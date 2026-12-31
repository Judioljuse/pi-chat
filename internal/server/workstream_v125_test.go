package server

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestV125WorkstreamsAndReadOnlyToolsAndSameOwnerPeer(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	other := e.human("other")
	g1 := owner.group("neon-ws")
	g2 := owner.group("cmd-ws")
	a1 := e.agent(owner, "Neon", g1)
	a2 := e.agent(owner, "Lead", g2)
	owner.ok("POST", "/groups/"+g1+"/members", obj{"agentId": a2.id})
	owner.ok("POST", "/groups/"+g2+"/members", obj{"agentId": a1.id})

	// Create cross-workspace tasks.
	t1 := taskOf(owner.ok("POST", "/groups/"+g1+"/tasks", obj{"title": "主线统筹", "assigneeId": a2.id, "dependsOn": []string{}}))["id"].(string)
	t2 := taskOf(owner.ok("POST", "/groups/"+g2+"/tasks", obj{"title": "阶段二独立复算", "assigneeId": a2.id, "dependsOn": []string{}}))["id"].(string)

	// Create workstream and attach both cross-group tasks.
	ws := owner.ok("POST", "/workstreams", obj{"title": "多因子与 LightGBM 主线", "summary": "跨群长期研究", "taskIds": []string{t1, t2}})["workstream"].(map[string]any)
	wsID := ws["id"].(string)
	if !strings.HasPrefix(wsID, "ws_") {
		t.Fatalf("expected ws_ prefix, got %q", wsID)
	}

	// Cross-owner must not see or modify this workstream.
	otherList := other.ok("GET", "/workstreams", nil)["workstreams"].([]any)
	if len(otherList) != 0 {
		t.Fatalf("other owner must not see workstream: %v", otherList)
	}
	if res := other.do("PATCH", "/workstreams/"+wsID, obj{"title": "hijack"}); res.status != 403 {
		t.Fatalf("expected 403 on cross-owner patch, got %d", res.status)
	}

	// work-overview includes workstreams and each task's workstreamId.
	ov := owner.ok("GET", "/work-overview", nil)
	wsArr := ov["workstreams"].([]any)
	if len(wsArr) != 1 || wsArr[0].(map[string]any)["id"] != wsID {
		t.Fatalf("unexpected workstreams in work-overview: %v", wsArr)
	}
	found := 0
	for _, raw := range ov["tasks"].([]any) {
		tk := raw.(map[string]any)
		if (tk["id"] == t1 || tk["id"] == t2) && tk["workstreamId"] == wsID {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("expected both tasks tagged with workstreamId=%s, found %d", wsID, found)
	}

	// Verify delegate MCP schema exposes parentTaskId and workstreamId.
	cmdTok := runToken(t, e, a1, g1, "project")
	_, listOut := mcpPost(t, e, cmdTok.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	var delProps map[string]any
	for _, raw := range listOut["result"].(map[string]any)["tools"].([]any) {
		tl := raw.(map[string]any)
		if tl["name"] == "delegate" {
			delProps = tl["inputSchema"].(map[string]any)["properties"].(map[string]any)
		}
	}
	if delProps["parentTaskId"] == nil || delProps["workstreamId"] == nil {
		t.Fatalf("delegate schema missing parentTaskId or workstreamId: %v", delProps)
	}

	// Verify task_update accepts workstreamId & parentTaskId.
	t3 := taskOf(owner.ok("POST", "/groups/"+g2+"/tasks", obj{"title": "后期补充实验", "assigneeId": a2.id, "dependsOn": []string{}}))["id"].(string)
	owner.ok("PATCH", "/tasks/"+t3, obj{"workstreamId": wsID, "parentTaskId": t1})
	var gotWS, gotParent string
	if err := e.s.db.R.QueryRow(`SELECT workstream_id, coalesce(parent_task_id,'') FROM tasks WHERE id=?`, t3).Scan(&gotWS, &gotParent); err != nil {
		t.Fatal(err)
	}
	if gotWS != wsID || gotParent != t1 {
		t.Fatalf("expected ws=%s parent=%s, got ws=%s parent=%s", wsID, t1, gotWS, gotParent)
	}

	// Verify read-only tools (memory_list, team_report, workstream) are visible on restricted runs
	// while write tools stay hidden and workstream(create) is rejected.
	rTok := runToken(t, e, a2, g2, "restricted")
	rNames := toolNames(t, e, rTok.token)
	for _, want := range []string{"task_list", "memory_list", "team_report", "workstream"} {
		if !has(rNames, want) {
			t.Fatalf("expected read-only tool %s on restricted run, got %v", want, rNames)
		}
	}
	for _, banned := range []string{"memory_write", "memory_forget", "task_add", "task_update", "delegate", "send_message"} {
		if has(rNames, banned) {
			t.Fatalf("write tool %s must remain hidden on restricted run: %v", banned, rNames)
		}
	}
	if txt, isErr := botTool(t, e, rTok.token, "workstream", obj{"action": "list"}); isErr || !strings.Contains(txt, wsID) {
		t.Fatalf("restricted workstream(list) failed: err=%v txt=%s", isErr, txt)
	}
	if _, isErr := botTool(t, e, rTok.token, "workstream", obj{"action": "create", "title": "blocked"}); !isErr {
		t.Fatalf("restricted workstream(create) must fail")
	}

	// Verify sameOwnerPeer flag on POST /run-tokens when a same-owner peer agent triggers a restricted wake.
	seq := int64(a1.send(g2, obj{"text": "@Lead 帮我看一下口径", "mentions": []string{a2.id}, "ignoreNew": true})["message"].(obj)["seq"].(float64))
	rt := a2.ok("POST", "/run-tokens", obj{"groupId": g2, "fromSeq": seq, "untilSeq": seq})
	if rt["tier"] != "restricted" || rt["sameOwnerPeer"] != true {
		t.Fatalf("expected restricted with sameOwnerPeer=true for peer agent wake, got %v", rt)
	}
	// External human without grant must NOT get sameOwnerPeer.
	owner.ok("POST", "/groups/"+g2+"/members", obj{"userId": other.id})
	oseq := int64(other.send(g2, obj{"text": "@Lead external ping", "mentions": []string{a2.id}, "ignoreNew": true})["message"].(obj)["seq"].(float64))
	ort := a2.ok("POST", "/run-tokens", obj{"groupId": g2, "fromSeq": oseq, "untilSeq": oseq})
	if ort["sameOwnerPeer"] == true {
		t.Fatalf("external human must NOT get sameOwnerPeer: %v", ort)
	}
}

func TestV125MultiRoundSwarmBranch(t *testing.T) {
	l, _, req, tok, _ := startManagedStep(t, nil)
	// Round 1 branch + atomic acceptance.
	txt1, bad := botTool(t, l.env, tok, "swarm", req)
	if bad {
		t.Fatalf("phase 1 branch failed: %s", txt1)
	}
	var got1 struct{ Run swarmRun }
	if err := json.Unmarshal([]byte(txt1), &got1); err != nil || got1.Run.ID == "" {
		t.Fatalf("phase 1 parse failed: %v %s", err, txt1)
	}
	child1 := got1.Run.ID

	// Re-branching while child1 is still running returns child1 (no duplicate).
	cur := l.current()
	req["accept"] = false
	req["revision"] = cur.Revision
	req["goal"] = "Phase 1 duplicate attempt"
	txtDup, bad := botTool(t, l.env, tok, "swarm", req)
	if bad {
		t.Fatalf("dup branch returned error instead of existing child: %s", txtDup)
	}
	var gotDup struct{ Run swarmRun }
	if err := json.Unmarshal([]byte(txtDup), &gotDup); err != nil || gotDup.Run.ID != child1 {
		t.Fatalf("expected active branch dedup to return %s, got %s", child1, txtDup)
	}

	// Mark child1 completed -> Phase 2 branch on the same parent step must succeed!
	if err := l.s.tx(func(tx *sql.Tx, after *[]func()) error {
		c, err := swarmLoad(tx, child1)
		if err != nil {
			return err
		}
		c.State = "completed"
		return l.s.swarmSave(tx, after, c)
	}); err != nil {
		t.Fatal(err)
	}
	cur = l.current()
	req["revision"] = cur.Revision
	req["goal"] = "Phase 2 controlled experiment"
	txt2, bad := botTool(t, l.env, tok, "swarm", req)
	if bad {
		t.Fatalf("phase 2 branch failed after child1 completed: %s", txt2)
	}
	var got2 struct{ Run swarmRun }
	if err := json.Unmarshal([]byte(txt2), &got2); err != nil || got2.Run.ID == "" || got2.Run.ID == child1 {
		t.Fatalf("expected new child2 distinct from %s, got %s", child1, txt2)
	}
	child2 := got2.Run.ID
	v := l.current().step("A")
	if v.Child != child2 || len(v.Children) != 2 || !slices.Contains(v.Children, child1) || !slices.Contains(v.Children, child2) {
		t.Fatalf("expected Child=%s and Children=[%s,%s], got Child=%s Children=%v", child2, child1, child2, v.Child, v.Children)
	}
}
