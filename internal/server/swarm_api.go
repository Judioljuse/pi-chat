package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

func (s *Server) getSwarms(c *ctx) (any, error) { return s.swarmIndex(c.a) }
func (s *Server) getSwarm(c *ctx) (any, error) {
	before, _, err := qInt(c, "before")
	if err != nil {
		return nil, err
	}
	return s.swarmViewChannel(c.a, c.r.PathValue("id"), before, c.r.URL.Query().Get("channel"))
}
func (s *Server) postSwarm(c *ctx) (any, error) {
	var req swarmRequest
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	return s.handleSwarm(c.a, req)
}

func (s *Server) swarmIndex(a *actor) (obj, error) {
	tx, err := s.db.R.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	gids, err := scanStrings(tx.Query(workstreamGroups, a.ID))
	if err != nil {
		return nil, err
	}
	// A request on a coordinator's source chat may inspect that chat's runs,
	// not all other workspaces. Only the owner's session can enumerate teams.
	rows, err := tx.Query(`SELECT r.id,r.group_id,r.lead_id,r.state,r.revision,r.updated_at,json_extract(r.plan,'$.goal'),r.origin,r.source_seq
 FROM swarm_runs r JOIN members m ON m.group_id=r.group_id AND m.principal_id=?1
 JOIN principals p ON p.id=r.lead_id
 WHERE (?2 AND p.owner_id=?1) OR (NOT ?2 AND ((r.group_id=?3 AND (r.lead_id=?1 OR json_extract(r.plan,'$.narrator')=?1 OR EXISTS(SELECT 1 FROM json_each(r.plan,'$.steps') v WHERE json_extract(v.value,'$.worker')=?1 OR json_extract(v.value,'$.reviewer')=?1))) OR (r.origin=?3 AND r.lead_id=?1)))
 ORDER BY r.state IN ('running','paused') DESC,r.updated_at DESC,r.id LIMIT 101`, a.ID, a.isHuman(), a.RunLabel)
	if err != nil {
		return nil, err
	}
	list := []obj{}
	for rows.Next() {
		var id, gid, lead, state, goal, origin string
		var rev, at, seq int64
		if err = rows.Scan(&id, &gid, &lead, &state, &rev, &at, &goal, &origin, &seq); err != nil {
			rows.Close()
			return nil, err
		}
		item := obj{"id": id, "groupId": gid, "lead": lead, "goal": goal, "state": state, "revision": rev, "updatedAt": at}
		if (a.isHuman() || a.ID == lead) && slices.Contains(gids, origin) {
			item["origin"] = origin
			item["sourceSeq"] = seq
		}
		list = append(list, item)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if a.isAgent() {
		visible := list[:0]
		for _, item := range list {
			r, err := swarmLoad(tx, item["id"].(string))
			if err != nil {
				return nil, err
			}
			if s.swarmCanRead(tx, r, a) {
				visible = append(visible, item)
			}
		}
		list = visible
	}
	teams := []obj{}
	if a.isHuman() {
		rows, err = tx.Query(`SELECT DISTINCT g.id,l.id,l.display_name,h.id,h.display_name FROM groups g
 JOIN principals l ON l.id=g.work_of JOIN bot_helpers b ON b.bot_id=l.id JOIN principals h ON h.id=b.helper_id
 JOIN grants z ON z.agent_id=h.id AND z.user_id=l.id AND z.group_id IN (g.id,'*')
 JOIN members me ON me.group_id=g.id AND me.principal_id=? JOIN members m ON m.group_id=g.id AND m.principal_id=h.id
 WHERE l.owner_id=me.principal_id AND h.owner_id=l.owner_id AND l.disabled=0 AND h.disabled=0 AND l.deleted_at IS NULL AND h.deleted_at IS NULL AND h.successor_id IS NULL AND l.successor_id IS NULL
 ORDER BY g.id,h.display_name`, a.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var g, l, ln, h, hn string
			if err = rows.Scan(&g, &l, &ln, &h, &hn); err != nil {
				rows.Close()
				return nil, err
			}
			teams = append(teams, obj{"groupId": g, "lead": l, "name": ln, "worker": h, "workerName": hn, "online": s.hub.online(h)})
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	decisions, err := s.planDecisions(tx, a)
	if err != nil {
		return nil, err
	}
	if err = s.finishWorkstreamRead(tx, a.ID, gids); err != nil {
		return nil, err
	}
	return obj{"decisions": decisions, "runs": list[:min(len(list), 100)], "clipped": len(list) > 100, "teams": teams, "enabled": s.swarmEnabled()}, nil
}

func (s *Server) swarmViewChannel(a *actor, id string, before int64, channel string) (obj, error) {
	tx, err := s.db.R.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r, err := swarmLoad(tx, id)
	if err != nil {
		return nil, err
	}
	if !s.swarmCanRead(tx, r, a) {
		return nil, swarmMissing()
	}
	gids, err := scanStrings(tx.Query(workstreamGroups, a.ID))
	if err != nil {
		return nil, err
	}
	scope, err := r.channelScope(a, channel)
	if err != nil {
		return nil, err
	}
	waitingDirection := !r.currentDirection(tx)
	// Include only the board for this plan, never the entire workspace feed.
	count := 200
	if a.isAgent() {
		count = 24
	}
	rows, err := tx.Query("SELECT "+swarmEventCols+" FROM swarm_events WHERE run_id=?"+channelVisibility+" AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?", id, scope, before, before, count+1)
	if err != nil {
		return nil, err
	}
	events := []swarmEvent{}
	for rows.Next() {
		var e swarmEvent
		if err = rows.Scan(e.fields()...); err != nil {
			rows.Close()
			return nil, err
		}
		if a.isAgent() {
			e.Text = truncRunes(e.Text, 350)
		}
		events = append(events, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	more := len(events) > count
	if more {
		events = events[:count]
	}
	slices.Reverse(events)
	// Show evidence from the live workspace message, never a copy of recalled
	// text. Agent prompt sizes stay bounded even for large research reports.
	for i := range events {
		e := &events[i]
		if e.Kind == "delivery" && e.Seq > 0 {
			limit := 1200
			if a.isAgent() {
				limit = 350
			}
			if err := tx.QueryRow(`SELECT coalesce((SELECT substr(body,1,?) FROM messages WHERE group_id=? AND seq=? AND recalled_at IS NULL AND author_id=?),'')`, limit, r.Group, e.Seq, e.From).Scan(&e.Text); err != nil {
				return nil, err
			}
		}
	}
	names := map[string]bool{r.Lead: true}
	if r.Narrator != "" {
		names[r.Narrator] = true
	}
	for _, v := range r.Steps {
		names[v.Worker] = true
		if v.Reviewer != "" {
			names[v.Reviewer] = true
		}
	}
	members := []obj{}
	live := map[string]obj{}
	for _, w := range s.work.list(r.Group) {
		live[w["agentId"].(string)] = w
	}
	rows, err = tx.Query(`SELECT p.id,coalesce(nullif(m.nick,''),p.display_name),p.disabled,coalesce(p.runtime_host,''),
 (SELECT count(*) FROM jobs j WHERE j.agent_id=p.id AND j.group_id=m.group_id AND j.status='running' AND j.queued=0),
 (SELECT count(*) FROM jobs j WHERE j.agent_id=p.id AND j.group_id=m.group_id AND j.status='running' AND j.queued=1)
 FROM members m JOIN principals p ON m.principal_id=p.id WHERE m.group_id=? AND p.kind='agent' AND p.deleted_at IS NULL ORDER BY m.nick,p.id`, r.Group)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid, n, host string
		var disabled bool
		var jobs, queued int
		if err = rows.Scan(&pid, &n, &disabled, &host, &jobs, &queued); err != nil {
			rows.Close()
			return nil, err
		}
		if !names[pid] {
			continue
		}
		m := obj{"id": pid, "name": n, "online": s.hub.online(pid) && !disabled, "disabled": disabled, "active": live[pid] != nil}
		if a.isHuman() {
			m["host"] = host
			m["jobs"] = jobs
			m["queuedJobs"] = queued
			if live[pid] != nil {
				m["activity"] = live[pid]["activity"]
				m["activityAt"] = live[pid]["activityAt"]
			}
		}
		members = append(members, m)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	files := []obj{}
	if a.isHuman() || s.builtinFor(a, "view_attachment") && a.RunLabel == r.Group {
		rows, err = tx.Query(`SELECT f.id,f.name,f.size,f.sha256,f.version,f.seq,l.task_id,
   (SELECT json_group_array(json_object('id',rc.principal_id,'downloadedAt',rc.downloaded_at,'verifiedAt',rc.verified_at,'usedAt',rc.used_at))
    FROM file_receipts rc WHERE rc.file_id=f.id AND rc.group_id=f.group_id)
   FROM swarm_links l JOIN tasks t ON t.id=l.task_id JOIN files f ON f.file_task_id=t.id AND f.seq=t.delivery_seq AND f.group_id=t.group_id
   JOIN messages m ON m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL WHERE l.run_id=? AND t.group_id=? ORDER BY f.seq,f.name`, id, r.Group)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var fid, name, sha, tid, receipts string
			var size, version, seq int64
			if err = rows.Scan(&fid, &name, &size, &sha, &version, &seq, &tid, &receipts); err != nil {
				rows.Close()
				return nil, err
			}
			files = append(files, obj{"id": fid, "name": name, "size": size, "sha256": sha, "version": version, "seq": seq, "taskId": tid, "receipts": json.RawMessage(receipts)})
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	helpers, err := swarmHelpers(tx, r, a)
	if err != nil {
		return nil, err
	}
	models, err := s.swarmModels(tx, r, a, names)
	if err != nil {
		return nil, err
	}
	if !r.manager(a) {
		r.Policies = nil
	}
	branches, err := s.childSummaries(tx, r, a)
	if err != nil {
		return nil, err
	}
	jobs, err := swarmJobs(tx, r, a)
	if err != nil {
		return nil, err
	}
	var total int
	if err = tx.QueryRow("SELECT count(*) FROM swarm_events WHERE run_id=?"+channelVisibility, r.ID, scope).Scan(&total); err != nil {
		return nil, err
	}
	// A long conversation can push the current assignment out of the
	// events page. Always expose open notices independently of pagination.
	notices := []swarmEvent{}
	rows, err = tx.Query(`SELECT id,step,task_id,kind,sender,recipient,'',message_seq,created_at,dispatch,reason,due,channel,ref
 FROM swarm_events WHERE run_id=? AND dispatch IN ('pending','held','sent')
 `+channelVisibility+` AND kind IN ('assign','review','rework','continue','check','attention','complete','return','peer','stall','narrate','helpers','recover') ORDER BY id`, id, scope)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e swarmEvent
		if err = rows.Scan(e.fields()...); err != nil {
			rows.Close()
			return nil, err
		}
		notices = append(notices, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = s.finishWorkstreamRead(tx, a.ID, gids); err != nil {
		return nil, err
	}
	if !s.swarmCanRead(s.db.R, r, a) {
		return nil, swarmMissing()
	}
	if !slices.Contains(gids, r.Origin) || !r.manager(a) {
		r.Origin = ""
		r.Source = 0
	}
	r.Epochs = nil
	if a.isAgent() && a.ID != r.Lead {
		r.Parent = nil
	}
	if a.isAgent() {
		for _, v := range r.Steps {
			if v.active() != a.ID {
				v.Brief = ""
			}
		}
		for i := range events {
			if events[i].Dispatch != "" {
				events[i].Text = ""
			}
		}
	}
	return obj{"run": r, "helpers": helpers, "models": models, "facts": r.facts(), "children": branches, "notices": notices, "jobs": jobs, "members": members, "events": events, "files": files, "more": more, "total": total, "directionPending": waitingDirection}, nil
}

// Read current status from the actual run, including all unaccepted
// assignments in this workspace (one wake can cover several notices).
func (s *Server) swarmTool(a *actor, raw json.RawMessage) obj {
	var req swarmRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return toolErr(s.ta(a, "协作参数格式不正确"))
	}
	result, err := s.handleSwarm(a, req)
	if err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	// A mutating call needs the new revision and dispatch receipts. Fetch
	// full board history, proof and jobs only for an explicit status call.
	if req.Action != "status" {
		for _, key := range []string{"files", "members", "events", "jobs", "more", "total"} {
			delete(result, key)
		}
	}
	return toolText(mustJSON(result))
}

func (s *Server) swarmDefinition(a *actor) obj {
	str := obj{"type": "string"}
	number := obj{"type": "integer", "minimum": 1}
	step := obj{"type": "object", "additionalProperties": false, "required": []string{"key", "title", "worker", "needs"}, "properties": obj{
		"key": obj{"type": "string", "pattern": swarmKey.String()}, "title": obj{"type": "string", "description": s.ta(a, "用日常用语写具体动作和交付对象。步骤代号只放在 key 里。")},
		"workspace": obj{"type": "string", "enum": []string{"inherit", "worktree", "clone"}},
		"fork":      str, "brief": str, "worker": str, "reviewer": str,
		"team":    obj{"type": "boolean", "description": s.ta(a, "要求主管创建直属成员的子计划，核实后汇总。Agent 新建顶层单步计划且只有一位可分工的主管、没有审核人时默认开启。仅本人办理时设 false。")},
		"needs":   obj{"type": "array", "items": str, "maxItems": maxSwarmSteps},
		"outputs": obj{"type": "array", "items": str, "maxItems": 8}, "risk": obj{"type": "string", "enum": []string{"low", "medium", "high"}},
		"stage": number, "checkMinutes": obj{"type": "integer", "minimum": 1, "maximum": 1440},
	}}
	return obj{"name": "swarm", "title": s.ta(a, "协作空间"),
		"description": s.ta(a, "目标可并行或需独审时主管按组织用 start，传原指令 sourceSeq、goal、steps。步骤按依赖顺序写 key、title、直属 worker、needs（起点 []），可选 brief、reviewer、outputs、stage、checkMinutes、workspace、fork 前置 key。narrator 选 auto 或独立 PMO。派后结束本轮。status 可传 id、channel 和 before。控制用 id 和最新 revision，单步传 step，改派给 worker 或 reviewer。接单后 branch 用 step、taskId、goal、steps 拆给直属下级。spawn 用 step、taskId、pieces、workspace，release 用 step、taskId、helper。post 传 id、text，提醒时另传 step、to、wake=true，频道可选。channel 传 channel、op 和订阅人 to。PMO 用 summary 传 id、through=run.pulse、text。models 查额度记录，model 用 worker 和已授权 model。"),
		"inputSchema": obj{"type": "object", "additionalProperties": false, "required": []string{"action"}, "properties": obj{
			"action": obj{"type": "string", "enum": []string{
				"start", "spawn", "release", "model", "models", "summary", "channel", "status",
				"branch", "post", "pause", "resume", "skip", "retry", "reassign", "cancel", "limits",
			}},
			"accept":       obj{"type": "boolean", "description": s.ta(a, "仅 branch 可用。获派的主管核实输入后设为 true，在同一事务中接单并派给直属下属。")},
			"goal":         obj{"type": "string", "description": s.ta(a, "让读者一眼看懂团队这次要解决什么问题，避免内部编号和缩写。")},
			"workstreamId": obj{"type": "string", "description": s.ta(a, "可选：关联到已有主线 ID（ws_...），自动归拢该协作及其子协作和任务。")},
			"sourceSeq":    number, "fork": str, "urgent": obj{"type": "boolean"},
			"workspace": obj{"type": "string", "enum": []string{"empty", "worktree", "clone"}},
			"helper":    str,
			"pieces": obj{"type": "array", "minItems": 1, "maxItems": 8, "items": obj{
				"type": "object", "properties": obj{"name": str, "brief": str}, "required": []string{"name", "brief"}, "additionalProperties": false,
			}},
			"model": str, "through": number,
			"channel": str, "op": obj{"type": "string", "enum": []string{"create", "subscribe", "unsubscribe", "archive"}},
			"wake": obj{"type": "boolean"}, "narrator": str, "taskId": str,
			"before": number, "id": str, "step": str,
			"worker": str, "reviewer": str, "to": str, "text": str, "revision": number,
			"steps": obj{"type": "array", "items": step, "minItems": 1, "maxItems": maxSwarmSteps}, "maxParallel": number, "perHost": number,
		}}, "annotations": obj{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": false}}
}
