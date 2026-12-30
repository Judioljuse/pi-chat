package server

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxBriefField = 240

// Only the agent's explanation is writable. An explanation, a chat reply
// and an actual option selection are deliberately separate facts.
type decisionBrief struct {
	Impact         string `json:"impact,omitempty"`
	Alternative    string `json:"alternative,omitempty"`
	Risk           string `json:"risk,omitempty"`
	Recommendation string `json:"recommendation,omitempty"`
}

// Snapshot the same authority and evidence that appear in the plain-text
// fallback. Never reconstruct a historical decision from today's task.
type decisionScope struct {
	IndependentReview bool   `json:"independentReview,omitempty"`
	Question          string `json:"question"`
	Title             string `json:"title"`
	Goal              string `json:"goal,omitempty"`
	Assignee          string `json:"assignee,omitempty"`
	Delivery          int64  `json:"deliverySeq,omitempty"`
	Author            string `json:"author,omitempty"`
}
type decisionDetails struct {
	Brief *decisionBrief `json:"brief,omitempty"`
	Refs  []int64        `json:"refs,omitempty"`
	Scope *decisionScope `json:"scope,omitempty"`
}

func (r decisionReq) details() (decisionDetails, error) {
	var d decisionDetails
	if r.Brief != nil {
		b := *r.Brief
		for _, field := range []*string{&b.Impact, &b.Alternative, &b.Risk, &b.Recommendation} {
			*field = strings.TrimSpace(cleanTaskNote(*field))
			if utf8.RuneCountInString(*field) > maxBriefField {
				return d, badRequest("每项决定说明最多 %d 字，请把长篇依据放在相关消息中", maxBriefField)
			}
		}
		if b != (decisionBrief{}) {
			d.Brief = &b
		}
	}
	for _, seq := range r.Refs {
		if seq > 0 && !slices.Contains(d.Refs, seq) {
			d.Refs = append(d.Refs, seq)
			if len(d.Refs) == 10 {
				break
			}
		}
	}
	return d, nil
}

func (d decisionDetails) encode() any {
	if d.Brief == nil && d.Scope == nil && len(d.Refs) == 0 {
		return nil
	}
	encoded, _ := json.Marshal(d)
	return string(encoded)
}

func addDecisionDetails(d obj, encoded string) {
	var details decisionDetails
	if encoded == "" || json.Unmarshal([]byte(encoded), &details) != nil {
		return
	}
	if details.Brief != nil {
		d["brief"] = details.Brief
	}
	if details.Scope != nil {
		d["scope"] = details.Scope
	}
	if len(details.Refs) > 0 {
		d["refs"] = details.Refs
	}
}

// Chat exports, terminal clients and older listeners see the explanation too.
func (s *Server) writeDecisionBrief(b *strings.Builder, brief *decisionBrief) {
	if brief == nil {
		return
	}
	for _, row := range [][2]string{
		{s.t("会发生什么"), brief.Impact},
		{s.t("其他选择"), brief.Alternative},
		{s.t("风险和限制"), brief.Risk},
		{s.t("建议和理由"), brief.Recommendation},
	} {
		if row[1] != "" {
			fmt.Fprintf(b, "\n%s  %s", row[0], row[1])
		}
	}
}

func (s *Server) briefSchema(a *actor) obj {
	field := func(desc string) obj {
		return obj{"type": "string", "maxLength": maxBriefField, "description": desc}
	}
	return obj{"type": "object", "additionalProperties": false, "properties": obj{
		"impact":         field(s.ta(a, "同意后谁会做什么，会影响谁，时间和费用是多少。")),
		"alternative":    field(s.ta(a, "不同意或暂缓会怎样，能否保持现状。")),
		"risk":           field(s.ta(a, "最大风险、不可撤回的动作、还没核实的条件。")),
		"recommendation": field(s.ta(a, "明确建议选哪项并解释原因。证据不足就说缺什么，不猜测。")),
	}}
}

var (
	// i18n-ignore: omnibus option prefix matching
	omnibusOption = regexp.MustCompile(`^(?:全按建议|全部批准|全部同意|全部采用|approve all|accept all)`)
)

// Reject bundled multi-question or jargon-heavy decision prompts from agents so
// owners receive focused, plain-language questions instead of code dumps.
func checkDecisionReadability(q string, opts []string) error {
	runes := utf8.RuneCountInString(q)
	if runes > 260 && ((strings.Contains(q, "①") && strings.Contains(q, "②")) ||
		(strings.Contains(q, "1)") && strings.Contains(q, "2)") && strings.Contains(q, "3)"))) {
		return badRequest("每张决定卡只问一件事，不要把 ①②③ 多个问题打包在一张卡里。请拆分提问，把背景依据放进群消息并用 refs 引用")
	}
	if runes > 360 && countJargonTokens(q) >= 3 {
		return badRequest("决定问题过长且包含过多代码参数、路径或提交号。请用 1–3 句日常白话说明需要拍板的事和影响，技术依据放到相关消息并用 refs 引用")
	}
	for _, o := range opts {
		if omnibusOption.MatchString(strings.ToLower(strings.TrimSpace(o))) && strings.Count(o, "；")+strings.Count(o, ";") >= 2 { // i18n-ignore
			return badRequest("不要把多个独立事项打包成「全按建议/全部批准」选项，请拆成独立决定卡")
		}
	}
	return nil
}
