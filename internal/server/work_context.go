package server

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
)

// A handoff is assembled at pickup, not at enqueue time. Never follow a
// task_origin into another group: the local brief is the disclosure boundary.
// The caller supplies a message number, never a group, principal or role.
type workTrigger struct {
	seq                       int64
	body, author, kind, event string
}

func (s *Server) workContext(c *ctx) (any, error) {
	var in struct {
		TriggerSeq int64 `json:"triggerSeq"`
		External   bool  `json:"external"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	a := c.a
	if a.ExecutionID == "" || a.RunLabel == "" || in.TriggerSeq < 1 {
		return nil, controlDenied()
	}
	out := obj{}
	err := s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if err := currentActor(tx, a); err != nil {
			return err
		}
		if _, err := s.role(tx, a, a.RunLabel); err != nil {
			return err
		}
		x := workTrigger{seq: in.TriggerSeq}
		err := tx.QueryRow(`SELECT m.body,coalesce(m.author_id,''),m.kind,coalesce(json_extract(m.meta,'$.type'),'')
          FROM messages m JOIN run_directions d ON d.group_id=m.group_id AND d.agent_id=?1 AND d.execution_id=?2
          WHERE m.group_id=?3 AND m.seq=?4 AND m.seq<=d.through_seq AND m.recalled_at IS NULL`,
			a.ID, a.ExecutionID, a.RunLabel, x.seq).Scan(&x.body, &x.author, &x.kind, &x.event)
		if err == sql.ErrNoRows {
			return controlDenied()
		}
		if err != nil {
			return err
		}
		// Pin the selected message and connector type across retries. The
		// same execution cannot subsequently pose as another role.
		result, err := tx.Exec(`UPDATE run_directions SET work_seq=?4,external_context=?5
		  WHERE agent_id=?1 AND execution_id=?2 AND group_id=?3 AND
		  (work_seq=0 OR (work_seq=?4 AND external_context=?5))`, a.ID, a.ExecutionID, a.RunLabel, x.seq, in.External)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return controlDenied()
		}
		task, role, err := s.pickupTask(tx, a, x)
		if err != nil {
			return err
		}
		if task != nil {
			h, err := s.handoff(tx, a, task, role)
			if err != nil {
				return err
			}
			out["handoff"] = h
		}
		return s.recallWork(tx, a, x, task, role, out, in.External)
	})
	return out, err
}

func (s *Server) pickupTask(tx *sql.Tx, a *actor, x workTrigger) (*taskRow, string, error) {
	id, role := a.DispatchTaskID, a.DispatchRole
	// A direct request takes precedence over a batched reminder.
	switch {
	case x.kind == "system" && x.event == "swarm":
		if !s.swarmCommand(tx, a.RunLabel, x.seq, a.ID) {
			return nil, "", nil
		}
		err := tx.QueryRow(`SELECT e.task_id FROM swarm_events e JOIN swarm_runs r ON r.id=e.run_id
            WHERE r.group_id=? AND e.message_seq=? AND e.recipient=? AND e.dispatch='sent'`, a.RunLabel, x.seq, a.ID).Scan(&id)
		if err != nil {
			return nil, "", err
		}
		role = ""
	case x.kind == "system" && x.event == "alarm" && opsCommander(a):
		if err := tx.QueryRow(`SELECT coalesce(json_extract(meta,'$.taskId'),'') FROM messages WHERE group_id=? AND seq=? AND json_extract(meta,'$.agentId')=?`, a.RunLabel, x.seq, a.ID).Scan(&id); err != nil {
			if err == sql.ErrNoRows {
				return nil, "", nil
			}
			return nil, "", err
		}
		role = ""
	case x.kind == "system" && x.event == "task_dispatch":
		target, roleNow, current := s.dispatchAt(tx, a.RunLabel, a.ID, a.ExecutionID, x.seq)
		if !current || id != "" && (target != id || roleNow != role) {
			return nil, "", changedAssignment()
		}
		id, role = target, roleNow
	case x.kind == "text" && x.author != "" && x.author != a.ID && opsCommander(a):
		// The post and the card are created atomically by delegate.
		if !directBoss(tx, a.ID, x.author) || s.workspaceBot(tx, a.RunLabel) != x.author {
			return nil, "", nil
		}
		err := tx.QueryRow(`SELECT t.id FROM live_tasks t JOIN task_assignments ta ON ta.task_id=t.id
            WHERE t.group_id=? AND t.source_seq=? AND t.created_by=? LIMIT 1`, a.RunLabel, x.seq, x.author).Scan(&id)
		if err == sql.ErrNoRows {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		role = "assignee"
	default:
		return nil, "", nil
	}
	if id == "" {
		return nil, "", nil
	}
	t, err := s.loadTask(tx, id)
	if err != nil {
		return nil, "", err
	}
	if t.GroupID != a.RunLabel || t.SwarmArchived {
		return nil, "", controlDenied()
	}
	switch {
	case a.ID == t.AssigneeID && (role == "" || role == "assignee"):
		role = "assignee"
	case (a.ID == t.ReviewerID || role == "reviewer" && t.ReviewerID == "" && fallbackReviewerInGroup(tx, t) == a.ID) && t.DeliveredBy != a.ID && t.DeliverySeq > 0 && (role == "" || role == "reviewer"):
		role = "reviewer"
	case a.ID == t.CreatedBy && (role == "" || role == "supervisor"):
		role = "supervisor"
	default:
		if x.kind == "text" || x.event == "task_dispatch" {
			return nil, "", changedAssignment()
		}
		return nil, "", nil
	}
	if !opsCommander(a) && !(role == "reviewer" && a.isReviewerScope(t.ID)) {
		return nil, "", nil
	}
	if x.kind == "text" || x.event == "task_dispatch" {
		if err := checkDirections(tx, a); err != nil {
			return nil, "", err
		}
		if err := claimAssignment(tx, a, t, x.seq, role, x.event == "task_dispatch"); err != nil {
			return nil, "", err
		}
	}
	return t, role, nil
}

// Store only identity/version information. The file list on the task page
// is historical and can span revisions. A worker must see the exact batch.
type inputVersion struct {
	Task     string `json:"taskId"`
	Scope    int64  `json:"scopeVersion"`
	Seq      int64  `json:"deliverySeq"`
	Cycle    int    `json:"cycle"`
	Status   string `json:"status"`
	Ready    bool   `json:"ready"`
	External bool   `json:"external,omitempty"`
}

func briefInputs(q querier, t *taskRow) ([]inputVersion, error) {
	inputs := []inputVersion{}
	if len(t.DependsOn) == 0 {
		return inputs, nil
	}
	rows, err := q.Query(`SELECT x.value,coalesce(p.scope_version,0),coalesce(p.delivery_seq,0),coalesce(p.cycle_count,0),
      coalesce(p.status,'missing'),coalesce(p.freeze_reason='' AND p.status='done' AND
        (p.delivery_seq=0 OR m.author_id=p.delivered_by) AND (p.independent_review=0 OR
         (p.reviewed_by IS NOT NULL AND p.reviewed_by<>p.delivered_by)),0),
      coalesce(p.group_id<>?2,0)
      FROM json_each(?1) x LEFT JOIN live_tasks p ON p.id=x.value
      LEFT JOIN messages m ON m.group_id=p.group_id AND m.seq=p.delivery_seq AND m.recalled_at IS NULL
      ORDER BY x.key`, mustJSON(t.DependsOn), t.GroupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v inputVersion
		if err := rows.Scan(&v.Task, &v.Scope, &v.Seq, &v.Cycle, &v.Status, &v.Ready, &v.External); err != nil {
			return nil, err
		}
		inputs = append(inputs, v)
	}
	return inputs, rows.Err()
}

func briefFiles(q querier, gid, id string, seq int64, reader string) ([]obj, error) {
	if seq <= 0 {
		return nil, nil
	}
	// Files from other groups are not inferred from project links. Only
	// same-room originals or an explicit, live forward are eligible.
	rows, err := q.Query(`SELECT DISTINCT f.id,f.name,f.version,
        CASE WHEN rc.used_at>=m.created_at THEN 'used' WHEN rc.verified_at>=m.created_at THEN 'verified'
             WHEN rc.downloaded_at>=m.created_at THEN 'downloaded' ELSE 'none' END
      FROM files f JOIN (
        SELECT id AS fid FROM files WHERE group_id=?1 AND seq=?3
        UNION SELECT file_id FROM task_deliverables WHERE group_id=?1 AND task_id=?2 AND bound_seq=?3 AND cycle_no=0
      ) b ON b.fid=f.id
      JOIN messages m ON m.group_id=?1 AND m.seq=?3 AND m.recalled_at IS NULL
      LEFT JOIN file_receipts rc ON rc.file_id=f.id AND rc.group_id=?1 AND rc.principal_id=?4
      WHERE (f.group_id=?1 OR EXISTS(SELECT 1 FROM forwarded_files fw JOIN messages m ON m.group_id=fw.group_id AND m.seq=fw.seq
           WHERE fw.file_id=f.id AND fw.group_id=?1 AND m.recalled_at IS NULL))
      AND (f.seq=0 OR EXISTS(SELECT 1 FROM messages m WHERE m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL))
      ORDER BY f.id LIMIT 21`, gid, id, seq, reader)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []obj
	for rows.Next() {
		var fid, name, receipt string
		var version int
		if err := rows.Scan(&fid, &name, &version, &receipt); err != nil {
			return nil, err
		}
		out = append(out, obj{"fileId": fid, "name": truncRunes(name, 96), "version": version, "receipt": receipt})
	}
	return out, rows.Err()
}

func (s *Server) handoff(tx *sql.Tx, a *actor, t *taskRow, role string) (obj, error) {
	inputs, err := briefInputs(tx, t)
	if err != nil {
		return nil, err
	}
	// Pin full versions on the server even when the worker cannot see a
	// linked workspace. Its content, identifiers and progress stay private.
	visible := slices.Clone(inputs)
	for i, in := range visible {
		if in.External {
			visible[i] = inputVersion{External: true, Status: "external"}
		}
	}
	h := obj{"taskId": t.ID, "scopeVersion": t.ScopeVersion, "cycle": t.CycleCount + 1, "role": role, "goal": t.Goal, "title": t.Title,
		"owner": t.AssigneeID, "reportTo": t.CreatedBy, "reviewer": t.ReviewerID, "independentReview": t.IndependentReview,
		"status": t.Status, "risk": t.Risk, "progress": truncRunes(t.Progress, 240), "blockedBy": truncRunes(t.BlockedBy, 240),
		"runningJob": t.HasRunningJob, "inputs": visible, "deliverySeq": t.DeliverySeq}
	if t.ReviewOf != "" {
		h["reviewOf"] = t.ReviewOf
	}
	if t.ReworkOf != "" {
		h["reworkOf"] = t.ReworkOf
	}
	if t.NotBefore > now() {
		h["notBefore"] = t.NotBefore
	}
	if t.FreezeReason != "" {
		h["freezeReason"] = truncRunes(t.FreezeReason, 240)
	}
	if t.DecisionState == "open" {
		h["waitingFor"] = "decision"
	}
	if t.DeliverySeq > 0 {
		author, err := deliveryAuthor(tx, t.GroupID, t.DeliverySeq)
		if err != nil || author != t.DeliveredBy {
			h["missingDelivery"], h["hold"] = true, true
		} else {
			h["deliveredBy"] = author
			if t.ReviewedBy != "" && t.ReviewedBy != author {
				h["reviewedBy"] = t.ReviewedBy
			}
			if needsReview(t) && role == "assignee" {
				h["hold"], h["waitingFor"] = true, "review"
			}
		}
	}
	if t.FreezeReason != "" || t.DecisionState == "open" || t.Status == "done" || t.Status == "cancelled" || t.NotBefore > now() {
		h["hold"] = true
	}
	if t.SwarmID == "" && len(inputs) > 0 {
		if ready, reason, _ := s.taskDepsReady(tx, t); !ready {
			h["hold"], h["waitingFor"] = true, reason
		}
	}
	if t.HasRunningJob {
		h["checkJobFirst"] = true
	}
	if t.SwarmID != "" {
		r, v, err := swarmTask(tx, t.ID)
		if err != nil {
			return nil, err
		}
		if v == nil || v.Task != t.ID || v.Version != t.ScopeVersion || !r.inputsValid(tx, v) {
			return nil, swarmConflict()
		}
		h["brief"], h["outputs"], h["team"] = v.Brief, v.Outputs, v.pendingTeam()
	} else {
		h["brief"] = truncRunes(t.Note, 600)
		var limits, acceptance string
		if err := tx.QueryRow("SELECT limits,acceptance FROM task_assignments WHERE task_id=?", t.ID).Scan(&limits, &acceptance); err == nil {
			h["limits"], h["acceptance"], h["requiresDelivery"] = limits, acceptance, true
		} else if err != sql.ErrNoRows {
			return nil, err
		}
		if t.SourceSeq.Valid {
			var text string
			err := tx.QueryRow(`SELECT body FROM messages WHERE group_id=? AND seq=? AND recalled_at IS NULL`, t.GroupID, t.SourceSeq.Int64).Scan(&text)
			if err == nil {
				h["sourceSeq"] = t.SourceSeq.Int64
				h["instruction"] = truncRunes(text, 1000)
				if len([]rune(text)) > 1000 {
					h["readFullSource"] = true
				}
			} else if err == sql.ErrNoRows {
				h["missingSource"], h["hold"] = true, true
			} else {
				return nil, err
			}
		}
	}
	if t.Rounds > 0 {
		var why string
		if err := tx.QueryRow(`SELECT detail FROM task_events WHERE group_id=? AND task_id=? AND kind='rejected' AND at>=? ORDER BY id DESC LIMIT 1`, t.GroupID, t.ID, t.LastCycleDoneAt).Scan(&why); err == nil {
			h["lastRejection"], h["rejectedSeq"] = why, t.RejectedSeq
		} else if err != sql.ErrNoRows {
			return nil, err
		}
	}
	materials := obj{}
	count := 0
	add := func(id string, seq int64) error {
		if seq <= 0 {
			return nil
		}
		if count >= maxTaskDeliverables {
			h["moreFiles"] = true
			return nil
		}
		list, err := briefFiles(tx, t.GroupID, id, seq, a.ID)
		if err != nil {
			return err
		}
		if len(list) > maxTaskDeliverables-count {
			h["moreFiles"] = true
			list = list[:maxTaskDeliverables-count]
		}
		if len(list) > 0 {
			materials[id] = list
			count += len(list)
		}
		return nil
	}
	if err := add(t.ID, t.DeliverySeq); err != nil {
		return nil, err
	}
	for _, in := range visible {
		if !in.External && (in.Ready || in.Task == t.ReviewOf || in.Task == t.ReworkOf) {
			if err := add(in.Task, in.Seq); err != nil {
				return nil, err
			}
		}
	}
	if count > 0 {
		h["files"] = materials
	}
	_, err = tx.Exec(`INSERT INTO run_task_briefs(agent_id,execution_id,group_id,task_id,role,scope_version,cycle,inputs)
      VALUES(?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, a.ID, a.ExecutionID, t.GroupID, t.ID, role, t.ScopeVersion, t.CycleCount, mustJSON(inputs))
	return h, err
}

func checkBrief(q querier, a *actor, t *taskRow) error {
	if a.ExecutionID == "" || a.TokenKind != "run" {
		return nil
	}
	var scope int64
	var cycle int
	var inputs string
	err := q.QueryRow(`SELECT scope_version,cycle,inputs FROM run_task_briefs
      WHERE agent_id=? AND execution_id=? AND group_id=? AND task_id=?`, a.ID, a.ExecutionID, t.GroupID, t.ID).Scan(&scope, &cycle, &inputs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	live, err := briefInputs(q, t)
	if err != nil {
		return err
	}
	if t.SourceSeq.Valid && t.SwarmID == "" {
		var intact bool
		if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE group_id=? AND seq=? AND recalled_at IS NULL)`, t.GroupID, t.SourceSeq.Int64).Scan(&intact); err != nil {
			return err
		}
		if !intact {
			return changedAssignment()
		}
	}
	if scope != t.ScopeVersion || cycle != t.CycleCount || strings.TrimSpace(inputs) != mustJSON(live) {
		return errf(409, "stale_handoff", "任务、轮次或前置交付有变化，请先核对最新版本再继续。")
	}
	return nil
}
