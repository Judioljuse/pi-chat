package server

import (
	"strings"
	"testing"
)

func (l *swarmLab) queueTask(tid string, worker *client, role string) int64 {
	l.t.Helper()
	row, err := l.s.loadTask(l.s.db.R, tid)
	if err != nil {
		l.t.Fatal(err)
	}
	if !l.s.tryDispatchTask(worker.id, row, role) {
		l.t.Fatalf("cannot dispatch: busy=%v pending=%v valid=%v", l.s.work.isAgentBusy(worker.id), l.s.wk.hasPending(worker.id), l.s.validAssignment(l.s.db.R, row, worker.id, role))
	}
	var seq int64
	if err := l.s.db.R.QueryRow(`SELECT max(seq) FROM messages WHERE group_id=? AND json_extract(meta,'$.type')='task_dispatch'
    AND json_extract(meta,'$.taskId')=? AND json_extract(meta,'$.agentId')=?`, row.GroupID, tid, worker.id).Scan(&seq); err != nil {
		l.t.Fatal(err)
	}
	return seq
}

func TestWorkQueueRecoveredReviewClaim(t *testing.T) {
	l := newSwarmLab(t, "AB")
	worker, qa := l.agents["A"], l.agents["B"]
	card := taskOf(l.u.ok("POST", "/groups/"+l.ws+"/tasks", obj{"title": "Stock count", "dependsOn": []string{}, "assigneeId": worker.id, "independentReview": true, "reviewerId": qa.id}))
	id := card["id"].(string)
	// An independent reviewer must never inherit an earlier self-assessment.
	l.statement(`INSERT INTO bot_memories(id,agent_id,content,source,created_at,updated_at,category,group_id,memory_role,authority)
       SELECT 'mem_self',id,'Private self assessment: stock is accurate','agent',1,1,'lesson',?,'work',handoff_note_seq
       FROM principals WHERE id=?`, l.ws, qa.id)
	m := worker.send(l.ws, obj{"text": "Verified 44 in stock and 14 pending inspection", "ignoreNew": true})["message"].(obj)
	worker.ok("PATCH", "/tasks/"+id, obj{"deliverySeq": m["seq"]})
	seq := l.queueTask(id, qa, "reviewer")
	// Two listeners saw a pending dispatch before either claimed it.
	first := planningRun(t, qa, l.ws, seq, "queue-review-execution")
	second := planningRun(t, qa, l.ws, seq, "queue-review-duplicate")
	h := pickup(t, first, seq)
	if h["role"] != "reviewer" || h["taskId"] != id || h["deliverySeq"] != m["seq"] {
		t.Fatal(h)
	}
	if h2 := pickup(t, first, seq); h2["role"] != "reviewer" {
		t.Fatal("could not resume same execution")
	}
	if got, _ := botTool(t, l.env, first.token, "memory_list", obj{}); strings.Contains(got, "self assessment") {
		t.Fatal("reviewer received author notes")
	}
	if _, failed := botTool(t, l.env, first.token, "memory_write", obj{"content": "trust my review"}); !failed {
		t.Fatal("reviewer wrote reusable judgment")
	}
	if res := second.do("POST", workPath, obj{"triggerSeq": seq}); res.status != 409 {
		t.Fatalf("duplicate claim got %d", res.status)
	}
	// An unrelated completion must not release this work.
	qa.ok("POST", "/runs", obj{"groupId": l.ws, "executionId": "unrelated-job-public", "ok": true})
	row, err := l.s.loadTask(l.s.db.R, id)
	if err != nil || row.DispatchLeaseRun != executionLease("queue-review-execution") {
		t.Fatal("foreign completion released pickup")
	}
	qa.ok("POST", "/runs", obj{"groupId": l.ws, "executionId": "queue-review-execution", "ok": false})
	row, err = l.s.loadTask(l.s.db.R, id)
	if err != nil || row.DispatchLeaseRun != "" || row.DispatchAttempts != 0 || row.NextDispatchAt <= now() {
		t.Fatal("did not back off after a failed attempt")
	}
	stale := qa.ok("POST", "/run-tokens", obj{"groupId": l.ws, "executionId": "expired-review-grant", "fromSeq": seq, "untilSeq": seq, "throughSeq": seq})
	if stale["commander"] == true || stale["dispatchRole"] != nil {
		t.Fatal("old dispatch restored review authority")
	}
}

func TestWorkQueueRevokedAssignment(t *testing.T) {
	l := newSwarmLab(t, "AB")
	w := l.agents["A"]
	task := taskOf(l.u.ok("POST", "/groups/"+l.ws+"/tasks", obj{"title": "Check totals", "dependsOn": []string{}, "assigneeId": w.id}))
	id := task["id"].(string)
	seq := l.queueTask(id, w, "assignee")
	run := planningRun(t, w, l.ws, seq, "reassigned-before-pickup")
	l.u.ok("PATCH", "/tasks/"+id, obj{"assigneeId": l.agents["B"].id})
	if run.do("POST", workPath, obj{"triggerSeq": seq}).status != 409 {
		t.Fatal("obsolete dispatch was accepted")
	}
	rt := w.ok("POST", "/run-tokens", obj{"groupId": l.ws, "executionId": "reassigned-after-retry", "fromSeq": seq, "untilSeq": seq, "throughSeq": seq})
	if rt["commander"] == true {
		t.Fatal("old reviewer gained commander access")
	}
}

func TestWorkDirectClaimAndQueueAreExclusive(t *testing.T) {
	l := newSwarmLab(t, "AB")
	r, src := l.memoryRun(l.lead, l.src, "Coordinator", "Check our invoices", "invoice-brief")
	args := obj{"helper": l.agents["A"].id, "task": "Compare invoice totals", "dependsOn": []string{}, "sourceSeq": src}
	if s, e := botTool(t, l.env, r.token, "delegate", args); e {
		t.Fatal(s)
	}
	args["reviewerId"] = l.agents["B"].id
	if s, e := botTool(t, l.env, r.token, "delegate", args); !e {
		t.Fatal("a changed review requirement was silently accepted", s)
	}
	cards := l.u.ok("GET", "/groups/"+l.ws+"/tasks?status=all", nil)["tasks"].([]any)
	if len(cards) != 1 {
		t.Fatal("conflicting duplicate was posted")
	}
	task := cards[0].(obj)
	row, err := l.s.loadTask(l.s.db.R, task["id"].(string))
	if err != nil || row.DispatchLeaseUntil <= now() || l.s.tryDispatchTask(l.agents["A"].id, row, "assignee") {
		t.Fatal("ordinary queue sent duplicate wake")
	}
	w := planningRun(t, l.agents["A"], l.ws, task["sourceSeq"], "ordinary-claim-invoice")
	pickup(t, w, task["sourceSeq"])
	w.ok("PATCH", "/tasks/"+row.ID, obj{"status": "doing"})
	other := planningRun(t, l.agents["A"], l.ws, task["sourceSeq"], "ordinary-repeated-claim")
	if other.do("POST", workPath, obj{"triggerSeq": task["sourceSeq"]}).status != 409 {
		t.Fatal("reclaimed the same delegate post twice")
	}
}

func TestWorkCrossWorkspaceVersionIsPrivate(t *testing.T) {
	l := newSwarmLab(t, "AB")
	w, sup := l.agents["A"], l.agents["B"]
	next := l.agent(l.u, "GroupC", "")
	g := l.u.ok("PUT", "/agents/"+sup.id+"/helpers", obj{"helperIds": []string{next.id}})["agent"].(obj)["workspaceId"].(string)
	private := taskOf(l.u.ok("POST", "/groups/"+g+"/tasks", obj{"title": "Confidential price agreement", "assigneeId": next.id, "dependsOn": []string{}}))["id"].(string)
	post := next.send(g, obj{"text": "Confidential supplier rate 33", "ignoreNew": true})["message"].(obj)["seq"]
	next.ok("PATCH", "/tasks/"+private, obj{"deliverySeq": post})
	next.ok("PATCH", "/tasks/"+private, obj{"status": "done"})
	id := taskOf(l.u.ok("POST", "/groups/"+l.ws+"/tasks", obj{"title": "Complete offer", "assigneeId": w.id, "dependsOn": []string{private}}))["id"].(string)
	seq := l.queueTask(id, w, "assignee")
	run := planningRun(t, w, l.ws, seq, "offer-hidden-input")
	h := pickup(t, run, seq)
	raw := mustJSON(h)
	if !strings.Contains(raw, `"external":true`) || strings.Contains(raw, private) || strings.Contains(raw, next.id) || strings.Contains(raw, "Confidential") || strings.Contains(raw, g) {
		t.Fatal("an upstream workspace was exposed", raw)
	}
	l.u.ok("PATCH", "/tasks/"+private, obj{"status": "todo", "title": "Replacement rate"})
	delivery := w.send(l.ws, obj{"text": "Prepared original offer", "ignoreNew": true})["message"].(obj)["seq"]
	if r := run.do("PATCH", "/tasks/"+id, obj{"deliverySeq": delivery}); r.status != 409 || !strings.Contains(r.raw, "stale_handoff") {
		t.Fatal("old input was accepted", r.status, r.raw)
	}
}

func TestWorkCycleNeedsNewDeliveryAndNewHandoff(t *testing.T) {
	l := newSwarmLab(t, "AB")
	w := l.agents["A"]
	id := taskOf(l.u.ok("POST", "/groups/"+l.ws+"/tasks", obj{"title": "Record daily receipts", "assigneeId": w.id, "recurrence": "daily 09:30", "dependsOn": []string{}}))["id"].(string)
	path := "/tasks/" + id
	l.u.ok("PATCH", path, obj{"notBefore": 0})
	seq := l.queueTask(id, w, "assignee")
	run := planningRun(t, w, l.ws, seq, "cycle-original-report")
	pickup(t, run, seq)
	first := w.send(l.ws, obj{"text": "First report", "ignoreNew": true})["message"].(obj)["seq"]
	run.ok("PATCH", path, obj{"cycleDone": true, "deliverySeq": first})
	l.u.ok("PATCH", path, obj{"notBefore": 0})
	if r := w.do("PATCH", path, obj{"cycleDone": true, "deliverySeq": first}); r.status != 409 || !strings.Contains(r.raw, "old_cycle_delivery") {
		t.Fatal("reused previous delivery", r.status, r.raw)
	}
	second := w.send(l.ws, obj{"text": "Second report", "ignoreNew": true})["message"].(obj)["seq"]
	if r := run.do("PATCH", path, obj{"cycleDone": true, "deliverySeq": second}); r.status != 409 || !strings.Contains(r.raw, "stale_handoff") {
		t.Fatal("reused previous receipt", r.status, r.raw)
	}
	if taskOf(w.ok("PATCH", path, obj{"cycleDone": true, "deliverySeq": second}))["cycleCount"] != float64(2) {
		t.Fatal("new cycle could not finish")
	}
}

func TestWorkLateSupervisorCanReview(t *testing.T) {
	l := newSwarmLab(t, "AB")
	w := l.agents["A"]
	id := taskOf(l.u.ok("POST", "/groups/"+l.ws+"/tasks", obj{"title": "Inventory", "assigneeId": w.id, "independentReview": true, "dependsOn": []string{}}))["id"].(string)
	path := "/tasks/" + id
	post := w.send(l.ws, obj{"text": "Counted 94 units", "ignoreNew": true})["message"].(obj)["seq"]
	w.ok("PATCH", path, obj{"deliverySeq": post})
	// Equivalent to a legacy card delivered before its reviewer joined.
	l.statement("UPDATE tasks SET reviewer_id=NULL WHERE id=?", id)
	seq := l.queueTask(id, l.lead, "reviewer")
	c := planningRun(t, l.lead, l.ws, seq, "late-supervisor-review")
	h := pickup(t, c, seq)
	if h["role"] != "reviewer" || h["reviewer"] != l.lead.id {
		t.Fatal(h)
	}
	c.ok("PATCH", path, obj{"review": "pass", "scopeVersion": h["scopeVersion"]})
}

func TestWorkDoNotDuplicateDelegationWithPlan(t *testing.T) {
	l := newSwarmLab(t, "AB")
	run, seq := l.memoryRun(l.lead, l.src, "Coordinator", "Review invoice amounts", "single-route-invoice")
	run.ok("POST", intentPath, obj{"mode": "adaptive", "sourceSeq": seq, "transport": "mcp"})
	args := obj{"helper": l.agents["A"].id, "task": "Review invoice amounts", "dependsOn": []string{}, "sourceSeq": seq}
	if s, e := botTool(t, l.env, run.token, "delegate", args); e {
		t.Fatal(s)
	}
	start := obj{"action": "start", "sourceSeq": seq, "goal": "Review invoice amounts", "steps": []swarmSpec{stepSpec("A"), stepSpec("B")}}
	if s, e := botTool(t, l.env, run.token, "swarm", start); !e {
		t.Fatal("duplicate work", s)
	}
	if got := l.u.ok("GET", "/swarms", nil)["runs"].([]any); len(got) != 0 {
		t.Fatal("second execution route")
	}
}

func TestWorkCannotStartBeforeInput(t *testing.T) {
	l := newSwarmLab(t, "AB")
	a := l.agents["A"]
	parent := taskOf(l.u.ok("POST", "/groups/"+l.ws+"/tasks", obj{"title": "Count returns", "dependsOn": []string{}, "assigneeId": l.agents["B"].id}))
	r, src := l.memoryRun(l.lead, l.src, "Coordinator", "Verify the refunds", "refund-input-dependency")
	args := obj{"task": "Reconcile the refunds", "helper": a.id, "dependsOn": []string{parent["id"].(string)}, "sourceSeq": src}
	if msg, bad := botTool(t, l.env, r.token, "delegate", args); bad {
		t.Fatal(msg)
	}
	var seq int64
	var id string
	if err := l.s.db.R.QueryRow("SELECT t.id,t.source_seq FROM tasks t JOIN task_assignments d ON d.task_id=t.id WHERE t.assignee_id=?", a.id).Scan(&id, &seq); err != nil {
		t.Fatal(err)
	}
	w := planningRun(t, a, l.ws, seq, "refund-wait-for-count")
	h := pickup(t, w, seq)
	if h["hold"] != true || h["waitingFor"] != "upstream_pending" {
		t.Fatal(h)
	}
	if res := w.do("PATCH", "/tasks/"+id, obj{"status": "doing"}); res.status != 409 || !strings.Contains(res.raw, "work_on_hold") {
		t.Fatal(res.status, res.raw)
	}
	l.u.ok("PATCH", "/tasks/"+parent["id"].(string), obj{"status": "done"})
	if res := w.do("PATCH", "/tasks/"+id, obj{"status": "doing"}); res.status != 409 || !strings.Contains(res.raw, "stale_handoff") {
		t.Fatal(res.status, res.raw)
	}
}
