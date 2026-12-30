package server

import (
	"slices"
	"strings"
	"testing"
)

const clearPath = "/task-history/clear"
const tidyPath = "/task-history/tidy"
const claimPath = "/me/task-tidy/claim"
const resultPath = "/me/task-tidy/result"

func historyTask(c *client, gid, title, status, note string, parents ...string) string {
	c.e.t.Helper()
	if parents == nil {
		parents = []string{}
	}
	return taskOf(c.ok("POST", "/groups/"+gid+"/tasks", obj{"title": title, "dependsOn": parents, "status": status, "note": note}))["id"].(string)
}

func findHistory(c *client, id string) obj {
	c.e.t.Helper()
	r := c.ok("GET", "/work-overview", nil)
	for _, v := range r["tasks"].([]any) {
		m := v.(obj)
		if m["id"] == id {
			return m
		}
	}
	c.e.t.Fatal("missing", id)
	return nil
}

func TestHistoryBlockedClock(t *testing.T) {
	e := newEnv(t)
	a := e.human("lead")
	g := a.group("tests")
	id := historyTask(a, g, "导入报告", "blocked", "")
	first := findHistory(a, id)
	if first["blockedAt"] != first["createdAt"] || first["blockedAt"].(float64) <= 0 {
		t.Fatal(first)
	}
	p := func(o obj) obj { return taskOf(a.ok("PATCH", "/tasks/"+id, o)) }
	// Make this independent of whether two HTTP requests share a millisecond.
	since := first["blockedAt"].(float64) - 60000
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET created_at=?,blocked_at=? WHERE id=?`, since, since, id); err != nil {
		t.Fatal(err)
	}
	edited := p(obj{"note": "asked for access", "blockedBy": "missing access"})
	if edited["blockedAt"] != since || edited["updatedAt"].(float64) <= since {
		t.Fatal(edited)
	}
	if p(obj{"status": "todo"})["blockedAt"] != float64(0) {
		t.Fatal("clock still running")
	}
	again := p(obj{"status": "blocked"})
	if again["blockedAt"] != again["updatedAt"] || again["blockedAt"] == since || again["blockedBy"] != "" {
		t.Fatal(again)
	}
}

func TestHistoryRunContextKeepsFreshAssignments(t *testing.T) {
	e := newEnv(t)
	a := e.human("lead")
	g := a.group("tasks")
	bot := e.agent(a, "researcher", g)
	makeTask := func(title, status, cause string) string {
		return taskOf(a.ok("POST", "/groups/"+g+"/tasks", obj{"title": title, "status": status, "blockedBy": cause, "assigneeId": bot.id, "note": "private extra detail", "dependsOn": []string{}}))["id"].(string)
	}
	for i := 0; i < 8; i++ {
		makeTask("old", "blocked", "waiting for an invoice")
	}
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET updated_at=?,blocked_at=? WHERE group_id=?`, now()-9*86400000, now()-10*86400000, g); err != nil {
		t.Fatal(err)
	}
	fresh := makeTask("today", "todo", "")
	watch := makeTask("check", "blocked", "常态值班（非阻塞）")
	recent := makeTask("new problem", "blocked", "missing access")
	items, err := e.s.runTasks(bot.id, g)
	if err != nil || len(items) != 6 || items[0]["id"] != recent || items[1]["id"] != fresh || items[2]["inactiveSince"] == nil || items[0]["blockedAt"] == nil {
		t.Fatal(err, items)
	}
	for _, x := range items {
		if x["id"] == watch || x["note"] != nil {
			t.Fatal(x)
		}
	}
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET status='done' WHERE group_id=? AND title='old'`, g); err != nil {
		t.Fatal(err)
	}
	items, err = e.s.runTasks(bot.id, g)
	if err != nil || len(items) != 3 || items[2]["id"] != watch || items[2]["historyHint"] != "watch" || items[2]["status"] != "blocked" {
		t.Fatal(err, items)
	}
}

func TestHistoryScopePreviewVisibilityAndRecovery(t *testing.T) {
	e := newEnv(t)
	a, b := e.human("lead"), e.human("member")
	g := a.group("one", b)
	other := a.group("two")
	bot := e.agent(a, "analyst", g)
	id := historyTask(a, g, "【月报】全局", "blocked", "")
	sub := historyTask(a, g, "[月报 | 复核 · 取数] 正文", "done", "", id)
	keep := historyTask(a, other, "【月报】二组", "todo", "")
	adjacent := historyTask(a, g, "【月报表】留存", "todo", "")
	request := obj{"groupId": g, "line": "月报"}
	for _, c := range []*client{bot, runToken(t, e, bot, g, "restricted")} {
		if r := c.do("POST", clearPath, request); r.status == 200 {
			t.Fatal("agent got cleanup", r)
		}
	}
	if r := b.ok("POST", clearPath, request); r["count"] != float64(0) {
		t.Fatal("non-manager", r)
	}
	if r := a.ok("POST", clearPath, obj{"groupId": g, "taskId": id}); r["count"] != float64(0) || r["entries"].([]any)[0].(obj)["protected"] != "dependency" {
		t.Fatal(r)
	}
	p := a.ok("POST", clearPath, request)
	if p["count"] != float64(2) || len(taskIDs(a.ok("GET", "/work-overview", nil))) != 4 {
		t.Fatal(p)
	}
	request["confirm"] = p["confirm"]
	a.ok("PATCH", "/tasks/"+sub, obj{"note": "changed"})
	if r := a.do("POST", clearPath, request); r.status != 409 {
		t.Fatal("stale preview committed", r)
	}
	delete(request, "confirm")
	request["confirm"] = a.ok("POST", clearPath, request)["confirm"]
	removed := a.ok("POST", clearPath, request)
	if removed["count"] != float64(2) {
		t.Fatal(removed)
	}
	for _, path := range []string{"/work-overview", "/tasks?status=all", "/groups/" + g + "/tasks", "/tasks?prefixed=1&status=all", "/workstream"} {
		r := a.ok("GET", path, nil)
		if strings.Contains(mustJSON(r), sub) || strings.Contains(mustJSON(r), id) {
			t.Fatal("still in", path, r)
		}
	}
	list := taskIDs(a.ok("GET", "/work-overview", nil))
	if !slices.Contains(list, keep) || !slices.Contains(list, adjacent) || len(list) != 2 {
		t.Fatal(list)
	}
	if e.s.openTaskCount(e.s.db.R, g) != 1 {
		t.Fatal("open count includes trash")
	}
	if a.do("PATCH", "/tasks/"+id, obj{"status": "doing"}).status != 404 {
		t.Fatal("trash editable")
	}
	if a.do("POST", "/groups/"+g+"/tasks", obj{"title": "new", "dependsOn": []string{id}}).status == 200 {
		t.Fatal("allowed a hidden prerequisite")
	}
	restore := obj{"groupId": g, "batch": removed["batch"]}
	if len(b.ok("GET", "/task-history/trash", nil)["batches"].([]any)) != 0 || b.do("POST", "/task-history/restore", restore).status == 200 {
		t.Fatal("someone else's bin")
	}
	bin := a.ok("GET", "/task-history/trash", nil)
	if len(bin["batches"].([]any)) != 1 {
		t.Fatal(bin)
	}
	if a.ok("POST", "/task-history/restore", restore)["count"] != float64(2) {
		t.Fatal("not restored")
	}
	if got := findHistory(a, sub); got["dependsOn"].([]any)[0] != id || got["note"] != "changed" {
		t.Fatal(got)
	}
}

func TestHistoryDependencyClosureAcrossLines(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("g")
	first := historyTask(a, g, "【发版】上游", "blocked", "")
	middle := historyTask(a, g, "【发版·复查】中间", "todo", "", first)
	outside := historyTask(a, g, "【周报】统计", "todo", "", middle)
	other := historyTask(a, g, "【发版·手册】无依赖", "done", "")
	if r := a.ok("POST", clearPath, obj{"groupId": g, "line": "发版"}); r["count"] != float64(1) {
		t.Fatal(r)
	}
	single := obj{"groupId": g, "taskId": outside}
	single["confirm"] = a.ok("POST", clearPath, single)["confirm"]
	batch := a.ok("POST", clearPath, single)["batch"]
	if n := len(taskIDs(a.ok("GET", "/work-overview", nil))); n != 3 {
		t.Fatal(n)
	}
	line := obj{"groupId": g, "line": "发版"}
	line["confirm"] = a.ok("POST", clearPath, line)["confirm"]
	all := a.ok("POST", clearPath, line)
	if all["count"] != float64(3) {
		t.Fatal(all, other)
	}
	if a.do("POST", "/task-history/restore", obj{"groupId": g, "batch": batch}).status != 409 {
		t.Fatal("broken dependency restored")
	}
	a.ok("POST", "/task-history/restore", obj{"groupId": g, "batch": all["batch"]})
	a.ok("POST", "/task-history/restore", obj{"groupId": g, "batch": batch})
}

func tidyBot(t *testing.T, e *env, c *client, group string) *client {
	t.Helper()
	bot := e.agent(c, "editor", group)
	sub := e.s.hub.subscribe(bot.id, true)
	t.Cleanup(func() { e.s.hub.unsubscribe(sub) })
	bot.ok("PUT", "/me/runtime", obj{"state": "idle", "listener": obj{"version": "test", "tidyModels": []string{"editor-2", "editor-1"}}})
	return bot
}

func startHistoryJob(a, b *client) obj {
	a.e.t.Helper()
	total := a.ok("GET", tidyPath, nil)["count"]
	return a.ok("POST", tidyPath, obj{"action": "start", "agentId": b.id, "model": "editor-1", "total": total, "instruction": "写得像给同事解释"})["job"].(obj)
}

func tidyReply(batch obj, answers []obj) obj {
	return obj{"id": batch["id"], "lease": batch["lease"], "items": answers}
}

func TestHistoryTidyOwnerModelPreviewAndApply(t *testing.T) {
	e := newEnv(t)
	a, b := e.human("owner"), e.human("reader")
	g := a.group("g", b)
	editor := tidyBot(t, e, a, g)
	other := e.agent(b, "stranger", g)
	keep := historyTask(a, g, "【数据·A】ETL_UAT_BLOCK", "blocked", "月报等财务表")
	a.ok("PATCH", "/tasks/"+keep, obj{"blockedBy": "缺十二月财务表"})
	stale := historyTask(a, g, "【数据·B】v1", "todo", "本方案已作废，改用新版")
	unproven := historyTask(a, g, "旧任务", "todo", "还在处理")
	fresh := historyTask(a, g, "临时排查", "todo", "旧检查已取消，本任务继续执行")
	changed := historyTask(a, g, "刚调整的任务", "todo", "")
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET updated_at=?,created_at=? WHERE id IN (?,?)`, now()-60*86400000, now()-90*86400000, stale, unproven); err != nil {
		t.Fatal(err)
	}
	for _, r := range []obj{{"agentId": other.id, "model": "editor-1"}, {"agentId": editor.id, "model": "unknown"}} {
		r["action"] = "start"
		r["total"] = 5
		if a.do("POST", tidyPath, r).status == 200 {
			t.Fatal("unavailable model accepted")
		}
	}
	job := startHistoryJob(a, editor)
	if job["state"] != "running" || job["total"] != float64(5) {
		t.Fatal(job)
	}
	if len(other.ok("POST", claimPath, nil)) > 0 || b.ok("GET", tidyPath, nil)["job"] != nil {
		t.Fatal("visible outside owner")
	}
	if editor.do("POST", tidyPath, obj{"action": "cancel", "id": job["id"]}).status == 200 {
		t.Fatal("agent got owner's path")
	}
	batch := editor.ok("POST", claimPath, nil)
	if batch["model"] != "editor-1" || len(batch["items"].([]any)) != 5 || editor.ok("POST", claimPath, nil)["pending"] != true {
		t.Fatal("claim", batch)
	}
	a.ok("PATCH", "/tasks/"+changed, obj{"note": "new"})
	answers := []obj{}
	for _, entry := range batch["items"].([]any) {
		m := entry.(obj)
		item := obj{"pos": m["pos"], "title": "核对月报所需的财务表", "background": "用于编制月报", "description": "核对数据", "line": "月报数据准备", "blocker": "还缺十二月的财务表", "blockerQuote": "缺十二月财务表", "delivery": "已完成", "deliveryQuote": "伪造结果", "obsoleteQuote": "本方案已作废，改用新版"}
		if m["title"] == "临时排查" {
			item["obsoleteQuote"] = "已取消"
		}
		answers = append(answers, item)
	}
	reply := tidyReply(batch, answers)
	if other.do("POST", resultPath, reply).status == 200 {
		t.Fatal("foreign result accepted")
	}
	editor.ok("POST", resultPath, reply)
	if editor.do("POST", resultPath, reply).status == 200 {
		t.Fatal("duplicate accepted")
	}
	jid := job["id"].(string)
	r := a.ok("GET", tidyPath, nil)["job"].(obj)
	if r["ready"] != float64(4) || r["skipped"] != float64(1) || r["state"] != "review" {
		t.Fatal(r)
	}
	if findHistory(a, keep)["reading"] != nil {
		t.Fatal("review auto-applied")
	}
	preview := "/task-history/preview?id=" + jid
	if b.do("GET", preview, nil).status == 200 {
		t.Fatal("leaked")
	}
	p := a.ok("GET", preview, nil)
	if len(p["removable"].([]any)) != 1 || p["removable"].([]any)[0] != stale {
		t.Fatal(p)
	}
	out := a.ok("POST", tidyPath, obj{"id": jid, "action": "apply", "removeIds": []string{stale, unproven, fresh}})["job"].(obj)
	if out["removed"] != float64(1) || out["applied"] != float64(3) {
		t.Fatal(out)
	}
	rewritten := findHistory(a, keep)
	if rewritten["reading"].(obj)["blocker"] == nil || rewritten["reading"].(obj)["delivery"] != nil || rewritten["title"] != "【数据·A】ETL_UAT_BLOCK" || rewritten["status"] != "blocked" {
		t.Fatal(rewritten)
	}
	if findHistory(a, changed)["reading"] != nil || findHistory(b, keep)["reading"] != nil || strings.Contains(mustJSON(editor.ok("GET", "/groups/"+g+"/tasks", nil)), "核对月报") {
		t.Fatal("incorrect audience")
	}
	previewEntry := func(who *client) obj {
		return who.ok("POST", clearPath, obj{"groupId": g, "taskId": keep})["entries"].([]any)[0].(obj)
	}
	if previewEntry(a)["displayTitle"] != rewritten["reading"].(obj)["title"] || previewEntry(b)["displayTitle"] != nil {
		t.Fatal("clear preview must keep personal titles private")
	}
	if findHistory(a, fresh)["reading"].(obj)["blocker"] != nil {
		t.Fatal("unsupported blocker")
	}
	a.ok("PATCH", "/tasks/"+keep, obj{"progress": "new progress"})
	if findHistory(a, keep)["reading"] != nil {
		t.Fatal("stale reading retained")
	}
	a.ok("POST", tidyPath, obj{"action": "reset", "id": jid})
	if findHistory(a, unproven)["reading"] != nil {
		t.Fatal("reset failed")
	}
}

func TestHistorySignalsDoNotChangeStatusOrGivePermission(t *testing.T) {
	for _, tc := range []struct {
		row  taskRow
		want string
	}{
		{taskRow{Status: "blocked", BlockedBy: "常态值班（非阻塞）：周五再检查"}, "watch"},
		{taskRow{Status: "blocked", BlockedBy: "常态值班（非阻塞）", Progress: "今天校验失败"}, ""},
		{taskRow{Status: "blocked", BlockedBy: "例行值守（非阻塞），本次发现故障"}, ""},
		{taskRow{Status: "blocked", Progress: "Routine watch (not blocked)"}, "watch"},
		{taskRow{Status: "blocked", Progress: "原卡已作废"}, "historical"},
		{taskRow{Status: "doing", Title: "每日巡检余量", Progress: "本轮巡检正常"}, "watch"},
		{taskRow{Status: "doing", Title: "每日巡检余量", Progress: "本次读取失败"}, ""},
		{taskRow{Status: "blocked", Progress: "是否由管理人接手？"}, ""},
		{taskRow{Status: "blocked", Progress: "建议由财务接手"}, ""},
		{taskRow{Status: "blocked", Progress: "现有工作由同组负责人接手，原任务停下。"}, "handoff"},
		{taskRow{Status: "doing", Title: "修复每日监控", Progress: "正在检查"}, ""},
		{taskRow{Status: "blocked", Progress: "原工作已转交产品组"}, "handoff"},
		{taskRow{Status: "blocked", BlockedBy: "t_1234567890"}, "prior"},
		{taskRow{Status: "blocked", Progress: "请求被 GitHub 拒绝（403）"}, "access"},
		{taskRow{Status: "blocked", Progress: "缺少两周的核对凭证"}, "evidence"},
		{taskRow{Status: "blocked", DecisionState: "answered", Progress: "等管理员批准"}, "verify"},
		{taskRow{Status: "blocked", DecisionState: "open", Progress: "原卡已作废"}, ""},
		{taskRow{Status: "blocked", Progress: "首审退回，缺少记录"}, "rework"},
		{taskRow{Status: "blocked", Rounds: 3}, "rework"},
		{taskRow{Status: "blocked", FreezeReason: "scope changed", Progress: "原卡已作废"}, ""},
		{taskRow{Status: "done", Note: "试验前提不成立，未运行"}, "closedRecord"},
		{taskRow{Status: "done", Note: "取消（非完成）：已不再需要"}, "closedRecord"},
		{taskRow{Status: "done", Progress: "已被后续任务取代"}, "closedRecord"},
		{taskRow{Status: "done", Note: "初稿结果作废，终稿已复核"}, ""},
		{taskRow{Status: "done", Note: "阅后取消了两条提醒"}, ""},
		{taskRow{Status: "done", Note: "试验前提不成立，未运行", DeliverySeq: 8}, ""},
		{taskRow{Status: "doing", DeliverySeq: 4, IndependentReview: true}, "review"},
		{taskRow{Status: "blocked", SwarmID: "team", Progress: "原卡已作废"}, ""},
	} {
		before := taskDigest(&tc.row)
		if got := tc.row.historyHint(); got != tc.want || taskDigest(&tc.row) != before {
			t.Errorf("hint=%q want %q for %+v", got, tc.want, tc.row)
		}
	}
	for _, title := range []string{"【高风险·只读】安全检查", "[medium risk | release] packaging", "【下一件】报表", "【背景】旧方案", "【来源】用户提出", "【最高优先】发布"} {
		if label, depth := workstreamPrefix(title); label != "" || depth != 0 {
			t.Errorf("metadata treated as workstream: %s", title)
		}
	}
}

func TestHistoryRemovalRequiresUnambiguousCurrentEvidence(t *testing.T) {
	for _, note := range []string{"要不要作废？", "本任务已作废？", "如果延期，本任务已取消。", "未取消", "取消一次检查，任务继续", "本任务已作废。恢复执行。", "本任务已取消。\n[2026-11-11 09:30 owner] 等待新资料", "本卡已取消的步骤仅限周报", "This task has been cancelled if necessary", "暂缓", "please delete this task", "check the closed task"} {
		row := taskRow{Status: "blocked", Note: note, Title: "本任务已作废"}
		if proof := row.removalProof(); proof != "" {
			t.Errorf("%q gave %q", note, proof)
		}
	}
	current := taskRow{Status: "blocked", Note: "[2026-11-11 09:30 owner] 本任务已取消。", UpdatedAt: now()}
	if got := current.removalProof(); got != "本任务已取消" {
		t.Fatal(got)
	}
	for _, row := range []taskRow{{Risk: "high"}, {IndependentReview: true}, {DeliverySeq: 1}, {DecisionState: "open"}, {NextCheckAt: now()}, {SwarmID: "team"}, {FreezeReason: "frozen"}, {RejectedSeq: 2}, {Rounds: 1}, {ReworkOf: "task"}, {Status: "doing"}, {Status: "done"}} {
		if row.Status == "" {
			row.Status = "blocked"
		}
		row.Note = current.Note
		if proof := row.removalProof(); proof != "" {
			t.Error("proposed a protected card", row)
		}
	}
	for _, note := range []string{"取消（非完成）：已不再需要", "重复卡：已并入 t_previous。", "测试建卡用，立即关闭，无内容。"} {
		x := taskRow{Status: "done", Note: note}
		if x.removalProof() == "" {
			t.Fatal("missed unexecuted placeholder", note)
		}
		x.DeliverySeq = 9
		if x.removalProof() != "" {
			t.Fatal("must preserve delivery")
		}
	}
	for _, note := range []string{"重复校对后已交付", "作废报告的第2页", "已取消两条旧提醒", "测试建卡失败，报告已交", "新结论取代旧结论", "取消（非完成）：待确认"} {
		x := taskRow{Status: "done", Note: note}
		if x.removalProof() != "" {
			t.Fatal("invalid removal", note)
		}
	}
	current.Progress = "ab"
	proposal := tidySuggestion{taskReading: taskReading{Title: "Keep", Category: "historical", Blocker: "获批", Next: "等负责人批准", Delivery: "完工"}, ObsoleteQuote: "已取消", BlockerQuote: "ab", DeliveryQuote: "ab"}
	reading, quote, ok := proposal.validate(&current, taskExcerpts{})
	if !ok || quote != "" || reading.Category != "" || reading.Next != "" || reading.Delivery != "" {
		t.Fatal(reading, quote)
	}
}

func TestHistoryIsolatedBatchesRetryAndLateResults(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	one, two := owner.group("one"), owner.group("two")
	bot := tidyBot(t, e, owner, one)
	historyTask(owner, one, "one", "done", "")
	historyTask(owner, two, "two", "todo", "")
	historyTask(owner, two, "two", "blocked", "")
	j := startHistoryJob(owner, bot)
	id := j["id"].(string)
	claim := func() obj { return bot.ok("POST", claimPath, nil) }
	first := claim()
	items := first["items"].([]any)
	if len(items) != 2 || items[0].(obj)["title"] != "two" || items[1].(obj)["title"] != "two" {
		t.Fatal("rooms mixed or done came first", items)
	}
	ok := obj{"pos": items[0].(obj)["pos"], "title": "Rewritten", "topic": "Team budget"}
	bot.ok("POST", resultPath, tidyReply(first, []obj{ok}))
	last := claim()
	if topics, _ := last["topics"].([]any); len(topics) > 0 {
		t.Fatal("copied topics between rooms")
	}
	if len(last["items"].([]any)) != 1 || last["items"].([]any)[0].(obj)["title"] != "one" {
		t.Fatal(last)
	}
	bot.ok("POST", resultPath, obj{"id": id, "lease": last["lease"], "error": "quota"})
	job := owner.ok("GET", tidyPath, nil)["job"].(obj)
	if job["ready"] != float64(1) || job["state"] != "paused" || job["failed"] != float64(2) {
		t.Fatal(job)
	}
	owner.ok("POST", tidyPath, obj{"action": "retry", "id": id})
	retry := claim()
	if topics, _ := retry["topics"].([]any); len(topics) != 1 || topics[0] != "Team budget" {
		t.Fatal("missing same-group topic")
	}
	if len(retry["items"].([]any)) != 1 || retry["items"].([]any)[0].(obj)["pos"] == ok["pos"] {
		t.Fatal("retried a success", retry)
	}
	if _, err := e.s.db.W.Exec("UPDATE task_tidy SET expires=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	renewed := claim()
	if renewed["lease"] == retry["lease"] || bot.do("POST", resultPath, tidyReply(retry, nil)).status != 409 {
		t.Fatal("expired lease still valid")
	}
	if _, err := e.s.db.W.Exec("UPDATE task_tidy SET expires=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if len(claim()) != 0 {
		t.Fatal("more than two attempts without a retry")
	}
	paused := owner.ok("GET", tidyPath, nil)["job"].(obj)
	if paused["state"] != "paused" || paused["error"] != "expired" {
		t.Fatal(paused)
	}
	owner.ok("POST", tidyPath, obj{"action": "retry", "id": id})
	if reply := claim(); reply["lease"] == nil || reply["lease"] == renewed["lease"] {
		t.Fatal("retry did not restart expired batch", reply)
	}
	owner.ok("POST", tidyPath, obj{"action": "cancel", "id": id})
	if bot.do("POST", resultPath, tidyReply(renewed, nil)).status != 409 || len(claim()) != 0 {
		t.Fatal("canceled result accepted")
	}
	var n int
	if err := e.s.db.R.QueryRow("SELECT count(*) FROM task_tidy_items").Scan(&n); err != nil || n != 0 {
		t.Fatal("private drafts after cancel", n, err)
	}
}

func TestHistoryRecoverReasonAfterScopeChange(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("general")
	id := historyTask(owner, g, "Budget", "todo", "")
	edited := taskOf(owner.ok("PATCH", "/tasks/"+id, obj{"title": "Budget report", "status": "blocked", "blockedBy": "Two invoices are missing"}))
	if edited["blockedBy"] != "Two invoices are missing" || edited["blockCount"] != float64(1) {
		t.Fatal(edited)
	}
	owner.ok("PATCH", "/tasks/"+id, obj{"status": "doing"})
	again := taskOf(owner.ok("PATCH", "/tasks/"+id, obj{"status": "blocked", "blockedBy": "Two invoices are missing"}))
	if again["blockCount"] != float64(1) {
		t.Fatal("reused a previous episode", again)
	}
}

func TestHistoryLargeSnapshotAndLine(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("data")
	agent := tidyBot(t, e, owner, g)
	const n = 2065
	if _, err := e.s.db.W.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<?1)
 INSERT INTO tasks(id,group_id,title,status,created_by,updated_by,created_at,updated_at)
 SELECT 'row'||i,?2,'[Import|Stage] #'||i,CASE WHEN i=?1 THEN 'todo' ELSE 'done' END,?3,?3,i,i FROM seq`, n, g, owner.id); err != nil {
		t.Fatal(err)
	}
	job := startHistoryJob(owner, agent)
	if job["total"] != float64(n) {
		t.Fatal("tidy snapshot clipped")
	}
	claim := agent.ok("POST", claimPath, nil)
	if claim["items"].([]any)[0].(obj)["status"] != "todo" {
		t.Fatal("active card not prioritized")
	}
	owner.ok("POST", tidyPath, obj{"id": job["id"], "action": "cancel"})
	input := obj{"groupId": g, "line": "Import"}
	p := owner.ok("POST", clearPath, input)
	if len(p["entries"].([]any)) != n || p["count"] != float64(n) {
		t.Fatal("preview clipped")
	}
	input["confirm"] = p["confirm"]
	result := owner.ok("POST", clearPath, input)
	if n != int(result["count"].(float64)) {
		t.Fatal("partial clear")
	}
	if count := owner.ok("POST", "/task-history/restore", obj{"groupId": g, "batch": result["batch"]})["count"]; count != float64(n) {
		t.Fatal("partial restore", count)
	}
}

func TestHistoryHandoffPausesProcessing(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("team")
	bot := tidyBot(t, e, owner, g)
	historyTask(owner, g, "Pay outstanding invoice", "todo", "")
	id := startHistoryJob(owner, bot)["id"]
	batch := bot.ok("POST", claimPath, nil)
	if _, err := e.s.db.W.Exec("UPDATE principals SET handoff_note_seq=handoff_note_seq+1 WHERE id=?", bot.id); err != nil {
		t.Fatal(err)
	}
	j := owner.ok("GET", tidyPath, nil)["job"].(obj)
	if j["state"] != "paused" || j["active"] != float64(0) || j["error"] != "unavailable" {
		t.Fatal(j)
	}
	if bot.do("POST", resultPath, tidyReply(batch, nil)).status == 200 {
		t.Fatal("accepted old handoff")
	}
	if owner.do("POST", tidyPath, obj{"action": "retry", "id": id}).status == 200 {
		t.Fatal("reused former agent identity")
	}
	owner.ok("POST", tidyPath, obj{"action": "cancel", "id": id})
}

func TestHistoryDraftDoesNotSendDataOrAuthorizeDeletion(t *testing.T) {
	e := newEnv(t)
	owner, other := e.human("owner"), e.human("other")
	g := owner.group("team", other)
	bot := tidyBot(t, e, owner, g)
	draft := func(id string, reading obj) obj {
		task, err := e.s.loadTask(e.s.db.R, id)
		if err != nil {
			t.Fatal(err)
		}
		return obj{"id": id, "version": draftVersion(task, taskExcerpts{}), "reading": reading, "obsolete": true}
	}
	stale := historyTask(owner, g, "stale", "todo", "")
	a := draft(stale, obj{"title": "Incorrect"})
	owner.ok("PATCH", "/tasks/"+stale, obj{"status": "doing"})
	keep := historyTask(owner, g, "Check receipts", "blocked", "补齐两笔凭证")
	b := draft(keep, obj{"title": "Check March receipts", "blocker": "Two receipts missing", "delivery": "Unverified", "category": "evidence", "status": "done"})
	b["blocker"] = []int{1, 2, 4}
	b["delivery"] = []int{5, 999999, 100}
	old := historyTask(owner, g, "test", "done", "本任务作废，未执行。")
	d := draft(old, obj{"title": "Cancelled trial"})
	foreign := historyTask(other, other.group("private"), "hidden", "todo", "")
	f := draft(foreign, obj{"title": "never shown"})
	req := func(who string, rows ...obj) obj {
		return obj{"action": "import", "draft": obj{"format": "pichat-readings/1", "ownerId": who, "entries": rows}}
	}
	for _, bad := range []obj{req(other.id, b), req(owner.id, b, b), req(owner.id), req(owner.id, f), req(owner.id, a)} {
		if owner.do("POST", tidyPath, bad).status == 200 {
			t.Fatal("accepted invalid draft")
		}
	}
	start := req(owner.id, d, b, a, f)
	if bot.do("POST", tidyPath, start).status == 200 {
		t.Fatal("listener imported")
	}
	j := owner.ok("POST", tidyPath, start)["job"].(obj)
	if j["state"] != "review" || j["agentId"] != "" || j["ready"] != float64(2) || j["skipped"] != float64(2) || len(bot.ok("POST", claimPath, nil)) > 0 {
		t.Fatal(j)
	}
	id := j["id"].(string)
	if owner.do("POST", tidyPath, start).status == 200 {
		t.Fatal("overwrote pending review")
	}
	preview := owner.ok("GET", "/task-history/preview?id="+id, nil)
	rows := preview["entries"].([]any)
	if len(rows) != 2 || len(preview["removable"].([]any)) != 1 || rows[0].(obj)["id"] != old || rows[1].(obj)["reason"] != "" {
		t.Fatal(preview)
	}
	if findHistory(owner, keep)["reading"] != nil || findHistory(owner, old) == nil {
		t.Fatal("changed before apply")
	}
	result := owner.ok("POST", tidyPath, obj{"action": "apply", "id": id})["job"].(obj)
	if result["applied"] != float64(2) || result["removed"] != float64(0) {
		t.Fatal(result)
	}
	task := findHistory(owner, keep)
	reading := task["reading"].(obj)
	if reading["blocker"] != "Two receipts missing" || reading["category"] != "evidence" || reading["delivery"] != nil || task["status"] != "blocked" || findHistory(other, keep)["reading"] != nil || findHistory(owner, stale)["reading"] != nil {
		t.Fatal(task)
	}
	owner.ok("POST", tidyPath, obj{"action": "reset", "id": id})
	if findHistory(owner, keep)["reading"] != nil {
		t.Fatal("personal reading not removed")
	}

	// Starting a second draft must not lock the owner out of undoing
	// the first one, even if the second draft gets discarded.
	pass := owner.ok("POST", tidyPath, start)["job"].(obj)
	owner.ok("POST", tidyPath, obj{"action": "apply", "id": pass["id"]})
	again := owner.ok("POST", tidyPath, start)["job"].(obj)
	reset := obj{"action": "reset-prior", "id": again["id"]}
	if owner.do("POST", tidyPath, reset).status == 200 {
		t.Fatal("reset during review")
	}
	cancelled := owner.ok("POST", tidyPath, obj{"action": "cancel", "id": again["id"]})["job"].(obj)
	if cancelled["hasReadings"] != true || findHistory(owner, keep)["reading"] == nil || other.do("POST", tidyPath, reset).status == 200 {
		t.Fatal("cancel changed prior summaries or another user could reset")
	}
	if owner.ok("POST", tidyPath, reset)["job"].(obj)["hasReadings"] != false || findHistory(owner, keep)["reading"] != nil {
		t.Fatal("original text not restored")
	}
}

func TestHistoryMasksCommonCredentialsBeforeClaim(t *testing.T) {
	secret := "pc_abcdeF0123456789"
	tsk := &taskRow{Title: "Receipt reconciliation " + secret, Note: "password=neverlogged", BlockedBy: "Bearer hidden-on-input", Status: "blocked", Progress: "task cancelled, " + secret}
	text := mustJSON(tidySource(tsk, 2, taskExcerpts{source: "api_key=keep-hidden", delivery: "https://user:pass@example.org/file", rejection: "-----BEGIN PRIVATE KEY-----\\nmaterial"}))
	for _, s := range []string{secret, "neverlogged", "hidden-on-input", "user:pass", "keep-hidden", "material", "removalEvidence"} {
		if strings.Contains(text, s) {
			t.Fatal("credential in payload")
		}
	}
	if !strings.Contains(text, "Receipt reconciliation") || !strings.Contains(text, "[redacted]") {
		t.Fatal("over-redaction")
	}
}

func TestHistoryBareTagsAreNotDeletionScopes(t *testing.T) {
	e := newEnv(t)
	a := e.human("lead")
	g, h := a.group("a"), a.group("b")
	id := historyTask(a, g, "[WIP] 开票", "todo", "")
	historyTask(a, g, "[WIP] 盘点", "todo", "")
	historyTask(a, h, "[WIP|财务] 结账", "todo", "")
	req := obj{"groupId": g, "line": "WIP"}
	if got := a.do("POST", clearPath, req).status; got != 404 {
		t.Fatal(got)
	}
	if a.ok("POST", clearPath, obj{"groupId": g, "taskId": id})["count"] != float64(1) {
		t.Fatal("missing single action")
	}
	historyTask(a, g, "[WIP/对账] 结账", "todo", "")
	if a.ok("POST", clearPath, req)["count"] != float64(3) {
		t.Fatal("missing parent and children")
	}
}

func TestHistoryDraftCannotFollowNamesToAnotherServer(t *testing.T) {
	first, second := newEnv(t), newEnv(t)
	a, b := first.human("owner"), second.human("owner")
	makeCard := func(c *client) string {
		return historyTask(c, c.group("workshop"), "Check packaging", "todo", "Waiting for a sample")
	}
	original, local := makeCard(a), makeCard(b)
	row, err := first.s.loadTask(first.s.db.R, original)
	if err != nil {
		t.Fatal(err)
	}
	version := draftVersion(row, taskExcerpts{})
	for _, attempt := range []struct{ owner, id string }{{a.id, original}, {b.id, original}, {b.id, local}} {
		req := obj{"action": "import", "draft": obj{"format": "pichat-readings/1", "ownerId": attempt.owner, "entries": []obj{{"id": attempt.id, "version": version, "reading": obj{"title": "Inspect a sample"}}}}}
		if code := b.do("POST", tidyPath, req).status; code != 400 && code != 409 {
			t.Fatalf("unexpected response to a foreign draft: %d", code)
		}
		if b.ok("GET", tidyPath, nil)["job"] != nil || findHistory(b, local)["reading"] != nil {
			t.Fatal("a draft crossed installations")
		}
	}
}

func TestHistoryTidyScopesAndIncrementalCounts(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("work")
	bot := tidyBot(t, e, owner, g)
	open1 := historyTask(owner, g, "核对一月账单", "doing", "等财务确认")
	owner.ok("PATCH", "/tasks/"+open1, obj{"assigneeId": bot.id})
	open2 := historyTask(owner, g, "修复登录超时", "blocked", "缺日志")
	done1 := historyTask(owner, g, "十二月归档", "done", "已结束")

	st := owner.ok("GET", tidyPath, nil)
	if st["count"] != float64(3) || st["openCount"] != float64(2) || st["pendingOpenCount"] != float64(2) || st["pendingCount"] != float64(3) {
		t.Fatalf("initial counts: %+v", st)
	}
	// Run scoped open-only cleanup: skips done1 completely.
	job := owner.ok("POST", tidyPath, obj{"action": "start", "agentId": bot.id, "model": "editor-1", "scope": "open", "total": 2})["job"].(obj)
	if job["total"] != float64(2) {
		t.Fatal(job)
	}
	batch := bot.ok("POST", claimPath+"?limit=4&concurrent=1", nil)
	items := batch["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 open tasks, got %d", len(items))
	}
	var ans []obj
	for _, x := range items {
		m := x.(obj)
		ans = append(ans, obj{"pos": m["pos"], "title": "白话：" + m["title"].(string)})
	}
	bot.ok("POST", resultPath, tidyReply(batch, ans))
	owner.ok("POST", tidyPath, obj{"action": "apply", "id": job["id"]})

	// Alarm (NextCheckAt) must NOT invalidate an applied reading.
	cmd := runToken(t, e, bot, g, "project")
	if txt, isErr := botTool(t, e, cmd.token, "wake_me", obj{"taskId": open1, "inMinutes": 30, "note": "check"}); isErr {
		t.Fatalf("wake_me failed: %s", txt)
	}
	if findHistory(owner, open1)["reading"] == nil {
		t.Fatal("alarm invalidated valid reading")
	}
	st = owner.ok("GET", tidyPath, nil)
	if st["pendingOpenCount"] != float64(0) || st["pendingCount"] != float64(1) {
		t.Fatalf("after open apply: %+v", st)
	}
	// Updating open2 makes only open2 pending-open; running pending-open keeps open1's reading intact!
	owner.ok("PATCH", "/tasks/"+open2, obj{"progress": "已拿到最新日志"})
	st = owner.ok("GET", tidyPath, nil)
	if st["pendingOpenCount"] != float64(1) || st["pendingCount"] != float64(2) {
		t.Fatalf("after updating open2: %+v", st)
	}
	inc := owner.ok("POST", tidyPath, obj{"action": "start", "agentId": bot.id, "model": "editor-1", "scope": "pending-open", "total": 1})["job"].(obj)
	b2 := bot.ok("POST", claimPath+"?limit=4&concurrent=1", nil)
	if len(b2["items"].([]any)) != 1 {
		t.Fatalf("expected 1 incremental task, got %+v", b2)
	}
	bot.ok("POST", resultPath, tidyReply(b2, []obj{{"pos": b2["items"].([]any)[0].(obj)["pos"], "title": "新版白话标题"}}))
	owner.ok("POST", tidyPath, obj{"action": "apply", "id": inc["id"]})
	if findHistory(owner, open1)["reading"].(obj)["title"] != "白话：核对一月账单" ||
		findHistory(owner, open2)["reading"].(obj)["title"] != "新版白话标题" ||
		findHistory(owner, done1)["reading"] != nil {
		t.Fatalf("incremental apply lost prior reading or touched done task")
	}
}

func TestHistoryTidyConcurrentLeasesAndAdaptiveShrink(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g1, g2 := owner.group("g1"), owner.group("g2")
	bot := tidyBot(t, e, owner, g1)
	for i := 0; i < 4; i++ {
		historyTask(owner, g1, "g1 task", "doing", "note")
	}
	for i := 0; i < 2; i++ {
		historyTask(owner, g2, "g2 task", "doing", "note")
	}
	job := owner.ok("POST", tidyPath, obj{"action": "start", "agentId": bot.id, "model": "editor-1", "scope": "all", "total": 6})["job"].(obj)

	// Two concurrent claims must succeed simultaneously with distinct leases!
	c1 := bot.ok("POST", claimPath+"?limit=4&concurrent=1", nil)
	c2 := bot.ok("POST", claimPath+"?limit=4&concurrent=1", nil)
	if c1["lease"] == nil || c2["lease"] == nil || c1["lease"] == c2["lease"] {
		t.Fatalf("expected distinct concurrent leases: c1=%v c2=%v", c1, c2)
	}
	// Third claim while no queued items remain returns pending:true (waits for siblings).
	if c3 := bot.ok("POST", claimPath+"?limit=4&concurrent=1", nil); c3["pending"] != true {
		t.Fatalf("expected pending while siblings active: %v", c3)
	}
	// Multi-item batch c1 times out with recoverable=true -> re-queues items and returns shrink=true without pausing job!
	r1 := bot.ok("POST", resultPath, obj{"id": job["id"], "lease": c1["lease"], "error": "timeout", "recoverable": true})
	if r1["more"] != true || r1["shrink"] != true {
		t.Fatalf("expected adaptive shrink, got %v", r1)
	}
	if st := owner.ok("GET", tidyPath, nil)["job"].(obj); st["state"] != "running" {
		t.Fatalf("job paused on recoverable multi-item timeout: %v", st)
	}
	// Finish c2 cleanly.
	var ans2 []obj
	for _, x := range c2["items"].([]any) {
		ans2 = append(ans2, obj{"pos": x.(obj)["pos"], "title": "已完成整理"})
	}
	bot.ok("POST", resultPath, obj{"id": job["id"], "lease": c2["lease"], "items": ans2, "recoverable": true})

	// Retry c1 items at limit=1: let first fail permanently (timeout), rest succeed -> job reaches review without stalling!
	c1Count := len(c1["items"].([]any))
	for i := 0; i < c1Count; i++ {
		one := bot.ok("POST", claimPath+"?limit=1&concurrent=1", nil)
		items := one["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("expected 1 item, got %v", one)
		}
		if i == 0 {
			bot.ok("POST", resultPath, obj{"id": job["id"], "lease": one["lease"], "error": "timeout", "recoverable": true})
		} else {
			bot.ok("POST", resultPath, obj{"id": job["id"], "lease": one["lease"], "items": []obj{{"pos": items[0].(obj)["pos"], "title": "单条整理成功"}}, "recoverable": true})
		}
	}
	done := owner.ok("GET", tidyPath, nil)["job"].(obj)
	if done["state"] != "review" || done["ready"] != float64(5) || done["failed"] != float64(1) {
		t.Fatalf("expected review with 5 ready + 1 failed, got %v", done)
	}
}

func TestTaskHumanSummaryDualTrackAndGuard(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("team")
	bot := e.agent(owner, "Lead", g)

	// Agent submitting jargon dump as summary gets rejected.
	if msg, bad := botTool(t, e, bot.token, "task_add", obj{
		"groupId":   g,
		"title":     "修复发布脚本",
		"dependsOn": []string{},
		"summary":   "提交 0ffbe323 合并 master e37a26d9，premerge 1019/0，app.py FACTOR_CENTER_DISABLE_WORKER==\"0\"",
	}); !bad || !strings.Contains(msg, "summary") {
		t.Fatalf("expected jargon summary rejection, got bad=%v msg=%q", bad, msg)
	}
	// Plain-language summary + technical note/progress both succeed cleanly.
	if msg, bad := botTool(t, e, bot.token, "task_add", obj{
		"groupId":   g,
		"title":     "核对发布前热改提交",
		"dependsOn": []string{},
		"note":      "commit 0ffbe323, premerge 1019/0, app.py checked",
		"summary":   "已把昨晚的线上临时修改整理成正式代码并测完，等负责人确认后下午即可发布。",
	}); bad {
		t.Fatalf("clean summary rejected: %s", msg)
	}
	tasks := owner.ok("GET", "/work-overview", nil)["tasks"].([]any)
	if len(tasks) != 1 || tasks[0].(obj)["summary"] != "已把昨晚的线上临时修改整理成正式代码并测完，等负责人确认后下午即可发布。" {
		t.Fatalf("summary missing from work-overview: %v", tasks)
	}
}
