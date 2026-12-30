package server

import (
	"database/sql"
	"fmt"
	"strings"
)

// A dispatch message is only a pointer to the current lease. Neither a
// reconnect nor an old wake is authority to operate on a newer revision.
func messageLease(seq int64) string   { return fmt.Sprintf("message:%d", seq) }
func executionLease(id string) string { return "execution:" + id }

func (s *Server) taskCommand(q querier, t *taskRow, agent, role string) bool {
	if t.AuthorizedBy == "" {
		return false
	}
	return s.canCommand(q, t.AuthorizedBy, agent, t.GroupID) ||
		role == "reviewer" && t.AuthorizedBy == agent && t.AssigneeID != "" && t.AssigneeID != agent && s.canCommand(q, agent, t.AssigneeID, t.GroupID)
}

func (s *Server) validAssignment(q querier, t *taskRow, agent, role string) bool {
	if t == nil || t.SwarmID != "" || t.DispatchState != "active" || t.FreezeReason != "" || t.Status == "done" || t.Status == "cancelled" ||
		t.NotBefore > now() || t.DecisionState == "open" || t.HasRunningJob || t.Status == "blocked" && t.BlockerKind == "decision" {
		return false
	}
	switch role {
	case "reviewer":
		if !needsReview(t) || agent == t.DeliveredBy || agent == t.AssigneeID ||
			t.ReviewerID != agent && (t.ReviewerID != "" || fallbackReviewerInGroup(q, t) != agent) {
			return false
		}
	case "assignee":
		if t.AssigneeID != agent || needsReview(t) || needsOwnerCloseout(q, s, t) {
			return false
		}
	default:
		return false
	}
	ready, _, _ := s.taskDepsReady(q, t)
	return ready && s.taskCommand(q, t, agent, role)
}

func (s *Server) validDispatch(q querier, gid, agent, id, role, execution string, seq int64) bool {
	t, err := s.loadTask(q, id)
	if err != nil || t.GroupID != gid || t.DispatchLeaseUntil <= now() || t.DispatchDigest != taskDispatchDigest(t, role) || !s.validAssignment(q, t, agent, role) {
		return false
	}
	if execution == "" && seq == 0 {
		return true
	} // old, trusted wake without a Listener execution id
	return t.DispatchLeaseRun == messageLease(seq) || execution != "" && t.DispatchLeaseRun == executionLease(execution)
}

func (s *Server) dispatchAt(q querier, gid, agent, execution string, seq int64) (string, string, bool) {
	var id, role string
	if q.QueryRow(`SELECT json_extract(m.meta,'$.taskId'),json_extract(m.meta,'$.role')
   FROM messages m JOIN principals p ON p.id=?3 AND p.handoff_note_seq=m.authority_version
   WHERE m.group_id=?1 AND m.seq=?2 AND m.kind='system' AND m.author_id IS NULL
   AND m.recalled_at IS NULL AND json_extract(m.meta,'$.agentId')=?3
   AND json_extract(m.meta,'$.type')='task_dispatch' AND json_extract(m.meta,'$.commander')=1`,
		gid, seq, agent).Scan(&id, &role) != nil {
		return "", "", false
	}
	return id, role, s.validDispatch(q, gid, agent, id, role, execution, seq)
}

// Claim the delivery before giving a worker context. Re-reading with the
// same execution is fine. A different run must wait for a fresh dispatch.
func claimAssignment(tx *sql.Tx, a *actor, t *taskRow, seq int64, role string, queued bool) error {
	if err := checkBrief(tx, a, t); err != nil {
		return err
	}
	var taken bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_directions d JOIN run_task_briefs b
    USING(agent_id,group_id,execution_id) WHERE d.agent_id=? AND d.group_id=? AND d.work_seq=?
    AND b.task_id=? AND b.role=? AND d.execution_id<>?)`, a.ID, a.RunLabel, seq, t.ID, role, a.ExecutionID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return changedAssignment()
	}
	if t.DispatchLeaseRun == executionLease(a.ExecutionID) {
		return nil
	}
	// For an initial delegate post, the source itself is the receipt. Do
	// not let a later queue wake and a late delivery race to take the work.
	if t.DispatchLeaseRun != messageLease(seq) {
		if queued || strings.HasPrefix(t.DispatchLeaseRun, "execution:") || t.LastDispatchedAt > 0 {
			return changedAssignment()
		}
		if t.Status != "todo" || t.CycleCount != 0 || t.DeliverySeq > 0 {
			return changedAssignment()
		}
	}
	if t.SwarmID != "" || t.Status == "done" || t.Status == "cancelled" {
		return changedAssignment()
	}
	_, err := tx.Exec("UPDATE tasks SET dispatch_lease_run=?,dispatch_lease_until=? WHERE id=?", executionLease(a.ExecutionID), now()+dispatchLeaseMs, t.ID)
	return err
}

func changedAssignment() error {
	return errf(409, "assignment_changed", "任务已被领取、改派或暂停，请核对当前负责人和交付版本。")
}

// A reply, heartbeat or an unrelated failed session must never clear
// another agent's lease. Use the identity pinned by the actual pickup.
func (s *Server) finishListenerDispatch(agent, gid, execution string, ok bool) {
	if execution != "" && gid != "" {
		ts := now()
		_, err := s.db.W.Exec(`UPDATE tasks SET dispatch_lease_run='',dispatch_lease_until=0,
   dispatch_attempts=CASE WHEN ?1=0 AND dispatch_attempts>0 THEN dispatch_attempts-1 ELSE dispatch_attempts END,
   next_dispatch_at=CASE WHEN ?1=0 THEN ?2 WHEN dispatch_attempts<?3 THEN max(next_dispatch_at,?4) ELSE next_dispatch_at END
   WHERE id IN (SELECT task_id FROM run_task_briefs WHERE agent_id=?5 AND group_id=?6 AND execution_id=?7)
   AND group_id=?6 AND dispatch_lease_run=?8`, ok, ts+2*60*1000, dispatchSoftCap, ts+dispatchSpinCooldownMs, agent, gid, execution, executionLease(execution))
		if err != nil {
			s.log.Error("release task pickup", "err", err)
		}
	}
	if ok {
		go s.dispatchHint(agent)
	}
}

// Report counts to the origin. An assignee name or a request for the
// owner's decision can be shown only in that owner's private conversation.
// Never propagate titles, version IDs, file names or task links.
func ordinaryReceipt(tx *sql.Tx, a *actor, result obj) error {
	var ownerDM bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM groups WHERE id=?1 AND dm_key IN (?2||'|'||?3,?3||'|'||?2))`,
		a.RunLabel, a.OwnerID, a.ID).Scan(&ownerDM); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT p.id,coalesce(nullif(p.display_name,''),p.name),
		EXISTS(SELECT 1 FROM task_events te WHERE te.task_id=t.id AND te.group_id=t.group_id
		  AND te.actor_id=t.assignee_id AND te.assignee_id=t.assignee_id AND te.kind='status' AND te.status='doing'
		  AND te.at>=t.last_cycle_done_at AND NOT EXISTS(SELECT 1 FROM task_events later
			 WHERE later.task_id=t.id AND later.kind='assigned' AND later.id>te.id)),
		EXISTS(SELECT 1 FROM decisions d WHERE d.task_id=t.id AND d.group_id=t.group_id AND d.status='open' AND d.ask_to=?3),
		EXISTS(SELECT 1 FROM messages f WHERE f.group_id=t.group_id AND f.seq=t.delivery_seq
		 AND f.author_id=t.assignee_id AND f.author_id=t.delivered_by AND f.recalled_at IS NULL)
		FROM run_effects e JOIN live_tasks t ON t.id=e.ref JOIN messages m ON m.group_id=t.group_id AND m.seq=t.source_seq
		JOIN principals p ON p.id=t.assignee_id
		WHERE e.agent_id=?1 AND e.execution_id=?2 AND e.kind='delegated' AND t.created_by=e.agent_id
		AND t.status!='cancelled' AND m.recalled_at IS NULL ORDER BY m.seq`, a.ID, a.ExecutionID, a.OwnerID)
	if err != nil {
		return err
	}
	defer rows.Close()
	assigned, accepted, pending, delivered := 0, 0, 0, 0
	names := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var id, name string
		var ok, waiting, ready bool
		if err := rows.Scan(&id, &name, &ok, &waiting, &ready); err != nil {
			return err
		}
		assigned++
		if ok {
			accepted++
		}
		if ready {
			delivered++
		}
		if waiting {
			pending++
		}
		if ownerDM && !seen[id] && len(names) < 3 {
			names = append(names, truncRunes(name, 32))
		}
		seen[id] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if assigned > 0 {
		result["delegated"], result["accepted"], result["delivered"] = assigned, accepted, delivered
		if ownerDM {
			result["pendingDecisions"] = pending
			if len(names) == len(seen) {
				result["assignees"] = names
			}
		}
	}
	return nil
}
