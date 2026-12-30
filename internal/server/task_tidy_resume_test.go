package server

import (
	"strings"
	"testing"
)

const parallelClaim = claimPath + "?limit=4&concurrent=1"

func TestTidyPendingOpenCanSeeButCannotEditFinishedInputs(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("warehouse")
	bot := tidyBot(t, e, a, g)
	historyTask(a, a.group("other"), "R246 门店盘点", "done", "other-room")
	peer := historyTask(a, g, "R246 门店盘点", "done", "已清点，未上传盘点表。 token=secrettext")
	target := historyTask(a, g, "R246 发货", "blocked", "仓库的盘点表传上来我才能发货。", peer)
	a.ok("PATCH", "/tasks/"+target, obj{"progress": "缺少仓库盘点表"})
	start := obj{"action": "start", "agentId": bot.id, "model": "editor-1", "scope": "pending-open", "total": 1}
	job := a.ok("POST", tidyPath, start)["job"].(obj)
	b := bot.ok("POST", parallelClaim, nil)
	m := b["items"].([]any)[0].(obj)
	ps, _ := m["peers"].([]any)
	if len(ps) != 1 || ps[0].(obj)["status"] != "done" || len(b["items"].([]any)) != 1 {
		t.Fatal("missing read-only input", b)
	}
	for _, secret := range []string{peer, target, "other-room", "secrettext"} {
		if strings.Contains(mustJSON(ps), secret) {
			t.Fatal("private reference leaked", ps)
		}
	}
	ans := obj{"pos": m["pos"], "title": "等待仓库盘点表后发货", "category": "prior", "blockerQuote": "缺少仓库盘点表", "blocker": "盘点表还没到", "relatedPos": ps[0].(obj)["pos"], "relation": "dependency", "comparison": "盘点结束，需核实是否收到盘点表", "peerQuote": "未上传盘点表"}
	bot.ok("POST", resultPath, tidyReply(b, []obj{ans, {"pos": ps[0].(obj)["pos"], "title": "不能改写此项"}}))
	if st := a.ok("GET", tidyPath, nil)["job"].(obj); st["state"] != "review" || st["ready"] != float64(1) || st["skipped"] != float64(0) {
		t.Fatal(st)
	}
	a.ok("POST", tidyPath, obj{"action": "apply", "id": job["id"]})
	if findHistory(a, peer)["reading"] != nil || findHistory(a, target)["reading"].(obj)["related"] == nil {
		t.Fatal("incorrect scope or missing comparison")
	}
	if st := a.ok("GET", tidyPath, nil); st["pendingOpenCount"] != float64(0) || st["pendingCount"] != float64(2) {
		t.Fatal(st)
	}
	a.ok("PATCH", "/tasks/"+peer, obj{"note": "已上传了新版本"})
	if st := a.ok("GET", tidyPath, nil); st["pendingOpenCount"] != float64(1) || findHistory(a, target)["reading"] != nil {
		t.Fatal("old comparison still considered current", st)
	}
	a.ok("POST", tidyPath, start)
}

func TestTidyResumeAcrossUpgrade(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("work")
	bot := tidyBot(t, e, a, g)
	historyTask(a, g, "核对退款金额", "doing", "查账")
	startHistoryJob(a, bot)
	b := bot.ok("POST", claimPath, nil)
	// Before per-batch leases were introduced, active rows only had the job lease.
	if _, err := e.s.db.W.Exec("UPDATE task_tidy_items SET lease='',expires=0 WHERE state='active'"); err != nil {
		t.Fatal(err)
	}
	b2 := bot.ok("POST", parallelClaim, nil)
	if b2["lease"] == nil || b2["lease"] == b["lease"] {
		t.Fatal("lost unfinished work after upgrade", b2)
	}
	if old := bot.do("POST", resultPath, tidyReply(b, []obj{{"pos": 1, "title": "已过期"}})); old.status != 409 {
		t.Fatal("reused pre-upgrade lease after a fresh claim", old.status)
	}

}

func TestTidyPartialResultsRetryOnlyUnusableRows(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("work")
	bot := tidyBot(t, e, a, g)
	for _, title := range []string{"核对运费", "核对税费", "核对退款"} {
		historyTask(a, g, title, "doing", "查账")
	}
	startHistoryJob(a, bot)
	b := bot.ok("POST", parallelClaim, nil)
	xs := b["items"].([]any)
	good := xs[0].(obj)["pos"]
	r := tidyReply(b, []obj{{"pos": good, "title": "核对金额"}, {"pos": xs[1].(obj)["pos"], "title": ""}})
	r["recoverable"] = true
	if out := bot.ok("POST", resultPath, r); out["more"] != true || out["shrink"] != true {
		t.Fatal("incomplete response stopped recovery", out)
	}
	for i := 0; i < 2; i++ {
		b = bot.ok("POST", claimPath+"?limit=1&concurrent=1", nil)
		m := b["items"].([]any)[0].(obj)
		if m["pos"] == good {
			t.Fatal("paid twice for an accepted answer")
		}
		bot.ok("POST", resultPath, tidyReply(b, []obj{{"pos": m["pos"], "title": "核实账单"}}))
	}
	if j := a.ok("GET", tidyPath, nil)["job"].(obj); j["state"] != "review" || j["ready"] != float64(3) {
		t.Fatal(j)
	}
}

func TestTidyTerminalErrorDrainsOtherLeases(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("work")
	bot := tidyBot(t, e, a, g)
	for range 3 {
		historyTask(a, g, "检查退货", "doing", "待核对")
	}
	job := startHistoryJob(a, bot)
	const one = claimPath + "?limit=1&concurrent=1"
	left := bot.ok("POST", one, nil)
	right := bot.ok("POST", one, nil)
	bot.ok("POST", resultPath, obj{"id": job["id"], "lease": left["lease"], "error": "unavailable", "recoverable": true})
	if r := bot.ok("POST", parallelClaim, nil); r["pending"] != true || r["items"] != nil {
		t.Fatal("another model request dispatched after permanent error", r)
	}
	pos := right["items"].([]any)[0].(obj)["pos"]
	r := tidyReply(right, []obj{{"pos": pos, "title": "核对退货记录"}})
	bot.ok("POST", resultPath, r)
	if dup := bot.do("POST", resultPath, r); dup.status != 409 {
		t.Fatal("replayed result", dup.status)
	}
	st := a.ok("GET", tidyPath, nil)["job"].(obj)
	if st["state"] != "paused" || st["error"] != "unavailable" || st["ready"] != float64(1) || st["failed"] != float64(1) || st["active"] != float64(0) {
		t.Fatal(st)
	}
	a.ok("POST", tidyPath, obj{"id": job["id"], "action": "retry"})
	b := bot.ok("POST", parallelClaim, nil)
	for _, item := range b["items"].([]any) {
		if item.(obj)["pos"] == pos {
			t.Fatal("retried final sibling", b)
		}
	}
}

func TestTidyPausesOnSustainedFailuresEvenAfterSuccess(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("work")
	bot := tidyBot(t, e, a, g)
	for range 8 {
		historyTask(a, g, "核对一月账单", "doing", "请查账")
	}
	job := startHistoryJob(a, bot)
	const one = claimPath + "?limit=1&concurrent=1"
	first := bot.ok("POST", one, nil)
	bot.ok("POST", resultPath, tidyReply(first, []obj{{"pos": first["items"].([]any)[0].(obj)["pos"], "title": "已核对一月账单"}}))
	for i := range 5 {
		var pos any
		for attempt := range 2 {
			b := bot.ok("POST", one, nil)
			got := b["items"].([]any)[0].(obj)["pos"]
			if attempt == 0 {
				pos = got
			} else if got != pos {
				t.Fatalf("first timeout of %v was not retried, got %v", pos, got)
			}
			out := bot.ok("POST", resultPath, obj{"id": job["id"], "lease": b["lease"], "error": "timeout", "recoverable": true})
			if out["more"] != (i < 4 || attempt == 0) {
				t.Fatal(i, attempt, out)
			}
		}
	}
	if st := a.ok("GET", tidyPath, nil)["job"].(obj); st["state"] != "paused" || st["ready"] != float64(1) || st["failed"] != float64(5) || st["error"] != "timeout" {
		t.Fatal(st)
	}
}

func TestTidyLegacyDigestNeverMasksChangedContent(t *testing.T) {
	row := taskRow{ID: "task", GroupID: "group", Title: "核对退款", Status: "doing"}
	old := taskContentDigest(&row, true)
	current := taskDigest(&row)
	if old == current || !matchesTaskDigest(&row, old) {
		t.Fatal("old reading did not survive upgrade")
	}
	row.HumanSummary = "还有两笔退款未到账"
	if matchesTaskDigest(&row, old) || matchesTaskDigest(&row, current) {
		t.Fatal("summary changed")
	}
	row.HumanSummary = ""
	row.Note = "未提交凭证"
	if matchesTaskDigest(&row, old) {
		t.Fatal("note changed")
	}
	row.Note = ""
	row.NextCheckAt = 123
	if matchesTaskDigest(&row, old) || !matchesTaskDigest(&row, current) {
		t.Fatal("old scheduled check mismatch or new check expired the reading")
	}
}

func TestTidyAcceptsInFlightSubmissionBeforeReclaim(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("work")
	bot := tidyBot(t, e, a, g)
	historyTask(a, g, "核对退款金额", "doing", "查账")
	startHistoryJob(a, bot)
	b := bot.ok("POST", claimPath, nil)
	// Before per-batch leases were introduced, active rows only had the job lease.
	if _, err := e.s.db.W.Exec("UPDATE task_tidy_items SET lease='',expires=0 WHERE state='active'"); err != nil {
		t.Fatal(err)
	}
	result := tidyReply(b, []obj{{"pos": 1, "title": "核对退款"}})
	bot.ok("POST", resultPath, result)
	if st := a.ok("GET", tidyPath, nil)["job"].(obj); st["state"] != "review" || st["ready"] != float64(1) {
		t.Fatal(st)
	}
	if dup := bot.do("POST", resultPath, result); dup.status != 409 {
		t.Fatal("accepted a duplicate lease", dup.status)
	}
}
