package server

import (
	"strings"
	"testing"
)

const workPath = "/me/work-context"

func pickup(t *testing.T, c *client, seq any) obj {
	t.Helper()
	res := c.ok("POST", workPath, obj{"triggerSeq": seq})
	h, ok := res["handoff"].(obj)
	if !ok {
		t.Fatalf("no task handoff: %+v", res)
	}
	return h
}

func TestWorkDelegateReceiptAndScope(t *testing.T) {
	l := newSwarmLab(t, "AB")
	seq := l.u.send(l.src, obj{"text": "@Coordinator Review the report against the index. PRIVATE-ORIGIN"})["message"].(obj)["seq"]
	first := planningRun(t, l.lead, l.src, seq, "automatic-ordinary-lead")
	input := obj{"sourceSeq": seq, "mode": "adaptive", "transport": "mcp"}
	if first.ok("POST", intentPath, input)["outcome"] != "planning" {
		t.Fatal("no choice")
	}
	brief := obj{"helper": "GroupA", "task": "Verify the attached references", "goal": "Match every reference", "dependsOn": []string{},
		"limits": "Do not publish", "acceptance": "Return an annotated index", "sourceSeq": seq}
	for range 2 {
		if msg, bad := botTool(t, l.env, first.token, "delegate", brief); bad {
			t.Fatal(msg)
		}
	}
	cards := l.u.ok("GET", "/groups/"+l.ws+"/tasks?status=all", nil)["tasks"].([]any)
	if len(cards) != 1 {
		t.Fatal("duplicate delegation", len(cards))
	}
	task := cards[0].(obj)
	input["finish"] = true
	receipt := first.ok("POST", intentPath, input)
	if receipt["delegated"] != float64(1) || receipt["accepted"] != float64(0) || strings.Contains(mustJSON(receipt), l.ws) || receipt["assignees"] != nil || receipt["pendingDecisions"] != nil {
		t.Fatal(receipt)
	}
	w := planningRun(t, l.agents["A"], l.ws, task["sourceSeq"], "assigned-ordinary-first")
	h := pickup(t, w, task["sourceSeq"])
	if h["taskId"] != task["id"] || h["role"] != "assignee" || !strings.Contains(mustJSON(h), "Do not publish") ||
		!strings.Contains(mustJSON(h), "annotated index") || strings.Contains(mustJSON(h), "PRIVATE-ORIGIN") || strings.Contains(mustJSON(h), l.src) {
		t.Fatal(h)
	}
	if res := w.do("POST", workPath, obj{"triggerSeq": 999999}); res.status < 400 {
		t.Fatal("future source")
	}
	path := "/tasks/" + task["id"].(string)
	w.ok("PATCH", path, obj{"status": "doing"})
	if res := w.do("PATCH", path, obj{"status": "done"}); res.status != 409 {
		t.Fatal("self-reported done without a delivery", res.status)
	}
	if got := first.ok("POST", intentPath, input); got["accepted"] != float64(1) {
		t.Fatal(got)
	}
	l.u.ok("PATCH", path, obj{"title": "Verify a different version"})
	s := l.agents["A"].send(l.ws, obj{"text": "Reviewed the original dataset with all 20 entries.", "ignoreNew": true})["message"].(obj)["seq"]
	if res := w.do("PATCH", path, obj{"deliverySeq": s}); res.status != 409 {
		t.Fatalf("stale delivery %d", res.status)
	}
}

func TestWorkSwarmReviewAndInput(t *testing.T) {
	l := newSwarmLab(t, "ABC")
	a := stepSpec("A")
	a.Reviewer = "GroupC"
	b := stepSpec("B", "A")
	b.Brief = "Only reconcile daily totals"
	l.start(a, b)
	l.patch("A", obj{"status": "doing"})
	submit := func(name string) string {
		_, f := uploadV123(l.env, l.agents["A"], name, []byte(name))
		fid := f["file"].(obj)["id"].(string)
		seq := l.agents["A"].send(l.ws, obj{"text": "Updated figures in " + name, "files": []string{fid}, "ignoreNew": true})["message"].(obj)["seq"]
		l.patch("A", obj{"deliverySeq": seq, "deliverables": []obj{{"fileId": fid}}})
		return fid
	}
	old := submit("obsolete.csv")
	review := func(key string) (*client, obj) {
		var seq int64
		if err := l.s.db.R.QueryRow(`SELECT max(message_seq) FROM swarm_events WHERE run_id=? AND kind='review'`, l.id).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		c := planningRun(t, l.agents["C"], l.ws, seq, key)
		return c, pickup(t, c, seq)
	}
	c, h := review("review-receipt-first")
	if h["role"] != "reviewer" || !strings.Contains(mustJSON(h), old) {
		t.Fatal(h)
	}
	file := func(h obj) obj {
		return h["files"].(obj)[h["taskId"].(string)].([]any)[0].(obj)
	}
	if file(h)["receipt"] != "none" {
		t.Fatal("false receipt")
	}
	l.receipt("C", "downloaded", []string{old}, nil)
	_, withReceipt := review("review-receipt-first")
	if file(withReceipt)["receipt"] != "downloaded" {
		t.Fatal("missing reader's receipt")
	}
	path := "/tasks/" + h["taskId"].(string)
	c.ok("PATCH", path, obj{"review": "reject", "scopeVersion": h["scopeVersion"], "note": "Missing expenses for day 3"})
	aSeq := l.current().step("A").Task
	trow, err := l.s.loadTask(l.s.db.R, aSeq)
	if err != nil {
		t.Fatal(err)
	}
	w := planningRun(t, l.agents["A"], l.ws, trow.SourceSeq.Int64, "work-receipt-second")
	rework := pickup(t, w, trow.SourceSeq.Int64)
	if !strings.Contains(mustJSON(rework), "Missing expenses") || strings.Contains(mustJSON(rework), old) {
		t.Fatal(rework)
	}
	next := submit("current.csv")
	if res := c.do("PATCH", path, obj{"review": "pass", "scopeVersion": h["scopeVersion"]}); res.status != 409 {
		t.Fatal("old review reused", res.status)
	}
	again, rev := review("review-receipt-second")
	if file(rev)["receipt"] != "none" || !strings.Contains(mustJSON(rev), next) || strings.Contains(mustJSON(rev), old) {
		t.Fatal(rev)
	}
	again.ok("PATCH", path, obj{"review": "pass", "scopeVersion": rev["scopeVersion"]})
	trow, err = l.s.loadTask(l.s.db.R, l.current().step("B").Task)
	if err != nil {
		t.Fatal(err)
	}
	worker := planningRun(t, l.agents["B"], l.ws, trow.SourceSeq.Int64, "downstream-work-next")
	h = pickup(t, worker, trow.SourceSeq.Int64)
	if !strings.Contains(mustJSON(h), next) || strings.Contains(mustJSON(h), old) || h["brief"] != b.Brief {
		t.Fatal(h)
	}
	if l.s.tryDispatchTask(l.agents["B"].id, trow, "assignee") {
		t.Fatal("dispatcher must not double dispatch")
	}
}
