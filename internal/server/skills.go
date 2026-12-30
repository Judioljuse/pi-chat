package server

// v0.9.5 shared skills: working methods every agent of an owner gets (self-check before handing
// in, review rules, independent check). pichat ships defaults; the owner may rewrite each one on
// the org page. Listeners install them as pichat-<name>/SKILL.md for Claude Code and Codex (and
// pi when it has a skills folder), so they load when needed instead of sitting in every prompt.

import (
	_ "embed"
	"net/http"
	"strings"
	"unicode/utf8"

	"pichat/internal/i18n"
)

const maxSkillBody = 8000

type skillDef struct{ name, title, desc, body string }

//go:embed visualize.md
var visualizeSkill string

//go:embed visualize.en.md
var visualizeSkillEn string

//go:embed plain-language.md
var plainLanguageSkill string

//go:embed plain-language.en.md
var plainLanguageSkillEn string

var builtinSkills = []skillDef{
	{"plain-language", i18n.K("给人看的审批和报告"), i18n.K("写给用户的决定、进度、研究报告和附件。先写结果和影响，解释选择、风险与建议，把复核依据放在最后。"), plainLanguageSkill},
	{"visualize", i18n.K("交互视图"), i18n.K("在 Pi-Chat 回答里主动设计自包含 HTML。适用于地图与围栏、趋势、调参推演、数据探索、核验依据和原理演示。"), visualizeSkill},
	{"self-check", i18n.K("交付前自查"), i18n.K("改代码、配置或报告时使用。按验收目标与风险选择验证，交付时说明结果、证据和限制。"), i18n.K(`# 交付前自查

先明确要改变的行为和验收条件。优先解决真实问题，选满足要求的简单方案。新增抽象、依赖、开关或兼容层前，确认具体需求和维护成本。

## 按影响验证
- 修复缺陷先复现，修改后验证原例和相关边界。数据计算抽样独立核算，页面改变核对相关交互和布局。
- 局部改动先跑相关检查。共享逻辑、跨模块或发布改动扩大回归范围。遵守项目要求的全部检查。
- 资金、生产、数据完整性和权限变更严格核实授权、失败路径和回滚。清理数据前核实备份和恢复能力。高风险交付安排独立复查。
- 缺少证据就查原始结果或换低成本验证，无法验证时说明缺什么、影响和替代证据。

回复派活消息，简述结果位置、通过的检查、遗留风险和下一步。不要把尝试过或仅已启动的工作报成完成。`)},
	{"review", i18n.K("审核规则"), i18n.K("验收代码、方案或报告时使用。按风险核对约定标准，集中给出可验证的缺陷，最多打回三轮。"), i18n.K(`# 审核规则

先核对目标、验收条件、变更范围和自查结果。低风险核对相关检查，中风险验证关键路径和边界，高风险逐项验证授权、数据完整性、生产影响和回滚。

- 第一轮集中列出阻塞交付的缺陷。每项说明触发条件、证据、实际影响和修复通过标准。证据不足先自己核实，能用最小实验确认就做。
- 偏好、推测和额外需求列为建议。后续只验证修复和受影响的回归；发现新的重大风险仍须指出。
- 用 task_update 给结论。review=pass 标完成；review=reject 在 note 写未通过项和验证方法。第三次打回自动暂停，由主管换方案、改派或处理缺口，不得重复同一轮。
- 审核不能代替必要的 owner 批准。`)},
	{"independent-check", i18n.K("独立复查"), i18n.K("交付高风险改动前，请未参与制作的审核人独立核对交付和风险。"), i18n.K(`# 独立复查

自己写的东西自己很难看出问题。高风险的改动交付前，找一个没参与开发的人再看一遍。

## 什么时候用
- 任务风险是高（交易、实盘、资金、删数据、权限、全局机制）。
- 或者项目明确要求独立复查。

## 怎么做
1. 核实实际作者和指定审核人。请未参与制作、具备相应权限和能力的审核人复查。只能在允许的范围内委派，缺人时标为待验收。辅助检查不能代替终审或 owner 审批。
2. 提供任务目标、验收标准、成果消息编号、本次改动的 diff 和相关测试结果，让审核人独立判断。
3. 请审核人回答：会不会出错、哪里可能出错、有没有漏掉的情况、怎么回滚。
4. 审核人指出的问题：确实存在的改掉；你认为不是问题的，在交付里写一句为什么。
5. 把复查结论附在交付里。`)},
}

// skillDoc is the agent connection guide for GET /skill.md: English with ?lang=en, the
// X-Pichat-Lang header or an English instance, Chinese otherwise.
func (s *Server) skillDoc(r *http.Request) string {
	doc := skillTemplate
	l := i18n.Norm(r.URL.Query().Get("lang"))
	if l == "" {
		l = s.reqLang(r, nil)
	}
	if l == "en" {
		doc = skillTemplateEn
	}
	return strings.ReplaceAll(doc, "{{URL}}", s.cfg.PublicURL)
}

// ownerSkillsFor lists an owner's shared skills; pichat's defaults are in lang, a body the owner
// rewrote is served as stored.
func (s *Server) ownerSkillsFor(owner, lang string) []obj {
	over := map[string]string{}
	rows, err := s.db.R.Query(`SELECT name,body FROM owner_skills WHERE owner_id=?`, owner)
	if err == nil {
		for rows.Next() {
			var n, b string
			rows.Scan(&n, &b)
			over[n] = b
		}
		rows.Close()
	}
	out := []obj{}
	for _, d := range builtinSkills {
		// Skill bodies are literal Markdown. Formatting them with Sprintf
		// would corrupt percentages in CSS, JavaScript and sample data.
		dflt := d.body
		if lang == "en" {
			if translated, ok := i18n.English(d.body); ok {
				dflt = translated
			}
		}
		body, custom := over[d.name]
		if !custom {
			body = dflt
		}
		out = append(out, obj{"name": d.name, "title": i18n.T(lang, d.title), "description": i18n.T(lang, d.desc), "body": body, "custom": custom, "default": dflt})
	}
	return out
}

// GET /skills (owner) and GET /me/skills (agent: its owner's), in the owner's language.
func (s *Server) getSkills(c *ctx) (any, error) {
	owner := c.a.ID
	if c.a.isAgent() {
		owner = c.a.OwnerID
	}
	return etagJSON(c, obj{"skills": s.ownerSkillsFor(owner, s.actorLang(c.a))})
}

// PUT /skills/{name} {body}: "" goes back to pichat's default.
func (s *Server) putSkill(c *ctx) (any, error) {
	name := c.r.PathValue("name")
	known := false
	for _, d := range builtinSkills {
		known = known || d.name == name
	}
	if !known {
		return nil, errf(404, "not_found", "没有这个 skill")
	}
	var req struct{ Body string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	body := strings.TrimSpace(req.Body)
	if utf8.RuneCountInString(body) > maxSkillBody {
		return nil, badRequest("skill 最多 %d 字", maxSkillBody)
	}
	var err error
	if body == "" {
		_, err = s.db.W.Exec(`DELETE FROM owner_skills WHERE owner_id=? AND name=?`, c.a.ID, name)
	} else {
		_, err = s.db.W.Exec(`INSERT INTO owner_skills(owner_id,name,body,updated_at) VALUES(?,?,?,?) ON CONFLICT(owner_id,name) DO UPDATE SET body=excluded.body,updated_at=excluded.updated_at`, c.a.ID, name, body, now())
	}
	if err != nil {
		return nil, err
	}
	return obj{"skills": s.ownerSkillsFor(c.a.ID, s.actorLang(c.a))}, nil
}
