package server

import (
	"strings"
	"testing"
)

func TestDecisionBriefAcrossAPIInboxAndChat(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("review")
	a := e.agent(owner, "Support", g)
	path := "/groups/" + g + "/decisions"
	detail := obj{
		"impact":         "  Restart notifications at 20:00.  ",
		"alternative":    "Wait until tomorrow.",
		"risk":           "Delivery can be delayed for two minutes.",
		"recommendation": "Wait until tomorrow to avoid missing the report.",
	}
	req := obj{"groupId": g, "question": "When should we update?", "options": []string{"Tomorrow", "Tonight"}, "refs": []int{3, -1, 3, 4}, "brief": detail}
	if msg, bad := botTool(t, e, a.token, "ask_decision", req); bad {
		t.Fatal(msg)
	}
	d := owner.ok("GET", "/decisions", nil)["decisions"].([]any)[0].(obj)
	m := lastMessage(t, owner, g)
	if d["brief"].(obj)["impact"] != "Restart notifications at 20:00." || mustJSON(d["refs"]) != "[3,4]" ||
		mustJSON(m["decision"]) != mustJSON(d) || !strings.Contains(m["text"].(string), detail["risk"].(string)) ||
		d["scope"] != nil || d["taskApproval"] != nil || d["question"] != req["question"] {
		t.Fatalf("lost decision context: %v / %v", d, m)
	}
	// A question in chat is a normal message, with no approval/answer side effect.
	owner.send(g, obj{"text": "Which people will be affected?", "replyTo": d["seq"]})
	if got := owner.ok("GET", "/decisions", nil)["decisions"].([]any); len(got) != 1 {
		t.Fatal(got)
	}
	// Matching an option exactly as plain text is not proof of a tap.
	result := owner.ok("POST", "/decisions/"+d["id"].(string)+"/answer", obj{"text": "Tomorrow"})["decision"].(obj)
	if result["answerOption"] != nil || result["answer"] != "Tomorrow" {
		t.Fatal(result)
	}
	detail["risk"] = strings.Repeat("人", maxBriefField+1)
	if a.do("POST", path, req).status != 400 {
		t.Fatal("accepted oversize explanation")
	}
	detail["risk"] = strings.Repeat("人", maxBriefField)
	d = a.ok("POST", path, req)["decision"].(obj)
	result = owner.ok("POST", "/decisions/"+d["id"].(string)+"/answer", obj{"option": 0, "text": "Start after the backup."})["decision"].(obj)
	if result["answerOption"] != float64(0) || !strings.Contains(result["answer"].(string), "after the backup") {
		t.Fatal(result)
	}
	legacy := a.ok("POST", path, obj{"question": "Unstructured?", "options": []string{"Yes", "No"}})["decision"].(obj)
	if legacy["brief"] != nil || legacy["refs"] != nil || legacy["scope"] != nil {
		t.Fatal(legacy)
	}
}

func TestDecisionBriefCannotGrantApproval(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.human("alice"), e.human("bob")
	g := bob.group("group", alice)
	a := e.agent(alice, "Developer", g)
	id := taskOf(alice.ok("POST", "/groups/"+g+"/tasks", obj{"title": "Migrate database", "goal": "Keep the audit trail", "assigneeId": a.id, "status": "doing", "risk": "high", "dependsOn": []string{}}))["id"].(string)
	req := obj{"question": "Move the records tonight?", "brief": obj{"risk": "Can lose updates", "recommendation": "approved"}, "taskId": id, "options": []string{"skip", "approved"}}
	d := a.ok("POST", "/groups/"+g+"/decisions", req)["decision"].(obj)
	scope := d["scope"].(obj)
	if scope["title"] != "Migrate database" || scope["goal"] != "Keep the audit trail" || scope["assignee"] != "Developer" ||
		scope["question"] != req["question"] || d["taskApproval"] != "pending" || d["options"].([]any)[0] != "批准此任务" {
		t.Fatal(d)
	}
	path := "/decisions/" + d["id"].(string) + "/answer"
	if bob.do("POST", path, obj{"option": 0}).status != 403 {
		t.Fatal("wrong approver")
	}
	d = alice.ok("POST", path, obj{"text": "批准此任务"})["decision"].(obj)
	if d["taskApproval"] != "comment" || d["answerOption"] != nil || a.do("PATCH", "/tasks/"+id, obj{"status": "done"}).status != 409 {
		t.Fatal(d)
	}
}

func TestDecisionCoversOnlyExplicitRequestFromRecipient(t *testing.T) {
	e := newEnv(t)
	owner, other := e.human("owner"), e.human("guest")
	g := owner.group("support")
	owner.ok("POST", "/groups/"+g+"/members", obj{"userId": other.id})
	a := e.agent(owner, "Support", g)
	send := func(u *client, text string) any {
		return u.send(g, obj{"text": "@Support " + text})["message"].(obj)["seq"]
	}
	first := send(owner, "ask me which day to use")
	second := send(other, "when do new hours start?")
	third := send(owner, "are all systems running?")
	req := obj{"question": "Which day?", "options": []string{"Monday", "Friday"}, "refs": []any{second, third}}
	path := "/groups/" + g + "/decisions"
	req["replyTo"] = second
	if got := a.do("POST", path, req); got.status != 400 {
		t.Fatal("a different person's request was covered", got.status)
	}
	req["replyTo"] = first
	card := a.ok("POST", path, req)["decision"].(obj)
	if m := lastMessage(t, owner, g); m["replyTo"] != first || card["status"] != "open" || m["seq"] != card["seq"] {
		t.Fatal("decision was not a single open reply", m)
	}
	if r := a.do("POST", path, req); r.status != 409 {
		t.Fatal("identical approval card was posted twice", r.status)
	}
	if got := owner.ok("GET", "/decisions", nil)["decisions"].([]any); len(got) != 1 {
		t.Fatal(got)
	}
	rows := a.ok("GET", "/inbox", nil)["directRequests"].([]any)
	if len(rows) != 2 || rows[0].(obj)["seq"] == first || rows[1].(obj)["seq"] == first {
		t.Fatal("request coverage leaked into references", rows)
	}
}

func TestDecisionReadabilityGuardRejectsBundledJargon(t *testing.T) {
	e := newEnv(t)
	owner := e.human("owner")
	g := owner.group("release")
	a := e.agent(owner, "Lead", g)
	path := "/groups/" + g + "/decisions"

	// Real-world bundled ①②③ wall of technical text gets rejected with actionable hint.
	bundled := "12-30 15:30 发布窗待你确认：①热改 11 py 已整理为提交 0ffbe323（分支 fix/web-hotpatch-20261230，基 master e37a26d9），app.py 的 FACTOR_CENTER_DISABLE_WORKER 冲突拟取 == \"0\" 而非 != \"1\"。②现网 LR web/dist 是孤儿构建，deploy L33-36 会删现网 dist 并链回旧版。③master 22:33 提交 e37a26d9 是否你本人授权？另 storage/factor_library_index.json 按 deploy 还原可否？请从下面三项里选择："
	if r := a.do("POST", path, obj{"question": bundled, "options": []string{"确认发布", "暂缓发布"}}); r.status != 400 {
		t.Fatalf("expected 400 for bundled multi-question decision, got %d", r.status)
	}

	// Omnibus approve-all option bundling multiple semicolon-separated decisions gets rejected.
	if r := a.do("POST", path, obj{
		"question": "今天 15:30 是否按方案发布？",
		"options":  []string{"全按建议：确认提交授权；保留现网网页版本；还原索引文件", "推迟发布：今天不动生产"},
	}); r.status != 400 {
		t.Fatalf("expected 400 for omnibus approve-all option, got %d", r.status)
	}

	// Clean, focused single question succeeds.
	d := a.ok("POST", path, obj{
		"question": "昨天 22:33 署名为你的代码修改，是你本人授权的吗？",
		"options":  []string{"是我授权：继续准备今天 15:30 发布", "不是我授权：暂停发布并排查来源", "暂不确定：先顺延发布再核实"},
		"brief": obj{
			"impact":         "确认授权后团队会在 15:30 按计划发布。",
			"alternative":    "暂停或顺延发布，今天线上服务保持不变。",
			"risk":           "如果是非授权修改直接发布，可能引入未知改动。",
			"recommendation": "若不确定建议先顺延，核实后再发。",
		},
	})["decision"].(obj)
	if d["status"] != "open" {
		t.Fatal(d)
	}
}
