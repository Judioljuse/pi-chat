package server

import (
	"database/sql"
	"strings"
	"time"
)

// Keep a request separate from both the per-group read cursor and the run that
// happened to see it. Only a message from the addressed agent can cover it.
type requestStatus struct {
	GroupID   string `json:"groupId"`
	Seq       int64  `json:"seq"`
	AgentID   string `json:"agentId"`
	Nick      string `json:"nick"`
	CreatedAt int64  `json:"createdAt"`
	StartedAt int64  `json:"startedAt,omitempty"`
	ReadAt    int64  `json:"readAt,omitempty"`
	FirstAt   int64  `json:"firstAt,omitempty"`
	FirstKind string `json:"firstKind,omitempty"`
	UpdateAt  int64  `json:"updateAt,omitempty"`
	AnswerAt  int64  `json:"answerAt,omitempty"`
	FirstSeq  int64  `json:"firstSeq,omitempty"`
	AnswerSeq int64  `json:"answerSeq,omitempty"`
	Read      bool   `json:"read"`
}

const requestSelect = `SELECT d.group_id,d.seq,d.agent_id,d.created_at,coalesce(d.started_at,0),
 coalesce((SELECT min(r.reply_seq) FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id),0),
 coalesce((SELECT min(r.reply_seq) FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id AND r.progress=0),0),
 m.last_read_seq>=d.seq,m.nick,coalesce(d.read_at,0),
 coalesce((SELECT sent_at FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id ORDER BY reply_seq LIMIT 1),0),
 coalesce((SELECT response_kind FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id ORDER BY reply_seq LIMIT 1),''),
 coalesce((SELECT min(sent_at) FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id AND response_kind IN ('progress','answer')),0),
 coalesce((SELECT min(sent_at) FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id AND r.progress=0),0)
 FROM direct_requests d JOIN members m ON m.group_id=d.group_id AND m.principal_id=d.agent_id WHERE `

func requests(q querier, filter string, args ...any) ([]requestStatus, error) {
	rows, err := q.Query(requestSelect+filter, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []requestStatus{}
	for rows.Next() {
		var r requestStatus
		if err := rows.Scan(&r.GroupID, &r.Seq, &r.AgentID, &r.CreatedAt, &r.StartedAt, &r.FirstSeq, &r.AnswerSeq, &r.Read, &r.Nick, &r.ReadAt, &r.FirstAt, &r.FirstKind, &r.UpdateAt, &r.AnswerAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// A second index into the inbox for an installed listener, including requests
// which another fetch has read but no worker has picked up. Only a day's work
// may be recovered this way (the same bound as a run-token range).
func (s *Server) directInbox(a *actor) ([]requestStatus, error) {
	return requests(s.db.R, `d.agent_id=? AND d.started_at IS NULL AND d.created_at>? AND NOT EXISTS
	 (SELECT 1 FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id AND r.progress=0)
	 ORDER BY d.created_at DESC LIMIT 100`, a.ID, now()-24*time.Hour.Milliseconds())
}

func fillRequests(q querier, reader *actor, gid string, lo, hi int64, bySeq map[int64]obj) error {
	filter := `d.group_id=? AND d.seq BETWEEN ? AND ?`
	args := []any{gid, lo, hi}
	if reader.isAgent() {
		filter += " AND d.agent_id=?"
		args = append(args, reader.ID)
	}
	list, err := requests(q, filter, args...)
	if err != nil {
		return err
	}
	for _, r := range list {
		if m := bySeq[r.Seq]; m != nil {
			rr, _ := m["requests"].([]requestStatus)
			m["requests"] = append(rr, r)
		}
	}
	return nil
}

func (s *Server) emitRequests(tx *sql.Tx, after *[]func(), gid string, seq int64) error {
	list, err := requests(tx, `d.group_id=? AND d.seq=?`, gid, seq)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	return s.emit(tx, after, gid, "request_state", obj{"groupId": gid, "seq": seq, "requests": list})
}

func (s *Server) recordRequests(tx *sql.Tx, after *[]func(), a *actor, gid string, seq, at int64, req sendReq, targets []target, members map[string]gm, explicit []string, all bool) error {
	if a.isHuman() {
		// Exclude mass broadcasts, decisions and disabled/non-members. A direct
		// @ in the same post as @all is still an individual request.
		if req.saveDecision != nil || (len(req.Files) == 0 && courtesy(req.Text)) {
			return nil
		}
		for _, t := range targets {
			if m := members[t.id]; m.kind != "agent" || m.disabled {
				continue
			}
			if all && t.reason == "mention" {
				found := false
				for _, id := range explicit {
					if id == t.id {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			if _, err := tx.Exec(`INSERT INTO direct_requests(group_id,seq,agent_id,created_at,owner_direction) VALUES(?,?,?,?,?)`, gid, seq, t.id, at, b2i(req.meta["type"] != "clarification" && members[t.id].owner == a.ID && !shortAck(req.Text))); err != nil {
				return err
			}
		}
		return nil
	}
	if len(req.Covers) > 32 || len(req.Covers) > 0 && req.ReplyTo == nil {
		return badRequest("covers 需要 replyTo，最多关联 32 条请求")
	}
	if req.ReplyTo == nil || req.Response == "notice" {
		return nil
	}
	// An explicit coverage list may only include this agent's requests in the
	// same group. The ordinary ReplyTo may point at a system/legacy message.
	kind := "answer"
	switch {
	case req.brief:
		kind = "brief"
	case len(req.Files) == 0 && shortAck(req.Text):
		kind = "ack"
	case req.Response == "progress":
		kind = "progress"
	}
	seen := map[int64]bool{}
	for _, ref := range append(req.Covers, *req.ReplyTo) {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		res, err := tx.Exec(`INSERT INTO request_replies(group_id,seq,agent_id,reply_seq,progress,response_kind,sent_at)
		 SELECT group_id,seq,agent_id,?,?,?,? FROM direct_requests WHERE group_id=? AND seq=? AND agent_id=?`,
			seq, b2i(kind != "answer"), kind, at, gid, ref, a.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if ref != *req.ReplyTo {
				return badRequest("只能关联本群发给自己的请求")
			}
			continue
		}
		s.updateClarification(tx, after, gid, ref)
		if err := s.emitRequests(tx, after, gid, ref); err != nil {
			return err
		}
	}
	return nil
}

func shortAck(body string) bool {
	// i18n-ignore: punctuation in both languages.
	switch strings.ToLower(strings.Trim(strings.TrimSpace(body), "!！。.,，~～👍 ")) {
	case "收到", "好的", "好", "ok", "okay", "got it", "ack", "已收到", "明白", "收到了解", "了解", "已阅", "acknowledged", "": // i18n-ignore: common acknowledgements
		return true
	}
	return false
}

// The listener can use this small snapshot while the main worker is busy. Only
// owner DMs include delegated tasks from other groups, and then only where
// both principals are members. No files, task notes or private tool output.
func (s *Server) requestBrief(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	seq, _, err := qInt(c, "seq")
	if err != nil {
		return nil, err
	}
	if _, err := s.role(s.db.R, c.a, gid); err != nil {
		return nil, err
	}
	var sender, text, kind string
	var started int64
	err = s.db.R.QueryRow(`SELECT m.author_id,m.body,g.kind,coalesce(d.started_at,0)
	  FROM direct_requests d JOIN messages m ON m.group_id=d.group_id AND m.seq=d.seq JOIN groups g ON g.id=d.group_id
	  WHERE d.group_id=? AND d.seq=? AND d.agent_id=? AND d.created_at>? AND m.recalled_at IS NULL AND `+viaCommandsSQL("m")+` AND NOT EXISTS
	  (SELECT 1 FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id)`,
		gid, seq, c.a.ID, now()-time.Hour.Milliseconds()).Scan(&sender, &text, &kind, &started)
	if err == sql.ErrNoRows {
		return obj{"pending": false}, nil
	}
	if err != nil {
		return nil, err
	}
	if !s.canCommand(s.db.R, sender, c.a.ID, gid) || shortAck(text) {
		return obj{"pending": false}, nil
	}
	private := kind == "dm" && sender == c.a.OwnerID
	rows, err := s.db.R.Query(`SELECT substr(t.title,1,70),t.status,coalesce(a.display_name,''),t.updated_at,
 substr(t.goal,1,100),t.freeze_reason<>'',t.delivery_seq>0 AND t.independent_review=1 FROM live_tasks t
	 LEFT JOIN principals a ON a.id=t.assignee_id
	 WHERE NOT EXISTS(SELECT 1 FROM swarm_links WHERE task_id=t.id AND archived=1) AND (t.assignee_id=?1 OR t.created_by=?1 OR t.lead_id=?1) AND (t.status NOT IN ('done','cancelled') OR t.freeze_reason<>'') AND (t.group_id=?2 OR
	  (?3 AND EXISTS(SELECT 1 FROM members WHERE group_id=t.group_id AND principal_id=?1)
	      AND EXISTS(SELECT 1 FROM members WHERE group_id=t.group_id AND principal_id=?4)))
	 ORDER BY t.updated_at DESC LIMIT 3`, c.a.ID, gid, private, sender)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []obj{}
	for rows.Next() {
		var title, status, name, goal string
		var at int64
		var frozen, pending bool
		if err := rows.Scan(&title, &status, &name, &at, &goal, &frozen, &pending); err != nil {
			return nil, err
		}
		if frozen {
			status = "frozen"
		} else if pending {
			status = "review"
		}
		items = append(items, obj{"title": title, "goal": goal, "status": status, "assignee": name, "updatedAt": at})
	}
	result := obj{"pending": true, "ownerDM": private, "text": text, "startedAt": started, "tasks": items, "lang": s.actorLang(c.a)}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if sender == c.a.OwnerID && s.swarmEnabled() {
		if runs, e := s.swarmSnapshots(c.a.ID, sender, gid, private, false); e == nil && len(runs) > 0 {
			result["swarms"] = runs
		}
	}
	return result, nil
}

// Pin each execution at its first pickup. Minting a fresh token after a network
// outage must not let an older session silently adopt a more recent direction.
// The run's own group and the owner's DM can supersede it. Unrelated groups,
// broadcasts, simple acknowledgements and other people's messages cannot.
func pinDirections(tx *sql.Tx, agent, key, gid string, through int64) error {
	if key == "" {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO run_directions(agent_id,execution_id,group_id,through_seq,dm_seq,created_at,memory_generation)
 SELECT ?1,?2,?3,CASE WHEN ?4>0 THEN min(g.last_seq,?4) ELSE g.last_seq END,
 coalesce((SELECT max(d.seq) FROM direct_requests d JOIN groups dm ON dm.id=d.group_id
 WHERE d.agent_id=?1 AND d.owner_direction=1 AND dm.kind='dm' AND d.group_id<>?3),0),?5,coalesce((SELECT generation FROM memory_policies WHERE agent_id=?1),0)
 FROM groups g WHERE g.id=?3 ON CONFLICT DO NOTHING`, agent, key, gid, through, now())
	return err
}

func checkDirections(q querier, a *actor) error {
	if a.TokenKind != "run" || a.ExecutionID == "" || !a.Commander {
		return nil
	}
	var fresh bool
	err := q.QueryRow(`SELECT NOT EXISTS(
 SELECT 1 FROM direct_requests d JOIN groups g ON g.id=d.group_id
 WHERE d.agent_id=r.agent_id AND d.owner_direction=1
 AND ((d.group_id=r.group_id AND d.seq>r.through_seq)
   OR (g.kind='dm' AND d.group_id<>r.group_id AND d.seq>r.dm_seq)))
 FROM run_directions r WHERE r.agent_id=? AND r.execution_id=? AND r.group_id=?`, a.ID, a.ExecutionID, a.RunLabel).Scan(&fresh)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if !fresh {
		return errf(409, "direction_changed", "owner 有更新的直达消息。暂停原计划，保留当前结果，等新一轮核对目标后再派工或验收。")
	}
	return nil
}

// Build the owner list on demand. Include started-but-unanswered work and
// keep message bodies in the chat, where current membership is rechecked.
func (s *Server) pendingRequests(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	list, err := requests(s.db.R, `d.agent_id=?1 AND d.created_at>?2
 AND EXISTS(SELECT 1 FROM members WHERE group_id=d.group_id AND principal_id=?3)
 AND EXISTS(SELECT 1 FROM messages WHERE group_id=d.group_id AND seq=d.seq AND author_id=?3 AND recalled_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id AND r.progress=0)
 ORDER BY d.created_at DESC,d.group_id,d.seq DESC LIMIT 51`, id, now()-7*24*time.Hour.Milliseconds(), c.a.ID)
	if err != nil {
		return nil, err
	}
	return obj{"requests": list[:min(len(list), 50)], "hasMore": len(list) > 50}, nil
}

func courtesy(text string) bool {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(text), "。！!.,，👍 ")) { // i18n-ignore: punctuation
	case "谢谢", "多谢", "辛苦了", "收到", "已收到", "thanks", "thank you", "got it": // i18n-ignore: no question
		return true
	}
	return false
}
