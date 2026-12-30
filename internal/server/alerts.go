package server

// v1.2.5 failure alerts. Nobody noticed a failing agent until the owner went looking (stock-cc
// failed 16% of its runs in a week, a gateway outage stopped every DeepSeek agent for an hour).
// Now the owner gets a message in their DM with the agent (and a push) when:
//   - one agent's last failAlertRuns runs all failed, and again when it recovers;
//   - several of the owner's agents failed with the same gateway error within outageWindow.
// Each alert is sent at most once per failAlertEvery.

import (
	"database/sql"
	"regexp"
	"sort"
	"strings"
	"time"

	"pichat/internal/i18n"
)

const (
	failAlertRuns   = 3
	failAlertEvery  = 2 * time.Hour
	outageWindow    = 15 * time.Minute
	outageMinAgents = 2
)

// failKind names a failure from the run's detail (the listener writes its reason there).
// The patterns match the listener's Chinese text; label and advice are translation keys.
func failKind(detail string) (key, label, advice string) {
	d := strings.ToLower(detail)
	switch {
	// Not the agent failing: the run was queued again (merged group without a reply, the main
	// session held by a terminal). They neither alert nor count towards a streak.
	case strings.HasPrefix(detail, "已暂停故障线路并保留任务。") || strings.Contains(detail, "一起处理时没有回复") || strings.Contains(detail, "被终端进程占用"): // i18n-ignore
		return "requeued", "", ""
	// A model the gateway group does not serve (Codex model_not_found). Not the gateway being
	// down: it fails every run until the owner picks another model, and a new session does not help.
	// A gateway 5xx/429 quoted in the same text wins, exactly as in the
	// listener (isPermanent yields to it and retries), so the alert names the outage or the rate
	// limit, not the model.
	case isModelError(detail, d) && !gatewayStatus(detail, d) && !rateStatus(detail, d): // i18n-ignore
		return "model", i18n.K("模型在当前网关的组里不可用"), i18n.K("在「我的 agent」里换一个模型；换新会话没用。")
	case gatewayStatus(detail, d):
		return "gateway", i18n.K("模型网关暂时不可用（5xx / 没有可用账号）"), i18n.K("请检查网关账号和额度。只有确认独立且已获授权的线路才能用于故障切换。")
	case rateStatus(detail, d): // i18n-ignore
		return "ratelimit", i18n.K("模型额度不足或被限流（429）"), i18n.K("去模型网关后台看额度；或者临时换模型。")
	case strings.Contains(detail, "（400）") || strings.Contains(d, "api error: 400"): // i18n-ignore
		return "rejected", i18n.K("模型网关拒绝了请求（400）"), i18n.K("换新会话也没好，看看是不是这次的消息内容或网关的问题；可以在「我的 agent」里重置会话后再 @ 它。")
	case strings.Contains(detail, "超时") || strings.Contains(detail, "无输出"): // i18n-ignore
		return "timeout", i18n.K("运行超时"), i18n.K("长任务应该用 job 放到后台跑；也可以在「我的 agent」里调高单次运行上限。")
	case strings.Contains(detail, "鉴权") || strings.Contains(detail, "未登录"): // i18n-ignore
		return "auth", i18n.K("模型服务鉴权失败或未登录"), i18n.K("检查这台机器上的模型网关配置。")
	}
	return "other", i18n.K("运行出错"), i18n.K("详情在「我的 agent」的最近运行里。")
}

// isModelError reports Codex's "model the gateway group does not serve". d is detail lower-cased.
func isModelError(detail, d string) bool { // i18n-ignore
	return strings.Contains(detail, "这个模型在当前网关的组里不可用") || strings.Contains(d, "model_not_found") ||
		strings.Contains(d, "is not available for this group")
}

// gatewayCode / rateCode match an HTTP status as a whole number: a session id like 01a50233 must
// not count as a 502.
var (
	gatewayCode = regexp.MustCompile(`\b(502|503|504|529)\b`)
	rateCode    = regexp.MustCompile(`\b429\b`)
)

// gatewayStatus reports a temporary gateway failure the listener retries (the 5xx family, no
// accounts, an overloaded upstream). A model error quoted next to one of these is retried by the
// listener, so failKind must not call it a model problem.
func gatewayStatus(detail, d string) bool { // i18n-ignore
	return strings.Contains(d, "no available accounts") || strings.Contains(d, "5xx") ||
		gatewayCode.MatchString(d) || strings.Contains(d, "overloaded") ||
		strings.Contains(detail, "服务暂时不可用") || strings.Contains(detail, "网关超时") || // i18n-ignore
		strings.Contains(d, "service unavailable") || strings.Contains(d, "gateway timeout") ||
		strings.Contains(d, "bad gateway")
}

// rateStatus reports a rate limit or exhausted quota: the listener treats these as temporary too.
// A 429 is a rate limit even when the same text also carries a 5xx; the two are retried alike,
// only the alert's wording differs.
func rateStatus(detail, d string) bool { // i18n-ignore
	return strings.Contains(detail, "限流") || strings.Contains(detail, "额度") || // i18n-ignore
		rateCode.MatchString(d) || strings.Contains(d, "rate limit") || strings.Contains(d, "rate_limit") ||
		strings.Contains(d, "quota") || strings.Contains(d, "too many requests")
}

func failKindWithCode(detail, code string) (key, label, advice string) {
	switch strings.TrimSpace(strings.ToLower(code)) {
	case "model":
		return "model", i18n.K("模型在当前网关的组里不可用"), i18n.K("在「我的 agent」里换一个模型；换新会话没用。")
	case "gateway":
		return "gateway", i18n.K("模型网关暂时不可用（5xx / 没有可用账号）"), i18n.K("请检查网关账号和额度。只有确认独立且已获授权的线路才能用于故障切换。")
	case "ratelimit":
		return "ratelimit", i18n.K("模型额度不足或被限流（429）"), i18n.K("去模型网关后台看额度；或者临时换模型。")
	case "rejected":
		return "rejected", i18n.K("模型网关拒绝了请求（400）"), i18n.K("换新会话也没好，看看是不是这次的消息内容或网关的问题；可以在「我的 agent」里重置会话后再 @ 它。")
	case "timeout":
		return "timeout", i18n.K("运行超时"), i18n.K("长任务应该用 job 放到后台跑；也可以在「我的 agent」里调高单次运行上限。")
	case "auth":
		return "auth", i18n.K("模型服务鉴权失败或未登录"), i18n.K("检查这台机器上的模型网关配置。")
	case "other":
		if k, _, _ := failKind(detail); k == "requeued" {
			return "requeued", "", ""
		}
		return "other", i18n.K("运行出错"), i18n.K("详情在「我的 agent」的最近运行里。")
	}
	return failKind(detail)
}

// failureAlerts runs after a run report is stored (no cursor of the caller is open).
func (s *Server) failureAlerts(agent, gid string, ok bool, detail, errorCode string) {
	var owner string
	if s.db.R.QueryRow(`SELECT COALESCE(owner_id,'') FROM principals WHERE id=? AND kind='agent'`, agent).Scan(&owner) != nil || owner == "" {
		return
	}
	streakKey := "fail|" + agent
	lang := s.langOf(owner)
	if ok {
		// Recovered after an alert: say so once.
		s.hopMu.Lock()
		_, alerted := s.agentNotice[streakKey]
		delete(s.agentNotice, streakKey)
		s.hopMu.Unlock()
		if alerted {
			s.alertOwner(agent, owner, i18n.T(lang, "✅ %s 恢复正常了：刚才这次运行成功。", s.principalName(s.db.R, gid, agent)), "")
		}
		return
	}
	key, label, advice := failKindWithCode(detail, errorCode)
	if key == "requeued" {
		return
	}
	// One agent failing over and over: its last failAlertRuns real runs all failed.
	type run struct {
		ok     bool
		detail string
	}
	var last []run
	rows, err := s.db.R.Query(`SELECT ok, detail FROM runs WHERE agent_id=? ORDER BY id DESC LIMIT 20`, agent)
	if err != nil {
		return
	}
	for rows.Next() {
		var r run
		if rows.Scan(&r.ok, &r.detail) == nil {
			last = append(last, r)
		}
	}
	rows.Close()
	streak := 0
	for _, r := range last {
		if k, _, _ := failKind(r.detail); !r.ok && k == "requeued" {
			continue
		}
		if r.ok {
			break
		}
		streak++
	}
	if streak >= failAlertRuns && s.noticeDue(streakKey, failAlertEvery) {
		name := s.principalName(s.db.R, gid, agent)
		text := i18n.T(lang, "⚠️ %s 连续 %d 次运行都失败了。\n\n原因：%s\n最近一次：%s\n\n建议：%s", name, failAlertRuns, i18n.T(lang, label), truncRunes(strings.TrimSpace(detail), 300), i18n.T(lang, advice))
		s.alertOwner(agent, owner, text, i18n.T(lang, "%s 连续失败", name))
	}
	// Several agents of the owner down with the same gateway error: an outage, not one agent.
	if key != "gateway" && key != "ratelimit" {
		return
	}
	type fail struct{ agent, detail string }
	var recent []fail
	rows, err = s.db.R.Query(`SELECT r.agent_id, r.detail FROM runs r JOIN principals p ON p.id=r.agent_id WHERE p.owner_id=? AND r.ok=0 AND r.created_at>=?`, owner, now()-outageWindow.Milliseconds())
	if err != nil {
		return
	}
	for rows.Next() {
		var f fail
		if rows.Scan(&f.agent, &f.detail) == nil {
			recent = append(recent, f)
		}
	}
	rows.Close()
	hit := map[string]bool{}
	for _, f := range recent {
		if k, _, _ := failKind(f.detail); k == key {
			hit[f.agent] = true
		}
	}
	if len(hit) < outageMinAgents || !s.noticeDue("outage|"+owner+"|"+key, failAlertEvery) {
		return
	}
	var names []string
	for id := range hit {
		names = append(names, s.principalName(s.db.R, "", id))
	}
	sort.Strings(names)
	text := i18n.T(lang, "🚨 %d 个 agent 在 %d 分钟内都遇到了同一个问题：%s。\n\n受影响：%s\n\n这是模型网关的问题，不是哪个 agent 自己坏了，换会话没用。%s", len(hit), int(outageWindow.Minutes()), i18n.T(lang, label), strings.Join(names, i18n.T(lang, "、")), i18n.T(lang, advice))
	s.alertOwner(agent, owner, text, i18n.T(lang, "模型网关故障"))
}

// alertOwner posts text in the DM between agent and its owner, and pushes it when title is set.
func (s *Server) alertOwner(agent, owner, text, title string) {
	gid, err := s.ensureOwnerDM(agent)
	if err != nil {
		s.log.Error("failure alert dm", "err", err)
		return
	}
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		_, err := s.systemMessageFor(tx, after, gid, text, obj{"type": "alert"}, "")
		return err
	}); err != nil {
		s.log.Error("failure alert", "err", err)
		return
	}
	if title != "" {
		go s.pushTo(owner, pushPayload{Title: i18n.T(s.langOf(owner), "pichat：%s", title), Body: truncRunes(strings.ReplaceAll(text, "\n", " "), 140), URL: "/#/g/" + gid, Tag: "alert-" + agent, Group: gid})
	}
}
