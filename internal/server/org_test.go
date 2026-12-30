package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func inboxMentions(c *client, gid string) float64 {
	for _, x := range c.ok("GET", "/inbox", nil)["groups"].([]any) {
		g := x.(map[string]any)
		if g["id"] == gid {
			return g["mentionsMe"].(float64)
		}
	}
	return 0
}

func TestWakeRules(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	boss := e.agent(alice, "Boss", gid)
	lead := e.agent(alice, "Lead", gid)
	peer := e.agent(alice, "Peer", gid)
	alice.ok("PUT", "/agents/"+lead.id+"/helpers", map[string]any{"helperIds": []string{}})
	alice.ok("PUT", "/agents/"+boss.id+"/helpers", map[string]any{"helperIds": []string{lead.id}})

	if r := alice.do("PATCH", "/agents/"+boss.id, map[string]any{"wakeFrom": "everyone"}); r.status != 400 {
		t.Fatalf("bad wakeFrom: %d", r.status)
	}
	if r := alice.do("PATCH", "/agents/"+boss.id, map[string]any{"wakeBatchMin": 500}); r.status != 400 {
		t.Fatalf("bad batch: %d", r.status)
	}
	ag := alice.ok("PATCH", "/agents/"+boss.id, map[string]any{"wakeFrom": "chain"})["agent"].(map[string]any)
	if ag["wakeFrom"] != "chain" || ag["wakeBatchMin"].(float64) != 0 {
		t.Fatalf("agent: %v", ag)
	}

	// chain: a peer agent's @ is held (not woken, not in the inbox count); its helper and a person wake it.
	r := peer.send(gid, map[string]any{"text": "@Boss 进度汇报", "ignoreNew": true})
	if notWokenReasons(r)[boss.id] != "wake_from" {
		t.Fatalf("peer woke boss: %v", r)
	}
	if n := inboxMentions(boss, gid); n != 0 {
		t.Fatalf("held @ counted: %v", n)
	}
	r = lead.send(gid, map[string]any{"text": "@Boss 交付了", "ignoreNew": true})
	if len(r["woken"].([]any)) != 1 {
		t.Fatalf("helper did not wake boss: %v", r)
	}
	r = alice.send(gid, map[string]any{"text": "@Boss 看一下", "ignoreNew": true})
	if len(r["woken"].([]any)) != 1 {
		t.Fatalf("owner did not wake boss: %v", r)
	}

	// batch: an agent's @ waits for the batch (hidden from the inbox until due); a person's comes at once.
	alice.ok("PATCH", "/agents/"+lead.id, map[string]any{"wakeBatchMin": 30})
	r = boss.send(gid, map[string]any{"text": "@Lead 做这个", "ignoreNew": true})
	if len(r["woken"].([]any)) != 1 {
		t.Fatalf("batched wake not scheduled: %v", r)
	}
	e.s.wk.mu.Lock()
	p := e.s.wk.pending[lead.id+"|"+gid]
	e.s.wk.mu.Unlock()
	if p == nil || time.Until(p.due) < 29*time.Minute {
		t.Fatalf("not batched: %+v", p)
	}
	if n := inboxMentions(lead, gid); n != 0 {
		t.Fatalf("not-yet-due @ counted: %v", n)
	}
	alice.send(gid, map[string]any{"text": "@Lead 急事", "ignoreNew": true})
	e.s.wk.mu.Lock()
	p = e.s.wk.pending[lead.id+"|"+gid]
	e.s.wk.mu.Unlock()
	if p != nil && time.Until(p.due) > time.Second {
		t.Fatalf("a person's @ did not bring the wake forward: %v", time.Until(p.due))
	}
	if n := inboxMentions(lead, gid); n != 1 {
		t.Fatalf("person's @ not counted: %v", n)
	}
	// Once due, the batched @ counts again.
	e.s.db.W.Exec(`UPDATE messages SET created_at=created_at-1900000 WHERE group_id=?`, gid)
	if n := inboxMentions(lead, gid); n != 2 {
		t.Fatalf("due @ not counted: %v", n)
	}
}

func TestScheduleModel(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	a1 := e.agent(alice, "A1", gid)
	if r := alice.do("POST", "/agents/"+a1.id+"/schedules", map[string]any{"groupId": gid, "name": "复盘", "prompt": "x", "at": "21:00", "model": "a b"}); r.status != 400 {
		t.Fatalf("bad model: %d", r.status)
	}
	sc := alice.ok("POST", "/agents/"+a1.id+"/schedules", map[string]any{"groupId": gid, "name": "复盘", "prompt": "x", "at": "21:00", "model": "acme::custom-model-1"})["schedule"].(map[string]any)
	if sc["model"] != "acme::custom-model-1" {
		t.Fatalf("schedule: %v", sc)
	}
	alice.ok("POST", "/schedules/"+sc["id"].(string)+"/run", nil)
	if m := lastMessage(t, alice, gid)["meta"].(map[string]any); m["runModel"] != "acme::custom-model-1" {
		t.Fatalf("meta: %v", m)
	}
	sc = alice.ok("PATCH", "/schedules/"+sc["id"].(string), map[string]any{"model": ""})["schedule"].(map[string]any)
	if sc["model"] != "" {
		t.Fatalf("cleared: %v", sc)
	}
}

func TestTeamReport(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	ceo := e.agent(alice, "CEO", gid)
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	other := e.agent(alice, "Other", gid)
	alice.ok("PUT", "/agents/"+ceo.id+"/helpers", map[string]any{"helperIds": []string{lead.id}})
	alice.ok("PUT", "/agents/"+lead.id+"/helpers", map[string]any{"helperIds": []string{dev.id}})
	dev.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "x", "inputTokens": 100, "outputTokens": 50})
	alice.ok("POST", "/groups/"+gid+"/tasks", map[string]any{"dependsOn": []string{}, "title": "修回测脚本", "assigneeId": dev.id, "status": "blocked", "note": "缺数据"})
	alice.ok("POST", "/groups/"+gid+"/tasks", map[string]any{"dependsOn": []string{}, "title": "别人的活", "assigneeId": other.id, "status": "doing"})
	txt, isErr := botTool(t, e, ceo.token, "team_report", map[string]any{})
	if isErr {
		t.Fatal(txt)
	}
	for _, want := range []string{"下面的 2 个 agent", "## Lead", "## Dev：运行 1 次（失败 0），150 token", "[卡住] 修回测脚本（g）：缺数据"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "Other") || strings.Contains(txt, "别人的活") {
		t.Fatalf("report includes an agent outside the team:\n%s", txt)
	}
}

func TestOrgChart(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g")
	ceo := e.agent(alice, "CEO", gid)
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	bobs := e.agent(bob, "BobAgent", "")

	ag := alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"bossId": ceo.id, "title": "开发主管", "duty": "管开发"})["agent"].(map[string]any)
	if ag["bossId"] != ceo.id || ag["orgTitle"] != "开发主管" || ag["orgDuty"] != "管开发" {
		t.Fatalf("lead: %v", ag)
	}
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": lead.id, "title": "开发"})
	// No cycles, no self, only my own agents.
	if r := alice.do("PUT", "/agents/"+ceo.id+"/org", map[string]any{"bossId": dev.id}); r.status != 400 {
		t.Fatalf("cycle: %d", r.status)
	}
	if r := alice.do("PUT", "/agents/"+ceo.id+"/org", map[string]any{"bossId": ceo.id}); r.status != 400 {
		t.Fatalf("self: %d", r.status)
	}
	if r := alice.do("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": bobs.id}); r.status != 400 {
		t.Fatalf("someone else's agent: %d", r.status)
	}
	if r := alice.do("PUT", "/agents/"+lead.id+"/org", map[string]any{"title": strings.Repeat("长", 21)}); r.status != 400 {
		t.Fatalf("long title: %d", r.status)
	}

	// The agent's /me says where it sits: boss with title, direct reports.
	me := lead.ok("GET", "/me", nil)["org"].(map[string]any)
	if me["title"] != "开发主管" || me["boss"].(map[string]any)["name"] != "CEO" {
		t.Fatalf("org: %v", me)
	}
	if reps := me["reports"].([]any); len(reps) != 1 || reps[0].(map[string]any)["title"] != "开发" {
		t.Fatalf("reports: %v", reps)
	}

	// Moving Dev to report to CEO directly leaves Lead's team and joins CEO's.
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": ceo.id})
	if len(lead.ok("GET", "/me", nil)["org"].(map[string]any)["reports"].([]any)) != 0 {
		t.Fatal("dev still under lead")
	}
	if n := len(ceo.ok("GET", "/me", nil)["org"].(map[string]any)["reports"].([]any)); n != 2 {
		t.Fatalf("ceo reports: %d", n)
	}
	// Top level: no boss.
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": ""})
	if dev.ok("GET", "/me", nil)["org"].(map[string]any)["boss"] != nil {
		t.Fatal("dev still has a boss")
	}
}

func TestOrgGrantsMarked(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	ceo := e.agent(alice, "CEO", gid)
	lead := e.agent(alice, "Lead", gid)
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"bossId": ceo.id})
	ag := alice.ok("GET", "/agents", nil)["agents"].([]any)
	for _, x := range ag {
		a := x.(map[string]any)
		gs := a["grants"].([]any)
		if len(gs) != 1 || gs[0].(map[string]any)["fromOrg"] != true {
			t.Fatalf("%s grants: %v", a["displayName"], gs)
		}
	}
}

func TestWorkspaceFollowsRename(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	ceo := e.agent(alice, "opus-1", gid)
	lead := e.agent(alice, "Lead", gid)
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"bossId": ceo.id})
	ws := alice.ok("GET", "/agents", nil)["agents"].([]any)[0].(map[string]any)["workspaceId"].(string)
	name := func() string { return alice.ok("GET", "/groups/"+ws, nil)["group"].(map[string]any)["name"].(string) }
	if name() != "opus-1 的工作区" {
		t.Fatalf("name: %s", name())
	}
	alice.ok("PATCH", "/agents/"+ceo.id, map[string]any{"displayName": "CEO"})
	if name() != "CEO 的工作区" {
		t.Fatalf("after rename: %s", name())
	}
	// A workspace whose name was left behind (made before v0.9.2) is fixed at start.
	e.s.db.W.Exec(`UPDATE groups SET name='old 的工作区' WHERE id=?`, ws)
	e.s.renameWorkspaces(context.Background())
	if name() != "CEO 的工作区" {
		t.Fatalf("after backfill: %s", name())
	}
}

func TestOrgsStrict(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	ceo := e.agent(alice, "CEO", gid)
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	qa := e.agent(alice, "QA", gid)
	pm := e.agent(alice, "PM", gid) // head of another organisation

	stock := alice.ok("POST", "/orgs", map[string]any{"name": "量化研究", "goal": "稳定盈利"})["org"].(map[string]any)
	if stock["strict"] != true {
		t.Fatalf("strict should default on: %v", stock)
	}
	dev2 := alice.ok("POST", "/orgs", map[string]any{"name": "pichat 开发"})["org"].(map[string]any)
	if ids, ok := dev2["agentIds"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("an empty organisation must list agentIds as []: %v", dev2["agentIds"])
	}
	if r := alice.do("POST", "/orgs", map[string]any{"name": ""}); r.status != 400 {
		t.Fatalf("empty name: %d", r.status)
	}
	alice.ok("PUT", "/agents/"+ceo.id+"/org", map[string]any{"orgId": stock["id"]})
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"bossId": ceo.id})
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": lead.id})
	alice.ok("PUT", "/agents/"+qa.id+"/org", map[string]any{"bossId": lead.id})
	alice.ok("PUT", "/agents/"+pm.id+"/org", map[string]any{"orgId": dev2["id"]})
	// Joining a boss means joining its organisation.
	if dev.ok("GET", "/me", nil)["org"].(map[string]any)["org"].(map[string]any)["name"] != "量化研究" {
		t.Fatal("dev not in its boss's organisation")
	}

	send := func(from *client, to string) map[string]any {
		return from.send(gid, map[string]any{"text": "@" + to + " 看一下", "ignoreNew": true})
	}
	woke := func(r map[string]any) bool { return len(r["woken"].([]any)) == 1 }
	if !woke(send(dev, "Lead")) || !woke(send(lead, "Dev")) {
		t.Fatal("boss and direct report should wake each other")
	}
	// v0.9.8: peers (same boss) wake each other.
	if !woke(send(dev, "QA")) {
		t.Fatal("peers should wake each other")
	}
	// A cousin (different boss, same organisation) is still blocked.
	cousin := e.agent(alice, "Cousin", gid)
	alice.ok("PUT", "/agents/"+cousin.id+"/org", map[string]any{"bossId": ceo.id})
	if r := send(dev, "Cousin"); woke(r) || notWokenReasons(r)[cousin.id] != "org" {
		t.Fatalf("cousin woke: %v", r)
	}
	if r := send(dev, "CEO"); woke(r) {
		t.Fatalf("skip-level woke: %v", r)
	}
	if r := send(lead, "PM"); woke(r) {
		t.Fatalf("cross-org non-head woke: %v", r)
	}
	if !woke(send(ceo, "PM")) {
		t.Fatal("heads of two organisations should wake each other")
	}
	if !woke(alice.send(gid, map[string]any{"text": "@QA 你来", "ignoreNew": true})) {
		t.Fatal("a person is never limited")
	}
	// The group was told why.
	var n int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND kind='system' AND body LIKE '按组织架构，Dev 的 @ 没有叫醒 Cousin%'`, gid).Scan(&n)
	if n != 1 {
		t.Fatalf("notices for Dev→Cousin: %d", n)
	}

	// Strict off: anyone in it may wake anyone.
	alice.ok("PATCH", "/orgs/"+stock["id"].(string), map[string]any{"strict": false})
	if !woke(send(dev, "CEO")) {
		t.Fatal("strict off still blocks")
	}
	// Deleting the organisation keeps the agents and their reporting lines.
	alice.ok("DELETE", "/orgs/"+stock["id"].(string), nil)
	me := dev.ok("GET", "/me", nil)["org"].(map[string]any)
	if me["org"] != nil || me["boss"].(map[string]any)["name"] != "Lead" {
		t.Fatalf("after delete: %v", me)
	}
	if len(alice.ok("GET", "/orgs", nil)["orgs"].([]any)) != 1 {
		t.Fatal("orgs list")
	}
}

func TestReviewLimits(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": lead.id})

	// Review: reject twice goes back to doing; the 3rd reject stops it (blocked) and tells the group.
	task := alice.ok("POST", "/groups/"+gid+"/tasks", map[string]any{"dependsOn": []string{}, "title": "修回测", "assigneeId": dev.id, "status": "doing", "risk": "medium"})["task"].(map[string]any)
	id := task["id"].(string)
	if task["risk"] != "medium" {
		t.Fatalf("risk: %v", task)
	}
	for i := 1; i <= 3; i++ {
		txt, isErr := botTool(t, e, lead.token, "task_update", map[string]any{"taskId": id, "review": "reject", "note": "测试没过"})
		if isErr {
			t.Fatalf("reject %d: %s", i, txt)
		}
	}
	got := alice.ok("GET", "/groups/"+gid+"/tasks", nil)["tasks"].([]any)[0].(map[string]any)
	if got["status"] != "blocked" || got["reviewRounds"].(float64) != 3 || !strings.Contains(got["note"].(string), "第 3 轮审核未通过") {
		t.Fatalf("after 3 rejects: %v", got)
	}
	var n int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND body LIKE '%3 轮审核没通过，自动停下%'`, gid).Scan(&n)
	if n != 1 {
		t.Fatalf("stop notices: %d", n)
	}
	if txt, isErr := botTool(t, e, dev.token, "task_update", map[string]any{"taskId": id, "review": "reject"}); !isErr {
		t.Fatalf("assignee rejected its own task: %s", txt)
	}

	// High risk: an agent can't close it until a decision about it is answered (org switch on by default).
	hi := alice.ok("POST", "/groups/"+gid+"/tasks", map[string]any{"dependsOn": []string{}, "title": "改实盘下单", "assigneeId": dev.id, "status": "doing", "risk": "high"})["task"].(map[string]any)
	if txt, isErr := botTool(t, e, lead.token, "task_update", map[string]any{"taskId": hi["id"], "review": "pass"}); !isErr || !strings.Contains(txt, "owner 批准") {
		t.Fatalf("high risk closed without approval: %s", txt)
	}
	d := lead.ok("POST", "/groups/"+gid+"/decisions", map[string]any{"question": "批准上线？", "options": []string{"批准", "不批准"}, "taskId": hi["id"]})["decision"].(map[string]any)
	alice.ok("POST", "/decisions/"+d["id"].(string)+"/answer", map[string]any{"option": 0})
	if txt, isErr := botTool(t, e, lead.token, "task_update", map[string]any{"taskId": hi["id"], "review": "pass"}); isErr {
		t.Fatalf("approved high risk not closed: %s", txt)
	}
	// With the organisation's switch off, high risk closes without asking.
	org := alice.ok("POST", "/orgs", map[string]any{"name": "o"})["org"].(map[string]any)
	alice.ok("PUT", "/agents/"+lead.id+"/org", map[string]any{"orgId": org["id"]})
	alice.ok("PATCH", "/orgs/"+org["id"].(string), map[string]any{"highOwner": false})
	hi2 := alice.ok("POST", "/groups/"+gid+"/tasks", map[string]any{"dependsOn": []string{}, "title": "改权限", "assigneeId": dev.id, "status": "doing", "risk": "high"})["task"].(map[string]any)
	if txt, isErr := botTool(t, e, lead.token, "task_update", map[string]any{"taskId": hi2["id"], "review": "pass"}); isErr {
		t.Fatalf("switch off still asks: %s", txt)
	}
}

func TestPingPongLimit(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	// Slow builds can deliver enough delayed wakes to hit the group's independent
	// hop cap before this test reaches the organisation's peer limit.
	alice.ok("PATCH", "/groups/"+gid, map[string]any{"hopLimit": -1})
	boss := e.agent(alice, "Boss", gid)
	a := e.agent(alice, "A", gid)
	b := e.agent(alice, "B", gid)
	org := alice.ok("POST", "/orgs", map[string]any{"name": "o", "strict": false})["org"].(map[string]any)
	alice.ok("PUT", "/agents/"+boss.id+"/org", map[string]any{"orgId": org["id"]})
	alice.ok("PUT", "/agents/"+a.id+"/org", map[string]any{"bossId": boss.id})
	alice.ok("PUT", "/agents/"+b.id+"/org", map[string]any{"bossId": boss.id})
	alice.send(gid, map[string]any{"text": "开始", "ignoreNew": true})
	send := func(from *client, to string) map[string]any {
		return from.send(gid, map[string]any{"text": "@" + to + " 再看一下", "ignoreNew": true})
	}
	woke := 0
	for i := 0; i < 8; i++ {
		var r map[string]any
		if i%2 == 0 {
			r = send(a, "B")
		} else {
			r = send(b, "A")
		}
		if len(r["woken"].([]any)) == 1 {
			woke++
		} else if why := notWokenReasons(r); why[a.id] != "ping_pong" && why[b.id] != "ping_pong" {
			t.Fatalf("round %d: %v", i, why)
		}
	}
	if woke != maxPingPong {
		t.Fatalf("woke %d times, want %d", woke, maxPingPong)
	}
	var n int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND body LIKE '%来回 6 次了，自动停下%'`, gid).Scan(&n)
	if n != 1 {
		t.Fatalf("notices: %d", n)
	}
	// A person speaking resets the count.
	alice.send(gid, map[string]any{"text": "继续", "ignoreNew": true})
	if r := send(a, "B"); len(r["woken"].([]any)) != 1 {
		t.Fatalf("not reset after a person spoke: %v", r)
	}
	// Boss and direct report are never limited.
	alice.send(gid, map[string]any{"text": "再来", "ignoreNew": true})
	for i := 0; i < 10; i++ {
		var r map[string]any
		if i%2 == 0 {
			r = send(a, "Boss")
		} else {
			r = boss.send(gid, map[string]any{"text": "@A 再看一下", "ignoreNew": true})
		}
		if len(r["woken"].([]any)) != 1 {
			t.Fatalf("boss/report limited at round %d: %v", i, notWokenReasons(r))
		}
	}
	// The organisation sets the peer limit; 0 = none.
	alice.ok("PATCH", "/orgs/"+org["id"].(string), map[string]any{"peerLimit": 0})
	alice.send(gid, map[string]any{"text": "不限了", "ignoreNew": true})
	for i := 0; i < 10; i++ {
		var r map[string]any
		if i%2 == 0 {
			r = send(a, "B")
		} else {
			r = send(b, "A")
		}
		if len(r["woken"].([]any)) != 1 {
			t.Fatalf("peer limit 0 still limits at round %d: %v", i, notWokenReasons(r))
		}
	}
	if r := alice.do("PATCH", "/orgs/"+org["id"].(string), map[string]any{"peerLimit": 101}); r.status != 400 {
		t.Fatalf("bad peer limit: %d", r.status)
	}
}

func TestSharedSkills(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g")
	a1 := e.agent(alice, "A1", gid)
	names := func(c *client, path string) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, x := range c.ok("GET", path, nil)["skills"].([]any) {
			m := x.(map[string]any)
			out[m["name"].(string)] = m
		}
		return out
	}
	got := names(a1, "/me/skills")
	for _, n := range []string{"self-check", "review", "independent-check", "plain-language"} {
		if got[n] == nil || got[n]["custom"] != false || !strings.Contains(got[n]["body"].(string), "#") {
			t.Fatalf("default %s: %v", n, got[n])
		}
	}
	alice.ok("PUT", "/skills/review", map[string]any{"body": "# 我的审核规则\n只报 bug"})
	if r := names(a1, "/me/skills")["review"]; r["custom"] != true || r["body"] != "# 我的审核规则\n只报 bug" {
		t.Fatalf("custom: %v", r)
	}
	if r := names(bob, "/skills")["review"]; r["custom"] != false {
		t.Fatalf("another owner sees alice's skill: %v", r)
	}
	if r := alice.do("PUT", "/skills/nope", map[string]any{"body": "x"}); r.status != 404 {
		t.Fatalf("unknown skill: %d", r.status)
	}
	alice.ok("PUT", "/skills/review", map[string]any{"body": ""})
	if r := names(a1, "/me/skills")["review"]; r["custom"] != false {
		t.Fatalf("reset: %v", r)
	}
}

func TestProposedSettings(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g", bob)
	dev := e.agent(alice, "Dev", gid)
	ceo := e.agent(alice, "CEO", gid)
	bobs := e.agent(bob, "BobAgent", gid)
	soul, duty := "简洁，先说结论", "管方向"
	body := map[string]any{"question": "改设置", "options": []string{"a", "b"}, "changes": []map[string]any{
		{"agentId": ceo.id, "soul": soul, "duty": duty}, {"agentId": dev.id, "ownerNotes": ""}}}
	if r := dev.do("POST", "/groups/"+gid+"/decisions", map[string]any{"question": "x", "options": []string{"a", "b"}, "changes": []map[string]any{{"agentId": bobs.id, "soul": "x"}}}); r.status != 400 {
		t.Fatalf("someone else's agent: %d", r.status)
	}
	d := dev.ok("POST", "/groups/"+gid+"/decisions", body)["decision"].(map[string]any)
	if d["askTo"].(map[string]any)["id"] != alice.id || d["options"].([]any)[0] != "批准，全部生效" || len(d["changes"].([]any)) != 2 {
		t.Fatalf("decision: %v", d)
	}
	// Nothing changes before the owner approves; bob can't approve.
	if ceo.ok("GET", "/me", nil)["soul"] != "" {
		t.Fatal("applied before approval")
	}
	if r := bob.do("POST", "/decisions/"+d["id"].(string)+"/answer", map[string]any{"option": 0}); r.status == 200 {
		t.Fatal("bob approved alice's agents")
	}
	alice.ok("POST", "/decisions/"+d["id"].(string)+"/answer", map[string]any{"option": 0})
	me := ceo.ok("GET", "/me", nil)
	if me["soul"] != soul || me["org"].(map[string]any)["duty"] != duty {
		t.Fatalf("not applied: %v", me)
	}
	// 不批准 changes nothing.
	d2 := dev.ok("POST", "/groups/"+gid+"/decisions", map[string]any{"question": "再改", "options": []string{"a", "b"}, "changes": []map[string]any{{"agentId": ceo.id, "soul": "别的"}}})["decision"].(map[string]any)
	alice.ok("POST", "/decisions/"+d2["id"].(string)+"/answer", map[string]any{"option": 1})
	if ceo.ok("GET", "/me", nil)["soul"] != soul {
		t.Fatal("rejected change applied")
	}
}

func TestCheckup(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": lead.id})
	for i := 0; i < 9; i++ {
		lead.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "claude full 30s 已回复"})
	}
	find := func(id string) map[string]any {
		for _, x := range alice.ok("GET", "/agents/overview", nil)["agents"].([]any) {
			if a := x.(map[string]any); a["id"] == id {
				return a["checkup"].(map[string]any)
			}
		}
		return nil
	}
	c := find(lead.id)
	if c["runs"].(float64) != 9 || c["delegated"].(float64) != 0 || len(c["warnings"].([]any)) != 0 {
		t.Fatalf("lead checkup: %v", c)
	}
	// Hands-on work is fine. Flag a stalled assignment without a follow-up.
	alice.ok("PUT", "/agents/"+dev.id+"/org", map[string]any{"bossId": lead.id})
	txt, isErr := botTool(t, e, lead.token, "task_add", map[string]any{"dependsOn": []string{}, "groupId": gid, "title": "写接口", "assignee": "Dev"})
	if isErr {
		t.Fatal(txt)
	}
	if c = find(lead.id); c["delegated"].(float64) != 1 || len(c["warnings"].([]any)) != 0 {
		t.Fatalf("after delegating: %v", c)
	}
	if _, err := e.s.db.W.Exec(`UPDATE tasks SET status='blocked' WHERE created_by=?`, lead.id); err != nil {
		t.Fatal(err)
	}
	if c = find(lead.id); len(c["warnings"].([]any)) != 1 || !strings.Contains(c["warnings"].([]any)[0].(string), "未设任务检查") {
		t.Fatalf("missing follow-up: %v", c)
	}
}

func TestCapSnapshot(t *testing.T) {
	short := "一行\n两行"
	if capSnapshotIn("zh", short, maxSnapshotBytes) != short {
		t.Fatal("short snapshot changed")
	}
	long := strings.Repeat("任务：修回测脚本，卡住了\n", 1000)
	got := capSnapshotIn("zh", long, maxSnapshotBytes)
	if !strings.Contains(got, "超过 8 KB") {
		t.Fatalf("no note: %q", got[len(got)-80:])
	}
	body := got[:strings.LastIndex(got, "\n…")]
	if len(body) > maxSnapshotBytes || !strings.HasSuffix(body, "卡住了") {
		t.Fatalf("not cut on a line: %d bytes, ends %q", len(body), body[len(body)-20:])
	}
}

func TestRatingsAndContextDefaults(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g", bob)
	a1 := e.agent(alice, "A1", gid)
	msg := a1.send(gid, map[string]any{"text": "做完了", "ignoreNew": true})["message"].(map[string]any)
	seq := int(msg["seq"].(float64))
	path := fmt.Sprintf("/groups/%s/messages/%d/rating", gid, seq)
	if r := a1.do("PUT", path, map[string]any{"value": 1}); r.status != 403 {
		t.Fatalf("agent rated: %d", r.status)
	}
	if r := alice.do("PUT", path, map[string]any{"value": 2}); r.status != 400 {
		t.Fatalf("bad value: %d", r.status)
	}
	alice.ok("PUT", path, map[string]any{"value": 1})
	got := bob.ok("PUT", path, map[string]any{"value": -1})["rating"].(map[string]any)
	if got["up"].(float64) != 1 || got["down"].(float64) != 1 {
		t.Fatalf("rating: %v", got)
	}
	last := lastMessage(t, alice, gid)
	if r := last["rating"].(map[string]any); r["mine"].(float64) != 1 || r["up"].(float64) != 1 {
		t.Fatalf("message rating: %v", last)
	}
	human := alice.send(gid, map[string]any{"text": "人说的", "ignoreNew": true})["message"].(map[string]any)
	if r := bob.do("PUT", fmt.Sprintf("/groups/%s/messages/%d/rating", gid, int(human["seq"].(float64))), map[string]any{"value": 1}); r.status != 400 {
		t.Fatalf("rated a person's message: %d", r.status)
	}

	// The run reports its reply and window; a DeepSeek agent's default limit follows its window.
	a1.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "x", "model": "deepseek-v4.1-flash", "contextTokens": 90000, "contextWindow": 1000000, "replySeq": seq})
	var ctx, reply int64
	e.s.db.R.QueryRow(`SELECT context_tokens,reply_seq FROM runs WHERE agent_id=? ORDER BY id DESC LIMIT 1`, a1.id).Scan(&ctx, &reply)
	if ctx != 90000 || reply != int64(seq) {
		t.Fatalf("run row: %d %d", ctx, reply)
	}
	if m := a1.ok("GET", "/me", nil)["contextMax"].(float64); m != 800000 {
		t.Fatalf("deepseek default limit: %v", m)
	}
	alice.ok("PATCH", "/agents/"+a1.id, map[string]any{"contextMax": 300000})
	if m := a1.ok("GET", "/me", nil)["contextMax"].(float64); m != 300000 {
		t.Fatalf("owner's limit must win: %v", m)
	}
	// A Claude agent keeps 200K even with a large window.
	a2 := e.agent(alice, "A2", gid)
	a2.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": true, "detail": "x", "model": "claude-sonnet-5-5", "contextWindow": 1000000})
	if m := a2.ok("GET", "/me", nil)["contextMax"].(float64); m != 200000 {
		t.Fatalf("claude default limit: %v", m)
	}
}

func TestContextQuality(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	a1 := e.agent(alice, "A1", gid)
	post := func(ctx int, ok bool, detail string) int {
		seq := 0
		if ok && !strings.Contains(detail, "无回复") {
			seq = int(a1.send(gid, map[string]any{"text": "答复", "ignoreNew": true})["message"].(map[string]any)["seq"].(float64))
		}
		a1.ok("POST", "/runs", map[string]any{"groupId": gid, "ok": ok, "detail": detail, "contextTokens": ctx, "replySeq": seq})
		return seq
	}
	good := post(30000, true, "已回复")
	post(30000, true, "无回复")
	bad := post(500000, true, "已回复")
	post(500000, false, "失败")
	alice.ok("PUT", fmt.Sprintf("/groups/%s/messages/%d/rating", gid, good), map[string]any{"value": 1})
	alice.ok("PUT", fmt.Sprintf("/groups/%s/messages/%d/rating", gid, bad), map[string]any{"value": -1})
	if r := e.human("bob").do("GET", "/agents/"+a1.id+"/quality", nil); r.status != 404 {
		t.Fatalf("someone else read it: %d", r.status)
	}
	bs := alice.ok("GET", "/agents/"+a1.id+"/quality", nil)["buckets"].([]any)
	if len(bs) != 2 {
		t.Fatalf("buckets: %v", bs)
	}
	small, big := bs[0].(map[string]any), bs[1].(map[string]any)
	if small["to"].(float64) != 50000 || small["runs"].(float64) != 2 || small["silent"].(float64) != 1 || small["up"].(float64) != 1 {
		t.Fatalf("small: %v", small)
	}
	if big["from"].(float64) != 400000 || big["runs"].(float64) != 2 || big["failed"].(float64) != 1 || big["down"].(float64) != 1 {
		t.Fatalf("big: %v", big)
	}
}

func TestProposedScheduleChange(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	lead := e.agent(alice, "Lead", gid)
	dev := e.agent(alice, "Dev", gid)
	alice.ok("POST", "/agents/"+lead.id+"/schedules", map[string]any{"groupId": gid, "name": "主线检查", "prompt": "没事就 [SILENT]", "everyMin": 120})
	if r := dev.do("POST", "/groups/"+gid+"/decisions", map[string]any{"question": "改", "options": []string{"a", "b"},
		"changes": []map[string]any{{"agentId": lead.id, "schedules": []map[string]any{{"name": "不存在", "prompt": "x"}}}}}); r.status != 400 {
		t.Fatalf("unknown schedule: %d", r.status)
	}
	d := dev.ok("POST", "/groups/"+gid+"/decisions", map[string]any{"question": "改主线检查", "options": []string{"a", "b"},
		"changes": []map[string]any{{"agentId": lead.id, "duty": "派活", "schedules": []map[string]any{{"name": "主线检查", "prompt": "看下属：谁空着就派下一件"}}}}})["decision"].(map[string]any)
	prompt := func() string {
		for _, x := range alice.ok("GET", "/agents/"+lead.id+"/schedules", nil)["schedules"].([]any) {
			if s := x.(map[string]any); s["name"] == "主线检查" {
				return s["prompt"].(string)
			}
		}
		return ""
	}
	if prompt() != "没事就 [SILENT]" {
		t.Fatal("changed before approval")
	}
	alice.ok("POST", "/decisions/"+d["id"].(string)+"/answer", map[string]any{"option": 0})
	if prompt() != "看下属：谁空着就派下一件" {
		t.Fatalf("not applied: %q", prompt())
	}
	if lead.ok("GET", "/me", nil)["org"].(map[string]any)["duty"] != "派活" {
		t.Fatal("duty not applied")
	}
}

func TestProposedSettingsRequireCurrentTarget(t *testing.T) {
	e := newEnv(t)
	u := e.human("owner")
	g := u.group("work")
	dev := e.agent(u, "Dev", g)
	schedules := "/agents/" + dev.id + "/schedules"
	newSchedule := func() string {
		return u.ok("POST", schedules, obj{"groupId": g, "name": "audit", "prompt": "original", "everyMin": 120})["schedule"].(obj)["id"].(string)
	}
	for _, mode := range []string{"deleted", "replaced", "duplicate", "edited"} {
		id := newSchedule()
		path := "/schedules/" + id
		d := dev.ok("POST", "/groups/"+g+"/decisions", obj{"question": "change schedule", "options": []string{"yes", "no"},
			"changes": []obj{{"agentId": dev.id, "duty": "new role", "schedules": []obj{{"name": "audit", "prompt": "proposed"}}}}})["decision"].(obj)
		switch mode {
		case "deleted", "replaced":
			u.ok("DELETE", path, nil)
			if mode == "replaced" {
				newSchedule()
			}
		case "duplicate":
			newSchedule()
		case "edited":
			u.ok("PATCH", path, obj{"prompt": "owner's new instructions"})
		}
		reply := "/decisions/" + d["id"].(string) + "/answer"
		if res := u.do("POST", reply, obj{"option": 0}); res.status != 409 {
			t.Fatalf("%s: stale approval returned %d", mode, res.status)
		}
		if role := dev.ok("GET", "/me", nil)["org"].(obj)["duty"]; role == "new role" {
			t.Fatal("partially applied proposal")
		}
		u.ok("POST", reply, obj{"option": 1})
		for _, row := range u.ok("GET", schedules, nil)["schedules"].([]any) {
			item := row.(obj)
			if item["name"] == "audit" {
				if item["prompt"] == "proposed" {
					t.Fatalf("wrote to %s target", mode)
				}
				u.ok("DELETE", "/schedules/"+item["id"].(string), nil)
			}
		}
	}
}
