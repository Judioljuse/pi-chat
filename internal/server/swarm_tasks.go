package server

import (
	"database/sql"
	"slices"
	"strings"

	"pichat/internal/i18n"
)

func swarmTask(q querier, id string) (*swarmRun, *swarmStep, error) {
	var rid, key string
	err := q.QueryRow("SELECT run_id,step FROM swarm_links WHERE task_id=?", id).Scan(&rid, &key)
	if err == sql.ErrNoRows {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	r, err := swarmLoad(q, rid)
	if err != nil {
		return nil, nil, err
	}
	v := r.step(key)
	if v == nil {
		return nil, nil, swarmConflict()
	}
	return r, v, nil
}

// Called inside updateTask, including the REST, CLI and MCP paths. An old
// issued task stays in history but may never supply a replacement's result.
func (s *Server) guardSwarm(tx *sql.Tx, r *swarmRun, v *swarmStep, a *actor, t *taskRow, p taskPatch) error {
	if p.CheckMinutes != nil && (r == nil || p.Progress == nil || strings.TrimSpace(*p.Progress) == "" || *p.CheckMinutes < 1 || *p.CheckMinutes > 1440) {
		return badRequest("仅协作步骤可在进度中指定 1 到 1440 分钟后的检查")
	}
	if r == nil {
		return nil
	}
	if err := currentActor(tx, a); err != nil {
		return err
	}
	if t.SwarmArchived || r.State == "cancelled" || v.State == "skipped" || v.Task != t.ID || v.Worker != t.AssigneeID || v.Reviewer != t.ReviewerID || v.Version != t.ScopeVersion || r.Group != t.GroupID {
		return swarmConflict()
	}
	if p.SetAssignee || p.ReviewerID != nil || p.IndependentReview != nil || p.DependsOn != nil || p.LeadID != nil || p.Goal != nil || p.Risk != nil || p.Title != nil {
		return errf(409, "swarm_plan", "请在协作空间调整步骤，不能单独改动计划内的任务")
	}
	if p.FreezeReason != nil && a.ID == r.Owner {
		return nil
	}
	if !s.swarmEnabled() || r.State != "running" || v.State == "blocked" || v.State == "ready_rework" || v.State == "stale" || v.State == "skipped" || v.State == "done" || v.State == "frozen" || v.State == "cancelled" || !s.swarmLeader(tx, r) || !s.swarmWorker(tx, r, v.Worker) || v.Reviewer != "" && !s.swarmWorker(tx, r, v.Reviewer) {
		return swarmConflict()
	}
	if !r.inputsValid(tx, v) {
		return errf(409, "swarm_stale", "前置交付已失效，请重新核对版本")
	}
	if p.Status != nil || p.Review != "" || p.DeliverySeq != nil {
		if err := checkDirections(tx, a); err != nil {
			return err
		}
		if !r.currentDirection(tx) {
			return errf(409, "direction_changed", "请先核对并回应新的指令")
		}
	}
	if p.Review != "" || p.DeliverySeq != nil || p.Status != nil && *p.Status == "done" {
		if v.needsTeam() && v.Child == "" {
			return errf(409, "swarm_team", "主管还没有向下派工。请先用 branch 交给直属成员，核对结果后再汇总交付。")
		}
		if swarmHasHelpers(tx, v.Task) {
			return errf(409, "swarm_helpers", "本步骤仍有临时执行者运行、排队或待确认退出")
		}
		if v.Child != "" {
			c, err := swarmLoad(tx, v.Child)
			if err != nil {
				return err
			}
			if c.State != "completed" || !s.swarmLeader(tx, c) || !c.currentDirection(tx) {
				return errf(409, "swarm_child", "子协作尚未完成或授权失效，请先核实并汇总")
			}
		}
		var active bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE swarm_task=? AND status='running')`, v.Task).Scan(&active); err != nil {
			return err
		}
		if active {
			return errf(409, "swarm_job", "本步骤已有后台作业，请先核实原作业")
		}
	}
	if p.DeliverySeq != nil && (p.Status != nil || p.Review != "") {
		return swarmConflict()
	}
	if p.Review != "" {
		if v.State != "review" || !swarmNotified(tx, r, v, a.ID) || a.ID != v.Reviewer || !s.swarmWorker(tx, r, a.ID) || p.ScopeVersion == nil || *p.ScopeVersion != v.Version || v.Seq == 0 {
			return independentRequired()
		}
		if p.Review == "pass" {
			return r.checkFiles(tx, v, v.Seq, a.ID, false)
		}
		if p.Note == nil || strings.TrimSpace(*p.Note) == "" {
			return badRequest("退回时请说明缺陷和通过条件")
		}
		return nil
	}
	if a.ID != v.Worker {
		return controlDenied()
	}
	if !swarmNotified(tx, r, v, a.ID) || p.Status != nil && *p.Status == "blocked" && p.DeliverySeq != nil {
		return swarmConflict()
	}
	if p.Status != nil && *p.Status == "todo" {
		return swarmConflict()
	}
	if v.State == "review" || v.State == "ready_review" {
		return swarmConflict()
	}
	if p.DeliverySeq != nil {
		if v.State != "doing" || t.Status != "doing" || *p.DeliverySeq <= t.SourceSeq.Int64 || !v.Imported && t.SourceSeq.Int64 <= 0 || v.Imported && !adoptedDelivery(tx, t, *p.DeliverySeq) {
			return errf(409, "swarm_delivery", "先接单，再绑定本轮派工后的新交付消息")
		}
		var bound bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM swarm_events e JOIN swarm_runs r ON r.id=e.run_id WHERE r.group_id=? AND e.kind='delivery' AND e.message_seq=? AND e.task_id<>?)`, r.Group, *p.DeliverySeq, v.Task).Scan(&bound); err != nil {
			return err
		}
		if bound {
			return errf(409, "swarm_delivery", "先接单，再绑定本轮派工后的新交付消息")
		}
		if err := r.checkFiles(tx, v, *p.DeliverySeq, "", false); err != nil {
			return err
		}
	}
	closing := p.Status != nil && *p.Status == "done"
	if closing && (v.State != "doing" || t.DeliverySeq == 0 || t.DeliveredBy != v.Worker) {
		return errf(409, "swarm_delivery", "先接单，再绑定本轮派工后的新交付消息")
	}
	if p.Status != nil && *p.Status == "doing" || p.DeliverySeq != nil || closing {
		if t.SourceSeq.Int64 <= 0 && !v.Imported {
			return swarmConflict()
		}
		for _, key := range v.Needs {
			up := r.step(key)
			if err := r.checkFiles(tx, up, up.Seq, v.Worker, p.DeliverySeq != nil || closing); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) swarmChanged(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep, before, t *taskRow, by string, p taskPatch) error {
	if r == nil {
		return nil
	}
	v.Seq = t.DeliverySeq
	v.Version = t.ScopeVersion
	var kind, detail string
	var seq int64
	switch {
	case p.FreezeReason != nil:
		if t.FreezeReason != "" {
			v.Progress = t.FreezeReason
			v.ProgressAt = now()
			return s.swarmInvalidate(tx, after, r, v, by, "frozen")
		}
		if v.State != "frozen" {
			return s.swarmSave(tx, after, r)
		}
		v.State = "stale"
		v.Reason = v.Key
		kind = "unfrozen"
	case p.Review == "reject":
		kind = "reject"
		v.State = t.Status
		if t.Status == "doing" {
			v.State = "ready_rework"
		}
		detail = cleanProgress(*p.Note)
		if err := r.retire(tx, v.Key); err != nil {
			return err
		}
	case t.Status == "done":
		kind = "done"
		if p.Review == "pass" && p.Note != nil {
			detail = cleanProgress(*p.Note)
		}
		v.State = "done"
		seq = v.Seq
		if err := r.retire(tx, v.Key); err != nil {
			return err
		}
	case p.DeliverySeq != nil && t.DeliverySeq != before.DeliverySeq:
		kind = "delivery"
		seq = v.Seq
		if v.Reviewer != "" {
			if err := r.retire(tx, v.Key); err != nil {
				return err
			}
			v.State = "ready_review"
		}
	case t.Status == "blocked" && (t.Status != before.Status || t.BlockedBy != before.BlockedBy):
		kind = "blocked"
		v.State = "blocked"
		detail = t.BlockedBy
	case t.Status == "doing" && t.Status != before.Status:
		kind = "accepted"
		v.State = "doing"
		detail = t.Progress
	case t.Progress != "" && t.Progress != before.Progress:
		kind = "progress"
		detail = t.Progress
	default:
		return nil
	}
	v.Reason = ""
	v.Progress = t.Progress
	v.ProgressAt = t.ProgressAt
	if kind == "blocked" || kind == "reject" {
		v.Progress = detail
		v.ProgressAt = now()
	}
	v.resetCheck()
	if p.CheckMinutes != nil && (kind == "accepted" || kind == "progress") {
		v.Due = now() + int64(*p.CheckMinutes)*60000
	}
	if kind == "accepted" || kind == "progress" {
		if err := r.closeChecks(tx, v); err != nil {
			return err
		}
	}
	if err := r.event(tx, v, kind, by, "", detail, seq); err != nil {
		return err
	}
	if kind == "blocked" || kind == "reject" && t.Status == "blocked" {
		if err := cancelHelpers(tx, v.Task); err != nil {
			return err
		}
		if err := s.cascadeSwarm(tx, after, r, v, "cancel"); err != nil {
			return err
		}
		if err := r.retire(tx, v.Key); err != nil {
			return err
		}
		if err := s.swarmNotify(tx, after, r, v, "attention", r.Lead, i18n.T(s.langOf(r.Lead), "Swarm %s 的步骤 %s 受阻，请查看任务 %s 并协调。", r.ID, v.Key, t.ID)); err != nil {
			return err
		}
	}
	return s.swarmAdvance(tx, after, r)
}

// Invalidate all materialized transitive consumers in topological order.
// Old task/message identities and receipt trails survive for audit; neither
// the old approval nor the output can silently follow a replacement.
func (s *Server) swarmBlock(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep, by string) error {
	if err := r.retire(tx, v.Key); err != nil {
		return err
	}
	if err := cancelHelpers(tx, v.Task); err != nil {
		return err
	}
	if err := s.cascadeSwarm(tx, after, r, v, "cancel"); err != nil {
		return err
	}
	if v.Task == "" {
		return nil
	}
	t, err := s.loadTask(tx, v.Task)
	if err != nil {
		return err
	}
	if err = s.watchApprovalChange(tx, after, t); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE tasks SET status='blocked',blocked_by=?,done_at=NULL,updated_at=?,updated_by=?,
 rejected_seq=max(rejected_seq,delivery_seq),delivery_seq=0,delivered_by=NULL,reviewed_by=NULL WHERE id=?`,
		s.t("协作输入或分工已变化，原结果暂不采信"), now(), by, v.Task); err != nil {
		return err
	}
	t, err = s.loadTask(tx, v.Task)
	if err != nil {
		return err
	}
	v.Version = t.ScopeVersion
	v.Seq = 0
	if err = logTaskEvent(tx, t, by, "withdrawn", "Swarm"); err != nil {
		return err
	}
	return s.emitTask(tx, after, t, false)
}
func (s *Server) swarmInvalidate(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep, by, reason string) error {
	if r.State == "cancelled" || v.State == "skipped" {
		return nil
	}
	if r.State == "completed" {
		if r.Parent != nil {
			p, up, err := r.parentStep(tx)
			if err == nil && p.State != "cancelled" && up.Seq != 0 {
				if err = s.swarmInvalidate(tx, after, p, up, by, "withdrawn"); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`DELETE FROM task_trash WHERE task_id IN (SELECT task_id FROM swarm_links WHERE run_id=?)`, r.ID); err != nil {
			return err
		}
		r.State = "running"
		if err := r.retire(tx, ""); err != nil {
			return err
		}
	}
	stale := map[string]bool{v.Key: true}
	for _, x := range r.Steps {
		if x != v && !slices.ContainsFunc(x.Needs, func(k string) bool { return stale[k] }) {
			continue
		}
		stale[x.Key] = true
		if x.Task == "" || x.State == "skipped" {
			continue
		}
		if err := s.swarmBlock(tx, after, r, x, by); err != nil {
			return err
		}
		x.State = "stale"
		x.Reason = v.Key
		if x == v && reason == "frozen" {
			x.State = "frozen"
		}
		x.resetCheck()
		if err := r.event(tx, x, "invalidated", by, "", v.Key, 0); err != nil {
			return err
		}
	}
	if r.State == "running" {
		if err := s.swarmNotify(tx, after, r, v, "attention", r.Lead, i18n.T(s.langOf(r.Lead), "Swarm %s 步骤 %s 的交付或授权已失效。已拦截相关结果，请确认修订范围再重新派工。", r.ID, v.Key)); err != nil {
			return err
		}
	}
	return s.swarmAdvance(tx, after, r)
}
func (s *Server) swarmRecall(tx *sql.Tx, after *[]func(), t *taskRow, by string) error {
	r, v, err := swarmTask(tx, t.ID)
	if err != nil || r == nil || v.Task != t.ID {
		return err
	}
	return s.swarmInvalidate(tx, after, r, v, by, "withdrawn")
}

// Use the normal owner decision card, scoped to the submitted evidence. A
// machine-generated request cannot itself approve anything. A comment, an
// explicit refusal or a cancelled approval never triggers another request.
func (s *Server) requestSwarmApproval(a *actor, r *swarmRun, v *swarmStep) {
	if !s.swarmEnabled() || !s.toolEnabled("ask_decision") {
		return
	}
	live, step, err := swarmTask(s.db.R, v.Task)
	if err != nil || live == nil || live.State != "running" || step.Task != v.Task || step.Version != v.Version || step.Reason != "approval" || !s.swarmLeader(s.db.R, live) || !live.currentDirection(s.db.R) || !s.swarmWorker(s.db.R, live, a.ID) {
		return
	}
	q := s.t("是否批准这次交付进入独立审核？")
	brief := &decisionBrief{
		Impact:      s.t("批准后，系统把本次交付交给审核人。通过审核后，这一步才能完成。"),
		Alternative: s.t("不批准，这一步会停在审批环节，依赖它的步骤仍需等待。"),
		Risk:        s.t("本次涉及高风险任务。请先打开交付消息核实具体影响和可撤回范围。"),
	}
	if _, err := s.createDecision(a, decisionReq{GroupID: r.Group, TaskID: v.Task, Question: q, Brief: brief, Options: []string{"Approve", "Decline"}, Refs: []int64{v.Seq}}); err != nil {
		s.log.Warn("swarm approval request", "task", v.Task, "err", err)
	}
}

func (s *Server) swarmApprovalGate(tx *sql.Tx, after *[]func(), r *swarmRun, v *swarmStep) error {
	var status string
	err := tx.QueryRow(`SELECT CASE WHEN status='canceled' THEN 'canceled' ELSE task_approval END FROM decisions
 WHERE task_id=? AND task_approval IS NOT NULL ORDER BY seq DESC LIMIT 1`, v.Task).Scan(&status)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	// Check again after an interrupted decision notification or server restart.
	v.Due = now() + 60000
	switch status {
	case "pending":
		v.Reason = "approval_pending"
		return nil
	case "":
		if v.Reason != "approval" && v.Reason != "approval_missing" && s.toolEnabled("ask_decision") {
			v.Reason = "approval"
			return nil
		}
		status = "missing"
	}
	reason := "approval_" + status
	if v.Reason != reason {
		v.Reason = reason
		text := i18n.T(s.langOf(r.Lead), "Swarm %s 步骤 %s 未获明确批准（%s）。核对审批记录，禁止自动重提或放行。", r.ID, v.Key, status)
		if err := s.swarmNotify(tx, after, r, v, "attention", r.Lead, text); err != nil {
			return err
		}
	}
	v.Due = 0
	return nil
}
