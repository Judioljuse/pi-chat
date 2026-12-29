package server

import (
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestHistoryCrossBatchRanking(t *testing.T) {
	rows := []taskRow{
		{ID: "order", Title: "【门店·发货】发货单回填 R246"},
		{ID: "wrong", Title: "【门店·发货】发货单回填 R247"},
		{ID: "other", Title: "【门店·发货】整理培训记录"},
		{ID: "right", Title: "R246 门店盘点", Status: "done"},
		{ID: "ref", Title: "审批回执", BlockedBy: "t_abcdefgh"},
		{ID: "t_abcdefgh", Title: "Mail the permit"},
		{ID: "review", Title: "Editorial review", taskDependencies: taskDependencies{ReviewOf: "t_abcdefgh"}},
		{ID: "rework", Title: "Correct translation", taskDependencies: taskDependencies{ReworkOf: "t_abcdefgh"}},
		{ID: "invoice", Title: "Invoice breakdown", DeliverySeq: 4},
		{ID: "audit", Title: "季度审计", SourceSeq: sql.NullInt64{Int64: 4, Valid: true}},
		{ID: "sign", Title: "Conformité réseau – attestation"},
		{ID: "net", Title: "Conformité réseau – vérification"},
		{ID: "q1", Title: "Supplier rebate 2026 Q1"},
		{ID: "q2", Title: "Supplier rebate 2026 Q2"},
		{ID: "work", Title: "发票核对", taskDependencies: taskDependencies{DependsOn: []string{"invoice"}}},
	}
	docs := make([]tidyDocument, len(rows))
	for i := range rows {
		docs[i] = tidyDoc(&rows[i], i+1)
	}
	refs := tidyCandidates(docs)
	for pos, want := range map[int]tidyRef{
		1: {4, "identifier"}, 4: {1, "identifier"}, 5: {6, "reference"}, 7: {6, "reviews"}, 8: {6, "revises"},
		10: {9, "usesDelivery"}, 11: {12, "similar"}, 15: {9, "prerequisite"},
	} {
		if !slices.Contains(refs[pos], want) {
			t.Error(pos, refs[pos], want)
		}
	}
	for _, skip := range []int{2, 3, 13, 14} {
		if len(refs[skip]) > 0 {
			t.Error("false match", skip, refs[skip])
		}
	}
	for i := range 500 {
		docs = append(docs, tidyDocument{id: fmt.Sprint("repeated", i), pos: len(docs) + 1, subject: "very common shared title", deps: []string{"invoice"}})
	}
	many := tidyCandidates(docs)
	if !reflect.DeepEqual(many, tidyCandidates(docs)) || len(many[9]) != 3 || len(many[499]) != 1 {
		t.Fatal("unstable or unbounded candidates")
	}
}

func TestHistorySameNamesDifferentScopesAndPeerTopics(t *testing.T) {
	rows := []taskRow{
		{ID: "a", Title: "【ORD-948】确认收款", Progress: "已收到"},
		{ID: "b", Title: "【ORD-949】确认收款"},
		{ID: "c", Title: "Review receipt", BlockedBy: "Awaiting payment on ORD-948"},
		{ID: "d", Title: "2026 research"},
		{ID: "e", Title: "2026 recruiting"},
	}
	var docs []tidyDocument
	for i := range rows {
		docs = append(docs, tidyDoc(&rows[i], i+1))
	}
	refs := tidyCandidates(docs)
	if !reflect.DeepEqual(refs[1], []tidyRef{{3, "identifier"}}) || len(refs[2])+len(refs[4])+len(refs[5]) != 0 {
		t.Fatal(refs)
	}
	x := obj{"peers": []tidyPeer{{Topic: "First"}, {Topic: "Shared"}}}
	y := obj{"peers": []tidyPeer{{Topic: "Second"}, {Topic: "Shared"}}}
	if got := tidyTopics([]obj{x, y}); !slices.Equal(got, []string{"Shared"}) {
		t.Fatal(got)
	}
	if got := tidyTopics([]obj{x, {}}); len(got) > 0 {
		t.Fatal("unrelated prior label", got)
	}
}

func TestHistoryModelCanCorrectTheFallbackWithoutChangingFacts(t *testing.T) {
	// The two statuses are identical. Only the evidence distinguishes them.
	for _, tc := range []struct{ progress, kind string }{
		{"原材料晚到，等供应商下周二补齐。", "prior"},
		{"换小乔跟这一单了，我这边就到这里。", "handoff"},
		{"This desk is staffed for routine observation only.", "watch"},
		{"先搁着，等下季预算。", "deferred"},
		{"已经改用新计划，这张只供查账。", "historical"},
		{"两处都写权限不足，但客户确认实际是发票丢失。", "evidence"},
		{"已转交仓库，但仓库退回，仍需我补合同。", "rework"},
		{"Handed off to a colleague, but the scan was rejected.", "rework"},
	} {
		row := taskRow{Status: "blocked", Progress: tc.progress}
		before := taskDigest(&row)
		s := tidySuggestion{taskReading: taskReading{Title: "Check records", Category: tc.kind}, CategoryQuote: tc.progress}
		if !quietCategory(tc.kind) {
			s.Blocker = tc.progress
			s.BlockerQuote = tc.progress
		}
		r, removed, ok := s.validate(&row, taskExcerpts{})
		if !ok || removed != "" || r.hint(&row) != tc.kind || taskDigest(&row) != before {
			t.Errorf("%s: %+v", tc.progress, r)
		}
		s.Category = "handoff"
		s.Blocker = ""
		s.BlockerQuote = ""
		for _, field := range []string{"decision", "freeze", "swarm", "review"} {
			copy := row
			switch field {
			case "decision":
				copy.DecisionState = "open"
			case "freeze":
				copy.FreezeReason = "old"
			case "swarm":
				copy.SwarmID = "active"
			case "review":
				copy.DeliverySeq = 1
				copy.IndependentReview = true
			}
			if r, _, _ := s.validate(&copy, taskExcerpts{}); r.Category != "" {
				t.Fatal(field, r)
			}
		}
	}
	for _, row := range []taskRow{
		{Status: "blocked", Progress: "已转交仓库，但仓库退回，仍需我补合同。"},
		{Status: "blocked", Progress: "已转交印刷厂，因缺少源文件被退回，仍需我处理。"},
		{Status: "blocked", Progress: "Handed off to intake, but the paperwork was returned."},
		{Status: "blocked", Note: "已转交仓库", Progress: "合同有问题，请补交"},
		{Status: "blocked", Progress: "已转交品牌部", BlockedBy: "未收到清单，客户仍需确认"},
		{Status: "blocked", Progress: "例行值守（非阻塞），今天发现故障"},
		{Status: "blocked", Progress: "本任务已取消，但被退回继续处理"},
	} {
		if quietCategory(row.historyHint()) || row.removalProof() != "" {
			t.Errorf("quieted live work %+v", row)
		}
		for _, kind := range []string{"watch", "handoff", "historical", "deferred"} {
			s := tidySuggestion{taskReading: taskReading{Title: "Test", Category: kind}, CategoryQuote: row.Progress}
			if r, _, _ := s.validate(&row, taskExcerpts{}); quietCategory(r.Category) {
				t.Error("accepted stale suppression", row, r)
			}
		}
	}
}

func TestHistoryPeerEvidenceAndExpiry(t *testing.T) {
	for _, change := range []string{"before claim", "during generation", "before preview", "after apply", "recall", "delete", "nothing"} {
		t.Run(change, func(t *testing.T) {
			e := newEnv(t)
			a, b := e.human("owner"), e.human("other")
			g := a.group("warehouse", b)
			bot := tidyBot(t, e, a, g)
			other := a.group("other room")
			historyTask(a, other, "R246 门店盘点", "done", "do-not-disclose")
			seq := a.send(g, obj{"text": "盘点申请"})["message"].(obj)["seq"]
			peer := taskOf(a.ok("POST", "/groups/"+g+"/tasks", obj{"title": "R246 门店盘点", "status": "done", "sourceSeq": seq, "note": "已清点，未上传盘点表。 token=private-credential", "dependsOn": []string{}}))["id"].(string)
			historyTask(a, g, "R247 门店盘点", "done", "wrong-order")
			target := historyTask(a, g, "R246 发货", "blocked", "仓库的盘点表传上来我才能发货。", peer)
			a.ok("PATCH", "/tasks/"+target, obj{"progress": "缺少仓库盘点表"})
			j := startHistoryJob(a, bot)
			edit := func() { a.ok("PATCH", "/tasks/"+peer, obj{"note": "上传了新版本"}) }
			if change == "before claim" {
				edit()
			}
			batch := bot.ok("POST", claimPath+"?limit=1", nil)
			if batch["timeoutSeconds"] != float64(540) || len(batch["items"].([]any)) != 1 {
				t.Fatal(batch)
			}
			m := batch["items"].([]any)[0].(obj)
			if m["title"] != "R246 发货" || m["hint"] != nil {
				t.Fatal(m)
			}
			answer := obj{"pos": m["pos"], "title": "等待仓库盘点表后发货", "category": "prior", "blockerQuote": "缺少仓库盘点表", "blocker": "盘点表还没到"}
			if change == "before claim" {
				if m["peers"] != nil {
					t.Fatal("stale source", m)
				}
				return
			}
			ps := m["peers"].([]any)
			raw := mustJSON(ps)
			for _, bad := range []string{"wrong-order", "do-not-disclose", "private-credential", peer, target} {
				if strings.Contains(raw, bad) {
					t.Fatal("leak", raw)
				}
			}
			if len(ps) != 1 || ps[0].(obj)["via"] != "prerequisite" {
				t.Fatal(ps)
			}
			answer["relatedPos"] = ps[0].(obj)["pos"]
			answer["relation"] = "dependency"
			answer["comparison"] = "已经拿到材料，可以发货"
			answer["peerQuote"] = "未上传盘点表"
			if change == "during generation" {
				edit()
			}
			bot.ok("POST", resultPath, tidyReply(batch, []obj{answer}))
			for {
				next := bot.ok("POST", claimPath, nil)
				if next["id"] == nil {
					break
				}
				var replies []obj
				for _, v := range next["items"].([]any) {
					replies = append(replies, obj{"pos": v.(obj)["pos"], "title": "盘点记录"})
				}
				bot.ok("POST", resultPath, tidyReply(next, replies))
			}
			if change == "before preview" {
				edit()
			}
			preview := a.ok("GET", "/task-history/preview?id="+j["id"].(string), nil)
			if change == "during generation" {
				for _, entry := range preview["entries"].([]any) {
					if entry.(obj)["id"] == target {
						t.Fatal("accepted a result using a changed peer")
					}
				}
				return
			}
			first := preview["entries"].([]any)[0].(obj)
			if first["id"] != target {
				t.Fatal(first)
			}
			if change == "before preview" {
				if first["stale"] != true {
					t.Fatal(first)
				}
			} else {
				rel := first["reading"].(obj)["related"].(obj)
				if first["historyHint"] != "verify" || rel["kind"] != "checkReceipt" || rel["digest"] != nil || rel["id"] != nil || rel["summary"] != nil || rel["quote"] != "未上传盘点表" {
					t.Fatal(first)
				}
			}
			a.ok("POST", tidyPath, obj{"action": "apply", "id": j["id"]})
			switch change {
			case "after apply":
				edit()
			case "recall":
				a.ok("DELETE", fmt.Sprintf("/groups/%s/messages/%v", g, seq), nil)
			case "delete":
				if _, err := e.s.db.W.Exec(`INSERT INTO task_trash VALUES(?,?,'batch','name',1)`, peer, a.id); err != nil {
					t.Fatal(err)
				}
			}
			task := findHistory(a, target)
			if task["status"] != "blocked" || findHistory(b, target)["reading"] != nil {
				t.Fatal("private or changed status", task)
			}
			if change == "nothing" {
				if task["historyHint"] != "verify" || task["reading"].(obj)["related"].(obj)["kind"] != "checkReceipt" {
					t.Fatal(task)
				}
			} else if task["reading"] != nil {
				t.Fatal("stale comparison", task)
			}
		})
	}
}

func TestHistoryNeverTrustInventedComparison(t *testing.T) {
	p := tidyPeer{tidyRef: tidyRef{Pos: 7, Via: "similar"}, id: "id", Title: "预算单", Progress: "没有付过重复费用。"}
	r := taskRow{Status: "blocked", Title: "采购单", Progress: "仍需核实预算"}
	s := tidySuggestion{taskReading: taskReading{Title: "费用", Related: &taskComparison{ID: "fake", Digest: "fake"}}, RelatedPos: 7, Relation: "duplicate", Comparison: "需要核实两笔费用", PeerQuote: "已经支付"}
	if got := s.comparison(&r, []tidyPeer{p}); got != nil {
		t.Fatal(got)
	}
	if x, _, _ := s.validate(&r, taskExcerpts{}); x.Related != nil {
		t.Fatal(x)
	}
	s.PeerQuote = "没有付过重复费用"
	if got := s.comparison(&r, []tidyPeer{p}); got == nil || got.Kind != "duplicate" || got.VerifiedLink {
		t.Fatal(got)
	}
	s.RelatedPos = 8
	if s.comparison(&r, []tidyPeer{p}) != nil {
		t.Fatal("accepted unlisted peer")
	}
}

func TestHistoryContradictoryReplacementsStayVisible(t *testing.T) {
	e := newEnv(t)
	a := e.human("owner")
	g := a.group("contracts")
	bot := tidyBot(t, e, a, g)
	for _, title := range []string{"F839 新协议", "F839 旧协议", "F839 备用协议"} {
		historyTask(a, g, title, "blocked", "本任务已取消。")
	}
	j := startHistoryJob(a, bot)
	for k := 1; k <= 3; k++ {
		batch := bot.ok("POST", claimPath+"?limit=1", nil)
		m := batch["items"].([]any)[0].(obj)
		item := obj{"pos": m["pos"], "title": "合同变更", "relatedPos": k%3 + 1, "relation": "superseded", "comparison": "改用另一份合同", "peerQuote": "本任务已取消", "obsoleteQuote": m["removalEvidence"]}
		bot.ok("POST", resultPath, tidyReply(batch, []obj{item}))
	}
	p := a.ok("GET", "/task-history/preview?id="+j["id"].(string), nil)
	if s := p["removable"].([]any); len(s) != 0 {
		t.Fatal(p)
	}
	for _, v := range p["entries"].([]any) {
		entry := v.(obj)
		if entry["historyHint"] != "verify" || entry["reading"].(obj)["related"].(obj)["kind"] != "conflict" || entry["reason"] != "" {
			t.Fatal(entry)
		}
	}
}

func TestHistoryMultipleInputsAndConflicts(t *testing.T) {
	card := taskRow{Status: "blocked", taskDependencies: taskDependencies{DependsOn: []string{"design", "approval"}}}
	design := tidyPeer{tidyRef: tidyRef{Pos: 3, Via: "prerequisite"}, id: "design", Title: "Drawing", Status: "done", Progress: "Sent the drawing."}
	approval := tidyPeer{tidyRef: tidyRef{Pos: 5, Via: "prerequisite"}, id: "approval", Title: "Permit", Status: "doing"}
	empty := tidySuggestion{}
	for _, peers := range [][]tidyPeer{{design}, {design, approval}, {approval, design}} {
		got := empty.comparison(&card, peers)
		if got == nil || got.Kind != "dependency" || len(peers) == 2 && got.ID != approval.id {
			t.Fatalf("incomplete dependency set: %+v", got)
		}
	}
	approval.Status = "done"
	peers := []tidyPeer{design, approval}
	if got := empty.comparison(&card, peers); got == nil || got.Kind != "checkReceipt" {
		t.Fatalf("both inputs done: %+v", got)
	}
	s := tidySuggestion{RelatedPos: 3, Relation: "conflict", PeerQuote: design.Progress, Comparison: "Check the two version numbers"}
	if got := s.comparison(&card, peers); got == nil || got.Kind != "conflict" || got.VerifiedLink {
		t.Fatalf("lost conflicting accounts: %+v", got)
	}
}

func TestHistoryLaterIssueOverridesInactiveText(t *testing.T) {
	for _, tc := range []struct{ msg, expected string }{
		{"已转交现场，图纸退回，需补签章。", "rework"},
		{"Handed off to the agency, but returned for corrections.", "rework"},
		{"已转交审计员，但仍缺报销凭证。", "evidence"},
		{"例行值守（非阻塞），今天读取失败，权限不足。", "access"},
		{"本任务已取消，明天重开。", ""},
		{"This task has been canceled. Restart tomorrow.", ""},
	} {
		r := taskRow{Status: "blocked", Progress: tc.msg}
		if h := r.historyHint(); h != tc.expected || r.removalProof() != "" {
			t.Errorf("got %q for %q", h, tc.msg)
		}
	}
	row := taskRow{Status: "blocked", Progress: "暂缓，直到下一季度再做。"}
	s := tidySuggestion{taskReading: taskReading{Title: "Plan budget", Blocker: "先暂停"}, BlockerQuote: row.Progress}
	if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "deferred" {
		t.Fatalf("a pause alone is not an action request: %+v", r)
	}
	s.Next = "Wait until the next quarter."
	if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "deferred" {
		t.Fatalf("a next step alone does not prove a current problem: %+v", r)
	}
	row.BlockedBy = "Access denied. Still unable to retrieve records."
	if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "access" {
		t.Fatalf("new work cannot be hidden: %+v", r)
	}
}

func TestHistoryPauseAloneDoesNotProveRejection(t *testing.T) {
	for _, message := range []string{"On hold until next quarter.", "暂缓，明年再评估。"} {
		row := taskRow{Status: "blocked", Progress: message}
		s := tidySuggestion{taskReading: taskReading{Title: "Quarterly review", Blocker: "The work was rejected.", Category: "rework"}, BlockerQuote: message}
		if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "deferred" || r.Blocker != "" {
			t.Errorf("%q: unsupported action request: %+v", message, r)
		}
		row.Progress += " Returned for corrections. We must still file the signed form."
		s.BlockerQuote = row.Progress
		if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "rework" || r.Blocker == "" {
			t.Errorf("later issue lost: %+v", r)
		}
	}
}

func TestHistorySameDayDifferentSpelling(t *testing.T) {
	for _, pair := range [][2]string{
		{"2026年1月12日 仓库盘点", "2026-01-12 仓库盘点"},
		{"20260112 weekly sales audit", "2026/1/12 weekly sales audit"},
		{"Sept. store expenses", "September store expenses"},
	} {
		docs := []tidyDocument{
			tidyDoc(&taskRow{ID: "a", Title: pair[0]}, 1),
			tidyDoc(&taskRow{ID: "b", Title: pair[1]}, 2),
		}
		if !slices.Contains(tidyCandidates(docs)[1], tidyRef{2, "similar"}) {
			t.Errorf("same subject and period not retrieved: %q", pair)
		}
	}
}

func TestHistoryPeriodsAndCommonWordsAreNotTaskLinks(t *testing.T) {
	for _, titles := range [][2]string{
		{"【第一季度】建筑合同复核", "【第二季度】建筑合同复核"},
		{"2026-01-02 warehouse closing", "2026-02-01 warehouse closing"},
		{"February expense reimbursement", "March expense reimbursement"},
		{"Jan. retail payroll", "Feb retail payroll"},
		{"2026年11月1日 车辆交接", "2026年1月11日 车辆交接"},
		{"6月4日 合规检查", "4月6日 合规检查"},
		{"2026.1.2 store closing", "2026.2.1 store closing"},
		{"20260913 配送地址", "20260913 教务系统"},
		{"Terms of the agreement", "Author of the play"},
	} {
		docs := []tidyDocument{
			tidyDoc(&taskRow{ID: "a", Title: titles[0]}, 1),
			tidyDoc(&taskRow{ID: "b", Title: titles[1]}, 2),
		}
		if got := tidyCandidates(docs); len(got) != 0 {
			t.Fatalf("mistook calendar or stop words for scope: %q: %v", titles, got)
		}
		docs[0].deps = []string{"b"}
		if !slices.Contains(tidyCandidates(docs)[1], tidyRef{2, "prerequisite"}) {
			t.Fatal("explicit dependency lost", titles)
		}
	}
}

func TestHistoryPlansAndDenialsAreNotDecisions(t *testing.T) {
	for _, tc := range []struct{ raw, span, claim string }{
		{"没有批准此项开支。", "批准", "已批准开支"},
		{"The request was not approved.", "approved", "It was approved"},
		{"If approved, submit the order.", "approved", "The order is approved"},
	} {
		card := taskRow{Title: "Check the order", Status: "blocked", Progress: tc.raw}
		s := tidySuggestion{taskReading: taskReading{Title: tc.claim, Background: tc.claim, Progress: tc.claim, Blocker: tc.claim}, ProgressQuote: tc.span, BlockerQuote: tc.span}
		r, _, ok := s.validate(&card, taskExcerpts{})
		if !ok || r.Title != card.Title || r.Background != "" || r.Progress != "" || r.Blocker != "" {
			t.Fatalf("invented approval: %+v", r)
		}
	}
	for _, tc := range []struct{ raw, span string }{
		{"计划明天提交报告。", "计划明天提交报告。"},
		{"未提交报告。", "提交报告"},
		{"The report was not submitted.", "The report was not submitted."},
		{"The report was not submitted.", "submitted"},
	} {
		card := taskRow{Status: "done", Progress: tc.raw}
		s := tidySuggestion{taskReading: taskReading{Title: "Report", Delivery: "Report submitted"}, DeliveryQuote: tc.span}
		if r, _, _ := s.validate(&card, taskExcerpts{}); r.Delivery != "" {
			t.Fatal("a plan is not a delivery", r)
		}
	}
	partial := taskRow{Status: "doing", DeliverySeq: 12}
	x := taskExcerpts{delivery: "Sent the drawings. Permit not submitted."}
	limit := tidySuggestion{taskReading: taskReading{Title: "Building permit", Delivery: x.delivery}, DeliveryQuote: x.delivery}
	if r, _, _ := limit.validate(&partial, x); r.Delivery != x.delivery {
		t.Fatal("lost limitation on submitted work", r)
	}
	limit.Delivery, limit.DeliveryQuote = "Permit submitted", "submitted"
	if r, _, _ := limit.validate(&partial, x); r.Delivery != "" {
		t.Fatal("wrongly elided a negative", r)
	}
	for _, msg := range []string{"本任务已取消。报告已提交。", "Task cancelled. A draft was delivered."} {
		card := taskRow{Status: "blocked", Progress: msg}
		if card.removalProof() != "" {
			t.Fatal("delivered work offered for cleanup")
		}
	}
}

func TestHistoryOnlyRelatedWorkInheritsTopics(t *testing.T) {
	e := newEnv(t)
	owner, colleague := e.human("owner"), e.human("colleague")
	group := owner.group("studio", colleague)
	bot := tidyBot(t, e, owner, group)
	historyTask(owner, group, "T630 supplier receipt", "done", "The supplier confirmed collection.")
	historyTask(owner, group, "Update the staff directory", "doing", "")
	target := historyTask(owner, group, "T630 stock adjustment", "blocked", "")
	const source = "Access denied was a misunderstanding. The carrier needs the signed pickup slip."
	owner.ok("PATCH", "/tasks/"+target, obj{"progress": source})
	job := startHistoryJob(owner, bot)
	for pos, title := range []string{"T630 stock adjustment", "Update the staff directory", "T630 supplier receipt"} {
		batch := bot.ok("POST", claimPath+"?limit=1", nil)
		item := batch["items"].([]any)[0].(obj)
		if item["title"] != title {
			t.Fatal(item)
		}
		answer := obj{"pos": item["pos"], "title": title}
		switch pos {
		case 0:
			if item["hint"] != nil || item["peers"].([]any)[0].(obj)["pos"] != float64(3) {
				t.Fatal(item)
			}
			answer["topic"] = "Stock returns"
			answer["category"], answer["blocker"], answer["blockerQuote"] = "evidence", "Signed pickup slip needed", "needs the signed pickup slip"
		case 1:
			if item["peers"] != nil || batch["topics"] != nil {
				t.Fatal("topic leaked to unrelated work", batch)
			}
			answer["topic"] = "Staffing"
		case 2:
			if got := mustJSON(batch["topics"]); got != `["Stock returns"]` {
				t.Fatal(got)
			}
			if item["peers"].([]any)[0].(obj)["topic"] != "Stock returns" {
				t.Fatal(item)
			}
		}
		bot.ok("POST", resultPath, tidyReply(batch, []obj{answer}))
	}
	owner.ok("POST", tidyPath, obj{"action": "apply", "id": job["id"]})
	for _, c := range []*client{owner, colleague} {
		task := findHistory(c, target)
		want := "access"
		if c == owner {
			want = "evidence"
		}
		if task["historyHint"] != want || task["status"] != "blocked" || task["progress"] != source {
			t.Fatal("private interpretation changed shared facts", task)
		}
	}
}

func TestHistorySparseFactsCannotInventAnAssignment(t *testing.T) {
	card := taskRow{Title: "Review refund", Status: "blocked", Progress: "The receipt is missing."}
	r := taskReading{Title: card.Title, Background: "An external auditor requested the original.", Description: "Get the signature of a manager.", Next: "Call the customer tomorrow.", Blocker: "Missing receipt"}
	r.restrictSparseInference(&card, taskExcerpts{source: card.Title})
	if r.Background != "" || r.Description != "" || r.Next != "" || r.Blocker != "Missing receipt" {
		t.Fatal(r)
	}
	card.Progress = "Receipts missing. Call the branch on Monday."
	r.Next = "Call the branch on Monday."
	r.restrictSparseInference(&card, taskExcerpts{})
	if r.Next == "" {
		t.Fatal("documented next action lost")
	}
}

func TestHistoryArchiveAfterOldProgress(t *testing.T) {
	for _, tc := range []struct{ cause, note string }{
		{"", "已归档。归档为 blocked，无法直接 done。"},
		{"Archived as blocked", ""},
		{"本卡已归档，后续看新任务", ""},
	} {
		row := taskRow{Status: "blocked", Progress: "The old case is still missing a document.", ProgressAt: 100, BlockedAt: 200, UpdatedAt: 210, BlockedBy: tc.cause, Note: tc.note}
		if row.historyHint() != "historical" || row.removalProof() != "" {
			t.Fatal("later archival obscured by an old update", tc)
		}
		row.ProgressAt = 220
		if quietCategory(row.historyHint()) {
			t.Fatal("disregarded newer problem", tc)
		}
		row.ProgressAt = 100
		row.Note += " Still missing the signed contract."
		if quietCategory(row.historyHint()) {
			t.Fatal("disregarded current note", tc)
		}
	}
	row := taskRow{Status: "blocked", Progress: "已归档两份申请，等待补齐第三份。", ProgressAt: 10, BlockedAt: 20}
	if quietCategory(row.historyHint()) {
		t.Fatal("archived documents mistaken for retired work")
	}
	row = taskRow{Status: "blocked", Progress: "已转交采购部门。", Note: "如果明天交接，须事先确认。", ProgressAt: 20, UpdatedAt: 21, BlockedAt: 10}
	if row.historyHint() != "handoff" {
		t.Fatal("old plan took precedence")
	}
}
func TestHistoryBothPartiesMustCorroborateHandoff(t *testing.T) {
	sender := taskRow{Status: "blocked", Progress: "The publishing desk took over the revised layout."}
	receiver := tidyPeer{id: "peer", tidyRef: tidyRef{Via: "identifier", Pos: 2}, Status: "doing", Progress: "Received the layout and started typesetting."}
	check := func(a taskRow, b tidyPeer, want bool) {
		t.Helper()
		s := tidySuggestion{Relation: "handoff", RelatedPos: 2, PeerQuote: b.Progress, Comparison: "Nobody started"}
		r := taskReading{Category: "rework", Blocker: "No activity", Related: s.comparison(&a, []tidyPeer{b})}
		r.checkHandoff(&a, []tidyPeer{b})
		if (r.Category == "handoff") != want || want && (r.Blocker != "" || r.Related.Summary != receiver.Progress) {
			t.Fatal(r)
		}
	}
	check(sender, receiver, true)
	for _, bad := range []string{"The publisher has not received it.", "Received but returned it for corrections.", "Work planned."} {
		b := receiver
		b.Progress = bad
		check(sender, b, false)
	}
	b := receiver
	b.Via = "similar"
	check(sender, b, false)
	b = receiver
	b.Status = "blocked"
	check(sender, b, false)
	a := sender
	a.Progress += " However, I still need to check the proofs."
	check(a, receiver, false)
	a = sender
	a.DecisionState = "open"
	check(a, receiver, false)
}

func TestHistoryOnlyQuotedReason(t *testing.T) {
	for _, tc := range []struct{ source, quote, category, want string }{
		{"The appeal was returned. I still need to sign the form.", "I still need to sign the form.", "rework", "I still need to sign the form."},
		{"This week's scan is missing.", "scan is missing", "evidence", "scan is missing"},
		{"On hold until the next funding cycle.", "On hold until the next funding cycle.", "access", ""},
		{"No update.", "still missing", "rework", ""},
		{"Submitted to the clerk.", "Submitted to the clerk.", "prior", ""},
		{"This is still missing.", "still missing", "unknown", ""},
	} {
		task := taskRow{Status: "blocked", Progress: tc.source}
		s := tidySuggestion{taskReading: taskReading{Title: "Check filing", Category: tc.category}, BlockerQuote: tc.quote}
		r, _, ok := s.validate(&task, taskExcerpts{})
		if !ok || r.Blocker != tc.want {
			t.Errorf("%q -> %q", tc.source, r.Blocker)
		}
	}
}

func TestHistoryBatchCannotSwapIdentifiersOrInventPeerApproval(t *testing.T) {
	card := taskRow{Title: "Order AV-782", Status: "blocked", Progress: "Awaiting missing documentation."}
	s := tidySuggestion{taskReading: taskReading{
		Title: "Ship order AV-783", Topic: "av-782", Progress: "AV-7820 is ready", Background: "Discuss PO118",
		Blocker: "AV-783 requires a permit", Category: "evidence",
	}, BlockerQuote: card.Progress}
	reading, _, ok := s.validate(&card, taskExcerpts{source: "Refund request PO118"})
	if !ok || reading.Title != card.Title || reading.Topic != "av-782" || reading.Progress != "" || reading.Background != "Discuss PO118" || reading.Blocker != "" || reading.Category != "" {
		t.Fatalf("mixed records: %+v", reading)
	}
	peer := tidyPeer{tidyRef: tidyRef{Pos: 2, Via: "similar"}, Title: "Renew permit", Progress: "The renewal is not approved."}
	s.RelatedPos, s.Relation, s.Comparison = 2, "followup", "Renewal approved. Shipment can proceed."
	for _, q := range []string{"approved", "The renewal is not approved.", "The renewal"} {
		s.PeerQuote = q
		if s.comparison(&card, []tidyPeer{peer}) != nil {
			t.Errorf("invented approval from %q", q)
		}
	}
	peer.Progress = "The renewal was approved."
	s.PeerQuote = peer.Progress
	if s.comparison(&card, []tidyPeer{peer}) == nil {
		t.Error("dropped supported approval")
	}
}

func TestHistoryVerbatimProblemInProgressIsNotAnInferredLabel(t *testing.T) {
	for _, tc := range []struct {
		progress, excerpt string
		want              bool
	}{
		{"Two attachments are missing.", "Two attachments are missing.", true},
		{"寄售申请无法提交，需要店长解锁。", "寄售申请无法提交", true},
		{"The room is unavailable. Call again next week.", "The room is unavailable.", true},
		{"The door is open.", "The door is open.", false},
		{"The documents are not missing.", "The documents are not missing.", false},
		{"The room is reserved.", "The room is unavailable.", false},
		{"无法确认是否已发送？", "无法确认", false},
	} {
		task := taskRow{Status: "blocked", Progress: tc.progress, ProgressAt: 5000, BlockedAt: 5000}
		s := tidySuggestion{taskReading: taskReading{Title: "Site visit", Progress: tc.excerpt, Category: "rework"}}
		r, _, ok := s.validate(&task, taskExcerpts{})
		if !ok || r.Category != "" || (r.Blocker != "") != tc.want || (tc.want && (r.Blocker != tc.progress || r.Progress != "")) {
			t.Errorf("%q: %+v", tc.progress, r)
		}
		task.BlockedAt = 9000
		if r, _, _ := s.validate(&task, taskExcerpts{}); r.Blocker != "" {
			t.Errorf("stale update: %+v", r)
		}
	}
}

func TestHistoryReplyNeedsAnActiveFormalInput(t *testing.T) {
	for _, tc := range []struct {
		msg, via, status string
		prior            bool
	}{
		{"The registrar has not replied about the new dates.", "prerequisite", "doing", true},
		{"等待公证处回函，才能完成登记。", "prerequisite", "doing", true},
		{"The registrar has not replied about the new dates.", "similar", "doing", false},
		{"The registrar has not replied about the new dates.", "prerequisite", "done", false},
		{"The registrar has not replied about the new dates.", "prerequisite", "todo", false},
		{"If the registrar has not replied, ask next week.", "prerequisite", "doing", false},
		{"The registrar has not confirmed read access.", "prerequisite", "doing", false},
		{"尚未确认时间，另一个系统缺少权限。", "prerequisite", "doing", false},
		{"等待主管确认审批范围。", "prerequisite", "doing", false},
		{"The elevator is unavailable.", "prerequisite", "doing", false},
	} {
		peer := tidyPeer{tidyRef: tidyRef{Pos: 1, Via: tc.via}, id: "venue", Title: "Reservation", Status: tc.status, Progress: "Checking available rooms."}
		task := taskRow{Status: "blocked", Progress: tc.msg, taskDependencies: taskDependencies{DependsOn: []string{peer.id}}}
		peers := []tidyPeer{peer}
		var s tidySuggestion
		r := taskReading{Category: "access", Blocker: "Permissions needed.", Related: s.comparison(&task, peers)}
		r.checkPendingReply(&task, peers)
		if (r.Category == "prior") != tc.prior || tc.prior && r.Blocker != task.Progress {
			t.Errorf("%+v => %+v", tc, r)
		}
	}
}

func TestHistorySharedNumberDoesNotReplaceTheOtherAction(t *testing.T) {
	task := taskRow{Title: "【展会】P637 确认布展时间"}
	peer := tidyPeer{Title: "【展会】P637 核对参展人数"}
	for _, tc := range [][2]string{
		{"P637 核对参展人数", "P637 确认布展时间"},
		{"问场馆 P637 几点能进场", "问场馆 P637 几点能进场"},
	} {
		r := taskReading{Title: tc[0]}
		r.keepDistinctTitle(&task, []tidyPeer{peer})
		if r.Title != tc[1] {
			t.Fatalf("%q => %q", tc[0], r.Title)
		}
	}
}

func TestHistoryEmptyNextStepDoesNotVetoAQuotedCancellation(t *testing.T) {
	task := taskRow{Status: "todo", Title: "Retire old print run", Progress: "本任务已取消。"}
	proof := task.removalProof()
	if proof == "" {
		t.Fatal("missing cancellation evidence")
	}
	s := tidySuggestion{taskReading: taskReading{Title: task.Title}, ObsoleteQuote: proof}
	for _, text := range []string{"无需处理", "无。", "No action required.", "N/A"} {
		s.Next = text
		if r, okProof, ok := s.validate(&task, taskExcerpts{}); !ok || okProof != proof || r.Next != "" {
			t.Errorf("placeholder %q: %+v, %q", text, r, okProof)
		}
	}
	for _, text := range []string{"无需处理，明天再查", "Wait until Tuesday", "No action needed until next week."} {
		s.Next = text
		if _, q, _ := s.validate(&task, taskExcerpts{}); q != "" {
			t.Errorf("lost follow-up %q", text)
		}
	}
	s.Next = "无需处理"
	task.Progress = "仍须交付样品。"
	if _, q, _ := s.validate(&task, taskExcerpts{}); q != "" {
		t.Error("accepted a stale claim without original evidence")
	}
}

func TestHistoryHandoffAloneCannotSubstantiateMissingMaterials(t *testing.T) {
	for _, msg := range []string{"后续维护已由工程部接手。", "后续工作全部由会计接手。", "Handed off to the front desk."} {
		row := taskRow{Status: "blocked", Progress: msg}
		s := tidySuggestion{taskReading: taskReading{Title: "Review", Category: "evidence", Blocker: "Missing financial statements"}, BlockerQuote: msg}
		if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "handoff" || r.Blocker != "" || r.Progress != msg {
			t.Errorf("unsupported allegation: %+v, %s", r, msg)
		}
		row.Progress += " They returned the forms. Supporting documents are missing."
		s.BlockerQuote = row.Progress
		if r, _, _ := s.validate(&row, taskExcerpts{}); r.hint(&row) != "evidence" || r.Blocker == "" {
			t.Errorf("suppressed later blocker: %+v", r)
		}
	}
}

func TestHistoryShortReasonRetainsTheExplanation(t *testing.T) {
	for _, tc := range []struct{ reason, progress string }{
		{"预约系统", "预约系统只允许查询，无法更改时段。"},
		{"Loan", "The loan still requires a guarantor's signature."},
	} {
		card := taskRow{Title: "Review", Status: "blocked", Progress: tc.progress, ProgressAt: 6000, BlockedAt: 5000}
		s := tidySuggestion{taskReading: taskReading{Title: card.Title, Blocker: tc.reason, Category: "verify", Next: ","}, BlockerQuote: tc.progress}
		r, _, ok := s.validate(&card, taskExcerpts{})
		r.restrictSparseInference(&card, taskExcerpts{})
		if !ok || r.Blocker != card.Progress || r.Next != "" {
			t.Fatal(r)
		}
		r.Blocker = tc.reason
		card.ProgressAt = 3000
		r.restrictSparseInference(&card, taskExcerpts{})
		if r.Blocker != tc.reason {
			t.Fatal("older progress overwrote a newer obstacle")
		}
		card.ProgressAt = 6000
		s.BlockerQuote = "unrelated evidence"
		r, _, _ = s.validate(&card, taskExcerpts{})
		r.restrictSparseInference(&card, taskExcerpts{})
		if r.Blocker != "" {
			t.Fatal("invalid evidence reintroduced", r)
		}
	}
}

func TestHistoryComparisonCannotDismissWorkOfTheRecipient(t *testing.T) {
	ticket := taskRow{Title: "Process replacement", Status: "doing", Progress: "Checking the returned goods."}
	peer := tidyPeer{tidyRef: tidyRef{Pos: 8, Via: "identifier"}, id: "origin", Title: "Return", Progress: "Handed over for inspection."}
	for _, tc := range []struct {
		text string
		keep bool
	}{
		{"对方已移交，当前正在清点，无需进一步操作。", false},
		{"移交结束，本任务已经完成。", false},
		{"The sender handed it over. No further action is needed.", false},
		{"This task can be closed.", false},
		{"寄件方已经移交，收件方正在清点。", true},
		{"The other task is done. Check the goods here.", true},
	} {
		s := tidySuggestion{RelatedPos: 8, Relation: "handoff", PeerQuote: peer.Progress, Comparison: tc.text}
		got := s.comparison(&ticket, []tidyPeer{peer})
		if got == nil || got.Quote != peer.Progress || got.Kind != "handoff" || (got.Summary != "") != tc.keep {
			t.Fatalf("%s: %+v", tc.text, got)
		}
	}
}
