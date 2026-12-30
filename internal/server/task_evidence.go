package server

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

func taskGoal(raw string) (string, error) {
	goal := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(goal) > 300 {
		return "", badRequest("业务目标最多 300 字")
	}
	return goal, nil
}
func independentRequired() error {
	return errf(409, "review_required", "此任务需要独立审核。先关联实际交付消息，再由另一人审核通过")
}
func controlDenied() error {
	return errf(403, "forbidden", "只有任务的授权负责人或其 owner 能操作，解除冻结和指定负责人仅限 owner")
}
func directBoss(q querier, agent, boss string) bool {
	var ok bool
	return q.QueryRow(`SELECT EXISTS(SELECT 1 FROM bot_helpers WHERE bot_id=? AND helper_id=?)`, boss, agent).Scan(&ok) == nil && ok
}
func checkTaskMember(q querier, gid, id string) error {
	var ok bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM members m JOIN principals p ON m.principal_id=p.id WHERE m.group_id=? AND p.id=? AND p.disabled=0 AND p.deleted_at IS NULL)`, gid, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return badRequest("审核人必须是本群的有效成员")
	}
	return nil
}
func ownerAgentInGroup(q querier, owner, gid, agent string) bool {
	var ok bool
	return q.QueryRow(`SELECT EXISTS(SELECT 1 FROM members m JOIN principals p ON m.principal_id=p.id WHERE m.group_id=? AND p.id=? AND p.owner_id=? AND p.kind='agent' AND p.disabled=0 AND p.deleted_at IS NULL AND p.successor_id IS NULL)`, gid, agent, owner).Scan(&ok) == nil && ok
}
func ownerControls(q querier, owner, gid, assignee, creator, lead string) bool {
	var id string
	return q.QueryRow(`SELECT COALESCE((SELECT owner_id FROM principals WHERE id=?),(SELECT owner_id FROM principals WHERE id=?),
 (SELECT coalesce(owner_id,id) FROM principals WHERE id=?),g.owner_id) FROM groups g WHERE g.id=?`, lead, assignee, creator, gid).Scan(&id) == nil && id == owner
}
func (p taskPatch) changesEvidence() bool {
	return p.Goal != nil || p.IndependentReview != nil || p.DeliverySeq != nil || p.ReviewerID != nil || p.LeadID != nil || p.FreezeReason != nil
}

// The assignee is a plan, not proof of authorship. Bind the submitted message
// to its stored author. Agents may submit their own work, never name someone
// else as the author. A person can link another member's existing delivery.
func deliveryAuthor(q querier, gid string, seq int64) (string, error) {
	var author, body string
	var attached bool
	err := q.QueryRow(`SELECT m.author_id,m.body,EXISTS(SELECT 1 FROM files WHERE group_id=m.group_id AND seq=m.seq)
 FROM messages m WHERE m.group_id=? AND m.seq=? AND m.recalled_at IS NULL AND m.author_id IS NOT NULL
 AND m.kind='text' AND coalesce(json_extract(m.meta,'$.type'),'')=''`, gid, seq).Scan(&author, &body, &attached)
	if err != nil || (!attached && shortAck(body)) {
		return "", badRequest("交付必须关联本群有效的成果消息或附件")
	}
	return author, nil
}

// Compare the last rejected post in this group only. IDs, names and order can
// change on re-upload. Keep duplicate files in the comparison, and allow a
// changed report with the same caption. This is not a semantic review.
func repeatsRejectedDelivery(q querier, gid string, rejected, seq int64) (bool, error) {
	var oldBody, body string
	var sameFiles bool
	err := q.QueryRow(`SELECT old.body,cur.body,
		(SELECT group_concat(sha256,',' ORDER BY sha256) FROM files WHERE group_id=old.group_id AND seq=old.seq) IS
		(SELECT group_concat(sha256,',' ORDER BY sha256) FROM files WHERE group_id=cur.group_id AND seq=cur.seq)
		FROM messages old JOIN messages cur ON cur.group_id=old.group_id
		WHERE old.group_id=? AND old.seq=? AND cur.seq=? AND old.recalled_at IS NULL`, gid, rejected, seq).Scan(&oldBody, &body, &sameFiles)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	normalize := func(text string) string { return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")) }
	return sameFiles && normalize(oldBody) == normalize(body), nil
}

func rejectedDelivery() error {
	return errf(409, "delivery_rejected", "此版交付已打回，请关联修改后新发的成果消息")
}

func (s *Server) evidenceChanges(tx *sql.Tx, after *[]func(), a *actor, t *taskRow, p taskPatch) ([]string, []any, error) {
	var sets []string
	var args []any
	add := func(col string, v any) { sets = append(sets, col+"=?"); args = append(args, v) }
	if p.ScopeVersion != nil && *p.ScopeVersion != t.ScopeVersion {
		if p.DependsOn != nil {
			return nil, nil, errf(409, "task_changed", "任务已更新，请重新读取并核对前置依赖")
		}
		return nil, nil, authorityChanged()
	}
	closing := p.Status != nil && *p.Status == "done"
	owner := func() bool {
		return a.isHuman() && ownerControls(tx, a.ID, t.GroupID, t.AssigneeID, t.CreatedBy, t.LeadID)
	}
	if t.LeadID != "" && a.ID != t.LeadID && !owner() && (p.DependsOn != nil || p.Risk != nil || p.Title != nil || p.Goal != nil || p.SetAssignee || p.IndependentReview != nil) {
		return nil, nil, controlDenied()
	}
	if p.FreezeReason != nil {
		reason := strings.TrimSpace(*p.FreezeReason)
		if utf8.RuneCountInString(reason) > 300 {
			return nil, nil, badRequest("冻结原因最多 300 字")
		}
		if !owner() && !(a.ID == t.LeadID && reason != "" && t.FreezeReason == "") {
			return nil, nil, controlDenied()
		}
		if p.LeadID != nil || p.Goal != nil || p.IndependentReview != nil || p.DeliverySeq != nil || p.ReviewerID != nil || p.SetAssignee || p.Title != nil || p.Risk != nil || p.Review != "" || p.Status != nil {
			return nil, nil, badRequest("请单独设置冻结状态")
		}
		add("freeze_reason", reason)
	} else if t.FreezeReason != "" && (p.CycleDone || p.DependsOn != nil || p.changesEvidence() || p.SetAssignee || p.Review != "" || p.Status != nil || p.Title != nil || p.Risk != nil) {
		return nil, nil, errf(409, "frozen", "任务已冻结，先由 owner 核对授权并解除冻结")
	}
	if p.DependsOn != nil {
		if p.ScopeVersion == nil {
			return nil, nil, badRequest("请单独更新 dependsOn 并提供当前 scopeVersion")
		}
		if err := validateDependencyEdit(tx, a, t, p.DependsOn); err != nil {
			return nil, nil, err
		}
		// Links describe inputs, not approval scope. Advance the edit version
		// without firing the evidence trigger or reopening an accepted card.
		if t.DependsOn == nil || !slices.Equal(t.DependsOn, p.DependsOn) {
			add("depends_on", mustJSON(p.DependsOn))
			add("scope_version", t.ScopeVersion+1)
		}
		// A standalone link edit must not recalculate review policy on legacy cards.
		return sets, args, nil
	}
	if (t.Status == "done" || t.Status == "cancelled") && p.FreezeReason == nil && (p.changesEvidence() || ((t.IndependentReview || t.LeadID != "") && (p.SetAssignee || p.Title != nil || p.Risk != nil))) && (p.Status == nil || closing) {
		return nil, nil, errf(409, "conflict", "先重新打开任务，再改动已验收的范围或交付")
	}
	if p.LeadID != nil {
		if !owner() || (*p.LeadID != "" && !ownerAgentInGroup(tx, a.ID, t.GroupID, *p.LeadID)) {
			return nil, nil, controlDenied()
		}
		add("lead_id", nullStr(*p.LeadID))
	}
	if p.Goal != nil {
		goal, err := taskGoal(*p.Goal)
		if err != nil {
			return nil, nil, err
		}
		add("goal", goal)
	}
	required := t.IndependentReview
	if p.IndependentReview != nil {
		required = *p.IndependentReview
		if !required && t.IndependentReview && (t.DeliverySeq != 0 || !owner()) {
			return nil, nil, independentRequired()
		}
	}
	reviewer := t.ReviewerID
	if p.ReviewerID != nil {
		if !owner() && a.ID != t.LeadID && !(a.ID == t.CreatedBy && t.LeadID == "") {
			return nil, nil, controlDenied()
		}
		reviewer = *p.ReviewerID
		if reviewer != "" {
			if err := checkTaskMember(tx, t.GroupID, reviewer); err != nil {
				return nil, nil, err
			}
			required = true
		}
		add("reviewer_id", nullStr(reviewer))
	}
	author := t.DeliveredBy
	seq := t.DeliverySeq
	if p.DeliverySeq != nil {
		seq = *p.DeliverySeq
		if t.RejectedSeq > 0 && seq <= t.RejectedSeq {
			return nil, nil, rejectedDelivery()
		}
		if seq <= 0 {
			return nil, nil, badRequest("交付必须关联本群有效的成果消息或附件")
		}
		var err error
		author, err = deliveryAuthor(tx, t.GroupID, seq)
		if err != nil {
			return nil, nil, err
		}
		if a.isAgent() && a.ID != author {
			return nil, nil, errf(403, "forbidden", "agent 只能提交自己发送的成果消息")
		}
		// A previous cycle's report and receipts cannot prove new work.
		// Include the sequence comparison for same-millisecond completions.
		if t.CycleCount > 0 {
			var current bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE group_id=? AND seq=? AND created_at>=?
				AND seq>(SELECT coalesce(max(delivery_seq),0) FROM task_cycles WHERE task_id=?))`,
				t.GroupID, seq, t.LastCycleDoneAt, t.ID).Scan(&current); err != nil {
				return nil, nil, err
			}
			if !current {
				return nil, nil, errf(409, "old_cycle_delivery", "上一轮的交付不能用于本轮，请提交本轮的新成果。")
			}
		}
		if t.RejectedSeq > 0 && seq != t.DeliverySeq {
			repeated, err := repeatsRejectedDelivery(tx, t.GroupID, t.RejectedSeq, seq)
			if err != nil {
				return nil, nil, err
			}
			if repeated {
				return nil, nil, rejectedDelivery()
			}
		}
		add("delivery_seq", seq)
		add("delivered_by", author)
	}
	if a.isAgent() && (closing || p.CycleDone || p.DeliverySeq != nil) && t.SwarmID == "" {
		var delegated bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_assignments WHERE task_id=?)`, t.ID).Scan(&delegated); err != nil {
			return nil, nil, err
		}
		if delegated && (seq <= t.SourceSeq.Int64 || author == "" || author != t.AssigneeID || p.SetAssignee) {
			return nil, nil, errf(409, "missing_delivery", "请先由本次执行人提交派工后的新成果消息，并用 deliverySeq 关联。")
		}
	}
	if reviewer != "" && author == reviewer {
		return nil, nil, independentRequired()
	}
	high := t.Risk == "high" || p.Risk != nil && *p.Risk == "high"
	controlled := t.LeadID != "" || t.Goal != "" || p.LeadID != nil && *p.LeadID != "" || p.Goal != nil && strings.TrimSpace(*p.Goal) != ""
	if reviewer != "" || high && (seq != 0 || controlled || p.Risk != nil && a.isAgent()) {
		required = true
	}
	if required != t.IndependentReview {
		add("independent_review", b2i(required))
	}
	if closing && p.changesEvidence() {
		return nil, nil, errf(409, "conflict", "交付或授权变更后，请重新核对再验收")
	}
	if p.Review != "" && seq > 0 && a.ID == author {
		return nil, nil, independentRequired()
	}
	if required && closing {
		if p.Review != "pass" || seq == 0 || author == "" || a.ID == author || (reviewer != "" && a.ID != reviewer) || p.SetAssignee || p.Title != nil || p.Risk != nil {
			return nil, nil, independentRequired()
		}
		actual, err := deliveryAuthor(tx, t.GroupID, seq)
		if err != nil || actual != author {
			return nil, nil, independentRequired()
		}
		add("reviewed_by", a.ID)
	} else if p.Review == "pass" && p.Status != nil && *p.Status != "done" && seq > 0 && author != "" && a.ID != author && (reviewer == "" || a.ID == reviewer) {
		// Decoupled high-risk review pass: record reviewed_by without marking done yet.
		actual, err := deliveryAuthor(tx, t.GroupID, seq)
		if err != nil || actual != author {
			return nil, nil, independentRequired()
		}
		add("reviewed_by", a.ID)
	}
	// A missing revision is neither an accepted delivery nor another
	// review round. Ordinary cards without a previous submission stay usable.
	if t.RejectedSeq > 0 && seq == 0 && (closing || p.Review == "reject") {
		return nil, nil, rejectedDelivery()
	}
	if p.Review == "reject" {
		if required && (p.changesEvidence() || reviewer != "" && reviewer != a.ID) {
			return nil, nil, independentRequired()
		}
		// Reject only the current delivery. Substituting an earlier message
		// here would leave the rejected report eligible for resubmission.
		if seq != t.DeliverySeq {
			return nil, nil, errf(409, "conflict", "打回任务时不能同时更换交付消息")
		}
		if seq != 0 {
			add("rejected_seq", seq)
			add("delivery_seq", 0)
			add("delivered_by", nil)
		}
	}
	if t.Risk == "high" && (p.changesEvidence() || p.Review == "reject") {
		if err := s.watchApprovalChange(tx, after, t); err != nil {
			return nil, nil, err
		}
		// With no linked delivery there is no delivery_seq change to fire
		// the evidence trigger. Retire even an approval still being opened.
		if p.Review == "reject" && seq == 0 {
			add("scope_version", t.ScopeVersion+1)
			if _, err := tx.Exec(`UPDATE decisions SET task_approval=NULL,status=CASE WHEN status='open' THEN 'canceled' ELSE status END
				WHERE task_id=? AND task_approval IS NOT NULL`, t.ID); err != nil {
				return nil, nil, err
			}
		}
	}
	return sets, args, nil
}

func logEvidenceChanges(tx *sql.Tx, before, after *taskRow, actor string) error {
	if before.FreezeReason != after.FreezeReason {
		kind := "frozen"
		if after.FreezeReason == "" {
			kind = "unfrozen"
		}
		if err := logTaskEvent(tx, after, actor, kind, after.FreezeReason); err != nil {
			return err
		}
	}
	if before.DeliverySeq != after.DeliverySeq && after.DeliverySeq != 0 {
		if err := logTaskEvent(tx, after, actor, "delivered", fmt.Sprintf("#%d %s", after.DeliverySeq, after.DeliveredBy)); err != nil {
			return err
		}
	}
	if before.Goal != after.Goal || before.LeadID != after.LeadID || before.IndependentReview != after.IndependentReview || before.ReviewerID != after.ReviewerID {
		return logTaskEvent(tx, after, actor, "scope", after.Goal)
	}
	return nil
}
func taskGoalArg(args toolArgs) string {
	if args.Goal != nil {
		return *args.Goal
	}
	return ""
}
func taskReviewerArg(args toolArgs) string {
	if args.ReviewerID != nil {
		return *args.ReviewerID
	}
	return ""
}

// A bridge checks a concrete, owner-approved release immediately before acting.
// Caller-supplied identity alone has no authority. The authenticated agent,
// current lead, current bridge binding and reviewed scope must all match.
// This endpoint is read-only. It never creates an approval or unfreezes work.
func (s *Server) taskAuthority(c *ctx) (any, error) {
	var req struct {
		AgentID, GroupID, BridgeIdentity, ApprovalID, Operation, Goal string
		AuthorityVersion, ScopeVersion                                *int64
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	id := c.r.PathValue("id")
	tx, err := s.db.R.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := s.loadTask(tx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.role(tx, c.a, t.GroupID); err != nil || t.GroupID != req.GroupID || (c.a.TokenKind == "run" && c.a.RunLabel != t.GroupID) {
		return nil, errf(404, "not_found", "任务不存在或你看不到它")
	}
	if err := currentActor(tx, c.a); err != nil {
		return nil, err
	}
	if err := checkDirections(tx, c.a); err != nil {
		return nil, err
	}
	if req.AgentID != c.a.ID || t.LeadID != c.a.ID || req.Operation != "release" || req.BridgeIdentity == "" || !ownerAgentInGroup(tx, c.a.OwnerID, t.GroupID, c.a.ID) {
		return nil, controlDenied()
	}
	var bridge string
	if err := tx.QueryRow(`SELECT bridge_identity FROM principals WHERE id=?`, c.a.ID).Scan(&bridge); err != nil {
		return nil, err
	}
	if bridge != req.BridgeIdentity || req.AuthorityVersion == nil || *req.AuthorityVersion != c.a.AuthorityVersion ||
		req.ScopeVersion == nil || *req.ScopeVersion != t.ScopeVersion || req.Goal != t.Goal || t.Goal == "" {
		return nil, authorityChanged()
	}
	if t.FreezeReason != "" {
		return nil, errf(409, "frozen", "任务已冻结，先由 owner 核对授权并解除冻结")
	}
	if t.Risk != "high" || t.Status != "done" || !t.IndependentReview || t.DeliveredBy == "" || t.ReviewedBy == "" || t.ReviewedBy == t.DeliveredBy {
		return nil, independentRequired()
	}
	if _, err := deliveryAuthor(tx, t.GroupID, t.DeliverySeq); err != nil {
		return nil, err
	}
	if req.ApprovalID == "" || t.ApprovalID != req.ApprovalID || !taskApproved(tx, id, t.AssigneeID, c.a.OwnerID) {
		return nil, highApprovalRequired()
	}
	var owner string
	if err := tx.QueryRow(`SELECT answered_by FROM decisions WHERE id=? AND task_id=?`, req.ApprovalID, id).Scan(&owner); err != nil || owner != c.a.OwnerID {
		return nil, highApprovalRequired()
	}
	return obj{"allowed": true, "operation": "release", "agentId": t.LeadID, "groupId": t.GroupID, "taskId": id, "deliverySeq": t.DeliverySeq, "scopeVersion": t.ScopeVersion, "authorityVersion": c.a.AuthorityVersion, "approvalId": t.ApprovalID}, nil
}

func (s *Server) recallDelivery(tx *sql.Tx, after *[]func(), gid string, seq int64, actor string) error {
	ids, err := scanStrings(tx.Query(`SELECT id FROM tasks WHERE group_id=? AND delivery_seq=? AND delivery_seq>0`, gid, seq))
	if err != nil {
		return err
	}
	for _, id := range ids {
		// A recalled result must invalidate approvals and wake its dependents
		// even if the owner already put the completed task in the bin.
		if _, err := tx.Exec(`DELETE FROM task_trash WHERE task_id=?`, id); err != nil {
			return err
		}
		t, err := s.loadTask(tx, id)
		if err != nil {
			return err
		}
		if err := s.watchApprovalChange(tx, after, t); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET delivery_seq=0,delivered_by=NULL,
   blocked_by=CASE WHEN status='done' THEN ? ELSE blocked_by END, status=CASE WHEN status='done' THEN 'blocked' ELSE status END,done_at=NULL,updated_at=?,updated_by=? WHERE id=?`, s.t("交付消息已撤回，需要重新提交"), now(), actor, id); err != nil {
			return err
		}
		t, err = s.loadTask(tx, id)
		if err != nil {
			return err
		}
		if err := logTaskEvent(tx, t, actor, "withdrawn", fmt.Sprintf("#%d", seq)); err != nil {
			return err
		}
		if err := s.emitTask(tx, after, t, false); err != nil {
			return err
		}
		if err := s.swarmRecall(tx, after, t, actor); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) transferTaskControl(tx *sql.Tx, after *[]func(), gid, from, to, actor string) error {
	ids, err := scanStrings(tx.Query(`SELECT id FROM live_tasks t WHERE group_id=? AND status NOT IN ('done','cancelled') AND NOT EXISTS(SELECT 1 FROM swarm_links WHERE task_id=t.id) AND (lead_id=? OR (lead_id IS NULL AND created_by=?))`, gid, from, from))
	if err != nil {
		return err
	}
	for _, id := range ids {
		before, err := s.loadTask(tx, id)
		if err != nil {
			return err
		}
		if err := s.watchApprovalChange(tx, after, before); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET lead_id=?,updated_by=?,updated_at=? WHERE id=?`, to, actor, now(), id); err != nil {
			return err
		}
		t, err := s.loadTask(tx, id)
		if err != nil {
			return err
		}
		if err := logEvidenceChanges(tx, before, t, actor); err != nil {
			return err
		}
		if err := s.emitTask(tx, after, t, false); err != nil {
			return err
		}
	}
	return nil
}
