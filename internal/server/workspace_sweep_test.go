package server

import (
	"context"
	"testing"
)

// wsOf: the agent's workspace id from GET /agents (the page's list form).
func wsOf(t *testing.T, c *client, id string) string {
	t.Helper()
	for _, x := range c.ok("GET", "/agents", nil)["agents"].([]any) {
		a := x.(map[string]any)
		if a["id"] == id {
			return a["workspaceId"].(string)
		}
	}
	t.Fatalf("agent %s not listed", id)
	return ""
}

// v1.6.2 item 1: a bot whose last helper goes away is not a boss any more; its workspace is
// dissolved in the same transaction, and a helper added later gets a fresh one.
func TestWorkspaceDissolvedWithLastHelper(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	boss := e.agent(alice, "Boss", gid)
	h1 := e.agent(alice, "H1", gid)
	h2 := e.agent(alice, "H2", gid)
	alice.ok("PUT", "/agents/"+boss.id+"/helpers", map[string]any{"helperIds": []string{h1.id, h2.id}})
	ws := wsOf(t, alice, boss.id)
	if ws == "" {
		t.Fatal("no workspace made")
	}
	boss.send(ws, map[string]any{"text": "派活给 H1", "ignoreNew": true})

	// One helper left: the workspace stays, h1 is still in it.
	alice.ok("PUT", "/agents/"+boss.id+"/helpers", map[string]any{"helperIds": []string{h1.id}})
	if r := alice.do("GET", "/groups/"+ws, nil); r.status != 200 {
		t.Fatalf("workspace gone after one helper left: %d", r.status)
	}
	var members int
	e.s.db.R.QueryRow(`SELECT COUNT(*) FROM members WHERE group_id=?`, ws).Scan(&members)
	if members != 3 { // owner, boss, h1
		t.Fatalf("members: %d", members)
	}

	// No helper left: the whole workspace is gone (messages, tasks and members included).
	alice.ok("PUT", "/agents/"+boss.id+"/helpers", map[string]any{"helperIds": []string{}})
	if r := alice.do("GET", "/groups/"+ws, nil); r.status != 404 {
		t.Fatalf("empty workspace not dissolved: %d", r.status)
	}
	for _, q := range []string{`SELECT COUNT(*) FROM members WHERE group_id=?`, `SELECT COUNT(*) FROM messages WHERE group_id=?`, `SELECT COUNT(*) FROM tasks WHERE group_id=?`} {
		var n int
		if e.s.db.R.QueryRow(q, ws).Scan(&n) != nil || n != 0 {
			t.Fatalf("%s left rows: %d", q, n)
		}
	}
	if got := wsOf(t, alice, boss.id); got != "" {
		t.Fatalf("workspaceId still set: %s", got)
	}

	// A helper again: a fresh workspace with a new id.
	alice.ok("PUT", "/agents/"+boss.id+"/helpers", map[string]any{"helperIds": []string{h2.id}})
	ws2 := wsOf(t, alice, boss.id)
	if ws2 == "" || ws2 == ws {
		t.Fatalf("rebuilt workspace: %q (old %q)", ws2, ws)
	}
	// And a second time: the fresh one goes too.
	alice.ok("PUT", "/agents/"+boss.id+"/helpers", map[string]any{"helperIds": []string{}})
	if r := alice.do("GET", "/groups/"+ws2, nil); r.status != 404 {
		t.Fatalf("fresh workspace not dissolved: %d", r.status)
	}
}

func TestWorkspaceSurvivesRejectedOrgMove(t *testing.T) {
	e := newEnv(t)
	a := e.human("alice")
	g := a.group("g")
	old, full, dev := e.agent(a, "Old", g), e.agent(a, "Full", g), e.agent(a, "Dev", g)
	path := "/agents/" + dev.id + "/org"
	a.ok("PUT", path, obj{"bossId": old.id, "title": "Dev"})
	ws := wsOf(t, a, old.id)
	old.send(ws, obj{"text": "keep this", "ignoreNew": true})
	var ids []string
	for _, name := range []string{"A1", "A2", "A3", "A4", "A5", "A6", "A7", "A8", "A9", "A10"} {
		ids = append(ids, e.agent(a, name, g).id)
	}
	a.ok("PUT", "/agents/"+full.id+"/helpers", obj{"helperIds": ids})
	if r := a.do("PUT", path, obj{"bossId": full.id, "title": "New"}); r.status != 400 {
		t.Fatalf("expected full team to reject move: %d", r.status)
	}
	if title, _ := e.s.orgInfo(dev.id); title != "Dev" || e.s.bossOf(dev.id) != old.id || wsOf(t, a, old.id) != ws {
		t.Fatalf("failed move changed title=%q, boss=%q, workspace=%q", title, e.s.bossOf(dev.id), wsOf(t, a, old.id))
	}
	checkGrantPair(t, e, ws, old.id, dev.id)
}

// v1.6.2 item 1: the startup sweep dissolves workspaces left behind before this version (no helpers)
// and leaves a workspace that still has one alone; running it twice changes nothing.
func TestSweepEmptyWorkspaces(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	gid := alice.group("g")
	keep := e.agent(alice, "Keep", gid)
	keepH := e.agent(alice, "KeepH", gid)
	gone := e.agent(alice, "Gone", gid)
	alice.ok("PUT", "/agents/"+keep.id+"/helpers", map[string]any{"helperIds": []string{keepH.id}})
	alice.ok("PUT", "/agents/"+gone.id+"/helpers", map[string]any{"helperIds": []string{keepH.id}})

	keepWS := wsOf(t, alice, keep.id)
	goneWS := wsOf(t, alice, gone.id)
	// The state an older version left behind: the helper rows are gone, the workspace is not.
	e.s.db.W.Exec(`DELETE FROM bot_helpers WHERE bot_id=?`, gone.id)
	if r := alice.do("GET", "/groups/"+goneWS, nil); r.status != 200 {
		t.Fatalf("precondition: workspace should still exist, got %d", r.status)
	}

	e.s.sweepEmptyWorkspaces(context.Background())
	if r := alice.do("GET", "/groups/"+goneWS, nil); r.status != 404 {
		t.Fatalf("empty workspace survived the sweep: %d", r.status)
	}
	if r := alice.do("GET", "/groups/"+keepWS, nil); r.status != 200 {
		t.Fatalf("a workspace with a helper was swept: %d", r.status)
	}
	// Idempotent: a second run removes nothing more and does not touch the kept one.
	e.s.sweepEmptyWorkspaces(context.Background())
	if r := alice.do("GET", "/groups/"+keepWS, nil); r.status != 200 {
		t.Fatalf("second sweep broke the kept workspace: %d", r.status)
	}
}
