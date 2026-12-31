package server

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"pichat/internal/i18n"
)

// While a newer owner request awaits an answer, do not start further
// work or sign off the old plan. The existing run-direction check still
// rejects old coordinator executions even after a newer reply.
func (r *swarmRun) localDirection(q querier) bool {
	var ok bool
	return q.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM direct_requests d JOIN groups g ON g.id=d.group_id
 WHERE d.agent_id=? AND d.owner_direction=1 AND (d.group_id IN (?,?) OR g.kind='dm') AND d.created_at>?
 AND NOT EXISTS (SELECT 1 FROM request_replies rr WHERE rr.group_id=d.group_id AND rr.seq=d.seq AND rr.agent_id=d.agent_id AND rr.progress=0))`,
		r.Lead, r.Origin, r.Group, r.Adopted).Scan(&ok) == nil && ok
}
func (r *swarmRun) inputsValid(q querier, v *swarmStep) bool {
	if len(v.Needs) != len(v.Inputs) {
		return false
	}
	for i, in := range v.Inputs {
		p := r.step(v.Needs[i])
		if p == nil || p.State != "done" || p.Task != in.Task || p.Version != in.Version || p.Seq != in.Seq {
			return false
		}
		var ok bool
		if q.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks t JOIN messages m ON m.group_id=t.group_id AND m.seq=t.delivery_seq
 WHERE t.id=? AND t.group_id=? AND t.scope_version=? AND t.delivery_seq=? AND t.status='done' AND t.freeze_reason=''
 AND t.delivered_by=? AND t.assignee_id=t.delivered_by AND m.recalled_at IS NULL AND m.author_id=t.delivered_by
 AND (t.independent_review=0 OR (t.reviewed_by=t.reviewer_id AND t.reviewed_by<>t.delivered_by)))`, in.Task, r.Group, in.Version, in.Seq, p.Worker).Scan(&ok) != nil || !ok {
			return false
		}
	}
	return true
}

// A required batch is one immutable task-linked message. Each named file
// must be present exactly once. Receipts are scoped to this recipient and
// this version, never inferred from another worker's download.
func (r *swarmRun) checkFiles(q querier, v *swarmStep, seq int64, reader string, used bool) error {
	if len(v.Outputs) == 0 {
		return nil
	}
	for _, name := range v.Outputs {
		var n, verified, consumed int
		err := q.QueryRow(`SELECT count(*),count(rc.verified_at),count(rc.used_at) FROM files f
 JOIN messages m ON m.group_id=f.group_id AND m.seq=f.seq AND m.recalled_at IS NULL
 LEFT JOIN file_receipts rc ON rc.file_id=f.id AND rc.group_id=f.group_id AND rc.principal_id=?
 WHERE f.group_id=? AND f.seq=? AND f.file_task_id=? AND f.uploader_id=? AND f.name=?`, reader, r.Group, seq, v.Task, v.Worker, name).Scan(&n, &verified, &consumed)
		if err != nil {
			return err
		}
		if n != 1 {
			return errf(409, "swarm_batch", "同一条交付消息必须绑定任务并包含指定文件 %s", name)
		}
		if reader != "" && verified != 1 {
			return errf(409, "swarm_input", "请先下载并校验指定版本 %s", name)
		}
		if used && consumed != 1 {
			return errf(409, "swarm_unused", "请确认实际使用的输入版本 %s", name)
		}
	}
	return nil
}
func (v *swarmStep) resetCheck() {
	v.Updated = now()
	v.Reminders = 0
	v.Due = 0
	if v.State == "queued" || v.State == "doing" || v.State == "review" {
		v.Due = v.Updated + int64(v.CheckMinutes)*time.Minute.Milliseconds()
	}
}
func (v *swarmStep) active() string {
	switch v.State {
	case "queued", "doing":
		return v.Worker
	case "review":
		return v.Reviewer
	}
	return ""
}
func swarmMachine(q querier, id string) string {
	var host string
	q.QueryRow("SELECT coalesce(runtime_host,'') FROM principals WHERE id=?", id).Scan(&host)
	if host == "" {
		return "@" + id
	}
	return host
}
func (s *Server) swarmRelease(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep) error {
	if v.State == "ready_rework" {
		v.State = "doing"
		v.Reason = ""
		v.resetCheck()
		return s.swarmNotify(tx, after, r, v, "rework", v.Worker, i18n.T(s.langOf(v.Worker), "Swarm %s 步骤 %s 被退回。查看任务 %s 的审核意见，重新交付新版本。", r.ID, v.Key, v.Task))
	}
	if v.State == "ready_review" {
		if err := r.closeChecks(tx, v); err != nil {
			return err
		}
		v.State = "review"
		v.Reason = ""
		v.resetCheck()
		return s.swarmNotify(tx, after, r, v, "review", v.Reviewer, s.swarmBrief(tx, r, v, "review"))
	}
	deps := []string{}
	v.Inputs = nil
	for _, key := range v.Needs {
		up := r.step(key)
		v.Inputs = append(v.Inputs, swarmInput{up.Task, up.Version, up.Seq})
		deps = append(deps, up.Task)
	}
	if !r.inputsValid(tx, v) {
		v.Reason = "inputs"
		v.Due = now() + 60000
		return nil
	}
	lead := &actor{ID: r.Lead, Kind: "agent", OwnerID: r.Owner, TokenKind: "agent", AuthorityVersion: r.Authority}
	var origin taskOrigin
	if r.Source > 0 {
		origin = taskOrigin{r.Origin, r.Source}
	}
	task, err := s.createTaskTx(tx, after, lead, r.Group, newTask{origin: origin,
		swarmID: r.ID, swarmStep: v.Key, WorkstreamID: r.WorkstreamID,
		taskDependencies: taskDependencies{DependsOn: deps}, Title: v.Title, Note: v.Brief, Assignee: &v.Worker,
		IndependentReview: v.Reviewer != "", ReviewerID: v.Reviewer, Goal: r.Goal, Risk: v.Risk,
	})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.status == 429 {
			v.Reason = "budget"
			v.Due = now() + 60000
			return nil
		}
		return err
	}
	v.Task = task["id"].(string)
	v.Version = task["scopeVersion"].(int64)
	v.State = "queued"
	v.Reason = ""
	v.Attempt++
	v.resetCheck()
	v.Started = v.Updated
	return s.swarmNotify(tx, after, r, v, "assign", v.Worker, s.swarmBrief(tx, r, v, "assign"))
}

// Advance only the earliest unfinished stage. Within it, explicit edges
// release independently. Count an auditor once and serialize that auditor's
// own assignments with reviews. Unknown hosts never collapse into one host.
func (s *Server) swarmAdvance(tx *sql.Tx, after *[]func(), r *swarmRun) error {
	if r.State != "running" {
		return s.swarmSave(tx, after, r)
	}
	if !s.swarmLeader(tx, r) || !s.swarmEnabled() {
		r.State = "paused"
		if err := r.retire(tx, ""); err != nil {
			return err
		}
		if err := r.event(tx, nil, "authority", "", "", "", 0); err != nil {
			return err
		}
		if err := s.swarmSave(tx, after, r); err != nil {
			return err
		}
		return s.cascadeSwarm(tx, after, r, nil, "pause")
	}
	if !r.currentDirection(tx) {
		for _, v := range r.Steps {
			if v.State == "waiting" || v.State == "ready_review" || v.State == "ready_rework" {
				v.Reason = "direction"
				v.Due = now() + 30000
			}
		}
		if err := s.swarmSave(tx, after, r); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE swarm_runs SET next_check=? WHERE id=?", now()+30000, r.ID)
		return err
	}
	if _, err := tx.Exec("UPDATE swarm_events SET due=? WHERE run_id=? AND dispatch='pending' AND reason='direction'", now(), r.ID); err != nil {
		return err
	}
	stage := maxSwarmSteps + 1
	caps, err := swarmAncestors(tx, r)
	if err != nil {
		return err
	}
	family, err := swarmFamily(tx, r, r.ID, false)
	if err != nil {
		return err
	}
	reserved := family.count
	busy := map[string]bool{}
	hosts := family.hosts
	reserve := func(w string) {
		if !busy[w] {
			busy[w] = true
			reserved++
			hosts[swarmMachine(tx, w)]++
		}
	}
	// A reassignment changes authority, not the state of an OS process.
	// Hold the replacement and keep the old host slot until an exit report
	// or timeout. Jobs still in the local queue recheck eligibility at start.
	prior := family.draining
	// Temporary workers are already counted in family. Keep reassigned
	// writers out of the step until the original lease has ended as well.
	rows, err := tx.Query(`SELECT l.step,l.task_id,j.agent_id FROM swarm_links l JOIN jobs j ON j.swarm_task=l.task_id
 WHERE l.run_id=?1 AND j.queued=0 AND j.status='running'
 UNION ALL SELECT step,task_id,'' FROM swarm_helpers WHERE run_id=?1 AND state IN ('running','stopping','unknown')`, r.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, task, w string
		if err = rows.Scan(&k, &task, &w); err != nil {
			rows.Close()
			return err
		}
		v := r.step(k)
		if v == nil || v.Task != task || w != "" && v.active() != w {
			prior[k] = true
			if w != "" {
				reserve(w)
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, v := range r.Steps {
		if v.State == "done" || v.State == "skipped" {
			continue
		}
		stage = min(stage, v.Stage)
		if w := v.active(); w != "" {
			if !s.swarmWorker(tx, r, v.Worker) || v.Reviewer != "" && !s.swarmWorker(tx, r, v.Reviewer) {
				if err := s.swarmBlock(tx, after, r, v, r.Lead); err != nil {
					return err
				}
				v.State, v.Reason = "blocked", "authority"
				v.resetCheck()
				if err := s.swarmNotify(tx, after, r, v, "attention", r.Lead, i18n.T(s.langOf(r.Lead), "Swarm %s 的步骤 %s 当前没有有效的执行或审核权限，请核对成员。", r.ID, v.Key)); err != nil {
					return err
				}
				continue
			}
			if v.liveChild(tx) || v.State == "doing" && swarmHasHelpers(tx, v.Task) {
				busy[w] = true
			} else {
				reserve(w)
			}
			if v.Due > 0 && v.Due <= now() {
				if err := s.swarmCheck(tx, after, r, v, w); err != nil {
					return err
				}
			}
		}
	}
	if stage > maxSwarmSteps {
		r.State = "completed"
		if err := r.retire(tx, ""); err != nil {
			return err
		}
		if r.Parent != nil {
			if err := s.swarmSave(tx, after, r); err != nil {
				return err
			}
			return s.swarmChildFinished(tx, after, r)
		}
		text := i18n.T(s.langOf(r.Lead), "Swarm %s 已结束。核对有效交付和未执行项，再向原请求人汇总。", r.ID)
		if err := s.swarmNotify(tx, after, r, nil, "complete", r.Lead, text); err != nil {
			return err
		}
		return s.swarmSave(tx, after, r)
	}
	for _, state := range []string{"ready_review", "ready_rework", "waiting"} {
		for _, v := range r.Steps {
			if v.State != state {
				continue
			}
			v.Due = 0
			if v.Stage != stage {
				v.Reason = "stage"
				continue
			}
			if slices.ContainsFunc(v.Needs, func(k string) bool { return r.step(k).State != "done" }) {
				v.Reason = "inputs"
				continue
			}
			w := v.Worker
			if state == "ready_review" {
				w = v.Reviewer
			}
			if !s.swarmWorker(tx, r, v.Worker) || v.Reviewer != "" && !s.swarmWorker(tx, r, v.Reviewer) {
				if v.Reason != "authority" {
					if err := s.swarmNotify(tx, after, r, v, "attention", r.Lead, i18n.T(s.langOf(r.Lead), "Swarm %s 的步骤 %s 当前没有有效的执行或审核权限，请核对成员。", r.ID, v.Key)); err != nil {
						return err
					}
				}
				v.Reason = "authority"
				v.Due = now() + 60000
				continue
			}
			if state == "ready_review" && v.Risk == "high" && s.highNeedsOwner(tx, v.Worker, v.Reviewer) && !taskApproved(tx, v.Task, v.Worker, r.Owner) {
				if err := s.swarmApprovalGate(tx, after, r, v); err != nil {
					return err
				}
				continue
			}
			switch {
			case prior[v.Key]:
				v.Reason = "prior_job"
				v.Due = now() + 60000
			case busy[w]:
				v.Reason = "worker"
				if len(prior) > 0 {
					v.Due = now() + 60000
				}
			case reserved >= r.Limit:
				v.Reason = "parallel"
				if len(prior) > 0 {
					v.Due = now() + 60000
				}
			case r.Policies[w].Hold != "":
				v.Reason = "quota"
			case exceedsFamily(caps, swarmMachine(tx, w), reserved, hosts[swarmMachine(tx, w)]):
				v.Reason = "ancestor"
				v.Due = now() + 30000
			case s.hostPressure(r.Owner, swarmMachine(tx, w)):
				v.Reason = "pressure"
				v.Due = now() + 30000
			case hosts[swarmMachine(tx, w)] >= r.PerHost:
				v.Reason = "host"
				v.Due = now() + 60000
			default:
				if err := s.swarmRelease(tx, after, r, v); err != nil {
					return err
				}
				if v.active() != "" {
					reserve(w)
				}
			}
		}
	}
	return s.swarmSave(tx, after, r)
}

func (s *Server) swarmCheck(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep, w string) error {
	// Suppress an alarm or a second model call for the same unchanged input.
	if v.liveChild(tx) || swarmHasHelpers(tx, v.Task) {
		v.Due = now() + int64(v.CheckMinutes)*time.Minute.Milliseconds()
		return nil
	}
	// Retry only the original, still-current notice when a delivery filter
	// has cleared. Never retry a peer ping, revoked authority or stale work.
	var held int64
	err := tx.QueryRow(`SELECT id FROM swarm_events WHERE run_id=? AND step=? AND task_id=? AND recipient=?
 AND dispatch='held' AND reason IN ('wake_from','org') AND kind IN ('assign','review','rework','continue','return','helpers')
 ORDER BY id DESC LIMIT 1`, r.ID, v.Key, v.Task, w).Scan(&held)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if held != 0 && r.Policies[w].Hold == "" && s.wakePolicy(w).allows(r.Lead) && s.orgBlocks(r.Lead, w) == "" {
		if _, err := tx.Exec("UPDATE swarm_events SET dispatch='pending',due=? WHERE id=?", now(), held); err != nil {
			return err
		}
		*after = append(*after, func() { s.deliverSwarm(held) })
	}
	var pending bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM alarms WHERE task_id=?) OR EXISTS(SELECT 1 FROM jobs WHERE swarm_task=? AND queued=1 AND status='running') OR EXISTS(SELECT 1 FROM swarm_events WHERE run_id=? AND step=? AND kind NOT IN ('peer','attention') AND dispatch IN ('pending','held'))`, v.Task, v.Task, r.ID, v.Key).Scan(&pending); err != nil {
		return err
	}
	v.Due = now() + int64(v.CheckMinutes)*time.Minute.Milliseconds()
	if pending {
		return nil
	}
	v.Reminders++
	if v.Reminders == 1 {
		text := i18n.T(s.langOf(w), "Swarm %s 步骤 %s（%s）到了约定检查时间。核实实际进度，更新 progress 或说明阻塞。不要重复启动。", r.ID, v.Key, v.Task)
		if v.pendingTeam() {
			text = i18n.T(s.langOf(w), "「%s」还没有下属分工记录。请核对接单状态，用 branch 继续派工或说明阻塞。不要重复创建计划。", v.Title)
		}
		return s.swarmNotify(tx, after, r, v, "check", w, text)
	}
	v.Due = 0
	if v.pendingTeam() {
		return s.swarmNotify(tx, after, r, v, "attention", r.Lead, i18n.T(s.langOf(r.Lead), "「%s」仍未收到下属分工回执。请查主管是否已接单、有无权限或工具故障，必要时改派。不要代接单。", v.Title))
	}
	return s.swarmNotify(tx, after, r, v, "attention", r.Lead, i18n.T(s.langOf(r.Lead), "Swarm %s 步骤 %s 跟进后仍无新证据，请核对投递和阻塞原因。", r.ID, v.Key))
}
