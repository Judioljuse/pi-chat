package server

import (
	"strings"
	"testing"
)

// v1.6.2 item 2: POST /org/replace hands from's whole position to to in one transaction: the same
// boss, title, duties and organisation, its reports, the workspace (open work kept and reassigned),
// joining the groups it was in, taking over its schedules, and the one-time notes.
func TestReplaceLead(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	orgID := alice.ok("POST", "/orgs", map[string]any{"name": "stock", "goal": "赚钱"})["org"].(map[string]any)["id"].(string)
	g1 := alice.group("g1")
	g2 := alice.group("g2")
	ceo := e.agent(alice, "CEO", "")
	lead := e.agent(alice, "Lead", g1)
	alice.ok("POST", "/groups/"+g2+"/members", map[string]any{"agentId": lead.id})
	dev := e.agent(alice, "Dev", g2)
	next := e.agent(alice, "Next", "")
	// Lead reports to CEO, runs Dev, is titled, and its tree is in the organisation.
	alice.ok("PUT", "/agents/"+ceo.id+"/helpers", map[string]any{"helperIds": []string{lead.id}})
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"bossId": ceo.id, "title": "负责人", "duty": "管 stock"})
	alice.ok("PUT", "/agents/"+lead.id+"/helpers", map[string]any{"helperIds": []string{dev.id}})
	ws := wsOf(t, alice, lead.id)
	if ws == "" {
		t.Fatal("no workspace made for Lead")
	}
	// The tree belongs to the organisation (CEO is its head, so it picks the org).
	alice.ok("PUT", "/agents/"+ceo.id+"/org", map[string]any{"orgId": orgID})
	// Open work in the workspace assigned to Lead, a finished task too (it must stay put), and a
	// schedule of Lead's in g2.
	alice.ok("POST", "/groups/"+ws+"/tasks", map[string]any{"title": "旧任务", "assigneeId": lead.id, "status": "done"})
	alice.ok("POST", "/groups/"+ws+"/tasks", map[string]any{"title": "跑回测"})
	{
		// Check the assignment really happened before the replacement (an unwritten task would make
		// the count assertions below pass for the wrong reason).
		tt := alice.ok("PATCH", "/tasks/"+taskIDin(t, alice, ws, "跑回测"), map[string]any{"assigneeId": lead.id})["task"].(map[string]any)
		_ = tt
		if as := tt["assignee"].(map[string]any); as["id"] != lead.id {
			t.Fatalf("task assignee: %v", tt)
		}
	}
	sc := alice.ok("POST", "/agents/"+lead.id+"/schedules", map[string]any{"groupId": g2, "name": "复盘", "prompt": "x", "at": "21:00"})["schedule"].(map[string]any)

	r := alice.ok("POST", "/org/replace", map[string]any{"from": lead.id, "to": next.id})
	if r["reassignedTasks"].(float64) != 1 || r["movedSchedules"].(float64) != 1 {
		t.Fatalf("counts: %v", r)
	}
	// g1 and g2 both (g1: as the lead's own group; g2: where the schedule lived).
	if joined := strs(r["joinedGroups"]); len(joined) != 2 {
		t.Fatalf("joined groups: %v", r["joinedGroups"])
	}

	// The position: Next under CEO with the title and duties, Lead outside the chart.
	if b := e.s.bossOf(next.id); b != ceo.id {
		t.Fatalf("next boss: %s", b)
	}
	if b := e.s.bossOf(lead.id); b != "" {
		t.Fatalf("lead still has a boss: %s", b)
	}
	if ti, du := e.s.orgInfo(next.id); ti != "负责人" || du != "管 stock" {
		t.Fatalf("title: %q %q", ti, du)
	}
	if ti, du := e.s.orgInfo(lead.id); ti != "" || du != "" {
		t.Fatalf("lead kept its title: %q %q", ti, du)
	}
	if e.s.orgOf(next.id) != orgID || e.s.orgOf(lead.id) != "" {
		t.Fatalf("org: next=%q lead=%q", e.s.orgOf(next.id), e.s.orgOf(lead.id))
	}
	// The reports and the workspace went with the position; the open task went to Next.
	if hs := helperIDs(e, next.id); !hs[dev.id] || hs[lead.id] {
		t.Fatalf("next's helpers: %v", hs)
	}
	if wsOf(t, alice, lead.id) != "" || wsOf(t, alice, next.id) != ws {
		t.Fatalf("workspace: lead=%q next=%q", wsOf(t, alice, lead.id), wsOf(t, alice, next.id))
	}
	if g := alice.ok("GET", "/groups/"+ws, nil)["group"].(map[string]any); g["name"] != "Next 的工作区" || g["workOf"] != next.id {
		t.Fatalf("workspace group: %v", g)
	}
	ts := alice.ok("GET", "/groups/"+ws+"/tasks?status=all", nil)["tasks"].([]any)
	if len(ts) != 2 {
		t.Fatalf("tasks in the workspace: %v", ts)
	}
	for _, x := range ts {
		task := x.(map[string]any)
		who := ""
		if as, ok := task["assignee"].(map[string]any); ok {
			who = as["id"].(string)
		}
		if task["status"] == "done" && who != "" && who != lead.id {
			t.Fatalf("the finished task changed hands: %v", task)
		}
		if task["status"] == "todo" && who != next.id {
			t.Fatalf("the open task: %v", task)
		}
	}
	// The schedule moved, and Next is in g2 (one notice there, a system message that wakes nobody).
	var owner string
	e.s.db.R.QueryRow(`SELECT agent_id FROM agent_schedules WHERE id=?`, sc["id"]).Scan(&owner)
	if owner != next.id {
		t.Fatalf("schedule owner: %s", owner)
	}
	if !memberOfGID(alice, g2, next.id) {
		t.Fatal("next not in g2")
	}
	var n int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND kind='system' AND body LIKE '组织变动%'`, g2).Scan(&n)
	if n != 1 {
		t.Fatalf("notices in g2: %d", n)
	}
	// The notes: /me says it once, POST /runs/start clears it, the next /me has nothing.
	if note := e.s.handoffNoteOf(next.id); !strings.Contains(note, "接替了 Lead") || !strings.Contains(note, "1 个直接下属") {
		t.Fatalf("next note: %q", note)
	}
	if note := e.s.handoffNoteOf(lead.id); !strings.Contains(note, "位置变了") {
		t.Fatalf("lead note: %q", note)
	}
	me := func(a *client) map[string]any { return a.ok("GET", "/me", nil) }
	if got := me(next)["handoffNote"]; got == nil || !strings.Contains(got.(string), "接替了 Lead") {
		t.Fatalf("/me handoffNote: %v", got)
	}
	// A failed run (or a 503 retry) must not consume the note: POST /runs/start and a failed
	// POST /runs leave it in place, so the next attempt still learns about the replacement.
	next.ok("POST", "/runs/start", map[string]any{"groupId": ws})
	next.ok("POST", "/runs", map[string]any{"groupId": ws, "ok": false, "detail": "codex 失败：503"})
	if got := me(next)["handoffNote"]; got == nil {
		t.Fatal("a failed run consumed the handoff note")
	}
	// A successful run consumes it: the next /me has nothing.
	next.ok("POST", "/runs/start", map[string]any{"groupId": ws})
	next.ok("POST", "/runs", map[string]any{"groupId": ws, "ok": true, "detail": "运行完成"})
	if got := me(next)["handoffNote"]; got != nil {
		t.Fatalf("note said twice: %v", got)
	}
}

// Replace with both agents having a workspace, schedules off, groups off, and from staying as a
// report: the old workspace's open task moves to the new one, then the old one is dissolved.
func TestReplaceLeadOptions(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	next := e.agent(alice, "Next", "")
	nextH := e.agent(alice, "NextH", "")
	alice.ok("PUT", "/agents/"+lead.id+"/helpers", map[string]any{"helperIds": []string{dev.id}})
	alice.ok("PUT", "/agents/"+next.id+"/helpers", map[string]any{"helperIds": []string{nextH.id}})
	leadWS, nextWS := wsOf(t, alice, lead.id), wsOf(t, alice, next.id)
	if leadWS == "" || nextWS == "" || leadWS == nextWS {
		t.Fatalf("workspaces: %q %q", leadWS, nextWS)
	}
	alice.ok("POST", "/groups/"+leadWS+"/tasks", map[string]any{"title": "跑回测"})
	alice.ok("PATCH", "/tasks/"+taskIDin(t, alice, leadWS, "跑回测"), map[string]any{"assigneeId": lead.id})
	alice.ok("POST", "/agents/"+lead.id+"/schedules", map[string]any{"groupId": gid, "name": "复盘", "prompt": "x", "at": "21:00"})
	r := alice.ok("POST", "/org/replace", map[string]any{"from": lead.id, "to": next.id, "joinGroups": false, "moveSchedules": false, "fromFate": "report"})
	if r["movedSchedules"].(float64) != 0 || r["reassignedTasks"].(float64) != 1 || len(strs(r["joinedGroups"])) != 0 {
		t.Fatalf("counts: %v", r)
	}
	_ = next
	// from is Next's report now, and Next commands it in the workspace.
	if b := e.s.bossOf(lead.id); b != next.id {
		t.Fatalf("lead boss: %s", b)
	}
	if r := alice.do("GET", "/groups/"+leadWS, nil); r.status != 404 {
		t.Fatalf("the old workspace should be gone: %d", r.status)
	}
	// The open task moved to Next's workspace; Done tasks do not move.
	ts := alice.ok("GET", "/groups/"+nextWS+"/tasks?status=all", nil)["tasks"].([]any)
	if len(ts) != 1 || ts[0].(map[string]any)["status"] != "todo" {
		t.Fatalf("moved tasks: %v", ts)
	}
	// Next is not in g (joinGroups off); the schedule stayed with lead.
	if memberOfGID(alice, gid, next.id) {
		t.Fatal("next joined g anyway")
	}
	var owner string
	e.s.db.R.QueryRow(`SELECT agent_id FROM agent_schedules ORDER BY created_at LIMIT 1`).Scan(&owner)
	if owner != lead.id {
		t.Fatalf("schedule moved: %s", owner)
	}
	if !memberOfGID(alice, nextWS, lead.id) {
		t.Fatal("lead not in next's workspace")
	}
}

// Permissions, the cycle and the helper cap. Nothing changes when the request is refused.
func TestReplaceLeadRefusals(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g")
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	alice.ok("PUT", "/agents/"+lead.id+"/helpers", map[string]any{"helperIds": []string{dev.id}})
	bobsAgent := e.agent(bob, "BobsAgent", "")
	if r := alice.do("POST", "/org/replace", map[string]any{"from": lead.id, "to": bobsAgent.id}); r.status != 403 {
		t.Fatalf("another owner's agent: %d %s", r.status, r.raw)
	}
	if r := alice.do("POST", "/org/replace", map[string]any{"from": lead.id, "to": lead.id}); r.status != 400 {
		t.Fatalf("itself: %d", r.status)
	}
	// A cycle: Dev is under Lead, so it cannot take Lead's place.
	if r := alice.do("POST", "/org/replace", map[string]any{"from": lead.id, "to": dev.id}); r.status != 400 {
		t.Fatalf("cycle: %d %s", r.status, r.raw)
	}
	// A bad fate.
	if r := alice.do("POST", "/org/replace", map[string]any{"from": lead.id, "to": e.agent(alice, "Other", "").id, "fromFate": "x"}); r.status != 400 {
		t.Fatalf("bad fate: %d", r.status)
	}
	// The cap: Next already has 9 reports, Lead adds 1 and the from-report option another: refused,
	// and nothing changed (Lead still runs Dev, its title stays).
	next := e.agent(alice, "Next", "")
	var hs []string
	for i := 0; i < maxHelpers-1; i++ {
		hs = append(hs, e.agent(alice, "N"+string(rune('a'+i)), "").id)
	}
	alice.ok("PUT", "/agents/"+next.id+"/helpers", map[string]any{"helperIds": hs})
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"title": "负责人", "duty": "x"})
	if r := alice.do("POST", "/org/replace", map[string]any{"from": lead.id, "to": next.id, "fromFate": "report"}); r.status != 400 {
		t.Fatalf("cap: %d %s", r.status, r.raw)
	}
	if e.s.bossOf(dev.id) != lead.id {
		t.Fatal("dev's boss changed by a refused request")
	}
	if ti, _ := e.s.orgInfo(lead.id); ti != "负责人" {
		t.Fatalf("lead's title changed by a refused request: %q", ti)
	}
	if ti, _ := e.s.orgInfo(next.id); ti != "" {
		t.Fatalf("next's title changed by a refused request: %q", ti)
	}
}

// A failed write half-way through rolls the whole replacement back: no boss, title or workspace
// change survives. A trigger refuses the task_events row written late in replaceFinish.
func TestReplaceLeadRollback(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	lead := e.agent(alice, "Lead", gid)
	next := e.agent(alice, "Next", "")
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"title": "负责人"})
	// Open work of Lead's in g: replaceFinish will reassign it and log the event, which fails.
	alice.ok("POST", "/groups/"+gid+"/tasks", map[string]any{"title": "跑回测"})
	alice.ok("PATCH", "/tasks/"+taskIDin(t, alice, gid, "跑回测"), map[string]any{"assigneeId": lead.id})
	e.s.db.W.Exec(`CREATE TRIGGER rollback_probe BEFORE INSERT ON task_events BEGIN SELECT RAISE(ABORT, 'probe'); END`)
	r := alice.do("POST", "/org/replace", map[string]any{"from": lead.id, "to": next.id})
	e.s.db.W.Exec(`DROP TRIGGER rollback_probe`)
	if r.status == 200 {
		t.Fatalf("the trigger did not fail the transaction: %s", r.raw)
	}
	if b := e.s.bossOf(next.id); b != "" {
		t.Fatalf("next has a boss after the rollback: %q", b)
	}
	if ti, _ := e.s.orgInfo(next.id); ti != "" {
		t.Fatalf("next kept the title after the rollback: %q", ti)
	}
	if ti, _ := e.s.orgInfo(lead.id); ti != "负责人" {
		t.Fatalf("lead lost its title in a rolled back replacement: %q", ti)
	}
	if n := memberOfGID(alice, gid, next.id); n {
		t.Fatal("next joined g despite the rollback")
	}
	var assignee string
	e.s.db.R.QueryRow(`SELECT COALESCE(assignee_id,'') FROM tasks WHERE group_id=?`, gid).Scan(&assignee)
	if assignee != lead.id {
		t.Fatalf("the task moved despite the rollback: %q", assignee)
	}
	if e.s.handoffNoteOf(next.id) != "" || e.s.handoffNoteOf(lead.id) != "" {
		t.Fatal("handoff notes written despite the rollback")
	}
}

func helperIDs(e *env, id string) map[string]bool {
	out := map[string]bool{}
	for _, x := range e.s.helpersOf(id) {
		out[x["id"].(string)] = true
	}
	return out
}

// taskIDin: the id of the task with title in gid ("" = none).
func taskIDin(t *testing.T, c *client, gid, title string) string {
	t.Helper()
	for _, x := range c.ok("GET", "/groups/"+gid+"/tasks?status=all", nil)["tasks"].([]any) {
		if x.(map[string]any)["title"] == title {
			return x.(map[string]any)["id"].(string)
		}
	}
	return ""
}

func memberOfGID(c *client, gid, pid string) bool {
	for _, x := range c.ok("GET", "/groups/"+gid, nil)["group"].(map[string]any)["members"].([]any) {
		if x.(map[string]any)["id"] == pid {
			return true
		}
	}
	return false
}

// The note is cleared by a successful run report, not by the run starting: one failing run keeps it
// for the retry, and only a finished run drops it.
func TestHandoffNoteClearedOnSuccessOnly(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	a := e.agent(alice, "A", gid)
	e.s.db.W.Exec(`UPDATE principals SET handoff_note='组织变动：测试' WHERE id=?`, a.id)
	a.ok("POST", "/runs/start", map[string]any{"groupId": gid})
	if got := e.s.handoffNoteOf(a.id); got == "" {
		t.Fatal("runs/start cleared the note")
	}
	a.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": false, "detail": "codex 失败：503"})
	if got := e.s.handoffNoteOf(a.id); got == "" {
		t.Fatal("a failed run cleared the note")
	}
	a.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "运行完成"})
	if got := e.s.handoffNoteOf(a.id); got != "" {
		t.Fatalf("a successful run did not clear the note: %q", got)
	}
}
