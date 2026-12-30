package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/store"
)

const (
	dispatchLeaseMs        = 15 * 60 * 1000
	dispatchSpinCooldownMs = 15 * 60 * 1000
	dispatchSoftCap        = 2
	dispatchHardCap        = 6
	dispatchOfflineWarnMs  = 30 * 60 * 1000
	dispatchOfflineEscMs   = 60 * 60 * 1000
	dispatchRetryEscMs     = 24 * 60 * 60 * 1000
	maxBulkCancelTasks     = 200
)

type offlineState struct {
	since     time.Time
	warned    bool
	escalated bool
}

var (
	verbalOwnerWaitRe = regexp.MustCompile(`(?i)((等|待)\s*(老板|owner|主人|人类|用户)[^\n。；;]{0,12}(批准|审批|拍板|确认|决定|同意|结卡|结案|审核)|waiting\s+(for|on)\s+(owner|human|approval|decision|closeout))`) // i18n-ignore: semantic detection pattern
	everyRecurRe      = regexp.MustCompile(`(?i)^every\s*(\d+)\s*([mhd])$`)                                                                                                             // i18n-ignore: recurrence grammar
)

// normalizeRecurrence validates and canonicalizes a recurring task schedule rule.
// Supported forms: "", "manual", "daily HH:MM", "weekdays HH:MM", "every <N><m|h|d>".
func normalizeRecurrence(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	low := strings.ToLower(s)
	if low == "manual" {
		return "manual", nil
	}
	if strings.HasPrefix(low, "daily ") || strings.HasPrefix(low, "daily@") {
		hm := strings.TrimSpace(s[6:])
		if _, err := time.Parse("15:04", hm); err != nil {
			return "", badRequest("recurrence 格式无效，支持 daily HH:MM、weekdays HH:MM、every Nm/Nh/Nd 或 manual")
		}
		return "daily " + hm, nil
	}
	if strings.HasPrefix(low, "weekdays ") || strings.HasPrefix(low, "weekdays@") {
		hm := strings.TrimSpace(s[9:])
		if _, err := time.Parse("15:04", hm); err != nil {
			return "", badRequest("recurrence 格式无效，支持 daily HH:MM、weekdays HH:MM、every Nm/Nh/Nd 或 manual")
		}
		return "weekdays " + hm, nil
	}
	if m := everyRecurRe.FindStringSubmatch(low); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 {
			return "", badRequest("recurrence 格式无效，支持 daily HH:MM、weekdays HH:MM、every Nm/Nh/Nd 或 manual")
		}
		unit := m[2]
		var dur time.Duration
		switch unit {
		case "m":
			dur = time.Duration(n) * time.Minute
		case "h":
			dur = time.Duration(n) * time.Hour
		case "d":
			dur = time.Duration(n) * 24 * time.Hour
		}
		if dur < 15*time.Minute || dur > 30*24*time.Hour {
			return "", badRequest("recurrence 间隔必须在 15 分钟到 30 天之间")
		}
		return fmt.Sprintf("every %d%s", n, unit), nil
	}
	return "", badRequest("recurrence 格式无效，支持 daily HH:MM、weekdays HH:MM、every Nm/Nh/Nd 或 manual")
}

func nextRecurrenceAt(rule string, from time.Time, loc *time.Location) (int64, error) {
	if loc == nil {
		loc = time.Local
	}
	nowT := from.In(loc)
	switch {
	case strings.HasPrefix(rule, "daily "):
		hm, err := time.ParseInLocation("15:04", strings.TrimPrefix(rule, "daily "), loc)
		if err != nil {
			return 0, err
		}
		next := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
		if !next.After(nowT) {
			next = next.AddDate(0, 0, 1)
		}
		return next.UnixMilli(), nil
	case strings.HasPrefix(rule, "weekdays "):
		hm, err := time.ParseInLocation("15:04", strings.TrimPrefix(rule, "weekdays "), loc)
		if err != nil {
			return 0, err
		}
		next := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
		if !next.After(nowT) {
			next = next.AddDate(0, 0, 1)
		}
		for next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
			next = next.AddDate(0, 0, 1)
		}
		return next.UnixMilli(), nil
	case strings.HasPrefix(rule, "every "):
		m := everyRecurRe.FindStringSubmatch(rule)
		if m == nil {
			return 0, badRequest("recurrence 格式无效，支持 daily HH:MM、weekdays HH:MM、every Nm/Nh/Nd 或 manual")
		}
		n, _ := strconv.Atoi(m[1])
		switch m[2] {
		case "m":
			return nowT.Add(time.Duration(n) * time.Minute).UnixMilli(), nil
		case "h":
			return nowT.Add(time.Duration(n) * time.Hour).UnixMilli(), nil
		case "d":
			return nowT.Add(time.Duration(n) * 24 * time.Hour).UnixMilli(), nil
		}
	}
	return 0, nil
}

// needsReview reports a delivered task that still awaits independent review.
func needsReview(t *taskRow) bool {
	return t != nil && t.DeliverySeq > 0 && t.ReviewedBy == "" && (t.IndependentReview || t.ReviewerID != "" || t.Risk == "high")
}

// needsOwnerCloseout reports a high-risk task that already passed independent
// review and now awaits owner closeout approval (never re-dispatch to assignee).
func needsOwnerCloseout(q querier, s *Server, t *taskRow) bool {
	return t != nil && t.Risk == "high" && t.DeliverySeq > 0 && t.ReviewedBy != "" &&
		t.Status != "done" && t.Status != "cancelled" && t.LeadID == "" &&
		s.highNeedsOwner(q, t.AssigneeID, t.ReviewedBy)
}

func findDirectSupervisorInGroup(q querier, gid, agentID string) string {
	if gid == "" || agentID == "" {
		return ""
	}
	var sup string
	_ = q.QueryRow(`SELECT b.bot_id FROM bot_helpers b
		JOIN members m ON m.group_id=? AND m.principal_id=b.bot_id
		JOIN principals p ON p.id=b.bot_id
		WHERE b.helper_id=? AND p.deleted_at IS NULL AND p.disabled=0 AND p.successor_id IS NULL
		ORDER BY b.bot_id LIMIT 1`, gid, agentID).Scan(&sup)
	return sup
}

// fallbackReviewerInGroup picks an eligible independent reviewer agent once a task is delivered
// without an explicit reviewerId: first the assignee's direct supervisor in the group, then the
// delegating agent that created the card. Never returns the delivery author, assignee, or a human.
func fallbackReviewerInGroup(q querier, t *taskRow) string {
	if t == nil {
		return ""
	}
	if sup := findDirectSupervisorInGroup(q, t.GroupID, t.AssigneeID); sup != "" && sup != t.DeliveredBy && sup != t.AssigneeID {
		return sup
	}
	if t.CreatedBy != "" && t.CreatedBy != t.DeliveredBy && t.CreatedBy != t.AssigneeID {
		var ok bool
		_ = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM principals p JOIN members m ON m.group_id=? AND m.principal_id=p.id
			WHERE p.id=? AND p.kind='agent' AND p.deleted_at IS NULL AND p.disabled=0 AND p.successor_id IS NULL)`, t.GroupID, t.CreatedBy).Scan(&ok)
		if ok {
			return t.CreatedBy
		}
	}
	return ""
}

func verbalOwnerWait(cause string) bool {
	return cause != "" && verbalOwnerWaitRe.MatchString(cause)
}

func (s *Server) loadDispatchMode() {
	var v string
	err := s.db.R.QueryRow(`SELECT COALESCE(value,'') FROM tool_settings WHERE key='dispatch.mode'`).Scan(&v)
	if err != nil || (v != "shadow" && v != "active") {
		v = "active"
	}
	s.dispatchMode.Store(v)
}

func (s *Server) getDispatchMode() string {
	if v, ok := s.dispatchMode.Load().(string); ok && (v == "shadow" || v == "active") {
		return v
	}
	return "active"
}

func (s *Server) adminGetDispatch(c *ctx) (any, error) {
	mode := s.getDispatchMode()
	rows, err := s.db.R.Query(`SELECT id,task_id,group_id,target_agent,role,commander,action,reason,created_at FROM dispatch_shadow_log ORDER BY created_at DESC, id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logs := []obj{}
	for rows.Next() {
		var id, at int64
		var cmd int
		var taskID, gid, agentID, role, action, reason string
		if err := rows.Scan(&id, &taskID, &gid, &agentID, &role, &cmd, &action, &reason, &at); err != nil {
			return nil, err
		}
		logs = append(logs, obj{"id": id, "taskId": taskID, "groupId": gid, "agentId": agentID, "role": role, "commander": cmd != 0, "action": action, "reason": reason, "at": at})
	}
	return obj{"mode": mode, "shadowLogs": logs}, rows.Err()
}

func (s *Server) adminPutDispatch(c *ctx) (any, error) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	mode := strings.TrimSpace(strings.ToLower(req.Mode))
	if mode != "active" && mode != "shadow" {
		return nil, badRequest("dispatchMode 只能是 active 或 shadow")
	}
	if err := s.setSetting(s.db.W, "dispatch.mode", &mode, nil); err != nil {
		return nil, err
	}
	s.dispatchMode.Store(mode)
	return obj{"mode": mode}, nil
}

// parseNotBeforeRaw parses unix ms/s integers or RFC 3339 / HH:MM strings.
func parseNotBeforeRaw(raw json.RawMessage, loc *time.Location) (int64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == `""` || s == "0" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n <= 0 {
			return 0, nil
		}
		if n < 1e12 {
			return n * 1000, nil
		}
		return n, nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0, badRequest("notBefore 格式无效，请传 unix 时间戳、HH:MM 或 RFC 3339")
	}
	str = strings.TrimSpace(str)
	if str == "" || str == "0" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(str, 10, 64); err == nil {
		if n <= 0 {
			return 0, nil
		}
		if n < 1e12 {
			return n * 1000, nil
		}
		return n, nil
	}
	if t, err := time.Parse(time.RFC3339, str); err == nil {
		return t.UnixMilli(), nil
	}
	if loc == nil {
		loc = time.Local
	}
	nowT := time.Now().In(loc)
	hm, err := time.ParseInLocation("15:04", str, loc)
	if err != nil {
		return 0, badRequest("notBefore 格式无效，请传 unix 时间戳、HH:MM 或 RFC 3339")
	}
	t := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
	if !t.After(nowT) {
		t = t.AddDate(0, 0, 1)
	}
	return t.UnixMilli(), nil
}

func isSupervisorOf(q querier, sup, target string) bool {
	if sup == "" || target == "" || sup == target {
		return false
	}
	seen := map[string]bool{target: true}
	frontier := []string{target}
	for depth := 0; depth < 8 && len(frontier) > 0; depth++ {
		var next []string
		for _, cur := range frontier {
			rows, err := q.Query(`SELECT bot_id FROM bot_helpers WHERE helper_id=?`, cur)
			if err != nil {
				return false
			}
			for rows.Next() {
				var boss string
				if rows.Scan(&boss) == nil {
					if boss == sup {
						rows.Close()
						return true
					}
					if !seen[boss] {
						seen[boss] = true
						next = append(next, boss)
					}
				}
			}
			rows.Close()
		}
		frontier = next
	}
	return false
}

func (s *Server) canCancelTask(q querier, a *actor, t *taskRow) bool {
	if a.isHuman() {
		role, err := s.role(q, a, t.GroupID)
		if err != nil {
			return false
		}
		if isManager(role) || t.CreatedBy == a.ID || ownerControls(q, a.ID, t.GroupID, t.AssigneeID, t.CreatedBy, t.LeadID) {
			return true
		}
		return false
	}
	if taskReadOnly(a) {
		return false
	}
	return a.ID == t.CreatedBy || a.ID == t.LeadID || isSupervisorOf(q, a.ID, t.AssigneeID)
}

func validateSupersede(tx *sql.Tx, id, sup string) error {
	if sup == id {
		return badRequest("替代任务 supersededBy 不存在、已取消或会形成循环")
	}
	cur := sup
	seen := map[string]bool{id: true}
	for i := 0; i < 32 && cur != ""; i++ {
		if seen[cur] {
			return badRequest("替代任务 supersededBy 不存在、已取消或会形成循环")
		}
		seen[cur] = true
		var status, next string
		err := tx.QueryRow(`SELECT status, coalesce(superseded_by,'') FROM live_tasks WHERE id=?`, cur).Scan(&status, &next)
		if err != nil || (i == 0 && status == "cancelled") {
			return badRequest("替代任务 supersededBy 不存在、已取消或会形成循环")
		}
		cur = strings.TrimSpace(next)
	}
	return nil
}

func (s *Server) handleCancelledDownstream(tx *sql.Tx, after *[]func(), a *actor, t *taskRow, sup string) error {
	rows, err := tx.Query(`SELECT DISTINCT dt.id FROM live_tasks dt, json_each(dt.depends_on) j
		WHERE j.value=? AND dt.status NOT IN ('done','cancelled') AND dt.id<>?`, t.ID, t.ID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var did string
		if rows.Scan(&did) == nil {
			ids = append(ids, did)
		}
	}
	rows.Close()
	for _, did := range ids {
		dt, err := s.loadTask(tx, did)
		if err != nil {
			continue
		}
		if sup != "" {
			var nextDeps []string
			seen := map[string]bool{}
			for _, d := range dt.DependsOn {
				if d == t.ID {
					d = sup
				}
				if d != dt.ID && !seen[d] {
					seen[d] = true
					nextDeps = append(nextDeps, d)
				}
			}
			if _, err := tx.Exec(`UPDATE tasks SET depends_on=?, updated_by=?, updated_at=?, scope_version=scope_version+1 WHERE id=?`,
				mustJSON(nextDeps), a.ID, now(), dt.ID); err != nil {
				return err
			}
			if err := logTaskEvent(tx, dt, a.ID, "dependencies", mustJSON(nextDeps)); err != nil {
				return err
			}
			if updated, err := s.loadTask(tx, dt.ID); err == nil {
				_ = s.emitTask(tx, after, updated, false)
			}
			continue
		}
		msg := s.t("前置任务「%s」已被取消且没有指定替代任务。请决定一并取消、改挂新任务或解除依赖。", t.Title)
		if err := s.escalateTaskTx(tx, after, dt, "upstream_cancelled", msg); err != nil {
			return err
		}
	}
	return nil
}

// POST /api/v1/tasks/bulk-cancel {taskIds, cancelReason, supersededBy?}
func (s *Server) bulkCancelTasks(c *ctx) (any, error) {
	var req struct {
		TaskIDs      []string `json:"taskIds"`
		CancelReason string   `json:"cancelReason"`
		SupersededBy string   `json:"supersededBy"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	reason := cleanProgress(req.CancelReason)
	if reason == "" || utf8.RuneCountInString(reason) > 300 {
		return nil, badRequest("取消任务时必须填写 cancelReason（1 到 300 字）")
	}
	if len(req.TaskIDs) == 0 || len(req.TaskIDs) > maxBulkCancelTasks {
		return nil, badRequest("批量取消最多一次 200 张")
	}
	if !c.a.isHuman() && taskReadOnly(c.a) {
		return nil, errf(403, "forbidden", "只有 owner 或具指挥权的上级主管能批量取消任务")
	}
	cancelled := []string{}
	skipped := []obj{}
	seen := map[string]bool{}
	for _, rawID := range req.TaskIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		st := "cancelled"
		p := taskPatch{Status: &st, CancelReason: &reason}
		if sup := strings.TrimSpace(req.SupersededBy); sup != "" {
			p.SupersededBy = &sup
		}
		if _, err := s.updateTask(c.a, id, p); err != nil {
			var ae *apiError
			msg := err.Error()
			if errors.As(err, &ae) {
				msg = ae.text(c.lang)
			}
			skipped = append(skipped, obj{"id": id, "error": msg})
			continue
		}
		cancelled = append(cancelled, id)
	}
	return obj{"cancelled": cancelled, "skipped": skipped, "count": len(cancelled)}, nil
}

// POST /api/v1/tasks/{id}/resume-dispatch
func (s *Server) resumeTaskDispatch(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	var out obj
	var wakeTarget string
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		t, err := s.loadTask(tx, id)
		if err != nil {
			return err
		}
		if !s.canCancelTask(tx, c.a, t) {
			return errf(403, "forbidden", "只有 owner 或具指挥权的上级主管能恢复自动调度")
		}
		if t.Status == "done" || t.Status == "cancelled" {
			return errf(409, "conflict", "已结束的任务无法恢复自动调度")
		}
		tsNow := now()
		if _, err := tx.Exec(`UPDATE tasks SET dispatch_state='active', dispatch_attempts=0, dispatch_total_count=0, dispatch_lease_run='', dispatch_lease_until=0, next_dispatch_at=0, last_active_at=?, updated_by=?, updated_at=? WHERE id=?`,
			tsNow, c.a.ID, tsNow, id); err != nil {
			return err
		}
		updated, err := s.loadTask(tx, id)
		if err != nil {
			return err
		}
		_ = logTaskEvent(tx, updated, c.a.ID, "resume_dispatch", s.t("自动调度已恢复"))
		_ = s.emitTask(tx, after, updated, false)
		out = s.tasksJSON(tx, c.a.ID, []taskRow{*updated})[0]
		wakeTarget = updated.AssigneeID
		if updated.DeliverySeq > 0 && updated.ReviewerID != "" && updated.ReviewedBy == "" {
			wakeTarget = updated.ReviewerID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if wakeTarget != "" {
		go s.dispatchHint(wakeTarget)
	}
	return obj{"task": out}, nil
}

func isClosedRecordPrereq(t *taskRow) bool {
	if t == nil || t.Status != "done" || t.DeliverySeq > 0 {
		return false
	}
	if t.IndependentReview {
		return true
	}
	note := strings.ToLower(t.Note)
	return strings.Contains(t.Note, "归档") || strings.Contains(t.Note, "旧卡") || strings.Contains(note, "closedrecord") // i18n-ignore: archive note heuristics
}

// taskDepsReady evaluates edge semantics:
//   - review_of: target has a submitted delivery and is unreviewed and not cancelled
//   - rework_of: target was rejected or blocked
//   - depends_on: all normal prerequisites are done with valid delivery (not closedRecord, not cancelled)
func (s *Server) taskDepsReady(q querier, t *taskRow) (bool, string, *taskRow) {
	if t.ReviewOf != "" {
		target, err := s.loadTask(q, t.ReviewOf)
		if err != nil || target.GroupID != t.GroupID || target.FreezeReason != "" {
			return false, "upstream_unavailable", nil
		}
		if target.Status == "cancelled" {
			return false, "upstream_cancelled", target
		}
		if target.DeliverySeq == 0 || target.ReviewedBy != "" {
			return false, "waiting_delivery", target
		}
		return true, "", nil
	}
	if t.ReworkOf != "" {
		target, err := s.loadTask(q, t.ReworkOf)
		if err != nil || target.GroupID != t.GroupID || target.FreezeReason != "" {
			return false, "upstream_unavailable", nil
		}
		if target.Status == "cancelled" {
			return false, "upstream_cancelled", target
		}
		if target.Status == "blocked" || target.RejectedSeq > 0 || target.Rounds > 0 {
			return true, "", nil
		}
		return false, "waiting_reject", target
	}
	for _, depID := range t.DependsOn {
		if depID == "" || depID == t.ID {
			continue
		}
		dep, err := s.loadTask(q, depID)
		if err != nil || dep.FreezeReason != "" {
			return false, "upstream_unavailable", nil
		}
		if dep.Status == "cancelled" {
			return false, "upstream_cancelled", dep
		}
		if dep.Status != "done" {
			return false, "upstream_pending", dep
		}
		if isClosedRecordPrereq(dep) {
			return false, "closed_record", dep
		}
	}
	return true, "", nil
}

func (s *Server) hasUnreadyDependency(q querier, t *taskRow) bool {
	if len(t.DependsOn) == 0 && t.ReviewOf == "" && t.ReworkOf == "" {
		return false
	}
	ready, _, _ := s.taskDepsReady(q, t)
	return !ready
}

func taskDispatchDigest(t *taskRow, role string) string {
	fields := []any{t.ID, role, t.Status, t.CycleCount, t.DeliverySeq, t.ReviewedBy, t.RejectedSeq, t.AssigneeID, t.ReviewerID, t.ScopeVersion, t.AuthorizedBy, t.NotBefore}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(mustJSON(fields))))[:16]
}

// ensureCloseoutDecision creates a server-side closeout approval card after an
// agent reviewer passes a high-risk task that still needs owner sign-off.
func (s *Server) ensureCloseoutDecision(taskID string) {
	var t *taskRow
	var ownerID, posterID string
	var exists bool
	if err := func() error {
		var err error
		t, err = s.loadTask(s.db.R, taskID)
		if err != nil || t.Status == "done" || t.Status == "cancelled" {
			return errors.New("skip")
		}
		s.db.R.QueryRow(`SELECT EXISTS(SELECT 1 FROM decisions WHERE task_id=? AND task_approval='pending' AND status='open' AND coalesce(approval_kind,'closeout')='closeout')`, taskID).Scan(&exists)
		if exists {
			return errors.New("exists")
		}
		if t.LeadID != "" {
			s.db.R.QueryRow(`SELECT owner_id FROM principals WHERE id=?`, t.LeadID).Scan(&ownerID)
		}
		if ownerID == "" && t.AssigneeID != "" {
			s.db.R.QueryRow(`SELECT owner_id FROM principals WHERE id=?`, t.AssigneeID).Scan(&ownerID)
		}
		if ownerID == "" {
			s.db.R.QueryRow(`SELECT owner_id FROM groups WHERE id=?`, t.GroupID).Scan(&ownerID)
		}
		posterID = t.ReviewedBy
		if posterID == "" {
			posterID = t.AssigneeID
		}
		return nil
	}(); err != nil || ownerID == "" || posterID == "" {
		return
	}
	targetGroup := t.GroupID
	var ownerInGroup bool
	s.db.R.QueryRow(`SELECT EXISTS(SELECT 1 FROM members WHERE group_id=? AND principal_id=?)`, targetGroup, ownerID).Scan(&ownerInGroup)
	if !ownerInGroup {
		dm := s.findOwnerDM(ownerID, posterID)
		if dm == "" {
			return
		}
		targetGroup = dm
	}
	q := s.t("任务「%s」已独审通过，等待 owner 批准结案。", t.Title)
	opts := []string{s.t("批准此任务结案"), s.t("不批准结案")}
	optJSON, _ := json.Marshal(opts)
	details := decisionDetails{
		Scope: &decisionScope{
			IndependentReview: t.IndependentReview,
			Question:          q,
			Title:             t.Title,
			Goal:              t.Goal,
			Assignee:          t.AssigneeName,
			Delivery:          t.DeliverySeq,
			Author:            t.DeliveredName,
		},
	}
	id := store.NewID("d_")
	var poster actor
	s.db.R.QueryRow(`SELECT id,kind,name,display_name,coalesce(owner_id,''),handoff_note_seq FROM principals WHERE id=? AND disabled=0 AND deleted_at IS NULL`, posterID).
		Scan(&poster.ID, &poster.Kind, &poster.Name, &poster.DisplayName, &poster.OwnerID, &poster.AuthorityVersion)
	if poster.ID == "" {
		return
	}
	text := s.t("@%s 【待你决定】%s\n1. %s\n2. %s\n%s", s.principalName(s.db.R, targetGroup, ownerID), q, opts[0], opts[1], t.ID)
	save := func(tx *sql.Tx, seq int64) error {
		var openDup bool
		tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM decisions WHERE task_id=? AND task_approval='pending' AND status='open')`, taskID).Scan(&openDup)
		if openDup {
			return errf(409, "conflict", "此任务已有待处理的审批，不要重复申请")
		}
		if _, err := tx.Exec(`INSERT INTO decisions(id,group_id,seq,agent_id,ask_to,question,options,created_at,task_id,changes,urgent,task_approval,approval_kind,details) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, targetGroup, seq, poster.ID, ownerID, q, string(optJSON), now(), t.ID, nil, 0, "pending", "closeout", details.encode()); err != nil {
			return err
		}
		if t.Status == "blocked" {
			if _, err := tx.Exec(`UPDATE tasks SET status='doing', blocked_by='', block_count=0, blocker_kind='', blocked_at=0, next_dispatch_at=0, dispatch_attempts=0, updated_at=? WHERE id=? AND status='blocked'`, now(), taskID); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err := s.postMessage(&poster, nil, targetGroup, sendReq{Text: text, Mentions: []string{ownerID}, IgnoreNew: true, saveDecision: save}); err != nil {
		s.log.Warn("closeout decision failed", "task", taskID, "err", err)
		return
	}
	if updated, err := s.loadTask(s.db.R, taskID); err == nil {
		_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
			return s.emitTask(tx, after, updated, false)
		})
	}
	s.emitDecision(targetGroup, id)
}

func (s *Server) findOwnerDM(ownerID, agentID string) string {
	var gid string
	_ = s.db.R.QueryRow(`SELECT g.id FROM groups g
		JOIN members m1 ON m1.group_id=g.id AND m1.principal_id=?
		JOIN members m2 ON m2.group_id=g.id AND m2.principal_id=?
		WHERE g.kind='dm' LIMIT 1`, ownerID, agentID).Scan(&gid)
	return gid
}

// escalateTaskTx notifies an online supervisor, or terminates at the human owner
// by creating an open decision card tied to the task.
func (s *Server) escalateTaskTx(tx *sql.Tx, after *[]func(), t *taskRow, reason, msg string) error {
	target := t.AssigneeID
	var onlineSup string
	if target != "" {
		seen := map[string]bool{target: true}
		frontier := []string{target}
		for depth := 0; depth < 8 && len(frontier) > 0 && onlineSup == ""; depth++ {
			var next []string
			for _, cur := range frontier {
				rows, err := tx.Query(`SELECT b.bot_id FROM bot_helpers b JOIN principals p ON p.id=b.bot_id
					WHERE b.helper_id=? AND p.deleted_at IS NULL AND p.disabled=0 AND p.successor_id IS NULL`, cur)
				if err != nil {
					break
				}
				for rows.Next() {
					var boss string
					if rows.Scan(&boss) == nil && !seen[boss] {
						seen[boss] = true
						var inGroup bool
						tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM members WHERE group_id=? AND principal_id=?)`, t.GroupID, boss).Scan(&inGroup)
						if inGroup && s.hub.online(boss) {
							onlineSup = boss
							rows.Close()
							break
						}
						next = append(next, boss)
					}
				}
				rows.Close()
				if onlineSup != "" {
					break
				}
			}
			frontier = next
		}
	}
	if onlineSup != "" && reason != "unauthorized" {
		full := s.t("⚠️ 任务「%s」需要介入：%s", t.Title, msg)
		meta := obj{"type": "task_escalation", "taskId": t.ID, "reason": reason, "agentId": onlineSup, "commander": true}
		seq, err := s.systemMessageFor(tx, after, t.GroupID, full, meta, onlineSup)
		if err != nil {
			return err
		}
		sup := onlineSup
		gid := t.GroupID
		*after = append(*after, func() { s.wk.schedule(sup, gid, "mention", seq, 0, true) })
		return nil
	}
	// Terminate escalation at human owner via decision card.
	var ownerID string
	if t.AssigneeID != "" {
		tx.QueryRow(`SELECT COALESCE(owner_id,'') FROM principals WHERE id=?`, t.AssigneeID).Scan(&ownerID)
	}
	if ownerID == "" && t.LeadID != "" {
		tx.QueryRow(`SELECT COALESCE(owner_id,'') FROM principals WHERE id=?`, t.LeadID).Scan(&ownerID)
	}
	if ownerID == "" {
		tx.QueryRow(`SELECT owner_id FROM groups WHERE id=?`, t.GroupID).Scan(&ownerID)
	}
	if ownerID == "" {
		return nil
	}
	var openExists bool
	tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM decisions WHERE task_id=? AND status='open')`, t.ID).Scan(&openExists)
	if openExists {
		return nil
	}
	opts := []string{s.t("改派给在线成员"), s.t("取消此任务"), s.t("暂停并稍后处理")}
	approvalKind := ""
	var taskApproval any
	switch reason {
	case "unauthorized":
		opts = []string{s.t("授权并交由执行"), s.t("不授权")}
		approvalKind = "authorize"
		taskApproval = "pending"
	case "closed_record":
		opts = []string{s.t("继续执行"), s.t("归档取消")}
	case "upstream_cancelled":
		opts = []string{s.t("取消此任务"), s.t("保留等待裁决")}
	case "missing_reviewer":
		opts = []string{s.t("指定审核人"), s.t("暂缓处理"), s.t("取消此任务")}
	}
	optJSON, _ := json.Marshal(opts)
	dID := store.NewID("d_")
	poster := t.AssigneeID
	if poster == "" {
		poster = t.CreatedBy
	}
	full := s.t("@%s 【待你决定】%s\n1. %s\n2. %s", s.principalName(tx, t.GroupID, ownerID), msg, opts[0], opts[1])
	if len(opts) > 2 {
		full += "\n3. " + opts[2]
	}
	seq, err := s.systemMessageFor(tx, after, t.GroupID, full, obj{"type": "decision", "taskId": t.ID, "reason": reason}, ownerID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO decisions(id,group_id,seq,agent_id,ask_to,question,options,created_at,task_id,urgent,task_approval,approval_kind,details) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		dID, t.GroupID, seq, poster, ownerID, msg, string(optJSON), now(), t.ID, 0, taskApproval, approvalKind, "{}"); err != nil {
		return err
	}
	if t.Status != "done" && t.Status != "cancelled" {
		_, _ = tx.Exec(`UPDATE tasks SET blocker_kind='decision' WHERE id=?`, t.ID)
	}
	gid := t.GroupID
	*after = append(*after, func() { s.emitDecision(gid, dID) })
	return nil
}

// notifyDownstreamOf wakes eligible downstream tasks immediately after commit.
func (s *Server) notifyDownstreamOf(taskID string) {
	rows, err := s.db.R.Query(`SELECT DISTINCT dt.id, COALESCE(dt.assignee_id,''), COALESCE(dt.reviewer_id,''), dt.delivery_seq, COALESCE(dt.reviewed_by,'')
		FROM live_tasks dt LEFT JOIN json_each(dt.depends_on) j ON 1=1
		WHERE (j.value=? OR dt.review_of=? OR dt.rework_of=?) AND dt.status NOT IN ('done','cancelled') AND dt.dispatch_state='active'`,
		taskID, taskID, taskID)
	if err != nil {
		return
	}
	agents := map[string]bool{}
	for rows.Next() {
		var did, assignee, reviewer, reviewed string
		var deliv int64
		if rows.Scan(&did, &assignee, &reviewer, &deliv, &reviewed) == nil {
			if deliv > 0 && reviewer != "" && reviewed == "" {
				agents[reviewer] = true
			} else if assignee != "" {
				agents[assignee] = true
			}
		}
	}
	rows.Close()
	for agentID := range agents {
		s.dispatchHint(agentID)
	}
}

// onRunFinishedForDispatch clears leases for finished runs, applies a 15-minute
// cooldown after the first spin without a hard state transition, and triggers
// the next eligible task for the agent.
func (s *Server) onRunFinishedForDispatch(agentID, gid, runTaskID string, ok bool) {
	tsNow := now()
	if !ok && runTaskID != "" {
		_, _ = s.db.W.Exec(`UPDATE tasks SET dispatch_lease_run='', dispatch_lease_until=0,
			dispatch_attempts=CASE WHEN dispatch_attempts>0 THEN dispatch_attempts-1 ELSE 0 END,
			next_dispatch_at=? WHERE id=?`, tsNow+2*60*1000, runTaskID)
		return
	}
	coolUntil := tsNow + dispatchSpinCooldownMs
	if runTaskID != "" {
		_, _ = s.db.W.Exec(`UPDATE tasks SET dispatch_lease_run='', dispatch_lease_until=0,
			next_dispatch_at=CASE WHEN dispatch_attempts>0 AND dispatch_attempts<? AND next_dispatch_at<? THEN ? ELSE next_dispatch_at END
			WHERE id=? AND dispatch_lease_until>0`, dispatchSoftCap, coolUntil, coolUntil, runTaskID)
	} else {
		_, _ = s.db.W.Exec(`UPDATE tasks SET dispatch_lease_run='', dispatch_lease_until=0,
			next_dispatch_at=CASE WHEN dispatch_attempts>0 AND dispatch_attempts<? AND next_dispatch_at<? THEN ? ELSE next_dispatch_at END
			WHERE group_id=? AND (assignee_id=? OR reviewer_id=?) AND dispatch_lease_run='pending' AND dispatch_lease_until>0`, dispatchSoftCap, coolUntil, coolUntil, gid, agentID, agentID)
	}
	if ok {
		go s.dispatchHint(agentID)
	}
}

func (s *Server) dispatchHint(agentID string) {
	if agentID == "" || !s.hub.online(agentID) || s.work.isAgentBusy(agentID) || s.wk.hasPending(agentID) {
		return
	}
	tsNow := now()
	rows, err := s.db.R.Query(taskSelect+` WHERE sl.task_id IS NULL AND t.status IN ('todo','doing','blocked')
		AND t.dispatch_state='active' AND t.freeze_reason=''
		AND (t.dispatch_lease_until=0 OR t.dispatch_lease_until<?)
		AND (t.not_before=0 OR t.not_before<=?)
		AND (t.next_dispatch_at=0 OR t.next_dispatch_at<=?)
		AND (t.assignee_id=?
			OR (t.reviewer_id=? AND t.delivery_seq>0 AND t.reviewed_by IS NULL)
			OR (t.reviewer_id IS NULL AND (t.independent_review=1 OR t.risk='high') AND t.delivery_seq>0 AND t.reviewed_by IS NULL
				AND t.assignee_id IS NOT NULL AND t.assignee_id<>? AND COALESCE(t.delivered_by,'')<>?
				AND (t.created_by=? OR EXISTS(SELECT 1 FROM bot_helpers bh JOIN members bm ON bm.group_id=t.group_id AND bm.principal_id=bh.bot_id WHERE bh.bot_id=? AND bh.helper_id=t.assignee_id))))
		ORDER BY ((t.reviewer_id=? OR (t.reviewer_id IS NULL AND (t.independent_review=1 OR t.risk='high'))) AND t.delivery_seq>0 AND t.reviewed_by IS NULL) DESC, t.status='doing' DESC, COALESCE(NULLIF(t.last_active_at,0),t.updated_at) ASC LIMIT 16`,
		tsNow, tsNow, tsNow, agentID, agentID, agentID, agentID, agentID, agentID, agentID)
	if err != nil {
		return
	}
	candidates, err := scanTasks(rows, nil)
	if err != nil {
		return
	}
	for i := range candidates {
		t := &candidates[i]
		if t.HasRunningJob {
			continue
		}
		// Skip tasks blocked on open decisions or unready upstream dependencies.
		if t.Status == "blocked" && t.BlockerKind == "decision" {
			continue
		}
		if t.DecisionState == "open" {
			continue
		}
		if needsOwnerCloseout(s.db.R, s, t) {
			if s.getDispatchMode() == "active" {
				tid := t.ID
				go s.ensureCloseoutDecision(tid)
			}
			continue
		}
		role := "assignee"
		if needsReview(t) {
			if t.ReviewerID == agentID {
				role = "reviewer"
			} else if t.ReviewerID == "" {
				rev := fallbackReviewerInGroup(s.db.R, t)
				if rev == agentID {
					role = "reviewer"
				} else if rev == "" && agentID == t.AssigneeID {
					if s.getDispatchMode() == "shadow" {
						s.logShadow(t.ID, t.GroupID, agentID, "assignee", "skip", "missing_reviewer", false)
					} else {
						_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
							res, err := tx.Exec(`UPDATE tasks SET dispatch_state='escalated', dispatch_lease_run='', dispatch_lease_until=0 WHERE id=? AND dispatch_state='active'`, t.ID)
							if err != nil {
								return err
							}
							if n, _ := res.RowsAffected(); n == 0 {
								return nil
							}
							msg := s.t("任务「%s」已提交交付 #%d，但未指定独立审核人且无直属主管可路由。请指定审核人或直接核验结卡。", t.Title, t.DeliverySeq)
							return s.escalateTaskTx(tx, after, t, "missing_reviewer", msg)
						})
					}
					continue
				} else {
					// Delivered and awaiting review: never re-dispatch back to the assignee.
					continue
				}
			} else {
				// Assigned to another reviewer: never re-dispatch back to the assignee.
				continue
			}
		}
		if role == "assignee" && t.Status == "blocked" && t.BlockerKind == "retry" && t.NextDispatchAt > tsNow {
			continue
		}
		ready, reason, dep := s.taskDepsReady(s.db.R, t)
		if !ready {
			if reason == "closed_record" || reason == "upstream_cancelled" {
				if s.getDispatchMode() == "shadow" {
					s.logShadow(t.ID, t.GroupID, agentID, role, "skip", reason, false)
					continue
				}
				_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
					msg := s.t("前置任务「%s」已被取消且没有指定替代任务。请决定一并取消、改挂新任务或解除依赖。", dep.Title)
					if reason == "closed_record" {
						msg = s.t("前置任务「%s」是无交付的历史归档结案（closedRecord），系统不会静默启动下游。请确认是否继续执行。", dep.Title)
					}
					return s.escalateTaskTx(tx, after, t, reason, msg)
				})
			}
			continue
		}
		if s.tryDispatchTask(agentID, t, role) {
			return
		}
	}
}

func (s *Server) logShadow(taskID, gid, agentID, role, action, reason string, commander bool) {
	if _, err := s.db.W.Exec(`INSERT INTO dispatch_shadow_log(task_id,group_id,target_agent,role,commander,action,reason,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		taskID, gid, agentID, role, b2i(commander), action, reason, now()); err != nil {
		s.log.Warn("shadow dispatch log", "err", err)
	}
}

func (s *Server) tryDispatchTask(agentID string, t *taskRow, role string) bool {
	// Swarm owns all its steps, including delayed, paused and adopted ones.
	if t.SwarmID != "" {
		return false
	}
	tsNow := now()
	if s.work.isAgentBusy(agentID) || s.wk.hasPending(agentID) {
		return false
	}
	// Check circuit breaker before claiming lease.
	if t.DispatchAttempts >= dispatchSoftCap || t.DispatchTotalCount >= dispatchHardCap {
		if s.getDispatchMode() == "shadow" {
			s.logShadow(t.ID, t.GroupID, agentID, role, "skip", "breaker_paused", false)
			return false
		}
		_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
			res, err := tx.Exec(`UPDATE tasks SET dispatch_state='escalated', dispatch_lease_run='', dispatch_lease_until=0 WHERE id=? AND dispatch_state='active'`, t.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil
			}
			msg := s.t("连续空转 %d 次未推进状态，已停止自动唤醒。请裁决改派、拆小或取消。", t.DispatchAttempts)
			if t.DispatchTotalCount >= dispatchHardCap {
				msg = s.t("累计自动唤醒已达 %d 次上限，已停止自动唤醒。请人工核查后决定后续动作。", t.DispatchTotalCount)
			}
			return s.escalateTaskTx(tx, after, t, "breaker_paused", msg)
		})
		return false
	}
	// Authority check: both assignee and reviewer wakes require an authorized_by that canCommand agentID.
	// A supervisor who created/authorized a task for a direct report may also be woken as its reviewer.
	commander := false
	if !s.taskCommand(s.db.R, t, agentID, role) {
		if s.getDispatchMode() == "shadow" {
			s.logShadow(t.ID, t.GroupID, agentID, role, "skip", "unauthorized", false)
			return false
		}
		_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
			if _, err := tx.Exec(`UPDATE tasks SET dispatch_state='escalated' WHERE id=? AND dispatch_state='active'`, t.ID); err != nil {
				return err
			}
			return s.escalateTaskTx(tx, after, t, "unauthorized", s.t("本任务由无指挥权限的成员指派，系统未自动签发执行权限。请 owner 确认是否授权执行。"))
		})
		return false
	}
	commander = true
	reason := "ready"
	switch {
	case role == "reviewer":
		reason = "review"
	case t.Rounds > 0 && t.DeliverySeq == 0:
		reason = "rework"
	case t.Status == "blocked" && t.BlockerKind == "retry":
		reason = "retry_due"
	case t.NotBefore > 0 && t.NotBefore <= tsNow:
		reason = "not_before_due"
	case t.DispatchAttempts >= 1:
		reason = "nudge_no_transition"
	}
	if s.getDispatchMode() == "shadow" {
		s.logShadow(t.ID, t.GroupID, agentID, role, "dispatch", reason, commander)
		return false
	}
	// Respect per-group hourly wake budgets.
	lim := s.groupLimits(s.db.R, t.GroupID)
	var ownerID string
	s.db.R.QueryRow(`SELECT COALESCE(owner_id,'') FROM principals WHERE id=?`, agentID).Scan(&ownerID)
	ak := agentBudgetKey(agentID, t.GroupID)
	if !s.rl.peek(ak, lim.perAgent, time.Hour) || !s.rl.allow(budgetKey(ownerID, t.GroupID), lim.wakes, time.Hour) {
		return false
	}
	s.rl.allow(ak, lim.perAgent, time.Hour)

	digest := taskDispatchDigest(t, role)
	var seq int64
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		live, err := s.loadTask(tx, t.ID)
		if err != nil {
			return err
		}
		if !s.validAssignment(tx, live, agentID, role) || live.NextDispatchAt > tsNow || taskDispatchDigest(live, role) != digest {
			return changedAssignment()
		}
		// An eligible supervisor can join after the delivery. Bind the
		// reviewer and the new scope atomically with this dispatch. A failed
		// lease claim rolls both back.
		if role == "reviewer" && live.ReviewerID == "" {
			if _, err := tx.Exec("UPDATE tasks SET reviewer_id=? WHERE id=?", agentID, live.ID); err != nil {
				return err
			}
			if live, err = s.loadTask(tx, live.ID); err != nil {
				return err
			}
			if err := logTaskEvent(tx, live, live.AuthorizedBy, "reviewer", agentID); err != nil {
				return err
			}
			if err := s.emitTask(tx, after, live, false); err != nil {
				return err
			}
			digest = taskDispatchDigest(live, role)
		}
		res, err := tx.Exec(`UPDATE tasks SET dispatch_lease_run=?, dispatch_lease_until=?, dispatch_attempts=dispatch_attempts+1, dispatch_total_count=dispatch_total_count+1, dispatch_digest=?, last_dispatched_at=?, next_dispatch_at=0
			WHERE id=? AND dispatch_state='active' AND (dispatch_lease_until=0 OR dispatch_lease_until<?)
			AND NOT EXISTS(SELECT 1 FROM swarm_links WHERE task_id=tasks.id)
			AND scope_version=? AND status=? AND cycle_count=? AND freeze_reason=''`,
			"pending", tsNow+dispatchLeaseMs, digest, tsNow, live.ID, tsNow, live.ScopeVersion, live.Status, live.CycleCount)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errors.New("lease_taken")
		}
		body := s.t("前置任务已就绪，请接单并开始执行（%s）。完成后用 deliverySeq 关联成果。", t.Title)
		switch reason {
		case "review":
			body = s.t("已提交新交付，请你作为独立审核人按授权核验原件、代码或测试，并使用 task_update(review=\"pass\"|\"reject\") 给出结论（%s）。", t.Title)
		case "rework":
			body = s.t("审核退回，请查看退回意见并提交新的交付版本（%s）。", t.Title)
		case "retry_due":
			body = s.t("任务复查时间已到，请核实阻塞是否已解除并更新状态（%s）。", t.Title)
		case "not_before_due":
			body = s.t("任务已到达预定执行时间，请开始执行（%s）。", t.Title)
		case "nudge_no_transition":
			body = s.t("上一轮运行未产生状态跃迁。本轮必须完成交付、绑定唤醒源标为 blocked，或申请取消（%s）。", t.Title)
		}
		text := s.t("📋 任务派发：%s", t.Title) + "\n" + body
		meta := obj{"type": "task_dispatch", "taskId": t.ID, "role": role, "agentId": agentID, "reason": reason, "commander": commander}
		seq, err = s.systemMessageFor(tx, after, t.GroupID, text, meta, agentID)
		if err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE tasks SET dispatch_lease_run=? WHERE id=?", messageLease(seq), t.ID)
		return err
	})
	if err != nil || seq == 0 {
		return false
	}
	s.wk.scheduleTaskDispatch(agentID, t.GroupID, t.ID, role, seq, commander)
	return true
}

// dispatchTick runs periodically from opsLoop: expires leases, checks offline
// thresholds (30m warn / 60m escalate), escalates 24h retry blockers, and
// dispatches ready work to idle online agents.
func (s *Server) dispatchTick() {
	tsNow := now()
	// 1. Release expired leases.
	_, _ = s.db.W.Exec(`UPDATE tasks SET dispatch_lease_run='', dispatch_lease_until=0 WHERE dispatch_lease_until>0 AND dispatch_lease_until<?`, tsNow)

	// 2. Escalate active retry-blocked tasks stuck > 24h.
	if s.getDispatchMode() == "active" {
		rows, err := s.db.R.Query(taskSelect+` WHERE sl.task_id IS NULL AND t.status='blocked' AND t.blocker_kind='retry'
			AND t.dispatch_state='active' AND COALESCE(NULLIF(t.last_active_at,0),t.updated_at)<? LIMIT 10`, tsNow-dispatchRetryEscMs)
		if err == nil {
			stale, _ := scanTasks(rows, nil)
			for i := range stale {
				t := &stale[i]
				_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
					if _, err := tx.Exec(`UPDATE tasks SET dispatch_state='escalated' WHERE id=?`, t.ID); err != nil {
						return err
					}
					return s.escalateTaskTx(tx, after, t, "retry_stale_24h", s.t("任务受阻超过 24 小时仍未解除，请裁决换方案、补资源或取消。"))
				})
			}
		}
	}

	// 2b. Self-heal already-reviewed high-risk tasks missing an open closeout decision.
	if s.getDispatchMode() == "active" {
		rows, err := s.db.R.Query(taskSelect + ` WHERE sl.task_id IS NULL
			AND t.status IN ('todo','doing','blocked') AND t.risk='high'
			AND t.delivery_seq>0 AND t.reviewed_by IS NOT NULL
			AND t.lead_id IS NULL AND t.freeze_reason=''
			AND t.dispatch_state IN ('active','escalated')
			AND NOT EXISTS(SELECT 1 FROM decisions d WHERE d.task_id=t.id AND d.status='open')
			LIMIT 20`)
		if err == nil {
			reviewed, _ := scanTasks(rows, nil)
			for i := range reviewed {
				t := &reviewed[i]
				if needsOwnerCloseout(s.db.R, s, t) && !taskApproved(s.db.R, t.ID, t.AssigneeID, "") {
					s.ensureCloseoutDecision(t.ID)
				}
			}
		}
	}

	// 3. Collect agents with active actionable work waiting.
	rows, err := s.db.R.Query(`SELECT t.id, t.group_id, COALESCE(t.assignee_id,''), COALESCE(t.reviewer_id,''), t.delivery_seq, COALESCE(t.reviewed_by,''), t.independent_review, t.risk, COALESCE(t.delivered_by,''), COALESCE(t.created_by,''), t.title
		FROM live_tasks t LEFT JOIN swarm_links sl ON sl.task_id=t.id
		WHERE sl.task_id IS NULL AND t.status IN ('todo','doing','blocked') AND t.dispatch_state='active' AND t.freeze_reason=''
		AND NOT (t.status='blocked' AND t.blocker_kind='decision')
		AND (t.not_before=0 OR t.not_before<=?)
		AND (t.next_dispatch_at=0 OR t.next_dispatch_at<=?)
		AND NOT EXISTS(SELECT 1 FROM decisions d WHERE d.task_id=t.id AND d.status='open')
		LIMIT 200`, tsNow, tsNow)
	if err != nil {
		return
	}
	type waitItem struct {
		id, gid, assignee, reviewer, reviewed, risk, delivered, createdBy, title string
		delivSeq                                                                 int64
		indReview                                                                bool
	}
	var items []waitItem
	for rows.Next() {
		var it waitItem
		var ind int
		if rows.Scan(&it.id, &it.gid, &it.assignee, &it.reviewer, &it.delivSeq, &it.reviewed, &ind, &it.risk, &it.delivered, &it.createdBy, &it.title) == nil {
			it.indReview = ind != 0
			items = append(items, it)
		}
	}
	rows.Close()
	waiting := map[string]string{}
	var missingRev []waitItem
	for _, it := range items {
		if it.risk == "high" && it.delivSeq > 0 && it.reviewed != "" {
			continue
		}
		target := it.assignee
		if it.delivSeq > 0 && it.reviewed == "" && (it.indReview || it.reviewer != "" || it.risk == "high") {
			if it.reviewer != "" {
				target = it.reviewer
			} else if rev := fallbackReviewerInGroup(s.db.R, &taskRow{GroupID: it.gid, AssigneeID: it.assignee, DeliveredBy: it.delivered, CreatedBy: it.createdBy}); rev != "" {
				target = rev
			} else {
				missingRev = append(missingRev, it)
				continue
			}
		}
		if target != "" {
			if _, ok := waiting[target]; !ok {
				waiting[target] = it.id
			}
		}
	}
	for _, it := range missingRev {
		if s.getDispatchMode() == "shadow" {
			s.logShadow(it.id, it.gid, it.assignee, "assignee", "skip", "missing_reviewer", false)
			continue
		}
		if t, err := s.loadTask(s.db.R, it.id); err == nil {
			_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
				res, err := tx.Exec(`UPDATE tasks SET dispatch_state='escalated', dispatch_lease_run='', dispatch_lease_until=0 WHERE id=? AND dispatch_state='active'`, t.ID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return nil
				}
				msg := s.t("任务「%s」已提交交付 #%d，但未指定独立审核人且无直属主管可路由。请指定审核人或直接核验结卡。", t.Title, t.DeliverySeq)
				return s.escalateTaskTx(tx, after, t, "missing_reviewer", msg)
			})
		}
	}

	// 4. Update offline timers and dispatch idle online agents.
	nowT := time.Now()
	s.offlineMu.Lock()
	for id := range s.offlineSince {
		if _, ok := waiting[id]; !ok || s.hub.online(id) {
			delete(s.offlineSince, id)
		}
	}
	var warnList, escList [][2]string
	for agentID, tid := range waiting {
		if s.hub.online(agentID) {
			delete(s.offlineSince, agentID)
			continue
		}
		st, ok := s.offlineSince[agentID]
		if !ok {
			s.offlineSince[agentID] = offlineState{since: nowT}
			continue
		}
		elapsed := nowT.Sub(st.since).Milliseconds()
		if elapsed >= dispatchOfflineEscMs && !st.escalated {
			st.escalated = true
			st.warned = true
			s.offlineSince[agentID] = st
			escList = append(escList, [2]string{agentID, tid})
		} else if elapsed >= dispatchOfflineWarnMs && !st.warned {
			st.warned = true
			s.offlineSince[agentID] = st
			warnList = append(warnList, [2]string{agentID, tid})
		}
	}
	s.offlineMu.Unlock()

	if s.getDispatchMode() == "active" {
		for _, pair := range warnList {
			agentID, tid := pair[0], pair[1]
			if t, err := s.loadTask(s.db.R, tid); err == nil {
				_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
					msg := s.t("责任人 %s 已离线超过 %d 分钟，且有可执行工作正在等待处理，请核查或改派。", s.principalName(tx, t.GroupID, agentID), 30)
					return s.escalateTaskTx(tx, after, t, "offline_warn", msg)
				})
			}
		}
		for _, pair := range escList {
			agentID, tid := pair[0], pair[1]
			if t, err := s.loadTask(s.db.R, tid); err == nil {
				_ = s.tx(func(tx *sql.Tx, after *[]func()) error {
					msg := s.t("责任人 %s 已离线超过 %d 分钟，无法推进任务。请决定改派给在线成员、暂缓还是取消。", s.principalName(tx, t.GroupID, agentID), 60)
					return s.escalateTaskTx(tx, after, t, "offline_escalate", msg)
				})
			}
		}
	}

	for agentID := range waiting {
		if s.hub.online(agentID) {
			s.dispatchHint(agentID)
		}
	}
}
