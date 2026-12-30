package server

// v0.7.0 bots. A bot is an agent with a soul (persona text in every prompt), long-term memories
// kept on the server, and helpers: other agents of the same owner that work in the bot's private
// workspace (a group with work_of = the bot) instead of in the owner's groups. The bot hands work
// to a helper with delegate, the helper delivers in the workspace (which wakes the bot), and the
// bot reports the result back to the group it came from with send_message.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

const (
	maxSoulChars     = 4000
	maxMemoryChars   = 1000
	maxMemories      = 200
	promptMemories   = 50
	maxHelpers       = 10
	maxReportedModel = 300
)

// ---- soul ----

func (s *Server) setSoul(id, soul string) error {
	soul = strings.TrimSpace(soul)
	if utf8.RuneCountInString(soul) > maxSoulChars {
		return badRequest("灵魂（角色设定）最多 %d 字", maxSoulChars)
	}
	_, err := s.db.W.Exec(`UPDATE principals SET soul=? WHERE id=?`, soul, id)
	return err
}

// ---- memories ----

type memory struct {
	ID, Content, Source  string
	CreatedAt, UpdatedAt int64
}

func (m memory) json() obj {
	return obj{"id": m.ID, "content": m.Content, "source": m.Source, "createdAt": m.CreatedAt, "updatedAt": m.UpdatedAt}
}

func (s *Server) memories(agent string, limit int) ([]memory, error) {
	rows, err := s.db.R.Query(`SELECT id,content,source,created_at,updated_at FROM bot_memories WHERE agent_id=? ORDER BY updated_at DESC, id LIMIT ?`, agent, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory
	for rows.Next() {
		var m memory
		if err := rows.Scan(&m.ID, &m.Content, &m.Source, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func cleanMemory(c string) (string, error) {
	c = strings.TrimSpace(c)
	if c == "" || utf8.RuneCountInString(c) > maxMemoryChars {
		return "", badRequest("一条记忆 1 到 %d 字", maxMemoryChars)
	}
	return c, nil
}

func (s *Server) addMemory(a *actor, agent, content, source string) (memory, error) {
	c, err := cleanMemory(content)
	if err != nil {
		return memory{}, err
	}
	m := memory{ID: store.NewID("mem_"), Content: c, Source: source}
	err = s.tx(func(tx *sql.Tx, _ *[]func()) error {
		n, err := countInt(tx, `SELECT COUNT(*) FROM bot_memories WHERE agent_id=?`, agent)
		if err != nil {
			return err
		}
		if n >= maxMemories {
			return errf(409, "conflict", "记忆已经有 %d 条了，先删掉过时的", maxMemories)
		}
		m.CreatedAt = now()
		m.UpdatedAt = m.CreatedAt
		if _, err = tx.Exec(`INSERT INTO bot_memories(id,agent_id,content,source,created_at,updated_at) VALUES(?,?,?,?,?,?)`, m.ID, agent, m.Content, m.Source, m.CreatedAt, m.UpdatedAt); err != nil {
			return err
		}
		return recordEffect(tx, a, "memory", m.ID)
	})
	return m, err
}

// memoryOwner returns the agent a memory belongs to, if caller may change it: the agent itself
// (not from a restricted run) or the agent's owner.
func (s *Server) memoryOwner(a *actor, mid string) (string, error) {
	var agent string
	if err := s.db.R.QueryRow(`SELECT agent_id FROM bot_memories WHERE id=?`, mid).Scan(&agent); err != nil {
		return "", errf(404, "not_found", "没有这条记忆")
	}
	if a.isHuman() {
		if err := s.ownAgent(s.db.R, a, agent); err != nil {
			return "", errf(404, "not_found", "没有这条记忆")
		}
		return agent, nil
	}
	if a.ID != agent || opsAllowed(a) != nil {
		return "", errf(404, "not_found", "没有这条记忆")
	}
	return agent, nil
}

func (s *Server) getAgentMemories(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	ms, err := s.memories(id, maxMemories)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, m := range ms {
		out = append(out, m.json())
	}
	return obj{"memories": out}, nil
}

func (s *Server) postAgentMemory(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	var req struct{ Content string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	m, err := s.addMemory(c.a, id, req.Content, "owner")
	if err != nil {
		return nil, err
	}
	return obj{"memory": m.json()}, nil
}

func (s *Server) patchMemory(c *ctx) (any, error) {
	mid := c.r.PathValue("id")
	if _, err := s.memoryOwner(c.a, mid); err != nil {
		return nil, err
	}
	var req struct{ Content string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	content, err := cleanMemory(req.Content)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.W.Exec(`UPDATE bot_memories SET content=?,updated_at=? WHERE id=?`, content, now(), mid); err != nil {
		return nil, err
	}
	return obj{}, nil
}

func (s *Server) deleteMemory(c *ctx) (any, error) {
	mid := c.r.PathValue("id")
	if _, err := s.memoryOwner(c.a, mid); err != nil {
		return nil, err
	}
	_, err := s.db.W.Exec(`DELETE FROM bot_memories WHERE id=?`, mid)
	return obj{}, err
}

// ---- helpers and the workspace ----

func (s *Server) helpersOf(bot string) []obj {
	rows, err := s.db.R.Query(`SELECT h.helper_id,p.display_name,COALESCE(p.platform,'') FROM bot_helpers h JOIN principals p ON p.id=h.helper_id
		WHERE h.bot_id=? AND p.deleted_at IS NULL ORDER BY h.created_at`, bot)
	if err != nil {
		return []obj{}
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, name, platform string
		rows.Scan(&id, &name, &platform)
		out = append(out, obj{"id": id, "name": name, "platform": platform})
	}
	return out
}

// botsOf lists the bots agent works for, with their workspaces.
func (s *Server) botsOf(agent string) []obj {
	rows, err := s.db.R.Query(`SELECT h.bot_id,p.display_name,COALESCE(g.id,'') FROM bot_helpers h JOIN principals p ON p.id=h.bot_id
		LEFT JOIN groups g ON g.work_of=h.bot_id WHERE h.helper_id=? AND p.deleted_at IS NULL`, agent)
	if err != nil {
		return []obj{}
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, name, ws string
		rows.Scan(&id, &name, &ws)
		out = append(out, obj{"id": id, "name": name, "workspaceId": ws})
	}
	return out
}

func (s *Server) workspaceOf(bot string) string {
	var gid string
	s.db.R.QueryRow(`SELECT id FROM groups WHERE work_of=?`, bot).Scan(&gid)
	return gid
}

// PUT /agents/{id}/helpers {helperIds}: the owner sets the bot's helpers. The workspace is made on
// first use; helpers join it and get a grant so the bot commands them there (only there).
func (s *Server) putHelpers(c *ctx) (any, error) {
	bot := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, bot); err != nil {
		return nil, err
	}
	var req struct {
		HelperIDs []string `json:"helperIds"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		return s.setHelpers(tx, after, c.a, bot, req.HelperIDs)
	}); err != nil {
		return nil, err
	}
	a, err := s.agentJSON(bot)
	return obj{"agent": a}, err
}

// setHelpers makes helperIDs the bot's helpers (owner's agents only): the workspace is made on first
// use, helpers join it and get the grants that let the bot command them there (only there).
func (s *Server) setHelpers(tx *sql.Tx, after *[]func(), owner *actor, bot string, helperIDs []string) error {
	if err := s.ownAgent(tx, owner, bot); err != nil {
		return err
	}
	if len(helperIDs) > maxHelpers {
		return badRequest("一个 bot 最多 %d 个手下", maxHelpers)
	}
	want := map[string]bool{}
	for _, h := range helperIDs {
		if h == bot {
			return badRequest("bot 不能是自己的手下")
		}
		if err := s.ownAgent(tx, owner, h); err != nil {
			return badRequest("手下必须是你自己的 agent")
		}
		var isBot int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM bot_helpers WHERE bot_id=? AND helper_id=?`, h, bot).Scan(&isBot); err != nil {
			return err
		}
		if isBot > 0 {
			return badRequest("%s 已经把这个 bot 当手下了，不能互为手下", s.principalName(tx, "", h))
		}
		want[h] = true
	}

	ws, err := workspaceID(tx, owner.ID, bot)
	if err != nil {
		return err
	}
	if ws == "" && len(want) > 0 {
		ws, err = s.newWorkspace(tx, after, owner.ID, bot, s.principalName(tx, "", bot))
		if err != nil {
			return err
		}
	}
	cur, err := scanStrings(tx.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=?`, bot))
	if err != nil {
		return err
	}
	for _, h := range cur {
		if want[h] {
			delete(want, h)
			continue
		}
		if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE bot_id=? AND helper_id=?`, bot, h); err != nil {
			return err
		}
		if ws != "" {
			// removeMember unassigns tasks even when the workspace itself survives.
			if err := checkDeparture(tx, ws, h); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM grants WHERE group_id=? AND ((agent_id=? AND user_id=?) OR (agent_id=? AND user_id=?))`, ws, h, bot, bot, h); err != nil {
				return err
			}
			if err := s.removeMember(tx, after, ws, h, s.t(" 不再是手下，离开了工作区")); err != nil {
				return err
			}
		}
	}
	for h := range want {
		if _, err := tx.Exec(`INSERT INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, bot, h, now()); err != nil {
			return err
		}
		if err := s.joinReport(tx, after, ws, bot, h); err != nil {
			return err
		}
	}
	if ws != "" {
		if _, err := s.dissolveIfEmpty(tx, after, bot, ws); err != nil {
			return err
		}
	}
	*after = append(*after, func() { s.hub.sendHumans(owner.ID, encodeEvent(0, "groups", obj{})) })
	return nil
}

// sweepEmptyWorkspaces (v1.6.2): dissolve every workspace whose bot has no helper left. Run once at
// startup for the workspaces left behind before this version; idempotent, it logs each one it removed.
func (s *Server) sweepEmptyWorkspaces(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT g.id,g.work_of,COALESCE(p.display_name,'') FROM groups g LEFT JOIN principals p ON p.id=g.work_of
		WHERE g.work_of IS NOT NULL AND g.work_of <> ''
		AND NOT EXISTS (SELECT 1 FROM bot_helpers h JOIN principals hp ON hp.id=h.helper_id WHERE h.bot_id=g.work_of AND hp.deleted_at IS NULL)`)
	if err != nil {
		return
	}
	type ws struct{ gid, bot, name string }
	var list []ws
	for rows.Next() {
		var w ws
		if rows.Scan(&w.gid, &w.bot, &w.name) == nil {
			list = append(list, w)
		}
	}
	rows.Close()
	for _, w := range list {
		if ctx.Err() != nil {
			return
		}
		var removed bool
		err := s.tx(func(tx *sql.Tx, after *[]func()) error {
			var err error
			removed, err = s.dissolveIfEmpty(tx, after, w.bot, w.gid)
			return err
		})
		if err != nil {
			s.log.Error("解散空工作区失败", "group", w.gid, "bot", w.bot, "err", err)
			continue
		}
		if !removed {
			continue
		}
		s.log.Info("解散了没有手下的工作区", "group", w.gid, "bot", w.bot, "name", w.name)
	}
}

// workspaceBot: the bot whose workspace gid is ("" for ordinary groups).
func (s *Server) workspaceBot(q querier, gid string) string {
	var bot sql.NullString
	q.QueryRow(`SELECT work_of FROM groups WHERE id=?`, gid).Scan(&bot)
	return bot.String
}

// ---- MCP tools ----

func (s *Server) toolMemoryWrite(a *actor, args toolArgs) obj {
	if err := opsAllowed(a); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	m, err := s.addMemory(a, a.ID, args.Content, "agent")
	if err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	return toolText(s.ta(a, "已记下（%s）。以后每次运行，这条都会出现在你的提示词里。", m.ID))
}

func (s *Server) toolMemoryList(a *actor, args toolArgs) obj {
	if err := opsAllowed(a); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	ms, err := s.memories(a.ID, maxMemories)
	if err != nil {
		return toolErr(s.ta(a, "读取记忆失败"))
	}
	q := strings.ToLower(strings.TrimSpace(args.Query))
	var b strings.Builder
	n := 0
	for _, m := range ms {
		if q != "" && !strings.Contains(strings.ToLower(m.Content), q) {
			continue
		}
		n++
		fmt.Fprintf(&b, "\n%s [%s %s] %s", m.ID, s.ta(a, map[string]string{"agent": i18n.K("你记的"), "owner": i18n.K("owner 写的")}[m.Source]), time.UnixMilli(m.UpdatedAt).In(s.loc).Format("01-02"), m.Content)
	}
	if n == 0 {
		if q != "" {
			return toolText(s.ta(a, "没有匹配「%s」的记忆。", args.Query))
		}
		return toolText(s.ta(a, "没有记忆。"))
	}
	return toolText(s.ta(a, "你的记忆（%d 条，新→旧）：%s", n, b.String()))
}

func (s *Server) toolMemoryForget(a *actor, args toolArgs) obj {
	if err := opsAllowed(a); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	id := strings.TrimSpace(args.MemoryID)
	if _, err := s.memoryOwner(a, id); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	if _, err := s.db.W.Exec(`DELETE FROM bot_memories WHERE id=?`, id); err != nil {
		return toolErr(s.ta(a, "删除失败"))
	}
	return toolText(s.ta(a, "已删除 %s", id))
}

// delegate: the bot posts the task to a helper in its workspace (with an @, which wakes the
// helper when allowed) and records it as a todo task assigned to the helper.
func (s *Server) toolDelegate(a *actor, args toolArgs) obj {
	if err := opsAllowed(a); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	ws := s.workspaceOf(a.ID)
	helpers := s.helpersOf(a.ID)
	if ws == "" || len(helpers) == 0 {
		return toolErr(s.ta(a, "你还没有下属：owner 要先在「组织架构」里把别的 agent 设成你的下属"))
	}
	who := strings.TrimPrefix(strings.TrimSpace(args.Helper), "@")
	var helper obj
	for _, h := range helpers {
		if h["id"] == who || strings.EqualFold(h["name"].(string), who) || strings.EqualFold(s.principalName(s.db.R, ws, h["id"].(string)), who) {
			helper = h
			break
		}
	}
	if helper == nil {
		var names []string
		for _, h := range helpers {
			names = append(names, s.principalName(s.db.R, ws, h["id"].(string)))
		}
		return toolErr(s.ta(a, "没有这个手下：%s。你的手下：%s", who, strings.Join(names, s.ta(a, "、"))))
	}
	task := strings.TrimSpace(args.Task)
	if task == "" || utf8.RuneCountInString(task) > 8000 {
		return toolErr(s.ta(a, "task 1 到 8000 字：写清楚要做什么、交付什么、验收标准"))
	}
	if _, err := taskGoal(taskGoalArg(args)); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	if reviewer := taskReviewerArg(args); reviewer != "" {
		if err := checkTaskMember(s.db.R, ws, reviewer); err != nil {
			return toolErrFrom(s.actorLang(a), err)
		}
	}
	hid := helper["id"].(string)
	nick := s.principalName(s.db.R, ws, hid)
	if args.SourceGroupID != "" && (args.SourceGroupID != a.RunLabel || args.SourceSeq <= 0) || args.SourceSeq < 0 {
		return toolErr(s.ta(a, "跨群来源必须同时指定有效的来源群和消息序号"))
	}
	var origin taskOrigin
	if args.SourceSeq > 0 {
		origin = taskOrigin{a.RunLabel, int64(args.SourceSeq)}
	}
	if !validRisk(strings.TrimSpace(args.Risk)) {
		return toolErr(s.ta(a, "risk 只能是 low、medium 或 high"))
	}
	riskLine := ""
	if utf8.RuneCountInString(args.Limits) > 600 || utf8.RuneCountInString(args.Acceptance) > 600 {
		return toolErr(s.ta(a, "分工范围和验收条件分别不能超过 600 字"))
	}
	if k := map[string]string{
		"low":    i18n.K("\n风险：低。自查通过（测试和自动检查都过）就直接交付，不用等验收。"),
		"medium": i18n.K("\n风险：中。交付时附自检结果，会验收一次。"),
		"high":   i18n.K("\n风险：高。先说方案再动手；交付时附完整自检和影响范围，会逐项验收。"),
	}[strings.TrimSpace(args.Risk)]; k != "" {
		riskLine = s.ta(a, k)
	}
	if goal := taskGoalArg(args); goal != "" {
		riskLine += "\n" + s.ta(a, "业务目标 %s", goal)
	}
	if boolOr(args.IndependentReview, false) || taskReviewerArg(args) != "" || strings.TrimSpace(args.Risk) == "high" {
		riskLine += "\n" + s.ta(a, "需要独立审核。请用 deliverySeq 关联你实际发出的交付消息，交由另一人审核。")
	}
	if v := strings.TrimSpace(args.Limits); v != "" {
		riskLine += s.ta(a, "\n工作边界 %s", v)
	}
	if v := strings.TrimSpace(args.Acceptance); v != "" {
		riskLine += s.ta(a, "\n验收条件 %s", v)
	}
	text := "@" + nick + " " + task + riskLine + s.ta(a, "\n\n做完后在这里回复交付（写清楚改了什么、结果在哪、怎么验证）。")
	title := strings.SplitN(task, "\n", 2)[0]
	if utf8.RuneCountInString(title) > 80 {
		title = string([]rune(title)[:79]) + "…" // i18n-ignore: ellipsis
	}
	var t obj
	var duplicate string
	req := sendReq{Text: text, Mentions: []string{hid}, IgnoreNew: true}
	req.saveDelegation = func(tx *sql.Tx, after *[]func(), seq int64) error {
		if s.workspaceBot(tx, ws) != a.ID || !directBoss(tx, hid, a.ID) {
			return errForbidden()
		}
		if err := checkDirections(tx, a); err != nil {
			return err
		}
		if a.TokenKind == "run" && a.ExecutionID != "" {
			// Roll back the new post as well as its wake if a retry raced a
			// successful delegation. Different briefs can share a worker.
			err := tx.QueryRow(`SELECT t.id FROM run_effects e JOIN tasks t ON t.id=e.ref
				JOIN messages m ON m.group_id=t.group_id AND m.seq=t.source_seq
				WHERE e.agent_id=? AND e.execution_id=? AND e.kind='delegated'
				AND t.group_id=? AND t.assignee_id=? AND m.body=? LIMIT 1`, a.ID, a.ExecutionID, ws, hid, text).Scan(&duplicate)
			if err == nil {
				return swarmConflict()
			}
			if err != sql.ErrNoRows {
				return err
			}
			var started bool
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM swarm_intents i
				WHERE i.lead_id=? AND i.execution=? AND (i.relay_seq>0 OR EXISTS(
				SELECT 1 FROM swarm_runs r WHERE r.lead_id=i.lead_id AND r.origin=i.group_id AND r.source_seq=i.source_seq)))`, a.ID, a.ExecutionID).Scan(&started); err != nil {
				return err
			}
			if started {
				return swarmConflict()
			}
		}
		note := s.ta(a, "派活：#%d", seq)
		summary := ""
		if args.Summary != nil {
			summary = cleanHumanSummary(*args.Summary)
		}
		var err error
		nb, nerr := parseNotBeforeRaw(args.NotBefore, s.loc)
		if nerr != nil {
			return nerr
		}
		t, err = s.createTaskTx(tx, after, a, ws, newTask{taskDependencies: args.taskDependencies, Title: title, Note: note, Summary: summary, Status: "todo", Assignee: &hid, SourceGroupID: ws, origin: origin, SourceSeq: seq, Risk: strings.TrimSpace(args.Risk), Goal: taskGoalArg(args), IndependentReview: boolOr(args.IndependentReview, false), ReviewerID: taskReviewerArg(args), NotBefore: nb, ParentTaskID: strings.TrimSpace(args.ParentTaskID)})
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO task_assignments(task_id,limits,acceptance) VALUES(?,?,?)`, t["id"], strings.TrimSpace(args.Limits), strings.TrimSpace(args.Acceptance)); err != nil {
			return err
		}
		return recordEffect(tx, a, "delegated", t["id"].(string))
	}
	res, err := s.postMessage(a, nil, ws, req)
	if duplicate != "" {
		return toolText(s.ta(a, "已保留先前派工 %s，未重复发送。请核对实际接单状态。", duplicate))
	}
	if err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	seq := res["message"].(obj)["seq"].(int64)
	queued := slices.Contains(res["woken"].([]string), hid)
	result := s.ta(a, "已发到 %s，#%d", ws, seq)
	if queued && s.canCommand(s.db.R, a.ID, hid, ws) {
		result = s.ta(a, "已派给 @%s（工作区 %s #%d），尚未确认接单。", nick, ws, seq)
	}
	result += s.wakeReceipt(a, ws, res)
	taskID := t["id"].(string)
	result += s.ta(a, "，任务 %v", taskID) + dependencyReceipt(t)
	if opsCommander(a) && s.builtinFor(a, "wake_me") {
		// One check beyond the helper's batching window. Never poll indefinitely.
		delay := 30 + int(s.wakePolicy(hid).batch/time.Minute)
		al, err := s.setAlarm(a, ws, alarmReq{TaskID: taskID, InMinutes: flexInt(delay)}, hid)
		if err == nil {
			return toolText(result + s.ta(a, "。已设一次跟进 %s（%s），完成或改派后自动取消。", al["id"], time.UnixMilli(al["fireAt"].(int64)).In(s.loc).Format(time.RFC3339)))
		}
	}
	return toolText(result + s.ta(a, "。未能自动安排跟进，请核对定时权限、名额和任务状态。"))
}

// Only server-generated ids and reason codes go into the diagnostic. A queued
// wake is neither a confirmed delivery nor proof the recipient may execute.
func (s *Server) wakeReceipt(a *actor, gid string, res obj) string {
	var b strings.Builder
	if hint, ok := res["mentionHint"].(string); ok {
		b.WriteString(" " + hint)
	}
	for _, x := range res["notWoken"].([]obj) {
		b.WriteString(s.ta(a, " 未唤醒 %s（%s）。核对路由、限制或改派，不要重复发送。", x["id"], x["reason"]))
	}
	for _, id := range res["woken"].([]string) {
		if !s.canCommand(s.db.R, a.ID, id, gid) {
			b.WriteString(s.ta(a, " %s 仅排队收到信息，你在本群无权指挥它执行。", id))
		} else {
			b.WriteString(s.ta(a, " 已排队唤醒 %s，待确认接单。", id))
		}
	}
	return b.String()
}

// send_message: post to a group the agent is in (a bot reporting back from its workspace, or any
// agent that needs to say something in another group). Restricted runs never see it.
func (s *Server) toolSendMessage(a *actor, args toolArgs) obj {
	if err := opsAllowed(a); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	gid := strings.TrimSpace(args.GroupID)
	if gid == "" {
		return toolErr(s.ta(a, "缺少 groupId"))
	}
	text := strings.TrimSpace(args.Text)
	req := sendReq{Text: text, IgnoreNew: true, Covers: args.Covers, Response: args.Response}
	if args.ReplyTo > 0 {
		r := int64(args.ReplyTo)
		req.ReplyTo = &r
	}
	res, err := s.postMessage(a, nil, gid, req)
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.code == "silent" {
			return toolErr(s.ta(a, "这条是静默标记，没有发出"))
		}
		return toolErrFrom(s.actorLang(a), err)
	}
	return toolText(s.ta(a, "已发到 %s，#%d", gid, res["message"].(obj)["seq"]) + s.wakeReceipt(a, gid, res))
}

// ---- models the listener reports (v0.7.0 dropdown) ----

func cleanModels(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, m := range in {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] || !modelRe.MatchString(m) {
			continue
		}
		seen[m] = true
		out = append(out, m)
		if len(out) >= maxReportedModel {
			break
		}
	}
	return out
}

func (s *Server) reportedModels(id string) []string {
	var raw sql.NullString
	s.db.R.QueryRow(`SELECT runtime_models FROM principals WHERE id=?`, id).Scan(&raw)
	out := []string{}
	if raw.Valid {
		json.Unmarshal([]byte(raw.String), &out)
	}
	return out
}

// ---- CLIs the listener reports installed (v1.6.0) ----

// cleanClis keeps only the known CLIs, in the order they were sent.
func cleanClis(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range in {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] || !runAgents[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

func (s *Server) reportedClis(id string) []string {
	var raw sql.NullString
	s.db.R.QueryRow(`SELECT runtime_clis FROM principals WHERE id=?`, id).Scan(&raw)
	out := []string{}
	if raw.Valid {
		json.Unmarshal([]byte(raw.String), &out)
	}
	return out
}
