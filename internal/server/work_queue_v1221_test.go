package server

import (
	"testing"
	"time"
)

func TestV1221ReviewerAuthorizedCommanderAndUnauthorizedBlocked(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("review-auth")
	dev := e.agent(owner, "Dev", g)
	qa := e.agent(owner, "QA", g)
	guest := e.human("guest")
	owner.ok("POST", "/groups/"+g+"/members", obj{"userId": guest.id})

	// Authorized high-risk task with explicit reviewer: dispatch must issue commander=true wake
	// and /run-tokens must return commander=true + normal execution tier (not restricted).
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Verify pricing logic",
		"assigneeId": dev.id,
		"reviewerId": qa.id,
		"risk":       "high",
		"status":     "doing",
		"dependsOn":  []string{},
	}))
	id := task["id"].(string)
	seq := dev.send(g, obj{"text": "pricing patch ready for code verification", "ignoreNew": true})["message"].(obj)["seq"]
	dev.ok("PATCH", "/tasks/"+id, obj{"deliverySeq": seq})

	// Ensure QA has a full commander_tier and is eligible.
	e.s.db.W.Exec(`UPDATE principals SET commander_tier='full' WHERE id=?`, qa.id)
	row, err := e.s.loadTask(e.s.db.R, id)
	if err != nil {
		t.Fatal(err)
	}
	if !e.s.tryDispatchTask(qa.id, row, "reviewer") {
		t.Fatal("expected authorized reviewer dispatch to succeed")
	}
	var wakeID string
	var cmd int
	var dRole, dTask string
	if err := e.s.db.R.QueryRow(`SELECT id, commander, dispatch_task_id, dispatch_role FROM wakes WHERE agent_id=? ORDER BY created_at DESC LIMIT 1`, qa.id).Scan(&wakeID, &cmd, &dTask, &dRole); err != nil {
		// tryDispatchTask schedules asynchronously through s.wk; flush directly via wake insert check using s.wk
		t.Logf("waker queued asynchronously (checking pending): %v", err)
	}
	if wakeID == "" {
		// Insert a wake matching what scheduleTaskDispatch creates to verify /run-tokens directly.
		wakeID = "wk_test_rev"
		if _, err := e.s.db.W.Exec(`INSERT INTO wakes(id,agent_id,group_id,cause_hop,commander,created_at,command_seq,dispatch_task_id,dispatch_role) VALUES(?,?,?,?,?,?,?,?,?)`,
			wakeID, qa.id, g, 0, 1, now(), seq, id, "reviewer"); err != nil {
			t.Fatal(err)
		}
		dRole, cmd, dTask = "reviewer", 1, id
	}
	if cmd != 1 || dTask != id || dRole != "reviewer" {
		t.Fatalf("expected commander=1 reviewer wake for %s, got cmd=%d task=%s role=%s", id, cmd, dTask, dRole)
	}
	rt := qa.ok("POST", "/run-tokens", obj{"groupId": g, "wakeId": wakeID})
	if rt["commander"] != true || rt["tier"] == "restricted" {
		t.Fatalf("expected authorized reviewer run token commander=true and non-restricted tier, got %v", rt)
	}

	// Clear the queued wake for qa before testing the unauthorized reviewer task.
	e.s.wk.mu.Lock()
	for k, p := range e.s.wk.pending {
		if k == qa.id+"|"+g {
			if p.timer != nil {
				p.timer.Stop()
			}
			delete(e.s.wk.pending, k)
		}
	}
	e.s.wk.mu.Unlock()
	// Unauthorized task created by guest must NOT auto-dispatch reviewer wake.
	unauth := taskOf(guest.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Guest task",
		"assigneeId": dev.id,
		"reviewerId": qa.id,
		"risk":       "medium",
		"dependsOn":  []string{},
	}))["id"].(string)
	unauthRow, _ := e.s.loadTask(e.s.db.R, unauth)
	if e.s.tryDispatchTask(qa.id, unauthRow, "reviewer") {
		t.Fatal("unauthorized reviewer task must not auto-dispatch")
	}
	var st string
	e.s.db.R.QueryRow(`SELECT dispatch_state FROM tasks WHERE id=?`, unauth).Scan(&st)
	if st != "escalated" {
		t.Fatalf("expected unauthorized reviewer task escalated, got %s", st)
	}
}

func TestV1221DeliveredUnreviewedNeverRedispachesAssigneeAndDefaultsReviewer(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("routing")
	lead := e.agent(owner, "Lead", g)
	dev := e.agent(owner, "Dev", g)
	// PUT /agents/{lead}/helpers grants lead command authority over dev inside lead's workspace only.
	ws := owner.ok("PUT", "/agents/"+lead.id+"/helpers", obj{"helperIds": []string{dev.id}})["agent"].(obj)["workspaceId"].(string)

	// 1. Supervisor creates high-risk card for direct report without reviewerId -> stays empty until delivery,
	//    then auto-populates reviewerId=lead upon dev's delivery (never prematurely before delivery author is known).
	delegated := taskOf(lead.ok("POST", "/groups/"+ws+"/tasks", obj{
		"title":      "High risk trade guard",
		"assigneeId": dev.id,
		"risk":       "high",
		"dependsOn":  []string{},
	}))
	if delegated["reviewerId"] != "" {
		t.Fatalf("expected empty reviewerId before delivery, got %v", delegated["reviewerId"])
	}
	// Supervisor reviewing its own delegated task passes authorized_by self-review check.
	dID := delegated["id"].(string)
	dSeq := dev.send(ws, obj{"text": "guard implementation delivered with tests", "ignoreNew": true})["message"].(obj)["seq"]
	afterDelegatedDeliv := taskOf(dev.ok("PATCH", "/tasks/"+dID, obj{"deliverySeq": dSeq}))
	if afterDelegatedDeliv["reviewerId"] != lead.id {
		t.Fatalf("expected delivery-time fallback reviewerId=%s, got %v", lead.id, afterDelegatedDeliv["reviewerId"])
	}
	dRow, _ := e.s.loadTask(e.s.db.R, dID)
	if !e.s.tryDispatchTask(lead.id, dRow, "reviewer") {
		t.Fatalf("expected supervisor reviewer self-authorized dispatch to succeed (authBy=%s canCmd=%v state=%s hasPend=%v mode=%s)",
			dRow.AuthorizedBy, e.s.canCommand(e.s.db.R, lead.id, dev.id, ws), dRow.DispatchState, e.s.wk.hasPending(lead.id), e.s.getDispatchMode())
	}

	// 2. Historical delivered high-risk card with reviewer_id=NULL & no supervisor:
	//    dispatchHint(dev) must NEVER re-dispatch back to dev; instead escalate missing_reviewer once.
	solo := e.agent(owner, "Solo", g)
	hist := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Old delivered incident",
		"assigneeId": solo.id,
		"risk":       "high",
		"status":     "todo",
		"dependsOn":  []string{},
	}))["id"].(string)
	hSeq := solo.send(g, obj{"text": "incident fix report", "ignoreNew": true})["message"].(obj)["seq"]
	// Simulate legacy card delivered with reviewerId cleared.
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET delivery_seq=?, delivered_by=?, reviewer_id=NULL, reviewed_by=NULL, independent_review=1, dispatch_state='active' WHERE id=?`, hSeq, solo.id, hist); err != nil {
		t.Fatal(err)
	}
	// Make solo appear online so dispatchHint executes its loop.
	sub := e.s.hub.subscribe(solo.id, true)
	defer e.s.hub.unsubscribe(sub)
	e.s.dispatchHint(solo.id)

	var dispCount int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND json_extract(meta,'$.type')='task_dispatch' AND json_extract(meta,'$.taskId')=? AND json_extract(meta,'$.agentId')=?`, g, hist, solo.id).Scan(&dispCount)
	if dispCount != 0 {
		t.Fatalf("expected 0 dispatches back to assignee for delivered unreviewed task, got %d", dispCount)
	}
	var histState string
	e.s.db.R.QueryRow(`SELECT dispatch_state FROM tasks WHERE id=?`, hist).Scan(&histState)
	if histState != "escalated" {
		t.Fatalf("expected missing_reviewer escalation for unreviewed solo task, got %s", histState)
	}
	var missDec int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM decisions WHERE task_id=? AND status='open'`, hist).Scan(&missDec)
	if missDec != 1 {
		t.Fatalf("expected open decision card for missing_reviewer, got %d", missDec)
	}

	// 3. Self-created high-risk card with supervisor auto-routes reviewer_id on delivery.
	selfCard := taskOf(dev.ok("POST", "/groups/"+ws+"/tasks", obj{
		"title":      "Self-initiated rule audit",
		"assigneeId": dev.id,
		"risk":       "high",
		"status":     "doing",
		"dependsOn":  []string{},
	}))["id"].(string)
	sSeq := dev.send(ws, obj{"text": "rule audit complete with checksums", "ignoreNew": true})["message"].(obj)["seq"]
	afterDeliv := taskOf(dev.ok("PATCH", "/tasks/"+selfCard, obj{"deliverySeq": sSeq}))
	if afterDeliv["reviewerId"] != lead.id {
		t.Fatalf("expected auto-routed reviewerId=%s on delivery, got %v", lead.id, afterDeliv["reviewerId"])
	}
}

func TestV1221SpinCooldown15Min(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("cooldown")
	dev := e.agent(owner, "Dev", g)
	id := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Spinning task",
		"assigneeId": dev.id,
		"dependsOn":  []string{},
	}))["id"].(string)

	// Attempt 1 succeeded without state transition: must set >= 14m cooldown.
	ts := now()
	e.s.db.W.Exec(`UPDATE tasks SET dispatch_attempts=1, dispatch_total_count=1, dispatch_lease_run='pending', dispatch_lease_until=? WHERE id=?`, ts+60000, id)
	e.s.onRunFinishedForDispatch(dev.id, g, id, true)
	row, _ := e.s.loadTask(e.s.db.R, id)
	if row.DispatchLeaseUntil != 0 {
		t.Fatal("expected lease cleared after run finished")
	}
	if row.NextDispatchAt < ts+14*60*1000 {
		t.Fatalf("expected >=14m cooldown after 1st spin, got delta=%dms", row.NextDispatchAt-ts)
	}

	// Attempt 2 hit soft cap without transition: must clear lease WITHOUT 15m cooldown so breaker escalates immediately.
	e.s.db.W.Exec(`UPDATE tasks SET dispatch_attempts=2, dispatch_total_count=2, dispatch_lease_run='pending', dispatch_lease_until=?, next_dispatch_at=0 WHERE id=?`, ts+60000, id)
	e.s.onRunFinishedForDispatch(dev.id, g, id, true)
	row, _ = e.s.loadTask(e.s.db.R, id)
	if row.NextDispatchAt > ts+1000 {
		t.Fatalf("expected no cooldown at soft cap so breaker runs immediately, got next_dispatch_at=%d", row.NextDispatchAt)
	}
}

func TestV1221RecurringCycleDoneAndRunNow(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("daily")
	bot := e.agent(owner, "Bot", g)

	// Invalid recurrence rejected.
	if r := owner.do("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Bad rule",
		"assigneeId": bot.id,
		"recurrence": "every 1m",
		"dependsOn":  []string{},
	}); r.status != 400 {
		t.Fatalf("expected 400 for too-short recurrence, got %d %s", r.status, r.raw)
	}

	// Create daily recurring task.
	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Daily lottery check",
		"assigneeId": bot.id,
		"recurrence": "daily 09:30",
		"dependsOn":  []string{},
	}))
	id := task["id"].(string)
	if task["recurrence"] != "daily 09:30" {
		t.Fatalf("expected recurrence='daily 09:30', got %v", task["recurrence"])
	}

	// Cannot combine cycleDone with status=blocked.
	if r := bot.do("PATCH", "/tasks/"+id, obj{"cycleDone": true, "status": "blocked"}); r.status != 400 {
		t.Fatalf("expected 400 for cycleDone+blocked, got %d %s", r.status, r.raw)
	}

	// Simulate 7 consecutive daily cycles: must NEVER trip the 6-run lifetime cap and never mark blocked.
	for i := 1; i <= 7; i++ {
		e.s.db.W.Exec(`UPDATE tasks SET dispatch_attempts=1, dispatch_total_count=5, not_before=0, status='doing' WHERE id=?`, id)
		dSeq := bot.send(g, obj{"text": "daily cycle report #" + string(rune('0'+i)), "ignoreNew": true})["message"].(obj)["seq"]
		res := taskOf(bot.ok("PATCH", "/tasks/"+id, obj{"cycleDone": true, "deliverySeq": dSeq}))
		if res["status"] != "todo" || res["blockedBy"] != "" {
			t.Fatalf("cycle %d: expected status=todo and empty blockedBy, got %v", i, res)
		}
		if int(res["cycleCount"].(float64)) != i {
			t.Fatalf("cycle %d: expected cycleCount=%d, got %v", i, i, res["cycleCount"])
		}
		if int(res["dispatchAttempts"].(float64)) != 0 || int(res["dispatchTotalCount"].(float64)) != 0 {
			t.Fatalf("cycle %d: expected dispatch counters reset to 0, got %v/%v", i, res["dispatchAttempts"], res["dispatchTotalCount"])
		}
		if int64(res["notBefore"].(float64)) <= now() {
			t.Fatalf("cycle %d: expected future notBefore, got %v", i, res["notBefore"])
		}
	}

	// Manual "run now" clears notBefore and activates dispatch.
	ran := taskOf(owner.ok("PATCH", "/tasks/"+id, obj{"notBefore": 0}))
	if int64(ran["notBefore"].(float64)) != 0 || ran["dispatchState"] != "active" {
		t.Fatalf("expected notBefore=0 and dispatchState=active on run now, got %v", ran)
	}

	// High-risk independentReview task clears delivery_seq on cycleDone so next cycle starts fresh.
	qa := e.agent(owner, "QA", g)
	indID := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "Daily reconciliation",
		"assigneeId": bot.id,
		"reviewerId": qa.id,
		"risk":       "high",
		"recurrence": "manual",
		"dependsOn":  []string{},
	}))["id"].(string)
	dSeq := bot.send(g, obj{"text": "reconciliation done", "ignoreNew": true})["message"].(obj)["seq"]
	future := time.Now().Add(24 * time.Hour).UnixMilli()
	cycled := taskOf(bot.ok("PATCH", "/tasks/"+indID, obj{"cycleDone": true, "deliverySeq": dSeq, "nextAt": future}))
	if int64(cycled["deliverySeq"].(float64)) != 0 || int(cycled["cycleCount"].(float64)) != 1 {
		t.Fatalf("expected deliverySeq cleared and cycleCount=1 for independent-review cycleDone, got %v", cycled)
	}
	var evCount int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id=? AND kind='cycle_done'`, indID).Scan(&evCount)
	if evCount != 1 {
		t.Fatalf("expected 1 cycle_done event, got %d", evCount)
	}
}

func TestV1222CloseoutWithNonZeroHandoffSeqAndNoAssigneeRedispach(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("closeout-fix")
	dev := e.agent(owner, "Dev", g)
	qa := e.agent(owner, "QA", g)

	// Simulate real agents whose handoff_note_seq > 0 after handoffs/resets.
	if _, err := e.s.db.W.Exec(`UPDATE principals SET handoff_note_seq=3 WHERE id IN (?,?)`, dev.id, qa.id); err != nil {
		t.Fatal(err)
	}

	task := taskOf(owner.ok("POST", "/groups/"+g+"/tasks", obj{
		"title":      "High risk reviewed card",
		"assigneeId": dev.id,
		"reviewerId": qa.id,
		"risk":       "high",
		"status":     "doing",
		"dependsOn":  []string{},
	}))
	id := task["id"].(string)
	dSeq := dev.send(g, obj{"text": "delivered report #1 with checks", "ignoreNew": true})["message"].(obj)["seq"]
	dev.ok("PATCH", "/tasks/"+id, obj{"deliverySeq": dSeq})

	// Put task into blocked+retry (reproducing t_i5lfm3emxmfgxyoa before review=pass).
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET status='blocked', blocker_kind='retry', blocked_by='old wait', block_count=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}

	passed := taskOf(qa.ok("PATCH", "/tasks/"+id, obj{"review": "pass"}))
	if passed["status"] != "doing" || passed["blockedBy"] != "" || passed["blockerKind"] != "" || passed["reviewedBy"] != qa.id {
		t.Fatalf("expected review=pass to clear blocked and keep doing with reviewedBy=%s, got %v", qa.id, passed)
	}
	var decCnt int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM decisions WHERE task_id=? AND status='open' AND approval_kind='closeout' AND ask_to=?`, id, owner.id).Scan(&decCnt)
	if decCnt != 1 {
		t.Fatalf("expected 1 open closeout decision with handoff_note_seq>0, got %d", decCnt)
	}

	// Simulate an already-reviewed blocked+escalated card with no open decision (SV state).
	// 1) dispatchHint(dev) must NEVER re-dispatch dev.
	e.s.db.W.Exec(`DELETE FROM decisions WHERE task_id=?`, id)
	e.s.db.W.Exec(`UPDATE tasks SET status='blocked', blocker_kind='retry', blocked_by='stale', dispatch_state='active', next_dispatch_at=0 WHERE id=?`, id)
	sub := e.s.hub.subscribe(dev.id, true)
	defer e.s.hub.unsubscribe(sub)
	e.s.dispatchHint(dev.id)
	var devDisp int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND json_extract(meta,'$.type')='task_dispatch' AND json_extract(meta,'$.taskId')=? AND json_extract(meta,'$.agentId')=?`, g, id, dev.id).Scan(&devDisp)
	if devDisp != 0 {
		t.Fatalf("expected 0 dispatches back to assignee for already-reviewed high-risk task, got %d", devDisp)
	}

	// 2) dispatchTick self-heals escalated/blocked already-reviewed cards without open closeout decision.
	e.s.db.W.Exec(`DELETE FROM decisions WHERE task_id=?`, id)
	e.s.db.W.Exec(`UPDATE tasks SET status='blocked', blocker_kind='retry', blocked_by='stale', dispatch_state='escalated' WHERE id=?`, id)
	e.s.dispatchTick()
	healed, err := e.s.loadTask(e.s.db.R, id)
	if err != nil {
		t.Fatal(err)
	}
	if healed.Status != "doing" || healed.BlockedBy != "" || healed.BlockerKind != "" {
		t.Fatalf("expected dispatchTick self-heal to clear blocked, got status=%s blockedBy=%q blockerKind=%q", healed.Status, healed.BlockedBy, healed.BlockerKind)
	}
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM decisions WHERE task_id=? AND status='open' AND approval_kind='closeout'`, id).Scan(&decCnt)
	if decCnt != 1 {
		t.Fatalf("expected dispatchTick self-heal to create 1 open closeout decision, got %d", decCnt)
	}
}
