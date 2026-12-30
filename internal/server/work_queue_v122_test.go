package server

import (
	"strings"
	"testing"
	"time"

	"pichat/internal/store"
)

func TestV122AuthorizeVsCloseoutAndNotBefore(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("release")
	dev := e.agent(owner, "Dev", g)
	qa := e.agent(owner, "QA", g)

	future := time.Now().Add(2 * time.Hour).UnixMilli()
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Production restart",
		"assigneeId": dev.id,
		"reviewerId": qa.id,
		"risk":       "high",
		"status":     "todo",
		"notBefore":  future,
		"dependsOn":  []string{},
	}))
	id := task["id"].(string)

	// Explicit closeout without delivery must be rejected.
	if r := dev.do("POST", "/groups/"+g+"/decisions", obj{
		"taskId":       id,
		"approvalKind": "closeout",
		"question":     "Close out?",
		"options":      []string{"yes", "no"},
	}); r.status != 400 {
		t.Fatalf("expected 400 for closeout without delivery, got %d %s", r.status, r.raw)
	}

	// Explicit authorize approval never sets status='done' and respects notBefore.
	d := dev.ok("POST", "/groups/"+g+"/decisions", obj{
		"taskId":       id,
		"approvalKind": "authorize",
		"question":     "Authorize restart at planned window?",
		"options":      []string{"yes", "no"},
	})["decision"].(obj)
	if d["approvalKind"] != "authorize" || d["options"].([]any)[0] != "批准执行" {
		t.Fatalf("unexpected authorize decision: %v", d)
	}
	ans := owner.ok("POST", "/decisions/"+d["id"].(string)+"/answer", obj{"option": 0})
	if !strings.Contains(ans["decision"].(obj)["answer"].(string), "将在到达预定时间") {
		t.Fatalf("expected notBefore notice in answer: %v", ans["decision"])
	}
	afterAuth := owner.ok("GET", "/groups/"+g+"/tasks", nil)["tasks"].([]any)[0].(obj)
	if afterAuth["status"] == "done" {
		t.Fatalf("authorize approval must never mark task done: %v", afterAuth)
	}

	// Agent cannot submit delivery before notBefore.
	seq := dev.send(g, obj{"text": "restart report complete with logs", "ignoreNew": true})["message"].(obj)["seq"]
	if r := dev.do("PATCH", "/tasks/"+id, obj{"deliverySeq": seq}); r.status != 409 {
		t.Fatalf("expected 409 not_before on early delivery, got %d %s", r.status, r.raw)
	}

	// Move notBefore to past, deliver, then QA review=pass decouples into reviewedBy + closeout decision.
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET not_before=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	dev.ok("PATCH", "/tasks/"+id, obj{"deliverySeq": seq})
	passed := taskOf(qa.ok("PATCH", "/tasks/"+id, obj{"review": "pass"}))
	if passed["reviewedBy"] != qa.id || passed["status"] == "done" {
		t.Fatalf("expected decoupled review=pass keeping task open with reviewedBy: %v", passed)
	}
	var closeoutID string
	if err := e.s.db.R.QueryRow(`SELECT id FROM decisions WHERE task_id=? AND approval_kind='closeout' AND status='open'`, id).Scan(&closeoutID); err != nil {
		t.Fatalf("expected auto-created closeout decision: %v", err)
	}
	// Owner approves closeout -> marks done in same tx.
	owner.ok("POST", "/decisions/"+closeoutID+"/answer", obj{"option": 0})
	done, err := e.s.loadTask(e.s.db.R, id)
	if err != nil || done.Status != "done" {
		t.Fatalf("expected closeout approval to mark task done: %+v %v", done, err)
	}
}

func TestV122CancelledSupersedeAndBulkCancel(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("work")
	dev := e.agent(owner, "Dev", g)

	old := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "old task", "assigneeId": dev.id, "dependsOn": []string{}}))["id"].(string)
	rep := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "new task", "assigneeId": dev.id, "dependsOn": []string{}}))["id"].(string)
	down := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "downstream", "assigneeId": dev.id, "dependsOn": []string{old}}))["id"].(string)

	// Cancelled requires cancelReason.
	if r := owner.do("PATCH", "/tasks/"+old, obj{"status": "cancelled"}); r.status != 400 {
		t.Fatalf("expected 400 without cancelReason, got %d", r.status)
	}
	// Cancel with supersededBy relinks downstream dependsOn automatically.
	owner.ok("PATCH", "/tasks/"+old, obj{"status": "cancelled", "cancelReason": "replaced by v2", "supersededBy": rep})
	dRow, err := e.s.loadTask(e.s.db.R, down)
	if err != nil || len(dRow.DependsOn) != 1 || dRow.DependsOn[0] != rep {
		t.Fatalf("expected downstream relinked to %s, got %+v %v", rep, dRow, err)
	}

	// Running job blocks cancel.
	jRes := dev.ok("POST", "/jobs", obj{"groupId": g, "label": "backtest", "taskId": rep})
	if r := owner.do("PATCH", "/tasks/"+rep, obj{"status": "cancelled", "cancelReason": "stop"}); r.status != 409 {
		t.Fatalf("expected 409 while job running, got %d %s", r.status, r.raw)
	}
	e.s.endJob(jRes["job"].(obj)["id"].(string), "done", nil, "ok", "")

	// Cancel rep without replacement escalates downstream to owner decision card.
	owner.ok("PATCH", "/tasks/"+rep, obj{"status": "cancelled", "cancelReason": "dropped"})
	var escCount int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM decisions WHERE task_id=? AND status='open'`, down).Scan(&escCount)
	if escCount != 1 {
		t.Fatalf("expected escalation decision for downstream task, got %d", escCount)
	}

	// Bulk cancel + resume-dispatch.
	b1 := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "legacy 1", "assigneeId": dev.id, "dependsOn": []string{}}))["id"].(string)
	b2 := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "legacy 2", "assigneeId": dev.id, "dependsOn": []string{}}))["id"].(string)
	e.s.db.W.Exec(`UPDATE tasks SET dispatch_state='legacy_paused' WHERE id=?`, b2)
	resumed := owner.ok("POST", "/tasks/"+b2+"/resume-dispatch", obj{})["task"].(obj)
	if resumed["dispatchState"] != "active" {
		t.Fatalf("expected resumed dispatchState=active, got %v", resumed)
	}
	bc := owner.ok("POST", "/tasks/bulk-cancel", obj{"taskIds": []string{b1, b2}, "cancelReason": "cleanup"})
	if bc["count"].(float64) != 2 {
		t.Fatalf("expected 2 cancelled, got %v", bc)
	}
}

func TestV122ShadowModeBreakerAndScopedReviewer(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("lab")
	dev := e.agent(owner, "Dev", g)
	qa := e.agent(owner, "QA", g)

	// Enable shadow mode via admin API.
	owner.ok("PUT", "/admin/dispatch", obj{"mode": "shadow"})
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "shadow job", "assigneeId": dev.id, "dependsOn": []string{}}))
	id := task["id"].(string)

	// Run dispatchShadowTest -> writes shadow log, 0 wake messages.
	e.s.dispatchShadowTest(t, dev.id, id)
	adminState := owner.ok("GET", "/admin/dispatch", nil)
	if adminState["mode"] != "shadow" || len(adminState["shadowLogs"].([]any)) != 1 {
		t.Fatalf("expected GET /admin/dispatch shadowLogs=1, got %v", adminState)
	}

	// authorized_by privilege guard: non-commander member task cannot auto-issue commander wake.
	guest := e.human("guest")
	owner.ok("POST", "/groups/"+g+"/members", obj{"userId": guest.id})
	owner.ok("PUT", "/admin/dispatch", obj{"mode": "active"})
	unauth := taskOf(guest.ok("POST", "/groups/"+g+"/tasks", obj{"title": "unauthorized task", "assigneeId": dev.id, "dependsOn": []string{}}))["id"].(string)
	unauthRow, _ := e.s.loadTask(e.s.db.R, unauth)
	if unauthRow.AuthorizedBy != guest.id {
		t.Fatalf("expected authorizedBy=%s, got %s", guest.id, unauthRow.AuthorizedBy)
	}
	if e.s.tryDispatchTask(dev.id, unauthRow, "assignee") {
		t.Fatal("non-commander task must not auto-dispatch")
	}
	var unauthState, unauthKind string
	e.s.db.R.QueryRow(`SELECT dispatch_state FROM tasks WHERE id=?`, unauth).Scan(&unauthState)
	e.s.db.R.QueryRow(`SELECT approval_kind FROM decisions WHERE task_id=? AND status='open'`, unauth).Scan(&unauthKind)
	if unauthState != "escalated" || unauthKind != "authorize" {
		t.Fatalf("expected escalated + authorize decision, got state=%s kind=%s", unauthState, unauthKind)
	}
	owner.ok("PUT", "/admin/dispatch", obj{"mode": "shadow"})

	// Hard-transition breaker: progress edits must NOT reset dispatch_attempts.
	e.s.db.W.Exec(`UPDATE tasks SET dispatch_attempts=1, dispatch_state='active' WHERE id=?`, id)
	dev.ok("PATCH", "/tasks/"+id, obj{"progress": "still looking at logs"})
	row, _ := e.s.loadTask(e.s.db.R, id)
	if row.DispatchAttempts != 1 {
		t.Fatalf("progress-only edit must not reset dispatch_attempts, got %d", row.DispatchAttempts)
	}

	// Technical failure backoff decrements attempts without tripping business breaker.
	e.s.onRunFinishedForDispatch(dev.id, g, id, false)
	row, _ = e.s.loadTask(e.s.db.R, id)
	if row.DispatchAttempts != 0 || row.NextDispatchAt <= now() {
		t.Fatalf("expected technical backoff on !ok, got attempts=%d next=%d", row.DispatchAttempts, row.NextDispatchAt)
	}

	// Scoped reviewer run token may only review its bound task.
	seq := dev.send(g, obj{"text": "delivered report for QA check", "ignoreNew": true})["message"].(obj)["seq"]
	dev.ok("PATCH", "/tasks/"+id, obj{"deliverySeq": seq})
	owner.ok("PATCH", "/tasks/"+id, obj{"reviewerId": qa.id})
	tok, _, err := e.s.newToken(e.s.db.W, qa.id, "run", g, g, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	e.s.db.W.Exec(`UPDATE tokens SET run_tier='restricted', dispatch_task_id=?, dispatch_role='reviewer' WHERE hash=?`, id, store.Hash(tok))
	revClient := &client{e: e, token: tok, hc: qa.hc}
	if r := revClient.do("PATCH", "/tasks/"+id, obj{"title": "tampered"}); r.status != 403 {
		t.Fatalf("scoped reviewer must not edit title: %d %s", r.status, r.raw)
	}
	revClient.ok("PATCH", "/tasks/"+id, obj{"review": "pass"})
	// Test 6-run lifetime cap and offline escalation terminating at human owner.
	owner.ok("PUT", "/admin/dispatch", obj{"mode": "active"})
	capTask := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{"title": "cap job", "assigneeId": dev.id, "dependsOn": []string{}}))["id"].(string)
	e.s.db.W.Exec(`UPDATE tasks SET dispatch_total_count=6, dispatch_attempts=0, dispatch_state='active' WHERE id=?`, capTask)
	capRow, _ := e.s.loadTask(e.s.db.R, capTask)
	if e.s.tryDispatchTask(dev.id, capRow, "assignee") {
		t.Fatal("expected lifetime cap=6 to pause auto-dispatch")
	}
	var capState string
	e.s.db.R.QueryRow(`SELECT dispatch_state FROM tasks WHERE id=?`, capTask).Scan(&capState)
	if capState != "escalated" {
		t.Fatalf("expected escalated after cap=6, got %s", capState)
	}
	var capDec int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM decisions WHERE task_id=? AND status='open' AND ask_to=?`, capTask, owner.id).Scan(&capDec)
	if capDec != 1 {
		t.Fatalf("expected escalation decision card to human owner, got %d", capDec)
	}
}

func (s *Server) dispatchShadowTest(t *testing.T, agentID, taskID string) {
	t.Helper()
	row, err := s.loadTask(s.db.R, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if s.tryDispatchTask(agentID, row, "assignee") {
		t.Fatal("shadow mode must not actually dispatch")
	}
	var cnt int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM dispatch_shadow_log WHERE task_id=?`, taskID).Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("expected 1 shadow log row, got %d", cnt)
	}
}

func TestV122ReviewOfClosedRecordAndCrossGroup(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g1 := owner.group("g1")
	g2 := owner.group("g2")
	lead := e.agent(owner, "Lead", g1)
	dev := e.agent(owner, "Dev", g1)
	owner.ok("POST", "/groups/"+g2+"/members", obj{"agentId": lead.id})
	owner.ok("POST", "/groups/"+g2+"/members", obj{"agentId": dev.id})

	// review_of is ready while target is doing with deliverySeq > 0.
	base := taskOf(owner.ok("POST", "/groups/"+g1+"/tasks", obj{"title": "analysis", "assigneeId": dev.id, "status": "doing", "dependsOn": []string{}}))["id"].(string)
	seq := dev.send(g1, obj{"text": "complete analysis output with numbers", "ignoreNew": true})["message"].(obj)["seq"]
	dev.ok("PATCH", "/tasks/"+base, obj{"deliverySeq": seq})
	rev := taskOf(owner.ok("POST", "/groups/"+g1+"/tasks", obj{"title": "review analysis", "assigneeId": lead.id, "reviewOf": base, "dependsOn": []string{}}))["id"].(string)
	revRow, _ := e.s.loadTask(e.s.db.R, rev)
	if ready, reason, _ := e.s.taskDepsReady(e.s.db.R, revRow); !ready {
		t.Fatalf("expected review_of ready while base is doing with delivery, got reason=%s", reason)
	}

	// closedRecord (done without delivery + archive note) blocks silent downstream auto-start.
	arch := taskOf(owner.ok("POST", "/groups/"+g1+"/tasks", obj{"title": "archived card", "note": "旧卡归档结案", "status": "done", "dependsOn": []string{}}))["id"].(string)
	child := taskOf(owner.ok("POST", "/groups/"+g1+"/tasks", obj{"title": "waiting child", "assigneeId": dev.id, "dependsOn": []string{arch}}))["id"].(string)
	childRow, _ := e.s.loadTask(e.s.db.R, child)
	if ready, reason, _ := e.s.taskDepsReady(e.s.db.R, childRow); ready || reason != "closed_record" {
		t.Fatalf("expected closed_record block, got ready=%v reason=%s", ready, reason)
	}

	// Regular group chats still reject cross-group dependsOn.
	if r := owner.do("POST", "/groups/"+g2+"/tasks", obj{"title": "cross chat forbidden", "assigneeId": lead.id, "dependsOn": []string{base}}); r.status != 400 {
		t.Fatalf("expected regular cross-chat dependsOn to fail with 400, got %d %s", r.status, r.raw)
	}

	// Cross-workspace same-owner dependsOn (both work_of IS NOT NULL) succeeds.
	h1 := e.agent(owner, "Helper1", "")
	h2 := e.agent(owner, "Helper2", "")
	ws1 := owner.ok("PUT", "/agents/"+lead.id+"/helpers", obj{"helperIds": []string{h1.id}})["agent"].(obj)["workspaceId"].(string)
	ws2 := owner.ok("PUT", "/agents/"+h1.id+"/helpers", obj{"helperIds": []string{h2.id}})["agent"].(obj)["workspaceId"].(string)
	owner.ok("POST", "/groups/"+ws2+"/members", obj{"agentId": lead.id})
	w1 := taskOf(owner.ok("POST", "/groups/"+ws1+"/tasks", obj{"title": "ws1 prep", "assigneeId": lead.id, "dependsOn": []string{}}))["id"].(string)
	w2 := taskOf(owner.ok("POST", "/groups/"+ws2+"/tasks", obj{"title": "ws2 child", "assigneeId": lead.id, "dependsOn": []string{w1}}))["id"].(string)
	if r := owner.do("DELETE", "/tasks/"+w1, nil); r.status != 409 {
		t.Fatalf("expected deleting cross-workspace referenced task to return 409, got %d %s", r.status, r.raw)
	}

	// Commander mine=true returns tasks across groups.
	cmd := runToken(t, e, lead, g1, "project")
	res := cmd.ok("GET", "/tasks?mine=true&status=open", nil)
	rawRes := mustJSON(res)
	if !strings.Contains(rawRes, w2) || !strings.Contains(rawRes, rev) {
		t.Fatalf("expected commander mine=true to include %s and %s: %s", w2, rev, rawRes)
	}

	// Cross-workspace opsGroup: commander run token in g1 can create alarm/job in its own workspace ws1 keeping commander=true.
	al := cmd.ok("POST", "/alarms", obj{"groupId": ws1, "inMinutes": 15, "note": "check"})["alarm"].(obj)
	var alCmd int
	e.s.db.R.QueryRow(`SELECT commander FROM alarms WHERE id=?`, al["id"]).Scan(&alCmd)
	if alCmd != 1 {
		t.Fatalf("expected cross-workspace alarm commander=1, got %d", alCmd)
	}
	jb := cmd.ok("POST", "/jobs", obj{"groupId": ws1, "label": "check", "taskId": w1})["job"].(obj)
	var jbCmd int
	e.s.db.R.QueryRow(`SELECT commander FROM jobs WHERE id=?`, jb["id"]).Scan(&jbCmd)
	if jbCmd != 1 {
		t.Fatalf("expected cross-workspace job commander=1, got %d", jbCmd)
	}
}
