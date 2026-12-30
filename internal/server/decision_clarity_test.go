package server

import (
	"strings"
	"testing"
)

func TestDecisionClarityBoundaries(t *testing.T) {
	for _, tc := range []struct {
		q       string
		options []string
		brief   *decisionBrief
		want    string
	}{
		{"明天能发货吗？", []string{"全部发货", "只发已验收的订单"}, nil, ""},
		{"昨天的采购单是你本人授权的吗？", []string{"是我授权的", "不是我授权的", "暂不确定，先核实"}, nil, ""},
		{"是否现在恢复网站？", []string{"全按建议：恢复并清空缓存", "暂缓"}, nil, "combined"},
		{"订单 20261230 和 20261231 合计 1000000 元，是否延期付款？", nil, nil, ""},
		{"Can I release revision 82dd012 after the smoke test?", nil, nil, ""},
		{"付款资料是你本人授权的吗？", []string{"确认并付款", "不知道"}, nil, "authority"},
		{"更改收款账户是您本人授权的吗？", []string{"是，现在付款", "否，冻结付款", "还不确定"}, nil, "authority"},
		{"昨天改送货地址，你批准过吗？", []string{"是我批准的，继续发货", "先检查"}, nil, "authority"},
		{"Did you authorize the new account?", []string{"Yes, pay now", "No", "Check first"}, nil, "authority"},
		{"昨天换了收款账户，是您批准的吗？", []string{"我批准过", "我没批准", "待核实"}, &decisionBrief{Impact: "确认后马上转账。"}, "authority"},
		{"昨天换了收款账户，是您批准的吗？", []string{"是，仍不付款", "否，暂停付款", "还不确定"}, &decisionBrief{Impact: "只核实来源，不付款。"}, ""},
		{"Did you approve the new account?", []string{"Yes, do not pay", "No", "Check first"}, nil, ""},
		{"更改账号是您授权的吗？", []string{"不同意转账", "请先核对"}, nil, ""},
		{"Did you approve this transfer? Can we now pay the balance?", nil, nil, "authority"},
		{"是否今晚升级？", nil, &decisionBrief{Impact: "jobs.py LOAD_FROM_DB == 1"}, "technical"},
		{"请确认" + strings.Repeat("历史细节", 40), nil, nil, "long"},
	} {
		if got := decisionClarity(tc.q, tc.options, tc.brief); got != tc.want {
			t.Errorf("%q got %q, want %q", tc.q, got, tc.want)
		}
	}
}

func TestDecisionClarityRewriteAndLegacy(t *testing.T) {
	e := newEnv(t)
	owner := e.human("reader")
	g := owner.group("ops")
	a := e.agent(owner, "maintainer", g)
	path := "/groups/" + g + "/decisions"
	q := "下午发布，未确认即顺延。① main.py 默认 USE_CACHE == 1。② 站点可能回退。③ 这次提交是否你本人授权？是否同时发布？"
	opts := []string{"全按建议：确认授权并发布", "暂停核实"}
	bad := obj{"question": q, "options": opts, "brief": obj{"impact": "下午更新网站。"}}
	if res := a.do("POST", path, bad); res.status != 400 {
		t.Fatal(res.status)
	}
	if ds := owner.ok("GET", "/decisions", nil)["decisions"].([]any); len(ds) != 0 {
		t.Fatal("posted a rejected request")
	}
	// A new, single question still works and does not generate any inferred approval.
	clean := obj{"question": "昨天更改收款账户，是你本人授权的吗？", "options": []string{"我授权过", "不是我授权的", "暂不确定，先核实"}}
	d := a.ok("POST", path, clean)["decision"].(obj)
	if d["clarity"] != nil || d["status"] != "open" {
		t.Fatal(d)
	}
	if _, err := e.s.db.W.Exec("UPDATE decisions SET question=?,options=? WHERE id=?", q, mustJSON(opts), d["id"]); err != nil {
		t.Fatal(err)
	}
	card := owner.ok("GET", "/decisions", nil)["decisions"].([]any)[0].(obj)
	if card["clarity"] != "authority" || card["question"] != q || card["options"].([]any)[0] != opts[0] || card["answer"] != nil {
		t.Fatal(card)
	}
}

func TestDecisionOriginCheckCannotUseFixedApproval(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("payments")
	b := e.agent(a, "Accountant", g)
	task := taskOf(a.ok("POST", "/groups/"+g+"/tasks", obj{"title": "Pay the invoice", "assigneeId": b.id, "status": "doing", "risk": "high", "dependsOn": []string{}}))
	path := "/groups/" + g + "/decisions"
	request := obj{"question": "Did you approve the earlier account change?", "options": []string{"Yes", "No", "Check first"}, "taskId": task["id"]}
	if response := b.do("POST", path, request); response.status != 400 {
		t.Fatal("offered a task approval for an identity check", response.status)
	}
	delete(request, "taskId")
	d := b.ok("POST", path, request)["decision"].(obj)
	if d["taskApproval"] != nil || len(d["options"].([]any)) != 3 {
		t.Fatal(d)
	}
	a.ok("POST", "/decisions/"+d["id"].(string)+"/answer", obj{"option": 0})
	if res := b.do("PATCH", "/tasks/"+task["id"].(string), obj{"status": "done"}); res.status != 409 {
		t.Fatal("a past fact became new permission", res.status)
	}

	// Existing task approvals may include this phrasing. Preserve the
	// actual fixed options and put the warning before the controls.
	request["taskId"] = task["id"]
	request["question"] = "May we pay this invoice?"
	stored := b.ok("POST", path, request)["decision"].(obj)
	if _, err := e.s.db.W.Exec(`UPDATE decisions SET details=json_set(details,'$.scope.question',?) WHERE id=?`, "Did you approve the earlier account change?", stored["id"]); err != nil {
		t.Fatal(err)
	}
	card := a.ok("GET", "/decisions", nil)["decisions"].([]any)[0].(obj)
	if card["clarity"] != "authority" || card["taskApproval"] != "pending" || card["answer"] != nil {
		t.Fatal(card)
	}
}
