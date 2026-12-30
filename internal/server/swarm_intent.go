package server

import (
	"database/sql"
	"slices"
	"time"
)

// These receipts have no execution side effects. Only a real swarm_runs row
// counts as a plan. The listener may lose a response or invent an ID.
type planRequest struct {
	Source    int64  `json:"sourceSeq"`
	Mode      string `json:"mode"`
	Transport string `json:"transport"`
	Urgent    bool   `json:"urgent"`
	Finish    bool   `json:"finish"`
}

func (s *Server) planIntent(c *ctx) (any, error) {
	var in planRequest
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	return s.updateIntent(c.a, in)
}

func (s *Server) updateIntent(a *actor, in planRequest) (obj, error) {
	restricted := a.TokenKind == "run" && a.RunTier == "restricted" && a.RunGroup == a.RunLabel && !in.Finish && in.Transport == "missing"
	if (!opsCommander(a) && !restricted) || a.ExecutionID == "" || in.Source < 1 ||
		!slices.Contains([]string{"parallel", "explicit", "declined", "continuation", "adaptive"}, in.Mode) ||
		!slices.Contains([]string{"mcp", "bridge", "missing"}, in.Transport) {
		return nil, controlDenied()
	}
	var result obj
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if err := currentActor(tx, a); err != nil {
			return err
		}
		if err := checkDirections(tx, a); err != nil {
			return err
		}
		if !sourceInTurn(tx, a, in.Source) {
			return controlDenied()
		}
		r := &swarmRun{Lead: a.ID, Owner: a.OwnerID, Authority: a.AuthorityVersion, Origin: a.RunLabel, Source: in.Source}
		if restricted {
			// An owner instruction can be capped locally. This diagnostic is
			// deliberately write-only and never authorises a relay or a start.
			if !s.swarmSource(tx, r) {
				return controlDenied()
			}
			t := now()
			_, err := tx.Exec(`INSERT INTO swarm_intents(group_id,source_seq,lead_id,execution,authority,mode,transport,urgent,outcome,created_at,updated_at)
			 VALUES(?,?,?,?,?,?,'missing',0,'restricted',?,?) ON CONFLICT DO NOTHING`, r.Origin, r.Source, r.Lead, a.ExecutionID, a.AuthorityVersion, in.Mode, t, t)
			result = obj{"outcome": "restricted"}
			return err
		}
		if _, err := tx.Exec(`DELETE FROM swarm_intents WHERE group_id=? AND source_seq=? AND lead_id=? AND outcome='restricted'`, r.Origin, r.Source, r.Lead); err != nil {
			return err
		}
		var parentID string
		if !s.swarmSource(tx, r) {
			p, _, err := s.relaySource(tx, a, in.Source)
			if err != nil {
				return controlDenied()
			}
			in.Urgent = p.Urgent
			parentID = p.ID
		}
		key := []any{r.Origin, r.Source, r.Lead}
		var execution, state string
		var epoch int64
		err := tx.QueryRow(`SELECT execution,outcome,authority FROM swarm_intents WHERE group_id=? AND source_seq=? AND lead_id=?`, key...).Scan(&execution, &state, &epoch)
		if err == sql.ErrNoRows {
			if in.Finish {
				return swarmConflict()
			}
			switch {
			case in.Mode == "declined" || in.Mode == "continuation":
				state = in.Mode
			case !s.swarmEnabled():
				state = "disabled"
			case in.Transport == "missing":
				state = "missing"
			case !s.planningTeam(tx, r):
				state = "no_team"
			default:
				state = "planning"
			}
			t := now()
			_, err = tx.Exec(`INSERT INTO swarm_intents(group_id,source_seq,lead_id,execution,authority,mode,transport,urgent,outcome,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, r.Origin, r.Source, r.Lead, a.ExecutionID, a.AuthorityVersion, in.Mode, in.Transport, b2i(in.Urgent), state, t, t)
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if execution != a.ExecutionID || epoch != a.AuthorityVersion {
			return swarmConflict()
		}
		var id string
		err = tx.QueryRow(`SELECT id FROM swarm_runs WHERE lead_id=?1 AND origin=?2 AND
		 ((source_seq=?3 AND ?4='') OR (?4<>'' AND id=(SELECT json_extract(plan,'$.steps[0].child') FROM swarm_runs WHERE id=?4)))`, r.Lead, r.Origin, r.Source, parentID).Scan(&id)
		if err == nil {
			state = "created"
		} else if err != sql.ErrNoRows {
			return err
		} else if in.Finish && state == "planning" {
			var wrote bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_effects WHERE agent_id=? AND execution_id=? AND kind<>'progress')`, a.ID, a.ExecutionID).Scan(&wrote); err != nil {
				return err
			}
			state = "no_receipt"
			if wrote {
				state = "other_action"
			}
		}
		if _, err = tx.Exec(`UPDATE swarm_intents SET outcome=?,updated_at=? WHERE lead_id=? AND execution=?`, state, now(), a.ID, a.ExecutionID); err != nil {
			return err
		}
		result = obj{"outcome": state, "runId": id, "urgent": in.Urgent}
		if id != "" {
			run, err := swarmLoad(tx, id)
			if err != nil || !s.swarmCanRead(tx, run, a) {
				return swarmMissing()
			}
			facts := run.facts()
			counts := obj{}
			for _, field := range []string{"total", "queued", "doing", "waiting", "blocked", "review", "done", "skipped"} {
				counts[field] = facts[field]
			}
			result["counts"] = counts
			// One root card is not proof the manager has assigned their team.
			// Return just the verified stage, without the private child run ID.
			if run.State == "running" && len(run.Steps) == 1 {
				v := run.Steps[0]
				switch {
				case v.pendingTeam():
					result["teamStage"] = v.State
				case v.needsTeam() && v.Child != "" && v.State == "doing":
					result["teamStage"] = "linked"
				}
			}
		}
		if in.Finish && id == "" {
			// Only report counts. A private workspace may contain names and
			// materials the user did not share with the origin group.
			var assigned, accepted int
			if err := tx.QueryRow(`SELECT count(*),coalesce(sum(EXISTS(SELECT 1 FROM task_events te
				WHERE te.task_id=t.id AND te.actor_id=t.assignee_id AND te.kind='status' AND te.status='doing')),0)
				FROM run_effects e JOIN live_tasks t ON t.id=e.ref JOIN messages m ON m.group_id=t.group_id AND m.seq=t.source_seq
				WHERE e.agent_id=? AND e.execution_id=? AND e.kind='delegated' AND t.created_by=e.agent_id
				AND t.status!='cancelled' AND t.assignee_id IS NOT NULL AND m.recalled_at IS NULL`, a.ID, a.ExecutionID).Scan(&assigned, &accepted); err != nil {
				return err
			}
			if assigned > 0 {
				result["delegated"], result["accepted"] = assigned, accepted
			}
		}
		// Routine decisions (including simple answers) do not generate board events.
		if in.Mode == "adaptive" && id == "" {
			return nil
		}
		return s.emit(tx, after, r.Origin, "swarm", obj{"groupId": r.Origin})
	})
	return result, err
}

// Limit planning to this turn's addressed message. A second invocation
// cannot revive an old command by passing a different sequence number.
func sourceInTurn(q querier, a *actor, seq int64) bool {
	var ok bool
	return q.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_directions x
	 JOIN messages m ON m.group_id=x.group_id AND m.seq=?4 AND m.recalled_at IS NULL
	 WHERE x.agent_id=?1 AND x.execution_id=?2 AND x.group_id=?3 AND x.through_seq>=?4
	 AND m.created_at>=?5 AND NOT EXISTS(SELECT 1 FROM direct_requests d WHERE d.agent_id=x.agent_id
	  AND d.group_id=x.group_id AND d.seq>?4 AND d.seq<=x.through_seq))`, a.ID, a.ExecutionID, a.RunLabel, seq, now()-(24*time.Hour).Milliseconds()).Scan(&ok) == nil && ok
}

func (s *Server) planningTeam(q querier, r *swarmRun) bool {
	if q.QueryRow(`SELECT id FROM groups WHERE work_of=?`, r.Lead).Scan(&r.Group) != nil {
		return false
	}
	ids, err := scanStrings(q.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=?`, r.Lead))
	return err == nil && slices.ContainsFunc(ids, func(id string) bool { return s.swarmWorker(q, r, id) })
}

// Owner only. Do not put execution IDs, the text of a DM, or a private
// workspace's existence into member snapshots or group broadcasts.
func (s *Server) planDecisions(tx *sql.Tx, a *actor) ([]obj, error) {
	list := []obj{}
	if !a.isHuman() {
		return list, nil
	}
	rows, err := tx.Query(`SELECT i.group_id,i.source_seq,i.lead_id,l.display_name,i.mode,i.transport,i.urgent,
	 i.outcome,i.updated_at,coalesce(r.id,c.id,'')
	 FROM swarm_intents i JOIN principals l ON l.id=i.lead_id AND l.owner_id=?1 AND l.deleted_at IS NULL
	 JOIN members me ON me.group_id=i.group_id AND me.principal_id=?1
	 JOIN messages m ON m.group_id=i.group_id AND m.seq=i.source_seq AND m.recalled_at IS NULL
	 LEFT JOIN swarm_runs r ON r.origin=i.group_id AND r.source_seq=i.source_seq AND r.lead_id=i.lead_id
	 LEFT JOIN swarm_intents p ON p.relay_group=i.group_id AND p.relay_seq=i.source_seq AND p.recipient=i.lead_id
	 LEFT JOIN swarm_runs root ON root.origin=p.group_id AND root.source_seq=p.source_seq AND root.lead_id=p.lead_id
	 LEFT JOIN swarm_runs c ON c.id=json_extract(root.plan,'$.steps[0].child') AND c.lead_id=i.lead_id
	 WHERE (i.mode<>'adaptive' OR r.id IS NOT NULL OR c.id IS NOT NULL) AND EXISTS(SELECT 1 FROM members mm WHERE mm.group_id=coalesce(r.group_id,c.group_id,i.group_id) AND mm.principal_id=?1)
	 ORDER BY i.updated_at DESC LIMIT 30`, a.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, lead, name, mode, transport, outcome, id string
		var seq, at int64
		var urgent bool
		if err = rows.Scan(&gid, &seq, &lead, &name, &mode, &transport, &urgent, &outcome, &at, &id); err != nil {
			return nil, err
		}
		if id != "" {
			outcome = "created"
		} else if outcome == "planning" && now()-at > (30*time.Minute).Milliseconds() {
			outcome = "no_receipt"
		}
		list = append(list, obj{"groupId": gid, "sourceSeq": seq, "lead": lead, "name": name, "mode": mode, "transport": transport, "urgent": urgent, "outcome": outcome, "runId": id, "updatedAt": at})
	}
	return list, rows.Err()
}
