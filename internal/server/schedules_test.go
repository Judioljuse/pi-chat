package server

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSchedules(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g", bob)
	a1 := e.agent(alice, "A1", gid)
	base := map[string]any{"groupId": gid, "name": "整理记忆", "prompt": "用 memory_list 看一遍，删掉过时的"}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for kk, vv := range base {
			m[kk] = vv
		}
		m[k] = v
		return m
	}
	if r := alice.do("POST", "/agents/"+a1.id+"/schedules", base); r.status != 400 {
		t.Fatalf("no time: %d", r.status)
	}
	if r := alice.do("POST", "/agents/"+a1.id+"/schedules", with("everyMin", 5)); r.status != 400 {
		t.Fatalf("too often: %d", r.status)
	}
	if r := alice.do("POST", "/agents/"+a1.id+"/schedules", with("at", "25:00")); r.status != 400 {
		t.Fatalf("bad time: %d", r.status)
	}
	if r := bob.do("POST", "/agents/"+a1.id+"/schedules", with("at", "02:00")); r.status != 404 {
		t.Fatalf("not owner: %d", r.status)
	}
	sc := alice.ok("POST", "/agents/"+a1.id+"/schedules", with("at", "02:00"))["schedule"].(map[string]any)
	next := time.UnixMilli(int64(sc["nextAt"].(float64))).In(e.s.loc)
	if next.Hour() != 2 || next.Minute() != 0 || !next.After(time.Now()) {
		t.Fatalf("next: %v", next)
	}
	// Due: one message addressed to A1, a commander wake, next_at moves a day on; a second pass does nothing.
	e.s.db.W.Exec(`UPDATE agent_schedules SET next_at=? WHERE id=?`, now()-1000, sc["id"])
	e.s.fireSchedules()
	last := lastMessage(t, alice, gid)
	if !strings.Contains(last["text"].(string), "定时任务「整理记忆」") || strs(last["mentions"])[0] != a1.id || last["meta"].(map[string]any)["type"] != "schedule" {
		t.Fatalf("message: %v", last)
	}
	n := alice.ok("GET", "/groups/"+gid, nil)["group"].(map[string]any)["lastSeq"]
	e.s.fireSchedules()
	if alice.ok("GET", "/groups/"+gid, nil)["group"].(map[string]any)["lastSeq"] != n {
		t.Fatal("fired twice")
	}
	time.Sleep(150 * time.Millisecond)
	if rt := a1.ok("POST", "/run-tokens", map[string]any{"groupId": gid}); rt["commander"] != true {
		t.Fatalf("not commander: %v", rt)
	}
	var got map[string]any
	for _, x := range alice.ok("GET", "/agents/"+a1.id+"/schedules", nil)["schedules"].([]any) {
		if x.(map[string]any)["id"] == sc["id"] {
			got = x.(map[string]any)
		}
	}
	if got["lastAt"] == nil || got["nextAt"].(float64) <= float64(now()) {
		t.Fatalf("after fire: %v", got)
	}
	// Disable, switch to an interval, run now, delete.
	alice.ok("PATCH", "/schedules/"+sc["id"].(string), map[string]any{"enabled": false, "everyMin": 60})
	// The poller may have selected this ID just before the owner disabled it.
	e.s.db.W.Exec(`UPDATE agent_schedules SET next_at=? WHERE id=?`, now()-1000, sc["id"])
	if err := e.s.fireSchedule(sc["id"].(string), true); err != nil {
		t.Fatal(err)
	}
	if alice.ok("GET", "/groups/"+gid, nil)["group"].(map[string]any)["lastSeq"] != n {
		t.Fatal("disabled schedule still fired")
	}
	alice.ok("POST", "/schedules/"+sc["id"].(string)+"/run", nil)
	if lm := lastMessage(t, alice, gid); lm["seq"] == n || !strings.Contains(lm["text"].(string), "整理记忆") {
		t.Fatal("run now didn't post")
	}
	alice.ok("DELETE", "/schedules/"+sc["id"].(string), nil)
	for _, x := range alice.ok("GET", "/agents/"+a1.id+"/schedules", nil)["schedules"].([]any) {
		if x.(map[string]any)["id"] == sc["id"] {
			t.Fatal("not deleted")
		}
	}
}

// Every paired agent gets the nightly memory tidy in its owner DM, once (v0.8.5).
func TestDefaultTidySchedule(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	a1 := e.agent(alice, "Helper", "") // in no group at all
	l := alice.ok("GET", "/agents/"+a1.id+"/schedules", nil)["schedules"].([]any)
	if len(l) != 1 || l[0].(map[string]any)["name"] != defaultTidyName || l[0].(map[string]any)["at"] != "02:00" || l[0].(map[string]any)["groupName"] != "私聊" {
		t.Fatalf("default: %v", l)
	}
	sc := l[0].(map[string]any)
	// The owner DM is offered as a place, and works for an agent that is in no group.
	ag := alice.ok("GET", "/agents", nil)["agents"].([]any)[0].(map[string]any)
	if gs := ag["scheduleGroups"].([]any); gs[0].(map[string]any)["id"] != ownerDMKey {
		t.Fatalf("schedule groups: %v", gs)
	}
	alice.ok("POST", "/agents/"+a1.id+"/schedules", map[string]any{"groupId": ownerDMKey, "name": "早报", "prompt": "汇报", "at": "09:00"})
	// Idle since it was set up: firing skips without a message.
	e.s.db.W.Exec(`UPDATE agent_schedules SET next_at=? WHERE id=?`, now()-1000, sc["id"])
	dm := sc["groupId"].(string)
	before := alice.ok("GET", "/groups/"+dm, nil)["group"].(map[string]any)["lastSeq"]
	e.s.fireSchedules()
	if alice.ok("GET", "/groups/"+dm, nil)["group"].(map[string]any)["lastSeq"] != before {
		t.Fatal("idle tidy still fired")
	}
	// A restricted CLI skips an agent trigger without starting a session.
	a1.ok("POST", "/runs", map[string]any{"groupId": dm, "ok": true, "detail": "agent 触发，未回复", "contextTokens": 100})
	e.s.db.W.Exec(`UPDATE agent_schedules SET next_at=?,created_at=? WHERE id=?`, now()-1000, now()-2000, sc["id"])
	e.s.fireSchedules()
	if alice.ok("GET", "/groups/"+dm, nil)["group"].(map[string]any)["lastSeq"] != before {
		t.Fatal("silent trigger woke the memory tidy")
	}
	quality := e.s.contextQuality(a1.id, 1)
	if e.s.checkup(a1.id, 0)["silentRuns"] != 1 || len(quality) != 1 || quality[0]["silent"] != int64(1) {
		t.Fatalf("silent trigger missing from run statistics: %v", quality)
	}
	// After a real run it fires.
	a1.ok("POST", "/runs", map[string]any{"groupId": dm, "ok": true, "detail": "claude project 9s 已回复"})
	e.s.db.W.Exec(`UPDATE agent_schedules SET next_at=? WHERE id=?`, now()-1000, sc["id"])
	e.s.fireSchedules()
	if lm := lastMessage(t, alice, dm); !strings.Contains(lm["text"].(string), "整理记忆") {
		t.Fatalf("tidy not fired: %v", lm)
	}
	// Deleting it is final: a restart's backfill doesn't add it again.
	alice.ok("DELETE", "/schedules/"+sc["id"].(string), nil)
	e.s.backfillDefaultSchedules(context.Background())
	for _, x := range alice.ok("GET", "/agents/"+a1.id+"/schedules", nil)["schedules"].([]any) {
		if x.(map[string]any)["name"] == defaultTidyName {
			t.Fatal("tidy came back")
		}
	}
}
