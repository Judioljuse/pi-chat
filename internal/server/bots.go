package server

// v0.7.0 bots. A bot is an agent with a soul (persona text in every prompt), long-term memories
// kept on the server, and helpers: other agents of the same owner that work in the bot's private
// workspace (a group with work_of = the bot) instead of in the owner's groups. The bot hands work
// to a helper with delegate, the helper delivers in the workspace (which wakes the bot), and the
// bot reports the result back to the group it came from with send_message.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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

func (s *Server) addMemory(agent, content, source string) (memory, error) {
	c, err := cleanMemory(content)
	if err != nil {
		return memory{}, err
	}
	var n int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM bot_memories WHERE agent_id=?`, agent).Scan(&n)
	if n >= maxMemories {
		return memory{}, errf(409, "conflict", "记忆已经有 %d 条了，先删掉过时的", maxMemories)
	}
	m := memory{ID: store.NewID("mem_"), Content: c, Source: source, CreatedAt: now(), UpdatedAt: now()}
	_, err = s.db.W.Exec(`INSERT INTO bot_memories(id,agent_id,content,source,created_at,updated_at) VALUES(?,?,?,?,?,?)`, m.ID, agent, m.Content, m.Source, m.CreatedAt, m.UpdatedAt)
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
	m, err := s.addMemory(id, req.Content, "owner")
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
	if err := s.setHelpers(c.a, bot, req.HelperIDs); err != nil {
		return nil, err
	}
	a, err := s.agentJSON(bot)
	return obj{"agent": a}, err
}

// setHelpers makes helperIDs the bot's helpers (owner's agents only): the workspace is made on first
// use, helpers join it and get the grants that let the bot command them there (only there).
func (s *Server) setHelpers(owner *actor, bot string, helperIDs []string) error {
	c := struct{ a *actor }{owner}
	req := struct{ HelperIDs []string }{helperIDs}
	if len(req.HelperIDs) > maxHelpers {
		return badRequest("一个 bot 最多 %d 个手下", maxHelpers)
	}
	want := map[string]bool{}
	for _, h := range req.HelperIDs {
		if h == bot {
			return badRequest("bot 不能是自己的手下")
		}
		if err := s.ownAgent(s.db.R, c.a, h); err != nil {
			return badRequest("手下必须是你自己的 agent")
		}
		var isBot int
		s.db.R.QueryRow(`SELECT COUNT(*) FROM bot_helpers WHERE bot_id=? AND helper_id=?`, h, bot).Scan(&isBot)
		if isBot > 0 {
			return badRequest("%s 已经把这个 bot 当手下了，不能互为手下", s.principalName(s.db.R, "", h))
		}
		want[h] = true
	}
	var botName string
	s.db.R.QueryRow(`SELECT display_name FROM principals WHERE id=?`, bot).Scan(&botName)
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		var ws string
		tx.QueryRow(`SELECT id FROM groups WHERE work_of=?`, bot).Scan(&ws)
		if ws == "" && len(want) > 0 {
			ws = store.NewID("g_")
			if _, err := tx.Exec(`INSERT INTO groups(id,kind,name,topic,owner_id,created_at,work_of) VALUES(?,?,?,?,?,?,?)`,
				ws, "group", workspaceName(botName), s.t("上级和下属私下干活的地方：下属在这里接活、交付，上级验收后把结论发回原来的群。"), c.a.ID, now(), bot); err != nil {
				return err
			}
			if _, err := s.addMember(tx, after, ws, c.a.ID, "owner"); err != nil {
				return err
			}
			if _, err := s.addMember(tx, after, ws, bot, "member"); err != nil {
				return err
			}
			// Bot and helpers pass work back and forth here: no hop cap (the per-agent hourly budget still applies).
			if _, err := tx.Exec(`UPDATE groups SET hop_limit=? WHERE id=?`, unlimitedHopLimit, ws); err != nil {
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
				tx.Exec(`DELETE FROM grants WHERE group_id=? AND ((agent_id=? AND user_id=?) OR (agent_id=? AND user_id=?))`, ws, h, bot, bot, h)
				if err := s.removeMember(tx, after, ws, h, s.t(" 不再是手下，离开了工作区")); err != nil {
					return err
				}
			}
		}
		for h := range want {
			if _, err := tx.Exec(`INSERT INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, bot, h, now()); err != nil {
				return err
			}
			if _, err := s.addMemberBy(tx, after, ws, h, "member", ""); err != nil {
				return err
			}
			// The bot commands its helpers in the workspace, and their deliveries there wake the bot
			// with its commander tier (so it can report back); both only in the workspace.
			for _, g := range [][2]string{{h, bot}, {bot, h}} {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO grants(agent_id,user_id,group_id,created_at) VALUES(?,?,?,?)`, g[0], g[1], ws, now()); err != nil {
					return err
				}
			}
		}
		// v1.6.2: a bot without a single helper is not a boss any more: dissolve its workspace in the
		// same transaction (the owner asked for it to go, chat records included). A later helper
		// makes a fresh one.
		if ws != "" {
			var left int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL`, bot).Scan(&left); err != nil {
				return err
			}
			if left == 0 {
				if err := s.dissolve(tx, after, ws); err != nil {
					return err
				}
			}
		}
		*after = append(*after, func() { s.hub.sendHumans(c.a.ID, encodeEvent(0, "groups", obj{})) })
		return nil
	})
	return err
}

// sweepEmptyWorkspaces (v1.6.2): dissolve every workspace whose bot has no helper left. Run once at
// startup for the workspaces left behind before this version; idempotent, it logs each one it removed.
func (s *Server) sweepEmptyWorkspaces() {
	rows, err := s.db.R.Query(`SELECT g.id,g.work_of,COALESCE(p.display_name,'') FROM groups g LEFT JOIN principals p ON p.id=g.work_of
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
		err := s.tx(func(tx *sql.Tx, after *[]func()) error { return s.dissolve(tx, after, w.gid) })
		if err != nil {
			s.log.Error("解散空工作区失败", "group", w.gid, "bot", w.bot, "err", err)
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
	m, err := s.addMemory(a.ID, args.Content, "agent")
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
// helper as a commander) and records it as a todo task assigned to the helper.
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
	hid := helper["id"].(string)
	nick := s.principalName(s.db.R, ws, hid)
	origin := ""
	if a.TokenKind == "run" && a.RunLabel != "" && a.RunLabel != ws {
		var gname, gkind string
		s.db.R.QueryRow(`SELECT name,kind FROM groups WHERE id=?`, a.RunLabel).Scan(&gname, &gkind)
		if gkind == "dm" {
			gname = s.ta(a, "私聊")
		}
		origin = s.ta(a, "「%s」（%s）", gname, a.RunLabel)
		if args.SourceSeq > 0 {
			origin += fmt.Sprintf("#%d", args.SourceSeq)
		}
	}
	riskLine := ""
	if k := map[string]string{
		"low":    i18n.K("\n风险：低。自查通过（测试和自动检查都过）就直接交付，不用等验收。"),
		"medium": i18n.K("\n风险：中。交付时附自检结果，会验收一次。"),
		"high":   i18n.K("\n风险：高。先说方案再动手；交付时附完整自检和影响范围，会逐项验收。"),
	}[strings.TrimSpace(args.Risk)]; k != "" {
		riskLine = s.ta(a, k)
	}
	text := "@" + nick + " " + task + riskLine + s.ta(a, "\n\n做完后在这里回复交付（写清楚改了什么、结果在哪、怎么验证）。")
	if origin != "" {
		text += s.ta(a, "\n来源：%s", origin)
	}
	res, err := s.postMessage(a, nil, ws, sendReq{Text: text, Mentions: []string{hid}, IgnoreNew: true})
	if err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	seq := res["message"].(obj)["seq"].(int64)
	title := strings.SplitN(task, "\n", 2)[0]
	if utf8.RuneCountInString(title) > 80 {
		title = string([]rune(title)[:79]) + "…" // i18n-ignore: ellipsis
	}
	note := s.ta(a, "派活：#%d", seq)
	if origin != "" {
		note += s.ta(a, "；来源：%s", origin)
	}
	tasks := ""
	// The bot's run token is scoped to the origin group; tasks in the workspace are created as the bot itself.
	if t, err := s.createTask(&actor{ID: a.ID, Kind: "agent", OwnerID: a.OwnerID, DisplayName: a.DisplayName, TokenKind: "agent"}, ws,
		newTask{Title: title, Note: note, Status: "todo", Assignee: &hid, SourceSeq: seq, Risk: strings.TrimSpace(args.Risk)}); err == nil {
		tasks = s.ta(a, "，任务 %v", t["id"])
	}
	back := origin
	if back == "" {
		back = s.ta(a, "原来的群")
	}
	return toolText(s.ta(a, "已派给 @%s（工作区 %s #%d%s）。它交付后你会在工作区被叫醒；验收后用 send_message 把结论发回%s。现在不用等它，可以结束本次运行。",
		nick, ws, seq, tasks, back))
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
	req := sendReq{Text: text, IgnoreNew: true}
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
	return toolText(s.ta(a, "已发到 %s，#%d", gid, res["message"].(obj)["seq"]))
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
