package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"pichat/internal/store"
)

// One personal, resumable job. The selected listener receives only a bounded
// batch. Its token cannot call any of the human preview/apply/restore paths.
type tidyAgent struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Models  []string `json:"models"`
	Current string   `json:"current"`
	Online  bool     `json:"online"`
	Epoch   int64    `json:"-"`
}

func (s *Server) tidyAgents(q querier, owner string) ([]tidyAgent, error) {
	rows, err := q.Query(`SELECT id,display_name,coalesce(runtime_listener,''),coalesce(run_model,''),handoff_note_seq
 FROM principals WHERE kind='agent' AND owner_id=? AND deleted_at IS NULL AND disabled=0 AND successor_id IS NULL ORDER BY display_name,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := []tidyAgent{}
	for rows.Next() {
		var a tidyAgent
		var raw string
		if err = rows.Scan(&a.ID, &a.Name, &raw, &a.Current, &a.Epoch); err != nil {
			return nil, err
		}
		a.Online = s.hub.online(a.ID)
		var l listenerReport
		if json.Unmarshal([]byte(raw), &l) == nil && l.Forward == "" {
			a.Models = cleanModels(l.TidyModels)
		}
		if a.Models == nil {
			a.Models = []string{}
		}
		agents = append(agents, a)
	}
	return agents, rows.Err()
}

type tidyJob struct {
	ID          string `json:"id"`
	Owner       string `json:"-"`
	Agent       string `json:"agentId"`
	Name        string `json:"agentName"`
	Model       string `json:"model"`
	Instruction string `json:"instruction"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty"`
	Total       int    `json:"total"`
	Ready       int    `json:"ready"`
	Failed      int    `json:"failed"`
	Skipped     int    `json:"skipped"`
	Active      int    `json:"active"`
	Applied     int    `json:"applied"`
	Removed     int    `json:"removed"`
	HasReadings bool   `json:"hasReadings"`
	Created     int64  `json:"createdAt"`
	Updated     int64  `json:"updatedAt"`
	Online      bool   `json:"online"`
	Lang        string `json:"-"`
	Epoch       int64  `json:"-"`
	Lease       string `json:"-"`
	Expires     int64  `json:"-"`
}

func (s *Server) loadTidy(q querier, owner string) (*tidyJob, error) {
	var j tidyJob
	err := q.QueryRow(`SELECT j.id,j.owner,coalesce(j.agent,''),coalesce(p.display_name,''),j.model,j.instruction,j.lang,j.epoch,j.state,j.error,j.total,
 j.created_at,j.updated_at,j.lease,j.expires,j.applied,j.removed,
 (SELECT count(*) FROM task_tidy_items WHERE job_id=j.id AND state='ready'),
 (SELECT count(*) FROM task_tidy_items WHERE job_id=j.id AND state='failed'),
 (SELECT count(*) FROM task_tidy_items WHERE job_id=j.id AND state='skipped' AND pos<=j.total),
 (SELECT count(*) FROM task_tidy_items WHERE job_id=j.id AND state='active'),
 EXISTS(SELECT 1 FROM task_readings WHERE user_id=j.owner)
 FROM task_tidy j LEFT JOIN principals p ON p.id=j.agent WHERE j.owner=?`, owner).
		Scan(&j.ID, &j.Owner, &j.Agent, &j.Name, &j.Model, &j.Instruction, &j.Lang, &j.Epoch, &j.State, &j.Error, &j.Total,
			&j.Created, &j.Updated, &j.Lease, &j.Expires, &j.Applied, &j.Removed, &j.Ready, &j.Failed, &j.Skipped, &j.Active, &j.HasReadings)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.Online = j.Agent != "" && s.hub.online(j.Agent)
	return &j, nil
}

const tidyVisible = ` WHERE coalesce(sl.archived,0)=0 AND t.group_id IN (SELECT group_id FROM members WHERE principal_id=?1)`

func (s *Server) tidyCounts(q querier, user string) (total, openCount, pendingOpen, pendingAll int, err error) {
	done := 0
	group, last := "", ""
	var lastTime int64
	for {
		ts, err := scanTasks(q.Query(taskSelect+tidyVisible+` AND ((t.status IN ('done','cancelled')),t.group_id,-t.updated_at,t.id)>(?2,?3,?4,?5) ORDER BY t.status IN ('done','cancelled'),t.group_id,t.updated_at DESC,t.id LIMIT 300`, user, done, group, lastTime, last))
		if err != nil {
			return 0, 0, 0, 0, err
		}
		readings, err := currentTaskReadings(q, user, ts)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		for i := range ts {
			t := &ts[i]
			total++
			_, fresh := readings[i]
			if t.Status != "done" && t.Status != "cancelled" {
				openCount++
				if !fresh {
					pendingOpen++
				}
			}
			if !fresh {
				pendingAll++
			}
			done, group, lastTime, last = b2i(t.Status == "done" || t.Status == "cancelled"), t.GroupID, -t.UpdatedAt, t.ID
		}
		if len(ts) < 300 {
			break
		}
	}
	return total, openCount, pendingOpen, pendingAll, nil
}

func (s *Server) tidyStatus(c *ctx) (any, error) {
	user := c.a.ID
	job, err := s.loadTidy(s.db.R, user)
	if err != nil {
		return nil, err
	}
	if c.r.URL.Query().Get("brief") == "1" {
		return obj{"job": job}, nil
	}
	agents, err := s.tidyAgents(s.db.R, user)
	if err != nil {
		return nil, err
	}
	total, openCount, pendingOpen, pendingAll, err := s.tidyCounts(s.db.R, user)
	return obj{"agents": agents, "job": job, "count": total, "openCount": openCount, "pendingOpenCount": pendingOpen, "pendingCount": pendingAll}, err
}

type tidyRequest struct {
	ID, Action, AgentID, Model, Instruction, Scope string
	RemoveIDs                                      []string
	Draft                                          *readingDraft
	Total                                          int
}

func (s *Server) tidyModel(q querier, user, id, model string) (int64, error) {
	agents, err := s.tidyAgents(q, user)
	if err != nil {
		return 0, err
	}
	for _, a := range agents {
		if a.ID == id && a.Online && slices.Contains(a.Models, model) {
			return a.Epoch, nil
		}
	}
	return 0, errf(409, "model_unavailable", "请选择自己在线且支持整理的 Agent 和模型")
}

func (s *Server) startTidy(tx *sql.Tx, c *ctx, req tidyRequest) error {
	user := c.a.ID
	epoch, err := s.tidyModel(tx, user, req.AgentID, req.Model)
	if err != nil {
		return err
	}
	scope := strings.TrimSpace(req.Scope)
	if scope == "" {
		scope = "all"
	}
	switch scope {
	case "all", "open", "pending", "pending-open":
	default:
		return badRequest("请求参数无效")
	}
	if req.Total < 1 || utf8.RuneCountInString(req.Instruction) > 600 {
		return badRequest("请求参数无效")
	}
	incremental := scope == "pending" || scope == "pending-open"
	id := store.NewID("tidy_")
	at := now()
	if _, err = tx.Exec(`DELETE FROM task_tidy WHERE owner=?`, user); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO task_tidy(id,owner,agent,epoch,model,instruction,lang,state,created_at,updated_at,total)
 VALUES(?,?,?,?,?,?,?,'running',?,?,?)`, id, user, req.AgentID, epoch, req.Model, strings.TrimSpace(req.Instruction), c.lang, at, at, req.Total)
	if err != nil {
		return err
	}
	// Unfinished work comes first, even when a listener reaches its daily allowance.
	// Keep only a compact search document per task. Page full notes and
	// evidence independently of the 2,000-row overview cap.
	groups := make(map[string][]tidyDocument)
	stmt, err := tx.Prepare(`INSERT INTO task_tidy_items(job_id,pos,task_id,digest) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	pos := 0
	done := 0
	group, last := "", ""
	var lastTime int64
	onlyOpen := scope == "open" || scope == "pending-open"
	// Other visible tasks can explain the selected work. Give them positions
	// outside the editable range; only actually referenced peers are stored.
	peerPos := req.Total
	for {
		ts, err := scanTasks(tx.Query(taskSelect+tidyVisible+` AND ((t.status IN ('done','cancelled')),t.group_id,-t.updated_at,t.id)>(?2,?3,?4,?5) ORDER BY t.status IN ('done','cancelled'),t.group_id,t.updated_at DESC,t.id LIMIT 300`, user, done, group, lastTime, last))
		if err != nil {
			return err
		}
		var existing map[int]taskReading
		if incremental {
			if existing, err = currentTaskReadings(tx, user, ts); err != nil {
				return err
			}
		}
		for i := range ts {
			t := &ts[i]
			digest := taskDigest(t)
			done, group, lastTime, last = b2i(t.Status == "done" || t.Status == "cancelled"), t.GroupID, -t.UpdatedAt, t.ID
			_, fresh := existing[i]
			if fresh || (onlyOpen && (t.Status == "done" || t.Status == "cancelled")) {
				peerPos++
				d := tidyDoc(t, peerPos)
				d.contextDigest = digest
				groups[t.GroupID] = append(groups[t.GroupID], d)
				continue
			}
			pos++
			groups[t.GroupID] = append(groups[t.GroupID], tidyDoc(t, pos))
			if _, err = stmt.Exec(id, pos, t.ID, digest); err != nil {
				return err
			}
		}
		if len(ts) < 300 {
			break
		}
	}
	if pos != req.Total {
		return historyChanged()
	}
	return saveTidyContext(tx, id, groups)
}

func (s *Server) tidySignal(after *[]func(), to, kind string) {
	*after = append(*after, func() { s.hub.send(to, encodeEvent(0, kind, obj{})) })
}

func (s *Server) tidyAction(c *ctx) (any, error) {
	var req tidyRequest
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	user := c.a.ID
	var result *tidyJob
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		job, err := s.loadTidy(tx, user)
		if err != nil {
			return err
		}
		if req.Action != "start" && req.Action != "import" && (job == nil || job.ID != req.ID) {
			return historyChanged()
		}
		switch req.Action {
		case "start", "import":
			if job != nil && (job.State == "running" || job.State == "review" || job.State == "paused") {
				return historyChanged()
			}
			if req.Action == "import" {
				if err = s.importTidy(tx, c, req.Draft); err != nil {
					return err
				}
				break
			}
			if err = s.startTidy(tx, c, req); err != nil {
				return err
			}
			s.tidySignal(after, req.AgentID, "task_tidy")
		case "cancel":
			if job.State != "running" && job.State != "review" && job.State != "paused" {
				return historyChanged()
			}
			if _, err = tx.Exec(`UPDATE task_tidy SET state='cancelled',lease='',expires=0,error='',instruction='',updated_at=? WHERE id=?`, now(), job.ID); err != nil {
				return err
			}
			if _, err = tx.Exec(`DELETE FROM task_tidy_items WHERE job_id=?`, job.ID); err != nil {
				return err
			}
			if job.Agent != "" {
				*after = append(*after, func() { s.hub.send(job.Agent, encodeEvent(0, "task_tidy_cancel", obj{"id": job.ID})) })
			}
		case "retry":
			if job.State != "paused" && !(job.State == "review" && job.Failed > 0) {
				return historyChanged()
			}
			epoch, err := s.tidyModel(tx, user, job.Agent, job.Model)
			if err != nil {
				return err
			}
			if epoch != job.Epoch {
				return authorityChanged()
			}
			if _, err = tx.Exec(`UPDATE task_tidy_items SET state='queued',attempts=CASE WHEN state='failed' AND ? THEN 1 ELSE 0 END,lease='',expires=0 WHERE job_id=? AND state IN ('queued','active','failed')`, job.Error == "invalid" || job.Error == "timeout", job.ID); err != nil {
				return err
			}
			if _, err = tx.Exec(`UPDATE task_tidy SET state='running',lease='',expires=0,error='',updated_at=? WHERE id=?`, now(), job.ID); err != nil {
				return err
			}
			s.tidySignal(after, job.Agent, "task_tidy")
		case "apply":
			if job.State != "review" && job.State != "paused" {
				return historyChanged()
			}
			if err = s.applyTidy(tx, after, job, req.RemoveIDs); err != nil {
				return err
			}
			s.tidySignal(after, user, "task_reset")
		case "reset-prior":
			// Cancelling a new pass or undoing a partial pass can leave
			// personal summaries whose generating job no longer exists.
			if (job.State != "cancelled" && job.State != "applied") || job.Applied != 0 || !job.HasReadings {
				return historyChanged()
			}
			if _, err = tx.Exec(`DELETE FROM task_readings WHERE user_id=?`, user); err != nil {
				return err
			}
			s.tidySignal(after, user, "task_reset")
		case "reset":
			if job.State != "applied" {
				return historyChanged()
			}
			if _, err = tx.Exec(`DELETE FROM task_readings WHERE user_id=? AND job_id=?`, user, job.ID); err != nil {
				return err
			}
			if _, err = tx.Exec(`UPDATE task_tidy SET applied=0,updated_at=? WHERE id=?`, now(), job.ID); err != nil {
				return err
			}
			s.tidySignal(after, user, "task_reset")
		default:
			return badRequest("请求参数无效")
		}
		result, err = s.loadTidy(tx, user)
		if err == nil {
			s.tidySignal(after, user, "task_tidy_progress")
		}
		return err
	})
	return obj{"job": result}, err
}
