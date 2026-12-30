package server

import (
	"context"
	"testing"
	"time"
)

func TestWorkspaceRetainsReportWithPendingWork(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	boss, dev, qa := e.agent(a, "Boss", ""), e.agent(a, "Dev", ""), e.agent(a, "QA", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{dev.id, qa.id}})
	ws := wsOf(t, a, boss.id)
	a.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "pending", "assigneeId": dev.id})
	r := a.do("PUT", "/agents/"+dev.id+"/org", obj{"bossId": ""})
	var assigned string
	err := e.s.db.R.QueryRow(`SELECT COALESCE(assignee_id,'') FROM tasks WHERE group_id=?`, ws).Scan(&assigned)
	if err != nil || r.status != 409 || assigned != dev.id || !memberOfGID(a, ws, dev.id) || e.s.bossOf(dev.id) != boss.id {
		t.Fatalf("pending work lost on departure: status=%d assigned=%q err=%v", r.status, assigned, err)
	}
	checkGrantPair(t, e, ws, boss.id, dev.id)
}

func TestReplaceOptOutLeavesSharedGroupWorkAlone(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	g := a.group("shared")
	old, next := e.agent(a, "Old", g), e.agent(a, "Next", g)
	a.ok("PUT", "/agents/"+old.id+"/org", obj{"title": "Lead"})
	a.ok("POST", "/groups/"+g+"/tasks", obj{"dependsOn": []string{}, "title": "work", "assigneeId": old.id})
	a.ok("POST", "/agents/"+old.id+"/schedules", obj{"groupId": g, "name": "weekly", "prompt": "x", "at": "21:00"})
	r := a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id, "joinGroups": false, "moveSchedules": true})
	var tasks, schedules int
	err := e.s.db.R.QueryRow(`SELECT (SELECT COUNT(*) FROM tasks WHERE group_id=?1 AND assignee_id=?2), (SELECT COUNT(*) FROM agent_schedules WHERE group_id=?1 AND agent_id=?2 AND name='weekly')`, g, old.id).Scan(&tasks, &schedules)
	if err != nil || tasks != 1 || schedules != 1 || r["reassignedTasks"] != float64(0) || r["movedSchedules"] != float64(0) {
		t.Fatalf("ordinary group opt-out ignored: %v %d %d %v", r, tasks, schedules, err)
	}
}

func TestReplaceSharedGroupsAndBoss(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	b := e.human("bob")
	gid := b.group("shared", a)
	boss := e.agent(a, "Boss", "")
	old := e.agent(a, "Old", gid)
	next := e.agent(a, "Next", gid)
	dev := e.agent(a, "Dev", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{old.id, next.id}})
	a.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{dev.id}})
	ws, team := wsOf(t, a, boss.id), wsOf(t, a, old.id)
	for _, g := range []string{gid, ws, team} {
		a.ok("POST", "/groups/"+g+"/tasks", obj{"dependsOn": []string{}, "title": "work", "assigneeId": old.id})
	}
	a.ok("POST", "/agents/"+old.id+"/schedules", obj{"groupId": gid, "name": "weekly", "prompt": "x", "at": "21:00"})
	r := a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id, "fromFate": "report"})
	if r["reassignedTasks"] != float64(3) || r["movedSchedules"] != float64(1) || len(strs(r["joinedGroups"])) != 0 {
		t.Errorf("handover: %v", r)
	}
	if memberOfGID(a, ws, old.id) || !memberOfGID(a, ws, next.id) || !memberOfGID(a, team, old.id) || e.s.bossOf(dev.id) != next.id {
		t.Error("wrong reporting line or workspace membership")
	}
	if e.s.handoffNoteOf(dev.id) == "" {
		t.Error("no handoff for direct report")
	}
	for _, p := range [][3]string{{ws, boss.id, next.id}, {team, next.id, dev.id}, {team, next.id, old.id}} {
		checkGrantPair(t, e, p[0], p[1], p[2])
	}
	var n int
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM grants WHERE group_id=? AND (agent_id=? OR user_id=?)`, ws, old.id, old.id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("obsolete grants: %d %v", n, err)
	}
}

func checkGrantPair(t *testing.T, e *env, g, x, y string) {
	t.Helper()
	var n int
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM grants WHERE group_id=? AND ((agent_id=? AND user_id=?) OR (agent_id=? AND user_id=?))`, g, x, y, y, x).Scan(&n); err != nil || n != 2 {
		t.Fatalf("missing grants: %s %s %s: %d %v", g, x, y, n, err)
	}
}

func TestReplaceUnrelatedAndMembership(t *testing.T) {
	e := newEnv(t)
	a, b := e.human("alice"), e.human("bob")
	gid := b.group("shared", a)
	boss := e.agent(a, "Boss", "")
	old := e.agent(a, "Old", gid)
	next := e.agent(a, "Next", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{old.id}})
	ws := wsOf(t, a, boss.id)
	if _, err := e.s.db.W.Exec(`DELETE FROM members WHERE group_id=? AND principal_id=?`, gid, a.id); err != nil {
		t.Fatal(err)
	}
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 403 || memberOfGID(b, gid, next.id) {
		t.Fatal("owner outside group added an agent", r.status)
	}
	a.ok("POST", "/auth/redeem", obj{"code": b.ok("POST", "/groups/"+gid+"/invite", nil)["code"]})
	a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id, "fromFate": "report"})
	if !memberOfGID(b, gid, next.id) || memberOfGID(a, ws, old.id) || !memberOfGID(a, ws, next.id) {
		t.Fatal("membership not handed over")
	}
	checkGrantPair(t, e, ws, next.id, boss.id)
	checkGrantPair(t, e, wsOf(t, a, next.id), old.id, next.id)
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": boss.id}); r.status != 400 {
		t.Fatalf("indirect ancestor allowed: %d", r.status)
	}
}

func TestReplaceMergeSafety(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old := e.agent(a, "Old", "")
	next := e.agent(a, "Next", "")
	dev := e.agent(a, "Dev", "")
	h := e.agent(a, "H", "")
	a.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{dev.id}})
	a.ok("PUT", "/agents/"+next.id+"/helpers", obj{"helperIds": []string{h.id}})
	src, dst := wsOf(t, a, old.id), wsOf(t, a, next.id)
	a.send(src, obj{"text": "assignment"})
	a.ok("POST", "/groups/"+src+"/tasks", obj{"dependsOn": []string{}, "title": "linked", "sourceSeq": 1, "assigneeId": old.id})
	id := taskIDin(t, a, src, "linked")
	req := obj{"from": old.id, "to": next.id}
	if r := a.do("POST", "/org/replace", req); r.status != 409 || e.s.bossOf(dev.id) != old.id || wsOf(t, a, old.id) != src {
		t.Fatalf("lost source instead of rolling back: %d", r.status)
	}
	a.ok("PATCH", "/tasks/"+id, obj{"status": "done"})
	a.ok("POST", "/groups/"+src+"/tasks", obj{"dependsOn": []string{}, "title": "other", "assigneeId": old.id})
	id = taskIDin(t, a, src, "other")
	a.ok("POST", "/org/replace", req)
	checkGrantPair(t, e, dst, dev.id, next.id)
	if !memberOfGID(a, dst, dev.id) {
		t.Fatal("report missing")
	}
	var n int
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id=? AND group_id=? AND assignee_id=?`, id, dst, old.id).Scan(&n); err != nil || n == 0 {
		t.Fatalf("assignment history rewritten: %d %v", n, err)
	}
}

func TestReplaceProtectsPreviousWorkspace(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old, next, boss := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Boss", "")
	a.ok("PUT", "/agents/"+boss.id+"/helpers", obj{"helperIds": []string{next.id}})
	ws := wsOf(t, a, boss.id)
	a.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "pending", "assigneeId": next.id})
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 409 || e.s.bossOf(next.id) != boss.id {
		t.Fatalf("would erase prior assignment: %d", r.status)
	}
	if _, err := e.s.db.W.Exec(`DELETE FROM bot_helpers WHERE bot_id=?`, boss.id); err != nil {
		t.Fatal(err)
	}
	e.s.sweepEmptyWorkspaces(context.Background())
	if wsOf(t, a, boss.id) != ws {
		t.Fatal("startup deleted open work")
	}
}

func TestHandoffRequiresCurrentVersion(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	g := a.group("g")
	old := e.agent(a, "Old", g)
	next := e.agent(a, "Next", g)
	replace := func() { a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id}) }
	replace()
	first := next.ok("GET", "/me", nil)["handoffNoteSeq"]
	a.ok("POST", "/org/replace", obj{"from": next.id, "to": old.id})
	replace()
	latest := next.ok("GET", "/me", nil)["handoffNoteSeq"]
	for _, ack := range []any{nil, first} {
		next.ok("POST", "/runs", obj{"groupId": g, "ok": true, "handoffNoteSeq": ack})
		if e.s.handoffNoteOf(next.id) == "" {
			t.Fatalf("stale ack %v cleared version %v", ack, latest)
		}
	}
	next.ok("POST", "/runs", obj{"groupId": g, "ok": true, "handoffNoteSeq": latest})
	if e.s.handoffNoteOf(next.id) != "" {
		t.Fatal("current note not consumed")
	}
}

func TestReplaceProtectsLinkedApproval(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old, next := e.agent(a, "Old", ""), e.agent(a, "Next", "")
	for _, b := range []*client{old, next} {
		h := e.agent(a, "H"+b.id[2:8], "")
		a.ok("PUT", "/agents/"+b.id+"/helpers", obj{"helperIds": []string{h.id}})
	}
	ws := wsOf(t, a, old.id)
	a.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "pending", "assigneeId": old.id, "risk": "high"})
	id := taskIDin(t, a, ws, "pending")
	d := old.ok("POST", "/groups/"+ws+"/decisions", obj{"question": "release?", "options": []string{"yes", "no"}, "taskId": id})["decision"].(map[string]any)
	a.ok("POST", "/decisions/"+d["id"].(string)+"/answer", obj{"option": 0})
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 409 || wsOf(t, a, old.id) != ws {
		t.Fatalf("lost approval for unfinished task: %d", r.status)
	}
}

func TestReplaceScheduleLimitRollsBack(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	g := a.group("shared")
	old, next := e.agent(a, "Old", g), e.agent(a, "Next", g)
	var existing int
	if err := e.s.db.R.QueryRow(`SELECT COUNT(*) FROM agent_schedules WHERE agent_id=?`, next.id).Scan(&existing); err != nil {
		t.Fatal(err)
	}
	for i := existing; i <= maxSchedules; i++ {
		agent := next
		if i == maxSchedules {
			agent = old
		}
		a.ok("POST", "/agents/"+agent.id+"/schedules", obj{"groupId": g, "name": "daily" + string(rune('a'+i)), "prompt": "x", "at": "20:30"})
	}
	a.ok("POST", "/groups/"+g+"/tasks", obj{"dependsOn": []string{}, "title": "pending", "assigneeId": old.id})
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 409 {
		t.Fatalf("schedule limit: %d", r.status)
	}
	var owner string
	if err := e.s.db.R.QueryRow(`SELECT assignee_id FROM tasks WHERE group_id=?`, g).Scan(&owner); err != nil || owner != old.id {
		t.Fatal("assignment not rolled back", err)
	}
	a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id, "moveSchedules": false})
}

func TestReplaceCannotTakeAnotherOwnersWorkspace(t *testing.T) {
	e := newEnv(t)
	a, b := e.human("alice"), e.human("bob")
	old, next, h := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Dev", "")
	a.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{h.id}})
	ws := wsOf(t, a, old.id)
	a.ok("POST", "/groups/"+ws+"/members", obj{"userId": b.id})
	a.ok("DELETE", "/groups/"+ws+"/members/"+a.id, nil)
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 403 || memberOfGID(b, ws, next.id) {
		t.Fatalf("owner left but could still take the workspace: %d", r.status)
	}
	e.s.sweepEmptyWorkspaces(context.Background())
	if r := b.do("GET", "/groups/"+ws, nil); r.status != 200 {
		t.Fatalf("new owner's group was deleted: %d", r.status)
	}
}

func TestReplaceDoesNotOrphanGuestWork(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	old, next, h, k, guest := e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Dev", ""), e.agent(a, "QA", ""), e.agent(a, "Guest", "")
	a.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{h.id}})
	a.ok("PUT", "/agents/"+next.id+"/helpers", obj{"helperIds": []string{k.id}})
	ws := wsOf(t, a, old.id)
	a.ok("POST", "/groups/"+ws+"/members", obj{"agentId": guest.id})
	a.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "guest work", "assigneeId": guest.id})
	if r := a.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 409 || !memberOfGID(a, ws, guest.id) {
		t.Fatalf("guest's task moved to an inaccessible workspace: %d", r.status)
	}
}

func TestReplaceRebuildsMissingWorkspaces(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	boss, old, next, h, k := e.agent(a, "Boss", ""), e.agent(a, "Old", ""), e.agent(a, "Next", ""), e.agent(a, "Dev", ""), e.agent(a, "QA", "")
	for _, pair := range [][2]*client{{boss, old}, {next, h}} {
		a.ok("PUT", "/agents/"+pair[0].id+"/helpers", obj{"helperIds": []string{pair[1].id}})
		a.ok("DELETE", "/groups/"+wsOf(t, a, pair[0].id), nil)
	}
	a.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{k.id}})
	a.ok("POST", "/org/replace", obj{"from": old.id, "to": next.id})
	for _, pair := range [][2]*client{{boss, next}, {next, h}, {next, k}} {
		ws := wsOf(t, a, pair[0].id)
		if ws == "" || !memberOfGID(a, ws, pair[1].id) {
			t.Errorf("missing reporting workspace for %s", pair[1].id)
			continue
		}
		checkGrantPair(t, e, ws, pair[0].id, pair[1].id)
	}
}
func TestFrozenDeliveryStopsWorkspaceMerge(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	old, next, dev, qa := e.agent(u, "Old", ""), e.agent(u, "Next", ""), e.agent(u, "Dev", ""), e.agent(u, "QA", "")
	u.ok("PUT", "/agents/"+old.id+"/helpers", obj{"helperIds": []string{dev.id}})
	u.ok("PUT", "/agents/"+next.id+"/helpers", obj{"helperIds": []string{qa.id}})
	ws := wsOf(t, u, old.id)
	task := taskOf(u.ok("POST", "/groups/"+ws+"/tasks", obj{"dependsOn": []string{}, "title": "complete but frozen", "leadId": old.id, "status": "done"}))
	u.ok("PATCH", "/tasks/"+task["id"].(string), obj{"freezeReason": "hold release"})
	if r := u.do("POST", "/org/replace", obj{"from": old.id, "to": next.id}); r.status != 409 {
		t.Fatal(r)
	}
	if list, _, err := e.s.checkExceptions(e.s.db.R, old.id, ws, time.Now()); err != nil || len(list) != 1 || list[0].reasons[0] != "冻结中，不能放行" {
		t.Fatal(list, err)
	}
}
