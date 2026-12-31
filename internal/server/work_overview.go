package server

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// One read-only snapshot for the Tasks page and the small progress line in
// chat. There is no new kind of task or write-side projection to keep in sync.
// Only the human owner can see a plan. Reading a source chat is never enough.
type workPlan struct {
	ID        string            `json:"id"`
	Group     string            `json:"groupId"`
	Lead      string            `json:"lead"`
	Origin    string            `json:"origin,omitempty"`
	Source    int64             `json:"sourceSeq,omitempty"`
	State     string            `json:"state"`
	Created   int64             `json:"createdAt"`
	Updated   int64             `json:"updatedAt"`
	Goal         string            `json:"goal"`
	WorkstreamID string            `json:"workstreamId,omitempty"`
	Steps        []*swarmStep      `json:"steps"`
	Parent    *swarmParent      `json:"parent,omitempty"`
	Held      bool              `json:"heldByParent,omitempty"`
	Names     map[string]string `json:"names"`
	Execution map[string]int    `json:"execution,omitempty"`
}

const workPlanLimit = 150
const workTaskLimit = 2000

func (s *Server) getWorkOverview(c *ctx) (any, error) {
	user := c.a.ID
	gid := c.r.URL.Query().Get("groupId")
	var seqs []int64
	if gid != "" {
		for _, v := range strings.Split(c.r.URL.Query().Get("seqs"), ",") {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 || len(seqs) >= 200 {
				return nil, badRequest("请求参数无效")
			}
			seqs = append(seqs, n)
		}
	}
	tx, release, err := s.beginSnapshot(c.r.Context())
	if err != nil {
		return nil, err
	}
	defer release()
	gids, err := scanStrings(tx.Query(workstreamGroups, user))
	if err != nil {
		return nil, err
	}
	if gid != "" && !slices.Contains(gids, gid) {
		return nil, errForbidden()
	}

	// Chat mode follows explicit links only, then descends through the current
	// child pointers. Never correlate unrelated work by title, author or date.
	args := []any{user}
	from := ""
	planFilter := ""
	taskFilter := ""
	if gid != "" {
		args = append(args, gid, mustJSON(seqs))
		from = `WITH RECURSIVE source(seq) AS (
   SELECT seq FROM messages WHERE group_id=?2 AND seq IN (SELECT value FROM json_each(?3)) AND recalled_at IS NULL
  ), bound(id) AS (
   SELECT id FROM live_tasks WHERE group_id=?2 AND source_seq IN source
   UNION SELECT task_id FROM task_origins WHERE group_id=?2 AND seq IN source
  ), linked(id) AS (
   SELECT id FROM swarm_runs WHERE origin=?2 AND source_seq>0 AND source_seq IN source
   UNION SELECT run_id FROM swarm_links WHERE archived=0 AND task_id IN bound
   UNION SELECT json_extract(v.value,'$.child') FROM linked l JOIN swarm_runs r ON r.id=l.id
     JOIN members m ON m.group_id=r.group_id AND m.principal_id=?1
     JOIN json_each(r.plan,'$.steps') v
     WHERE json_extract(r.plan,'$.owner')=?1 AND json_extract(v.value,'$.child') IS NOT NULL
   UNION SELECT ch.value FROM linked l JOIN swarm_runs r ON r.id=l.id
     JOIN members m ON m.group_id=r.group_id AND m.principal_id=?1
     JOIN json_each(r.plan,'$.steps') v, json_each(v.value,'$.children') ch
     WHERE json_extract(r.plan,'$.owner')=?1 AND json_type(v.value,'$.children')='array'
  ) `
		planFilter = " AND r.id IN linked"
		taskFilter = ` AND t.id IN (SELECT id FROM bound UNION
    SELECT task_id FROM swarm_links WHERE archived=0 AND run_id IN (SELECT value FROM json_each(?4)))`
	}
	rows, err := tx.Query(from+`SELECT r.plan, EXISTS(SELECT 1 FROM messages m JOIN members v ON v.group_id=m.group_id
   WHERE m.group_id=r.origin AND m.seq=r.source_seq AND v.principal_id=?1 AND m.recalled_at IS NULL)
   FROM swarm_runs r JOIN members u ON u.group_id=r.group_id AND u.principal_id=?1
   WHERE json_extract(r.plan,'$.owner')=?1
   AND NOT (r.state IN ('completed','cancelled')
     AND EXISTS(SELECT 1 FROM swarm_links l JOIN task_trash b ON b.task_id=l.task_id WHERE l.run_id=r.id)
     AND NOT EXISTS(SELECT 1 FROM swarm_links l JOIN live_tasks t ON t.id=l.task_id WHERE l.run_id=r.id AND l.archived=0))
   `+planFilter+`
   ORDER BY r.state IN ('running','paused') DESC,r.updated_at DESC,r.id LIMIT `+strconv.Itoa(workPlanLimit+1), args...)
	if err != nil {
		return nil, err
	}
	plans := []*workPlan{}
	planIDs := []string{}
	byID := map[string]*workPlan{}
	clipped := false
	for rows.Next() {
		if len(plans) == workPlanLimit {
			clipped = true
			break
		}
		var raw []byte
		var visible bool
		var p workPlan
		if err := rows.Scan(&raw, &visible); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			rows.Close()
			return nil, err
		}
		if !visible {
			p.Origin = ""
			p.Source = 0
		}
		p.Names = map[string]string{}
		plans = append(plans, &p)
		planIDs = append(planIDs, p.ID)
		byID[p.ID] = &p
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	dispatch := map[string]string{}
	if err := c.r.Context().Err(); err != nil {
		return nil, err
	}
	if len(plans) > 0 {
		if err = fillWorkPlans(tx, byID, planIDs, dispatch, user); err != nil {
			return nil, err
		}
	}
	if err := c.r.Context().Err(); err != nil {
		return nil, err
	}
	if gid != "" {
		args = append(args, mustJSON(planIDs))
	}
	ts, err := scanTasks(tx.Query(from+taskSelect+` WHERE coalesce(sl.archived,0)=0 AND t.group_id IN
   (SELECT group_id FROM members WHERE principal_id=?1)`+taskFilter+taskOrder+" LIMIT "+strconv.Itoa(workTaskLimit+1), args...))
	if err != nil {
		return nil, err
	}
	if len(ts) > workTaskLimit {
		ts = ts[:workTaskLimit]
		clipped = true
	}
	tasks := s.tasksJSON(tx, user, ts)
	if gid != "" {
		// Notes and full specifications belong in the existing task detail.
		for _, task := range tasks {
			delete(task, "note")
			delete(task, "goal")
		}
	}
	if err := c.r.Context().Err(); err != nil {
		return nil, err
	}
	workstreams, err := s.listWorkstreamsForOwner(tx, user)
	if err != nil {
		return nil, err
	}
	jobs := []obj{}
	sinceJob := now() - 86400_000
	jrows, jerr := tx.Query(`SELECT id,agent_id,group_id,coalesce(task_id,''),coalesce(swarm_task,''),label,status,exit_code,queued,wait_note,started_at,coalesce(ended_at,0),heartbeat_at,last_output_at,tail_output,timeout_min
		FROM jobs
		WHERE group_id IN (SELECT value FROM json_each(?))
		AND (status='running' OR ended_at>=?)
		ORDER BY status='running' DESC, COALESCE(NULLIF(ended_at,0), started_at) DESC, id
		LIMIT 100`, mustJSON(gids), sinceJob)
	if jerr != nil {
		return nil, jerr
	}
	for jrows.Next() {
		var jid, aid, jgid, tid, stask, label, status, waitNote, tailOut string
		var exitCode sql.NullInt64
		var queued bool
		var startedAt, endedAt, heartbeatAt, lastOutAt int64
		var tmo int
		if err := jrows.Scan(&jid, &aid, &jgid, &tid, &stask, &label, &status, &exitCode, &queued, &waitNote, &startedAt, &endedAt, &heartbeatAt, &lastOutAt, &tailOut, &tmo); err != nil {
			jrows.Close()
			return nil, err
		}
		var code any
		if exitCode.Valid {
			code = exitCode.Int64
		}
		jobs = append(jobs, obj{
			"id": jid, "agentId": aid, "groupId": jgid, "taskId": tid, "swarmTask": stask,
			"label": label, "status": status, "exitCode": code, "queued": queued, "waitNote": waitNote,
			"startedAt": startedAt, "endedAt": endedAt, "heartbeatAt": heartbeatAt, "lastOutputAt": lastOutAt,
			"tailOutput": tailOut, "timeoutMin": tmo,
		})
	}
	jrows.Close()
	if err = jrows.Err(); err != nil {
		return nil, err
	}
	if err = s.finishWorkstreamRead(tx, user, gids); err != nil {
		return nil, err
	}
	working := []obj{}
	for _, g := range gids {
		for _, w := range s.work.list(g) {
			w["groupId"] = g
			working = append(working, w)
		}
	}
	agents := map[string]obj{}
	arows, aerr := s.db.R.Query(`SELECT DISTINCT p.id, COALESCE(p.last_seen_at,0) FROM principals p
		JOIN members m ON m.principal_id=p.id
		WHERE p.kind='agent' AND p.deleted_at IS NULL AND m.group_id IN (SELECT value FROM json_each(?))`, mustJSON(gids))
	if aerr == nil {
		for arows.Next() {
			var aid string
			var seen int64
			if arows.Scan(&aid, &seen) == nil {
				agents[aid] = obj{"online": s.hub.online(aid), "lastSeenAt": seen}
			}
		}
		arows.Close()
	}
	return etagJSON(c, obj{"tasks": tasks, "plans": plans, "workstreams": workstreams, "jobs": jobs, "working": working, "dispatch": dispatch, "clipped": clipped, "agents": agents})
}

func fillWorkPlans(tx *sql.Tx, plans map[string]*workPlan, ids []string, dispatch map[string]string, user string) error {
	// Retain the underlying plan and receipts in the Swarm audit. A removed
	// task must not reappear as a step with no card in the human overview.
	removed, err := scanStrings(tx.Query(`SELECT b.task_id FROM task_trash b JOIN swarm_links l ON l.task_id=b.task_id WHERE l.run_id IN (SELECT value FROM json_each(?))`, mustJSON(ids)))
	if err != nil {
		return err
	}
	if len(removed) > 0 {
		set := map[string]bool{}
		for _, id := range removed {
			set[id] = true
		}
		for _, p := range plans {
			p.Steps = slices.DeleteFunc(p.Steps, func(v *swarmStep) bool { return set[v.Task] })
		}
	}
	// Trim the projection, including parent and child pointers across a revoked
	// workspace. A retired child is history, not the current assignment.
	for _, p := range plans {
		if parent := p.Parent; parent != nil {
			valid := false
			if pp := plans[parent.ID]; pp != nil && pp.Group == parent.Group {
				for _, v := range pp.Steps {
					if v.Key == parent.Step && v.Task == parent.Task && v.Worker == p.Lead && (v.Child == p.ID || slices.Contains(v.Children, p.ID)) {
						valid = true
						break
					}
				}
			}
			if !valid {
				p.Parent = nil
			}
		}
	}
	for _, p := range plans {
		for _, v := range p.Steps {
			v.Brief = ""
			v.Fork = ""
			v.Outputs = nil
			v.Inputs = nil
			if child := plans[v.Child]; child == nil || child.Parent == nil || child.Parent.ID != p.ID || child.Parent.Step != v.Key {
				v.Child = ""
			}
			v.Children = slices.DeleteFunc(v.Children, func(cid string) bool {
				child := plans[cid]
				return child == nil || child.Parent == nil || child.Parent.ID != p.ID || child.Parent.Step != v.Key
			})
		}
	}
	rows, err := tx.Query(`SELECT r.id,m.principal_id,coalesce(nullif(m.nick,''),p.display_name) FROM json_each(?) x
   JOIN swarm_runs r ON r.id=x.value JOIN members m ON m.group_id=r.group_id JOIN principals p ON p.id=m.principal_id
   WHERE p.kind='agent' AND p.deleted_at IS NULL`, mustJSON(ids))
	if err != nil {
		return err
	}
	for rows.Next() {
		var rid, agent, n string
		if err = rows.Scan(&rid, &agent, &n); err != nil {
			rows.Close()
			return err
		}
		p := plans[rid]
		if p.Lead == agent {
			p.Names[agent] = n
			continue
		}
		for _, v := range p.Steps {
			if v.Worker == agent || v.Reviewer == agent {
				p.Names[agent] = n
				break
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = tx.Query(`SELECT e.run_id,e.task_id,e.step,e.recipient,e.dispatch FROM json_each(?) x
    JOIN swarm_events e ON e.run_id=x.value
    WHERE e.dispatch IN ('pending','held','sent') AND e.kind IN ('assign','review','continue','rework') ORDER BY e.id`, mustJSON(ids))
	if err != nil {
		return err
	}
	for rows.Next() {
		var rid, task, step, agent, state string
		if err = rows.Scan(&rid, &task, &step, &agent, &state); err != nil {
			rows.Close()
			return err
		}
		for _, v := range plans[rid].Steps {
			if v.Task != "" && v.Task == task && v.Key == step && v.active() == agent {
				dispatch[task] = state
				break
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	// Include retired assignments. A replacement must not hide a process
	// that has not yet exited. A stopped queue entry never started. A manual
	// release after lease expiry alone is not an exit acknowledgement.
	rows, err = tx.Query(`WITH execution(run,state) AS (
 SELECT l.run_id,CASE WHEN j.status='running' THEN 'running'
  WHEN j.exit_code IS NOT NULL THEN 'ended' ELSE 'unknown' END
 FROM json_each(?1) x JOIN swarm_links l ON l.run_id=x.value JOIN jobs j ON j.swarm_task=l.task_id
 JOIN principals p ON p.id=j.agent_id AND p.owner_id=?2 WHERE j.queued=0
 UNION ALL
 SELECT h.run_id,CASE WHEN h.reported_exit_at>0 OR h.state IN ('done','failed') THEN 'ended'
  WHEN h.state IN ('running','stopping') AND h.expires>?3 THEN h.state ELSE 'unknown' END
 FROM json_each(?1) x JOIN swarm_helpers h ON h.run_id=x.value
 JOIN principals p ON p.id=h.agent_id AND p.owner_id=?2 WHERE h.started_at>0
) SELECT run,state,count(*) FROM execution GROUP BY run,state`, mustJSON(ids), user, now())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rid, state string
		var count int
		if err = rows.Scan(&rid, &state, &count); err != nil {
			return err
		}
		p := plans[rid]
		if p.Execution == nil {
			p.Execution = map[string]int{}
		}
		p.Execution[state] = count
	}
	return rows.Err()
}
