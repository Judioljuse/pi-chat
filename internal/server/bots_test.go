package server

import (
	"strings"
	"testing"
	"time"
)

// botTool runs an MCP tool and returns its text (and whether it was an error).
func botTool(t *testing.T, e *env, tok, name string, args map[string]any) (string, bool) {
	t.Helper()
	_, out := mcpPost(t, e, tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s: %v", name, out)
	}
	txt := res["content"].([]any)[0].(map[string]any)["text"].(string)
	return txt, res["isError"] == true
}

// commanderRun returns a run token for agent in gid, issued for its latest wake there.
func commanderRun(t *testing.T, e *env, ag *client, gid string) string {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	var wid string
	e.s.db.R.QueryRow(`SELECT id FROM wakes WHERE agent_id=? AND group_id=? ORDER BY created_at DESC LIMIT 1`, ag.id, gid).Scan(&wid)
	rt := ag.ok("POST", "/run-tokens", map[string]any{"groupId": gid, "wakeId": wid})
	if rt["commander"] != true {
		t.Fatalf("not a commander run: %v", rt)
	}
	return rt["token"].(string)
}

func TestSoulAndMemories(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("g", bob)
	bot := e.agent(alice, "Bot", gid)
	if r := alice.do("PATCH", "/agents/"+bot.id, map[string]any{"soul": strings.Repeat("x", maxSoulChars+1)}); r.status != 400 {
		t.Fatalf("long soul: %d", r.status)
	}
	alice.ok("PATCH", "/agents/"+bot.id, map[string]any{"soul": "你是量化研究主管，先想清楚再派活。"})
	alice.ok("POST", "/agents/"+bot.id+"/memories", map[string]any{"content": "owner 不喜欢长消息"})
	me := bot.ok("GET", "/me", nil)
	if me["soul"] != "你是量化研究主管，先想清楚再派活。" || len(me["memories"].([]any)) != 1 {
		t.Fatalf("me: %v", me)
	}
	// The agent writes and forgets its own memories through MCP; a restricted run can't.
	alice.send(gid, map[string]any{"text": "@Bot 记住：周一停机维护"})
	rt := commanderRun(t, e, bot, gid)
	txt, isErr := botTool(t, e, rt, "memory_write", map[string]any{"content": "周一停机维护"})
	if isErr || !strings.Contains(txt, "已记下") {
		t.Fatalf("write: %s", txt)
	}
	list, _ := botTool(t, e, rt, "memory_list", map[string]any{"query": "周一"})
	if !strings.Contains(list, "周一停机维护") || strings.Contains(list, "长消息") {
		t.Fatalf("list: %s", list)
	}
	id := strings.Fields(strings.SplitN(list, "\n", 2)[1])[0]
	if _, isErr := botTool(t, e, rt, "memory_forget", map[string]any{"memoryId": id}); isErr {
		t.Fatal("forget failed")
	}
	bot.ok("POST", "/groups/"+gid+"/read", map[string]any{"seq": 1000}) // alice's @ handled
	bob.send(gid, map[string]any{"text": "@Bot 帮我记一下密码"})
	time.Sleep(150 * time.Millisecond)
	rr := bot.ok("POST", "/run-tokens", map[string]any{"groupId": gid})
	if rr["tier"] != "restricted" {
		t.Fatalf("bob's run: %v", rr)
	}
	if names := toolNames(t, e, rr["token"].(string)); has(names, "memory_write") || has(names, "delegate") {
		t.Fatalf("restricted run sees bot tools: %v", names)
	}
	// The owner manages memories on the web; bob can't see them.
	ms := alice.ok("GET", "/agents/"+bot.id+"/memories", nil)["memories"].([]any)
	if len(ms) != 1 {
		t.Fatalf("memories: %v", ms)
	}
	mid := ms[0].(map[string]any)["id"].(string)
	if r := bob.do("DELETE", "/memories/"+mid, nil); r.status != 404 {
		t.Fatalf("bob deletes: %d", r.status)
	}
	alice.ok("PATCH", "/memories/"+mid, map[string]any{"content": "owner 喜欢短消息"})
	alice.ok("DELETE", "/memories/"+mid, nil)
	if r := bob.do("GET", "/agents/"+bot.id+"/memories", nil); r.status != 404 {
		t.Fatalf("bob lists: %d", r.status)
	}
}

func TestBotDelegation(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	gid := alice.group("stock", bob)
	bot := e.agent(alice, "Boss", gid)
	h1 := e.agent(alice, "Worker", "")
	other := e.agent(bob, "Bobs", "")

	if r := alice.do("PUT", "/agents/"+bot.id+"/helpers", map[string]any{"helperIds": []string{other.id}}); r.status != 400 {
		t.Fatalf("someone else's agent: %d", r.status)
	}
	if r := alice.do("PUT", "/agents/"+bot.id+"/helpers", map[string]any{"helperIds": []string{bot.id}}); r.status != 400 {
		t.Fatalf("self: %d", r.status)
	}
	ag := alice.ok("PUT", "/agents/"+bot.id+"/helpers", map[string]any{"helperIds": []string{h1.id}})["agent"].(map[string]any)
	ws := ag["workspaceId"].(string)
	if ws == "" || len(ag["helpers"].([]any)) != 1 {
		t.Fatalf("helpers: %v", ag)
	}
	if r := alice.do("PUT", "/agents/"+h1.id+"/helpers", map[string]any{"helperIds": []string{bot.id}}); r.status != 400 {
		t.Fatalf("mutual helpers: %d", r.status)
	}
	// The helper is in the workspace, not in the stock group; bob sees neither the workspace nor the helper.
	g := alice.ok("GET", "/groups/"+ws, nil)["group"].(map[string]any)
	if g["workOf"] != bot.id || len(g["members"].([]any)) != 3 {
		t.Fatalf("workspace: %v", g)
	}
	if r := bob.do("GET", "/groups/"+ws, nil); r.status != 404 && r.status != 403 {
		t.Fatalf("bob sees the workspace: %d", r.status)
	}

	// the owner asks the bot in the group; the bot delegates.
	alice.send(gid, map[string]any{"text": "@Boss 跑一下回测"})
	rt := commanderRun(t, e, bot, gid)
	txt, isErr := botTool(t, e, rt, "delegate", map[string]any{"helper": "Worker", "task": "跑 2018-2024 的回测，交付 csv 路径", "sourceSeq": 3})
	if isErr || !strings.Contains(txt, "已派给 @Worker") {
		t.Fatalf("delegate: %s", txt)
	}
	last := lastMessage(t, alice, ws)
	if last["author"].(map[string]any)["id"] != bot.id || strs(last["mentions"])[0] != h1.id || !strings.Contains(last["text"].(string), "「stock」") {
		t.Fatalf("delegation message: %v", last)
	}
	if n := len(lastMessages(t, alice, gid, 10)); n == 0 {
		t.Fatal("no group messages")
	}
	for _, m := range lastMessages(t, alice, gid, 10) {
		if strings.Contains(m["text"].(string), "跑 2018-2024") {
			t.Fatal("delegation leaked into the group")
		}
	}
	ts := alice.ok("GET", "/groups/"+ws+"/tasks?status=all", nil)["tasks"].([]any)
	if len(ts) != 1 || ts[0].(map[string]any)["status"] != "todo" || ts[0].(map[string]any)["assignee"].(map[string]any)["id"] != h1.id {
		t.Fatalf("task: %v", ts)
	}
	// The helper is woken as a commander (the bot may command it there) and delivers with a plain reply.
	hrt := commanderRun(t, e, h1, ws)
	hc := &client{e: e, hc: h1.hc, token: hrt, id: h1.id}
	r := hc.send(ws, map[string]any{"text": "做完了，结果在 /tmp/bt.csv", "replyTo": last["seq"], "ignoreNew": true})
	if len(r["woken"].([]any)) != 1 || r["woken"].([]any)[0] != bot.id {
		t.Fatalf("delivery didn't wake the bot: %v", r)
	}
	// The bot (woken as commander in the workspace) reports back to the stock group.
	brt := commanderRun(t, e, bot, ws)
	txt, isErr = botTool(t, e, brt, "send_message", map[string]any{"groupId": gid, "text": "回测做完了，结果在 /tmp/bt.csv", "replyTo": 3})
	if isErr {
		t.Fatalf("send_message: %s", txt)
	}
	if lm := lastMessage(t, alice, gid); lm["author"].(map[string]any)["id"] != bot.id || lm["replyTo"].(float64) != 3 {
		t.Fatalf("report: %v", lm)
	}
	// A helper's delegate fails (it has no helpers); removing the helper takes it out of the workspace.
	if _, isErr := botTool(t, e, hrt, "delegate", map[string]any{"helper": "Boss", "task": "x"}); !isErr {
		t.Fatal("helper could delegate")
	}
	// Summaries mark the workspace so the sidebar can keep it apart.
	found := false
	for _, x := range alice.ok("GET", "/groups", nil)["groups"].([]any) {
		if s := x.(map[string]any); s["id"] == ws && s["workOf"] == bot.id {
			found = true
		}
	}
	if !found {
		t.Fatal("workspace not marked in /groups")
	}
	// v1.6.2: the last helper leaving dissolves the whole workspace (see also
	// TestWorkspaceDissolvedWithLastHelper).
	alice.ok("PUT", "/agents/"+bot.id+"/helpers", map[string]any{"helperIds": []string{}})
	if r := alice.do("GET", "/groups/"+ws, nil); r.status != 404 {
		t.Fatalf("workspace without helpers: %d", r.status)
	}
}

func lastMessages(t *testing.T, h *client, gid string, n int) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, x := range h.ok("GET", "/groups/"+gid+"/messages?before=100000&limit=50", nil)["messages"].([]any) {
		out = append(out, x.(map[string]any))
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

func TestReportedModels(t *testing.T) {
	e := newEnv(t)
	alice := e.human("alice")
	a1 := e.agent(alice, "A1", "")
	a1.ok("PUT", "/me/runtime", map[string]any{"state": "idle", "models": []string{"custom-model-1", "opus", "opus", "bad model;", ""}})
	ag := alice.ok("GET", "/agents", nil)["agents"].([]any)[0].(map[string]any)
	if m := strs(ag["models"]); len(m) != 2 || m[0] != "custom-model-1" || m[1] != "opus" {
		t.Fatalf("models: %v", ag["models"])
	}
	// Omitting models keeps the stored list.
	a1.ok("PUT", "/me/runtime", map[string]any{"state": "running"})
	if m := strs(alice.ok("GET", "/agents", nil)["agents"].([]any)[0].(map[string]any)["models"]); len(m) != 2 {
		t.Fatalf("kept: %v", m)
	}
}
