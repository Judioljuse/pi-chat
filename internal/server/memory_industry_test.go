package server

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// Synthetic, bilingual retrieval labels. Every case has two required records:
// the owner's durable preference and the one relevant project convention.
// The other topics, expired entries, candidates and a same-topic convention
// belonging to another room must never be in the selected set.
func TestIndustryRecall(t *testing.T) {
	cases := []struct {
		topic, required string
		questions       [4]string
	}{
		{"净值 回撤 复权 drawdown dividends", "策略比较统一用含分红再投资的调整后价格。",
			[4]string{"按周展示组合净值", "复权数据缺了两天，核对一下", "最大回撤出现在什么时候？", "Compare drawdown with dividends reinvested."}},
		{"库存 盘点 补货 warehouse replenishment", "盘点时将质检中的货品单列，不能算作可售。",
			[4]string{"每家门店的库存还有多少", "整理明天的补货建议", "找出实物和盘点表的差异", "Which warehouse needs replenishment?"}},
		{"课时 排课 出勤 attendance timetable", "调课按实际授课日记入班级记录。",
			[4]string{"核对本月课时", "下周排课有没有冲突", "帮我算各班出勤", "Check attendance against the timetable."}},
		{"装车 运单 物流 tracking shipment", "跨境包裹的签收时间按收件地时区列示。",
			[4]string{"更新运单上的预计送达时间", "核对装车记录", "汇总本周物流延误", "Show shipment tracking events."}},
		{"预约 门诊 分诊 appointment clinic", "候诊统计使用匿名编号，分开列出初诊和复诊。",
			[4]string{"门诊平均等多久", "统计分诊窗口工作量", "总结上周预约取消的比例", "Summarize clinic appointment cancellations."}},
		{"合同 条款 违约 contract clause", "逐条区分已签署文本和谈判草案。",
			[4]string{"合同的续签日期是哪天", "对比付款条款变化", "标出违约责任变更", "Review the indemnity clause in this contract."}},
		{"发布 回滚 构建 deployment rollback", "上线前验证恢复步骤，发布许可另查决定记录。",
			[4]string{"整理补丁的发布清单", "检查上次构建结果", "写一份回滚预案", "Review the deployment and rollback steps."}},
		{"质检 良率 批次 yield lot", "良品率按批次列明抽检数、通过数和返修数。",
			[4]string{"核实成品良率", "生成各批次抽检明细", "查一下质检误判", "Report yield by lot."}},
		{"客诉 工单 退款 complaints refunds", "退款统计按支付渠道拆分，退还运费另列。",
			[4]string{"找出重复退款", "梳理售后工单", "归类昨天的客诉", "Summarize complaints about refunds."}},
	}
	const pref = "汇报先用一句话说明对业务的影响。"
	fixture := func() *swarmLab {
		l := newSwarmLab(t, "AB")
		l.remember(obj{"content": pref})
		for _, x := range cases {
			l.remember(obj{"content": x.required, "topic": x.topic, "groupId": l.src})
			l.remember(obj{"content": "Must not cross groups", "topic": x.topic, "groupId": l.ws})
		}
		for i := range 50 {
			m := l.remember(obj{"groupId": l.src, "topic": cases[i%len(cases)].topic, "content": fmt.Sprintf("Do not use stale #%d", i)})
			if i%2 == 0 {
				l.statement("UPDATE bot_memories SET state='candidate',confirmed=0 WHERE id=?", m["id"])
			} else {
				l.statement("UPDATE bot_memories SET expires_at=1 WHERE id=?", m["id"])
			}
		}
		return l
	}
	total := 0
	// Each owner stays under the normal per-minute message budget.
	var l *swarmLab
	for i, x := range cases {
		if i%3 == 0 {
			l = fixture()
		}
		for _, q := range x.questions {
			total++
			r, seq := l.memoryRun(l.lead, l.src, "Coordinator", q, fmt.Sprintf("industry-%02d", total))
			requireRecall(t, r.ok("POST", workPath, obj{"triggerSeq": seq}), pref, x.required)
		}
	}
	t.Logf("%d labeled queries in %d domains, both required entries present and no unrelated ones", total, len(cases))
}

func TestLessonClassificationByDomain(t *testing.T) {
	for _, x := range []struct{ reason, key string }{
		{"运输单的起止日期错误", "dates"},
		{"报价口径冲突，采购表按箱、报价按件", "units"},
		{"新报告正文和附件版本不一致", "revision"},
		{"小样本不能外推到全年", "claim-limit"},
		{"The service charged twice after a restart", "retry"},
		{"扩展操作超出授权范围", "boundary"},
		{"文件缺失，接收人无法访问", "original"},
		{"Customer records are unredacted", "privacy"},
		{"Invoice totals do not match the line items", "totals"},
		{"Missing regression tests for the new flow", "checks"},
		{"引用缺证标未知，不可当作定论", "evidence"},
		{"暂不同意，稍后再看", ""},
		{"证据齐全，本轮主要是不够直观", ""},
		{"未通过，先不要按这个方案处理", ""},
	} {
		got := ""
		if check := lessonFor(x.reason); check != nil {
			got = check.key
		}
		if got != x.key {
			t.Errorf("%s got %q want %q", x.reason, got, x.key)
		}
	}
}

func TestMemoryBudgetAndDeduplication(t *testing.T) {
	makeItem := func(body string) memory {
		return memory{Content: body, Category: "preference", Source: "owner", State: "active", Live: true, Confirmed: true}
	}
	items := []memory{
		makeItem(strings.Repeat("A", 601) + "do not ship"),
		makeItem("Short"), makeItem(" short "), makeItem(strings.Repeat("好", 590)),
		makeItem("Test"), makeItem("x"),
	}
	out := selectMemories(items, "", now())
	size := 0
	for _, m := range out {
		size += utf8.RuneCountInString(m.Content)
	}
	if len(out) != 3 || out[0].Content != "Short" || out[2].Content != "Test" || size != 599 {
		t.Fatal("incorrect length, duplicate or truncated rule", size, len(out))
	}
}
