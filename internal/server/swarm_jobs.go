package server

import "database/sql"

// Only the Listener's job command supplies this explicit link. Do not infer
// computer utilisation, task completion or a stop from agent presence.
func (s *Server) swarmJobLive(tx *sql.Tx, r *swarmRun, v *swarmStep, gid, agent, task string) bool {
	return r != nil && r.Group == gid && r.State == "running" && v.Task == task &&
		(v.State == "doing" || v.State == "review") && v.active() == agent &&
		s.swarmEnabled() && s.swarmLeader(tx, r) && s.swarmWorker(tx, r, agent) &&
		s.swarmWorker(tx, r, v.Worker) && (v.Reviewer == "" || s.swarmWorker(tx, r, v.Reviewer)) && r.currentDirection(tx) && r.inputsValid(tx, v) &&
		swarmNotified(tx, r, v, agent)
}

func (s *Server) swarmNewJob(tx *sql.Tx, after *[]func(), gid, agent, task, id string, queued bool) error {
	r, v, err := swarmTask(tx, task)
	if err != nil {
		return err
	}
	if !s.swarmJobLive(tx, r, v, gid, agent, task) || v.pendingTeam() || v.liveChild(tx) || swarmHasHelpers(tx, task) {
		return swarmConflict()
	}
	var running bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE swarm_task=? AND status='running')`, task).Scan(&running); err != nil {
		return err
	}
	if running {
		return errf(409, "swarm_job", "本步骤已有后台作业，请先核实原作业")
	}
	kind := "job_started"
	if queued {
		kind = "job_queued"
	}
	if err = r.event(tx, v, kind, agent, "", id, 0); err != nil {
		return err
	}
	if err = r.closeChecks(tx, v); err != nil {
		return err
	}
	v.resetCheck()
	return s.swarmSave(tx, after, r)
}

// Only a queued job can be stopped before execution. A running process
// remains visible until an exit report arrives (or the server marks it lost).
func (s *Server) swarmStartJob(tx *sql.Tx, after *[]func(), gid, agent, task, id string) (bool, error) {
	r, v, err := swarmTask(tx, task)
	if err != nil {
		return false, err
	}
	active := s.swarmJobLive(tx, r, v, gid, agent, task)
	kind := "job_started"
	if !active {
		kind = "job_skipped"
		if _, err = tx.Exec(`UPDATE jobs SET status='failed',ended_at=? WHERE id=? AND queued=1 AND status='running'`, now(), id); err != nil {
			return false, err
		}
	}
	if r == nil {
		return false, nil
	}
	_, err = r.record(tx, nil, swarmEvent{Key: v.Key, Task: task, Kind: kind, From: agent, Text: id})
	if err != nil {
		return false, err
	}
	if active {
		v.resetCheck()
	}
	return active, s.swarmSave(tx, after, r)
}

func (s *Server) swarmEndJob(tx *sql.Tx, after *[]func(), gid, agent, task, id, status, text string, meta obj) (int64, error) {
	r, v, err := swarmTask(tx, task)
	if err != nil || r == nil {
		return 0, err
	}
	// The existing job wake carries the result. Do not issue a second alarm
	// or let a result resurrect a retired step, even on a later reconnect.
	target, dispatch := "", ""
	kind := "job_" + status
	if meta["commander"] == true && s.swarmJobLive(tx, r, v, gid, agent, task) {
		target, dispatch = agent, "sent"
		if err = r.closeChecks(tx, v); err != nil {
			return 0, err
		}
		v.resetCheck()
	} else {
		meta["inactive"] = true
		meta["commander"] = false
	}
	meta["type"] = "swarm"
	meta["action"] = kind
	meta["swarmId"] = r.ID
	meta["step"] = v.Key
	meta["taskId"] = task
	meta["review"] = v.State == "review"
	// The listener registers a turn by event ID. Link the event and the
	// message in this transaction before publishing the wake.
	eventID, err := r.record(tx, nil, swarmEvent{Key: v.Key, Task: task, Kind: kind, To: target, Text: id, Dispatch: dispatch})
	if err != nil {
		return 0, err
	}
	if target != "" {
		meta["protocol"] = swarmProtocol
		meta["eventId"] = eventID
	}
	seq, err := s.systemMessageFor(tx, after, gid, text, meta, target)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec("UPDATE swarm_events SET message_seq=? WHERE id=?", seq, eventID); err != nil {
		return 0, err
	}
	if target == "" {
		// Reconsider any work held for this process. An obsolete result
		// never carries the authority to update the replacement.
		return 0, s.swarmAdvance(tx, after, r)
	}
	return seq, s.swarmSave(tx, after, r)
}

func swarmJobs(q querier, r *swarmRun, a *actor) ([]obj, error) {
	rows, err := q.Query(`SELECT j.id,j.agent_id,j.swarm_task,j.label,j.status,j.queued,j.started_at,coalesce(j.ended_at,0),j.exit_code
 FROM swarm_links l JOIN jobs j ON j.swarm_task=l.task_id WHERE l.run_id=? AND j.group_id=? AND (? OR j.agent_id=?)
 ORDER BY j.status='running' DESC,j.started_at DESC LIMIT 100`, r.ID, r.Group, a.isHuman(), a.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []obj{}
	for rows.Next() {
		var id, agent, task, label, state string
		var queued bool
		var at, end int64
		var code sql.NullInt64
		if err = rows.Scan(&id, &agent, &task, &label, &state, &queued, &at, &end, &code); err != nil {
			return nil, err
		}
		if queued && state == "running" {
			state = "queued"
		}
		if queued && state == "failed" && !code.Valid {
			state = "skipped"
		}
		x := obj{"id": id, "agentId": agent, "taskId": task, "label": label, "state": state, "startedAt": at, "endedAt": end}
		if code.Valid {
			x["exitCode"] = code.Int64
		}
		list = append(list, x)
	}
	return list, rows.Err()
}
