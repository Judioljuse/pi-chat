package server

import (
	"database/sql"
	"regexp"
)

// A normal @message is not a delegation credential. Reserve the first
// single-manager handoff in a live planning turn, and only inside the
// sender's own workspace. A reply, broadcast, forward, or task dispatch
// must never become a second assignment.
func (s *Server) stampRelay(tx *sql.Tx, a *actor, gid string, seq int64, req *sendReq, ids []string, broadcast bool) error {
	if !opsCommander(a) || a.ExecutionID == "" || len(ids) != 1 || broadcast || req.meta != nil ||
		req.saveDelegation != nil || req.saveDecision != nil || req.ReplyTo != nil || len(req.Files) > 0 || !s.swarmEnabled() ||
		!handoffAction.MatchString(req.Text) || s.workspaceBot(tx, gid) != a.ID {
		return nil
	}
	r := &swarmRun{Group: gid, Lead: a.ID, Owner: a.OwnerID, Authority: a.AuthorityVersion, Origin: a.RunLabel}
	err := tx.QueryRow(`SELECT source_seq FROM swarm_intents i WHERE lead_id=?1 AND execution=?2 AND group_id=?3 AND authority=?4
	 AND outcome='planning' AND relay_seq=0 AND mode IN ('parallel','explicit')
	 AND NOT EXISTS(SELECT 1 FROM swarm_runs r WHERE r.lead_id=i.lead_id AND r.origin=i.group_id AND r.source_seq=i.source_seq)
	 AND NOT EXISTS(SELECT 1 FROM run_effects WHERE agent_id=?1 AND execution_id=?2 AND kind<>'progress')`, a.ID, a.ExecutionID, a.RunLabel, a.AuthorityVersion).Scan(&r.Source)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	to := ids[0]
	if !s.swarmLocalLeader(tx, r) || !s.swarmWorker(tx, r, to) || !s.planningTeam(tx, &swarmRun{Lead: to, Owner: r.Owner}) || checkDirections(tx, a) != nil {
		return nil
	}
	if err := r.bindWorker(tx, to); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE swarm_intents SET relay_group=?,relay_seq=?,recipient=?,recipient_version=?,outcome='relayed',updated_at=?
	 WHERE lead_id=? AND execution=?`, gid, seq, to, r.Epochs[to], now(), a.ID, a.ExecutionID)
	if err != nil {
		return err
	}
	req.meta = obj{"swarmRelay": obj{"agentId": to, "source": seq}}
	return nil
}

var handoffAction = regexp.MustCompile(`(?i)组织|安排|负责|分派|牵头|分工|派工|执行|并行|启动|立项|交付|独立审|协调|评估|核查|\b(assign|organize|lead|deliver|coordinate|delegate|parallel|audit|review)\b`) // i18n-ignore: Chinese and English handoff verbs, not user-facing text

// Recheck both live messages, members, grants, reporting lines and
// identity generations on every release, not just on the original wake.
func (s *Server) relayLive(q querier, r *swarmRun) bool {
	if r.RelaySeq == 0 {
		return true
	}
	var to string
	var epoch int64
	err := q.QueryRow(`SELECT i.recipient,i.recipient_version FROM swarm_intents i
	 JOIN messages m ON m.group_id=i.relay_group AND m.seq=i.relay_seq
	 JOIN mentions n ON n.group_id=m.group_id AND n.seq=m.seq AND n.target_id=i.recipient AND n.reason='mention'
	 WHERE i.group_id=? AND i.source_seq=? AND i.lead_id=? AND i.authority=? AND i.relay_group=? AND i.relay_seq=?
	 AND m.author_id=i.lead_id AND m.recalled_at IS NULL AND json_extract(m.via,'$.kind')='run'
	 AND json_extract(m.meta,'$.swarmRelay.agentId')=i.recipient AND json_extract(m.meta,'$.swarmRelay.source')=m.seq AND `+viaCommandsSQL("m"),
		r.Origin, r.Source, r.Lead, r.Authority, r.Group, r.RelaySeq).Scan(&to, &epoch)
	return err == nil && r.Epochs[to] == epoch && s.swarmWorker(q, r, to)
}

// Reconstruct the *original* command scope from the server receipt. No
// text from either participant supplies a principal, tier or origin here.
func (s *Server) relaySource(tx *sql.Tx, a *actor, seq int64) (*swarmRun, *actor, error) {
	r := &swarmRun{Group: a.RunLabel, RelaySeq: seq, Owner: a.OwnerID, Epochs: map[string]int64{a.ID: a.AuthorityVersion}}
	var execution string
	err := tx.QueryRow(`SELECT i.lead_id,i.authority,i.execution,i.group_id,i.source_seq,i.urgent,coalesce(r.id,'')
	 FROM swarm_intents i LEFT JOIN swarm_runs r ON r.lead_id=i.lead_id AND r.origin=i.group_id AND r.source_seq=i.source_seq
	 WHERE i.relay_group=? AND i.relay_seq=? AND i.recipient=? AND i.recipient_version=?`, r.Group, seq, a.ID, a.AuthorityVersion).
		Scan(&r.Lead, &r.Authority, &execution, &r.Origin, &r.Source, &r.Urgent, &r.ID)
	if err != nil || !s.swarmLocalLeader(tx, r) {
		return nil, nil, controlDenied()
	}
	sender := &actor{ID: r.Lead, Kind: "agent", OwnerID: r.Owner, AuthorityVersion: r.Authority, TokenKind: "run", Commander: true, RunLabel: r.Origin, ExecutionID: execution, Lang: a.Lang}
	if r.ID == "" {
		if err := checkDirections(tx, sender); err != nil {
			return nil, nil, err
		}
	}
	return r, sender, nil
}

// A lost receipt or an ordinary task created by either manager must not
// produce a second team. Check both in the same transaction as the start.
func requireUndispatched(tx *sql.Tx, managers ...*actor) error {
	for _, a := range managers {
		var dispatched bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_effects WHERE agent_id=? AND execution_id=? AND kind IN ('created','swarm'))`,
			a.ID, a.ExecutionID).Scan(&dispatched)
		if err != nil {
			return err
		}
		if dispatched {
			return swarmConflict()
		}
	}
	return nil
}

func (s *Server) resolveIntent(tx *sql.Tx, after *[]func(), a *actor, req *swarmRequest) (bool, *swarmRun, error) {
	var state, execution string
	var relay, epoch int64
	var urgent bool
	err := tx.QueryRow(`SELECT outcome,relay_seq,urgent,execution,authority FROM swarm_intents WHERE group_id=? AND source_seq=? AND lead_id=?`,
		a.RunLabel, req.SourceSeq, a.ID).Scan(&state, &relay, &urgent, &execution, &epoch)
	if err != nil && err != sql.ErrNoRows {
		return true, nil, err
	}
	direct := s.swarmSource(tx, &swarmRun{Lead: a.ID, Origin: a.RunLabel, Source: req.SourceSeq})
	if direct && err == sql.ErrNoRows {
		// Older listeners do not send a preflight. Keep them compatible,
		// but don't let a bound execution choose another human message.
		var bound bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM swarm_intents WHERE lead_id=? AND execution=?)`, a.ID, a.ExecutionID).Scan(&bound); err != nil {
			return true, nil, err
		}
		if bound {
			return true, nil, swarmConflict()
		}
		return false, nil, nil
	}
	if direct {
		if relay > 0 || state != "planning" || execution != a.ExecutionID || epoch != a.AuthorityVersion || !sourceInTurn(tx, a, req.SourceSeq) {
			return true, nil, swarmConflict()
		}
		if err := requireUndispatched(tx, a); err != nil {
			return true, nil, err
		}
		req.Urgent = urgent
		return false, nil, nil
	}
	if req.Lead != "" && req.Lead != a.ID {
		return true, nil, controlDenied()
	}
	p, sender, err := s.relaySource(tx, a, req.SourceSeq)
	if err != nil {
		return true, nil, err
	}
	if p.ID != "" {
		parent, err := swarmLoad(tx, p.ID)
		if err != nil {
			return true, nil, err
		}
		v := parent.step("team")
		if v == nil || v.Child == "" || v.Worker != a.ID || parent.RelaySeq != p.RelaySeq {
			return true, nil, swarmConflict()
		}
		child, err := swarmLoad(tx, v.Child)
		if err != nil || !s.swarmCanRead(tx, child, a) {
			return true, nil, swarmMissing()
		}
		return true, child, nil
	}
	if !sourceInTurn(tx, a, req.SourceSeq) || state != "planning" || execution != a.ExecutionID || epoch != a.AuthorityVersion {
		return true, nil, controlDenied()
	}
	if err := requireUndispatched(tx, a, sender); err != nil {
		return true, nil, err
	}
	child, err := s.acceptRelay(tx, after, a, sender, p, *req)
	return true, child, err
}

// A subordinate choosing start is accepting the existing handoff. Bind a
// parent card to that exact assignment, without posting or waking it again.
// Failure anywhere rolls back both levels and every scheduled effect.
func (s *Server) acceptRelay(tx *sql.Tx, after *[]func(), a, sender *actor, p *swarmRun, req swarmRequest) (*swarmRun, error) {
	var text string
	if err := tx.QueryRow(`SELECT body FROM messages WHERE group_id=? AND seq=?`, p.Group, p.RelaySeq).Scan(&text); err != nil {
		return nil, err
	}
	title := truncRunes(cleanProgress(text), 100)
	parent, err := s.swarmPlan(tx, sender, swarmRequest{Goal: title, SourceSeq: p.Source, Urgent: p.Urgent,
		Steps: []swarmSpec{{Key: "team", Title: title, Worker: a.ID, Team: new(true)}}})
	if err != nil {
		return nil, err
	}
	parent.RelaySeq = p.RelaySeq
	if err = s.registerSwarm(tx, after, sender, parent); err != nil {
		return nil, err
	}
	v := parent.Steps[0]
	task, err := s.createTaskTx(tx, after, sender, parent.Group, newTask{taskDependencies: taskDependencies{DependsOn: []string{}}, swarmID: parent.ID, swarmStep: v.Key, WorkstreamID: parent.WorkstreamID, Title: title, Goal: title,
		SourceSeq: p.RelaySeq, origin: taskOrigin{p.Origin, p.Source}, Status: "doing", Assignee: &v.Worker})
	if err != nil {
		return nil, err
	}
	v.Task = task["id"].(string)
	v.Version = task["scopeVersion"].(int64)
	v.State = "doing"
	v.Attempt = 1
	v.Started = now()
	v.resetCheck()
	if _, err = parent.record(tx, v, swarmEvent{Kind: "assign", From: parent.Lead, To: a.ID, Dispatch: "sent"}); err != nil {
		return nil, err
	}
	if err = parent.event(tx, v, "accepted", a.ID, parent.Lead, "", 0); err != nil {
		return nil, err
	}
	if err = s.swarmSave(tx, after, parent); err != nil {
		return nil, err
	}
	if err = s.swarmLink(tx, after, sender, parent); err != nil {
		return nil, err
	}
	req.ID, req.Step, req.TaskID, req.Revision = parent.ID, v.Key, v.Task, parent.Revision
	return s.branchTx(tx, after, a, req)
}

func (s *Server) swarmLink(tx *sql.Tx, after *[]func(), a *actor, r *swarmRun) error {
	if r.Source == 0 {
		return nil
	}
	_, err := s.systemMessageFor(tx, after, r.Origin, s.ta(a, "Swarm 协作已启动，可在任务中查看进度。"), obj{"type": "swarm_link", "swarmId": r.ID, "ownerId": r.Owner, "sourceSeq": r.Source}, "")
	return err
}
