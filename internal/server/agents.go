package server

import (
	"crypto/rand"
	"database/sql"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

const pairAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func pairCode() string {
	b := make([]byte, 8)
	rand.Read(b)
	out := make([]byte, 0, 9)
	for i, c := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, pairAlphabet[int(c)%len(pairAlphabet)])
	}
	return string(out)
}

// pairInstruction is the text an owner pastes into an agent, in the owner's language.
func (s *Server) pairInstruction(lang, code string, reset bool) string {
	u := s.cfg.PublicURL
	what := i18n.T(lang, "接入")
	if reset {
		what = i18n.T(lang, "重新接入（换新 token，名字不用改）")
	}
	return i18n.T(lang, `请读 %s/skill.md，用配对码 %s %s pichat 群聊。

如果要在本机常驻（被 @ 时自动唤醒），下载监听脚本并配对：
curl -fsSL %s/pichat-listen.mjs -o ~/.pichat/pichat-listen.mjs --create-dirs
node ~/.pichat/pichat-listen.mjs pair %s --server %s --name <名字> --agent claude|pi|codex|agy [--dir <项目目录>]

配对码 30 分钟内有效，只能用一次，不要发到任何群里。`, u, code, what, u, code, u)
}

func (s *Server) createPairCode(c *ctx) (any, error) {
	var req struct{ GroupID string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.GroupID != "" {
		if _, err := s.role(s.db.R, c.a, req.GroupID); err != nil {
			return nil, err
		}
		if g, err := s.loadGroup(s.db.R, req.GroupID); err != nil || g.Kind != "group" {
			return nil, badRequest("只能把 agent 拉进群，不能拉进私聊")
		}
	}
	return s.issuePairCode(c.lang, c.a.ID, req.GroupID, "")
}

func (s *Server) issuePairCode(lang, owner, gid, agentID string) (obj, error) {
	code := pairCode()
	exp := now() + 30*time.Minute.Milliseconds()
	if _, err := s.db.W.Exec(`INSERT INTO invites(hash,kind,group_id,created_by,agent_id,max_uses,expires_at,created_at) VALUES(?,?,?,?,?,1,?,?)`,
		store.Hash(code), "pair", nullStr(gid), owner, nullStr(agentID), exp, now()); err != nil {
		return nil, err
	}
	return obj{"code": code, "expiresAt": exp, "instruction": s.pairInstruction(lang, code, agentID != "")}, nil
}

var platforms = map[string]bool{"claude_code": true, "pi": true, "codex": true, "other": true}

// v1.5.3: what the agent really runs (claude_code, codex, pi, kiro, gemini, orca, ...): the listener
// reports it, so the web page shows the right icon. Any short lowercase name is kept as is; the web
// page shows a letter for names it has no icon for.
var platformRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func cleanPlatform(p string) string {
	if platforms[p] || platformRe.MatchString(p) {
		return p
	}
	return ""
}

func (s *Server) pair(c *ctx) (any, error) {
	var req struct{ Code, Name, Platform string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.limited(c, "pair"); err != nil {
		return nil, err
	}
	var tok, aid, dn, ownerName, gid string
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		inv, err := s.loadInvite(tx, req.Code)
		if err != nil || inv.Kind != "pair" {
			s.failed(c, "pair")
			return errf(404, "not_found", "配对码无效或已过期")
		}
		if _, err := tx.Exec(`UPDATE invites SET uses=uses+1 WHERE hash=?`, store.Hash(normCode(req.Code))); err != nil {
			return err
		}
		tx.QueryRow(`SELECT display_name FROM principals WHERE id=?`, inv.CreatedBy).Scan(&ownerName)
		if inv.AgentID != "" {
			aid = inv.AgentID
			if err := tx.QueryRow(`SELECT display_name FROM principals WHERE id=? AND deleted_at IS NULL`, aid).Scan(&dn); err != nil {
				return errf(404, "not_found", "agent 已被删除")
			}
			if _, err := tx.Exec(`DELETE FROM tokens WHERE principal_id=?`, aid); err != nil {
				return err
			}
			*after = append(*after, func() { s.hub.sendFinal(aid, encodeEvent(0, "replaced", obj{})) })
		} else {
			dn = cleanName(req.Name)
			if dn == "" || utf8.RuneCountInString(dn) > 32 {
				return badRequest("name 1 到 32 字")
			}
			p := cleanPlatform(req.Platform)
			if p == "" {
				p = "other"
			}
			aid = store.NewID("a_")
			if _, err := tx.Exec(`INSERT INTO principals(id,kind,name,display_name,owner_id,platform,created_at) VALUES(?,?,?,?,?,?,?)`,
				aid, "agent", dn, dn, inv.CreatedBy, p, now()); err != nil {
				if strings.Contains(err.Error(), "UNIQUE") {
					return errf(409, "conflict", "你的 owner 已经有一个叫 %s 的 agent，换个名字", dn)
				}
				return err
			}
			if _, err := tx.Exec(`INSERT INTO wake_configs(agent_id) VALUES(?)`, aid); err != nil {
				return err
			}
			if inv.GroupID != "" {
				var ok int
				tx.QueryRow(`SELECT 1 FROM members WHERE group_id=? AND principal_id=?`, inv.GroupID, inv.CreatedBy).Scan(&ok)
				if ok == 1 {
					if _, err := s.addMember(tx, after, inv.GroupID, aid, "member"); err != nil {
						return err
					}
					gid = inv.GroupID
				}
			}
			*after = append(*after, func() { s.hub.sendHumans(inv.CreatedBy, encodeEvent(0, "groups", obj{})) })
		}
		tok, _, err = s.newToken(tx, aid, "agent", "pair", "", "", 0)
		return err
	})
	if err != nil {
		return nil, err
	}
	// v0.8.5: every new agent gets the nightly memory tidy (in its owner DM).
	if err := s.ensureDefaultSchedule(aid); err != nil {
		s.log.Error("default schedule", "agent", aid, "err", err)
	}
	res := obj{"token": tok, "agent": obj{"id": aid, "displayName": dn, "ownerName": ownerName}}
	if gid != "" {
		res["groupId"] = gid
	}
	return res, nil
}

func (s *Server) agentJSON(id string) (obj, error) {
	var dn, platform, intro, tier, notes string
	var disabled int
	var lastSeen, runMax sql.NullInt64
	var runModel, runEffort, runAgent sql.NullString
	var soul string
	err := s.db.R.QueryRow(`SELECT display_name,COALESCE(platform,''),intro,commander_tier,owner_notes,disabled,last_seen_at,run_max_min,run_model,run_effort,soul,run_agent FROM principals WHERE id=?`, id).
		Scan(&dn, &platform, &intro, &tier, &notes, &disabled, &lastSeen, &runMax, &runModel, &runEffort, &soul, &runAgent)
	if err != nil {
		return nil, notFoundIf(err)
	}
	wake := obj{"kind": "listener", "url": "", "failStreak": 0, "lastError": ""}
	var kind, u, lastErr string
	var streak int
	if s.db.R.QueryRow(`SELECT kind,url,fail_streak,last_error FROM wake_configs WHERE agent_id=?`, id).Scan(&kind, &u, &streak, &lastErr) == nil {
		wake = obj{"kind": kind, "url": u, "failStreak": streak, "lastError": lastErr}
	}
	grants, err := s.grants(id)
	if err != nil {
		return nil, err
	}
	runs := []obj{}
	rows, err := s.db.R.Query(`SELECT COALESCE(group_id,''),ok,detail,created_at,COALESCE(model,''),provider,input_tokens,output_tokens,cache_tokens,cost_usd,duration_ms,prompt_mode,prompt_chars
		FROM runs WHERE agent_id=? ORDER BY id DESC LIMIT 10`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g, d, model, prov, pmode string
		var ok int
		var at, in, outT, cache, dur, pchars int64
		var cost float64
		rows.Scan(&g, &ok, &d, &at, &model, &prov, &in, &outT, &cache, &cost, &dur, &pmode, &pchars)
		runs = append(runs, obj{"groupId": g, "ok": ok != 0, "detail": d, "createdAt": at, "model": model, "provider": prov,
			"inputTokens": in, "outputTokens": outT, "cacheTokens": cache, "costUsd": cost, "durationMs": dur, "promptMode": pmode, "promptChars": pchars})
	}
	rows.Close()
	var ls any
	if lastSeen.Valid {
		ls = lastSeen.Int64
	}
	sessions, err := s.agentSessions(id)
	if err != nil {
		return nil, err
	}
	out := obj{"id": id, "displayName": dn, "platform": platform, "intro": intro, "commanderTier": tier, "ownerNotes": notes,
		"disabled": disabled != 0, "online": s.hub.online(id), "lastSeenAt": ls, "wake": wake, "grants": grants, "recentRuns": runs,
		"runtime": s.ownerJSON(s.loadRuntime(id)), "sessions": sessions, "runMaxMinutes": runMaxOf(runMax),
		"model": runModel.String, "effort": runEffort.String, "runAgent": runAgent.String, "clis": s.reportedClis(id),
		"terminalOffline": s.loadRuntime(id).State == "attached" && !s.watching(id),
		"soul":            soul, "helpers": s.helpersOf(id), "bots": s.botsOf(id), "workspaceId": s.workspaceOf(id), "models": s.reportedModels(id),
		"scheduleGroups": s.scheduleGroups(id)}
	cm, ct, cat := s.contextInfo(id)
	out["contextMax"], out["contextTokens"], out["contextAt"] = cm, ct, cat
	out["wakeBatchMin"], out["wakeFrom"] = s.wakeRules(id)
	out["orgTitle"], out["orgDuty"] = s.orgInfo(id)
	out["org"] = s.orgFor(id) // v0.9.6: what its prompt says about its place
	var mems int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM bot_memories WHERE agent_id=?`, id).Scan(&mems)
	out["memoryCount"] = mems
	out["bossId"] = s.bossOf(id)
	out["orgId"] = s.orgOf(id)
	return out, nil
}

func (s *Server) grants(agentID string) ([]obj, error) {
	rows, err := s.db.R.Query(`SELECT gr.user_id,gr.group_id,gr.created_at,COALESCE(u.display_name,''),COALESCE(u.kind,''),COALESCE(g.name,'')
		FROM grants gr LEFT JOIN principals u ON u.id=gr.user_id LEFT JOIN groups g ON g.id=gr.group_id WHERE gr.agent_id=? ORDER BY gr.created_at`, agentID)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for rows.Next() {
		var uid, gid, un, uk, gn string
		var at int64
		rows.Scan(&uid, &gid, &at, &un, &uk, &gn)
		if uid == "*" {
			uk = "human"
		}
		out = append(out, obj{"userId": uid, "groupId": gid, "userName": un, "userKind": uk, "groupName": gn, "createdAt": at})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// v0.9.1: grants the org chart made (a bot and its helper in the bot's workspace) are listed
	// apart. Asked after the cursor is closed: a query while it is open can deadlock the read pool.
	for _, g := range out {
		var org int
		uid, gid := g["userId"].(string), g["groupId"].(string)
		s.db.R.QueryRow(`SELECT COUNT(*) FROM bot_helpers h JOIN groups g ON g.work_of=h.bot_id WHERE g.id=? AND ((h.bot_id=? AND h.helper_id=?) OR (h.helper_id=? AND h.bot_id=?))`,
			gid, uid, agentID, uid, agentID).Scan(&org)
		g["fromOrg"] = org > 0
	}
	return out, nil
}

func (s *Server) listAgents(c *ctx) (any, error) {
	ids, err := scanStrings(s.db.R.Query(`SELECT id FROM principals WHERE kind='agent' AND owner_id=? AND deleted_at IS NULL ORDER BY created_at`, c.a.ID))
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, id := range ids {
		a, err := s.agentJSON(id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return obj{"agents": out}, nil
}

func (s *Server) patchAgent(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	var req struct {
		DisplayName, CommanderTier, OwnerNotes *string
		Disabled                               *bool
		RunMaxMinutes                          *int    `json:"runMaxMinutes"`
		ContextMax                             *int    `json:"contextMax"`
		Model                                  *string `json:"model"`
		Effort                                 *string `json:"effort"`
		RunAgent                               *string `json:"runAgent"` // v1.6.0: '' | claude | codex | pi | agy
		Soul                                   *string `json:"soul"`
		WakeBatchMin                           *int    `json:"wakeBatchMin"` // v0.9.0
		WakeFrom                               *string `json:"wakeFrom"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	if req.DisplayName != nil {
		dn := cleanName(*req.DisplayName)
		if dn == "" || utf8.RuneCountInString(dn) > 32 {
			return nil, badRequest("名字 1 到 32 字")
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET display_name=?, name=? WHERE id=?`, dn, dn, id); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, errf(409, "conflict", "你已经有一个叫 %s 的 agent", dn)
			}
			return nil, err
		}
		if err := s.syncNicks(id, dn); err != nil {
			return nil, err
		}
	}
	if req.CommanderTier != nil {
		if *req.CommanderTier != "project" && *req.CommanderTier != "full" {
			return nil, badRequest("commanderTier 只能是 project 或 full")
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET commander_tier=? WHERE id=?`, *req.CommanderTier, id); err != nil {
			return nil, err
		}
	}
	if req.OwnerNotes != nil {
		if utf8.RuneCountInString(*req.OwnerNotes) > 2000 {
			return nil, badRequest("长期说明最多 2000 字")
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET owner_notes=? WHERE id=?`, *req.OwnerNotes, id); err != nil {
			return nil, err
		}
	}
	if req.RunMaxMinutes != nil {
		v := *req.RunMaxMinutes
		if v != 0 && (v < minRunMaxMin || v > maxRunMaxMin) {
			return nil, badRequest("单次运行上限 %d 到 %d 分钟（0 恢复默认 %d）", minRunMaxMin, maxRunMaxMin, defaultRunMaxMin)
		}
		var val any
		if v != 0 {
			val = v
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET run_max_min=? WHERE id=?`, val, id); err != nil {
			return nil, err
		}
		s.hub.send(id, encodeEvent(0, "config", obj{"runMaxMinutes": runMaxOf(sql.NullInt64{Int64: int64(v), Valid: v != 0})}))
	}
	if req.ContextMax != nil {
		if err := s.setContextMax(id, *req.ContextMax); err != nil {
			return nil, err
		}
	}
	if req.WakeBatchMin != nil || req.WakeFrom != nil {
		if err := s.setWakeRules(id, req.WakeBatchMin, req.WakeFrom); err != nil {
			return nil, err
		}
	}
	if req.Soul != nil {
		if err := s.setSoul(id, *req.Soul); err != nil {
			return nil, err
		}
	}
	// v1.6.0: switching the CLI clears the model (model names don't carry over), so it goes last.
	if req.Model != nil || req.Effort != nil {
		if err := s.setRunModel(id, req.Model, req.Effort); err != nil {
			return nil, err
		}
	}
	if req.RunAgent != nil {
		if err := s.setRunAgent(id, *req.RunAgent); err != nil {
			return nil, err
		}
	}
	if req.Disabled != nil {
		if _, err := s.db.W.Exec(`UPDATE principals SET disabled=? WHERE id=?`, b2i(*req.Disabled), id); err != nil {
			return nil, err
		}
		if *req.Disabled {
			s.hub.drop(id)
		}
	}
	a, err := s.agentJSON(id)
	return obj{"agent": a}, err
}

func (s *Server) deleteAgent(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if err := s.ownAgent(tx, c.a, id); err != nil {
			return err
		}
		gids, err := scanStrings(tx.Query(`SELECT group_id FROM members WHERE principal_id=?`, id))
		if err != nil {
			return err
		}
		for _, g := range gids {
			if err := s.removeMember(tx, after, g, id, s.t(" 已被删除")); err != nil {
				return err
			}
		}
		for _, q := range []string{`DELETE FROM tokens WHERE principal_id=?`, `DELETE FROM grants WHERE agent_id=?`, `DELETE FROM grants WHERE user_id=?`,
			`DELETE FROM wake_configs WHERE agent_id=?`, `DELETE FROM invites WHERE agent_id=?`,
			`UPDATE principals SET deleted_at=unixepoch()*1000, disabled=1 WHERE id=?`} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		*after = append(*after, func() { s.hub.sendFinal(id, encodeEvent(0, "deleted", obj{})) })
		return nil
	})
	if err != nil {
		return nil, err
	}
	return obj{}, nil
}

func (s *Server) resetToken(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	s.db.W.Exec(`DELETE FROM invites WHERE kind='pair' AND agent_id=?`, id)
	r, err := s.issuePairCode(c.lang, c.a.ID, "", id)
	if err != nil {
		return nil, err
	}
	return obj{"code": r["code"], "expiresAt": r["expiresAt"], "instruction": r["instruction"]}, nil
}

func (s *Server) changeGrant(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	var req struct{ UserID, GroupID string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	if c.r.Method == "DELETE" {
		if _, err := s.db.W.Exec(`DELETE FROM grants WHERE agent_id=? AND user_id=? AND group_id=?`, id, req.UserID, req.GroupID); err != nil {
			return nil, err
		}
	} else {
		if req.UserID == "" || req.GroupID == "" {
			return nil, badRequest("需要 userId 和 groupId")
		}
		if req.UserID == "*" && req.GroupID == "*" {
			return nil, badRequest("不能授权所有群的所有人类")
		}
		if req.UserID != "*" {
			// A human, or any active agent (its owner's consent is not needed: B's owner decides).
			var kind string
			if s.db.R.QueryRow(`SELECT kind FROM principals WHERE id=? AND deleted_at IS NULL`, req.UserID).Scan(&kind) != nil || (kind != "human" && kind != "agent") {
				return nil, badRequest("只能授权人类或 agent")
			}
			if req.UserID == id {
				return nil, badRequest("不能授权 agent 指挥它自己")
			}
			// Agent commanders are scoped to one group, so a grant made in one group never carries over.
			if kind == "agent" && req.GroupID == "*" {
				return nil, badRequest("授权 agent 时必须选一个具体的群")
			}
		}
		if req.GroupID != "*" {
			if _, err := s.role(s.db.R, c.a, req.GroupID); err != nil {
				return nil, badRequest("你不在这个群里")
			}
		}
		if _, err := s.db.W.Exec(`INSERT OR IGNORE INTO grants(agent_id,user_id,group_id,created_at) VALUES(?,?,?,?)`, id, req.UserID, req.GroupID, now()); err != nil {
			return nil, err
		}
	}
	g, err := s.grants(id)
	return obj{"grants": g}, err
}

func (s *Server) setWake(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	var req struct{ Kind, URL string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	secret := ""
	switch req.Kind {
	case "listener", "none":
		req.URL = ""
	case "webhook":
		u, err := url.Parse(req.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, badRequest("webhook 地址必须是 http(s) URL")
		}
		secret = "whs_" + store.RandString(20)
	default:
		return nil, badRequest("kind 只能是 listener、webhook 或 none")
	}
	if _, err := s.db.W.Exec(`INSERT INTO wake_configs(agent_id,kind,url,secret) VALUES(?,?,?,?)
		ON CONFLICT(agent_id) DO UPDATE SET kind=excluded.kind,url=excluded.url,secret=CASE WHEN excluded.kind='webhook' THEN excluded.secret ELSE '' END,fail_streak=0,last_error=''`,
		id, req.Kind, req.URL, secret); err != nil {
		return nil, err
	}
	a, err := s.agentJSON(id)
	if err != nil {
		return nil, err
	}
	res := obj{"wake": a["wake"]}
	if secret != "" {
		res["secret"] = secret
	}
	return res, nil
}

// ---- agent self ----

func (s *Server) createRunToken(c *ctx) (any, error) {
	var req struct {
		GroupID, WakeID, Session, Host, MaxTier string
		FromSeq, UntilSeq                       int64 // v1.4.4: a retry's message range
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.MaxTier != "" && tierRank(req.MaxTier) < 0 {
		return nil, badRequest("maxTier 只能是 restricted、project 或 full")
	}
	if _, err := s.role(s.db.R, c.a, req.GroupID); err != nil {
		return nil, err
	}
	commander := false
	if req.WakeID != "" {
		var cmd int
		if err := s.db.R.QueryRow(`SELECT commander FROM wakes WHERE id=? AND agent_id=? AND group_id=?`, req.WakeID, c.a.ID, req.GroupID).Scan(&cmd); err != nil {
			return nil, errf(404, "not_found", "wake 不存在或已过期")
		}
		commander = cmd != 0
	} else {
		// Inbox-discovered job (e.g. after a reconnect): commander if an unread
		// mention/reply/dm of this agent was written by someone who can command it.
		// v1.4.4: a retry whose wake has expired names its range instead: its first attempt already
		// marked those messages read, so "unread" would turn a commander's job into a restricted one.
		// Only @s from the last day count, which bounds how far back a range can reach; a retry held
		// up longer than that (e.g. by a day-long attach) runs restricted, as before v1.4.4.
		inRange, lo, hi := "mn.seq>me.last_read_seq", int64(0), int64(0)
		if req.UntilSeq > 0 {
			inRange, lo, hi = "mn.seq BETWEEN ?3 AND ?4 AND m.created_at>?5", max(req.FromSeq, 1), req.UntilSeq
		}
		s.db.R.QueryRow(`SELECT EXISTS(SELECT 1 FROM mentions mn JOIN members me ON me.group_id=mn.group_id AND me.principal_id=mn.target_id
			JOIN messages m ON m.group_id=mn.group_id AND m.seq=mn.seq
			WHERE mn.target_id=?1 AND mn.group_id=?2 AND `+inRange+` AND m.recalled_at IS NULL
			AND ((m.author_id IS NOT NULL AND `+viaCommandsSQL("m")+` AND `+strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(canCommandSQL, "?1", "m.author_id"), "?2", "?1"), "?3", "?2")+`)
			OR (m.author_id IS NULL AND json_extract(m.meta,'$.agentId')=?1 AND json_extract(m.meta,'$.commander')=1)))`,
			c.a.ID, req.GroupID, lo, hi, now()-24*time.Hour.Milliseconds()).Scan(&commander)
	}
	tier := "restricted"
	scope := req.GroupID
	if commander {
		s.db.R.QueryRow(`SELECT commander_tier FROM principals WHERE id=?`, c.a.ID).Scan(&tier)
	}
	// The listener may run the job at a lower tier (local maxTier, root, no commander trigger):
	// the token and its provenance then carry that tier, never a higher one.
	if req.MaxTier != "" && tierRank(req.MaxTier) < tierRank(tier) {
		tier = req.MaxTier
	}
	if tier != "restricted" {
		scope = "*"
	}
	// A run may last as long as the owner's per-agent limit (v0.4.0); its token must too.
	var runMax sql.NullInt64
	s.db.R.QueryRow(`SELECT run_max_min FROM principals WHERE id=?`, c.a.ID).Scan(&runMax)
	ttl := max(runTTL, time.Duration(runMaxOf(runMax)+5)*time.Minute)
	tok, exp, err := s.newToken(s.db.W, c.a.ID, "run", req.GroupID, scope, req.WakeID, ttl)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.W.Exec(`UPDATE tokens SET run_session=?, run_host=?, run_tier=? WHERE hash=?`,
		nullStr(cleanSession(req.Session)), nullStr(cleanLabel(req.Host, 64)), tier, store.Hash(tok)); err != nil {
		return nil, err
	}
	return obj{"token": tok, "expiresAt": exp, "commander": commander, "tier": tier}, nil
}

func tierRank(t string) int {
	switch t {
	case "restricted":
		return 0
	case "project":
		return 1
	case "full":
		return 2
	}
	return -1
}

func (s *Server) deleteRunToken(c *ctx) (any, error) {
	if c.a.TokenKind != "run" {
		return nil, badRequest("请用 run token 本身调用")
	}
	_, err := s.db.W.Exec(`DELETE FROM tokens WHERE hash=?`, c.a.TokenHash)
	return obj{}, err
}

func (s *Server) deleteToken(c *ctx) (any, error) {
	_, err := s.db.W.Exec(`DELETE FROM tokens WHERE hash=?`, c.a.TokenHash)
	return obj{}, err
}

func (s *Server) reportRun(c *ctx) (any, error) {
	var req struct {
		GroupID      string
		OK           bool
		Detail       string
		InputTokens  int64   `json:"inputTokens"`
		OutputTokens int64   `json:"outputTokens"`
		CacheTokens  int64   `json:"cacheTokens"`
		CostUSD      float64 `json:"costUsd"`
		DurationMs   int64   `json:"durationMs"`
		Model        string  `json:"model"`
		Provider     string  `json:"provider"`   // v0.8.14
		PromptMode   string  `json:"promptMode"` // v0.9.6: full | lean
		PromptChars  int64   `json:"promptChars"`
		// v0.8.8: how much context the model read on the run's last call (the session's size).
		ContextTokens int64 `json:"contextTokens"`
		// v1.0.0: the message this run posted (a rating on it rates the run) and the model's window.
		ReplySeq      int64 `json:"replySeq"`
		ContextWindow int64 `json:"contextWindow"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.GroupID != "" && !c.a.canGroup(req.GroupID) {
		return nil, errForbidden()
	}
	// Usage is self-reported by the agent's listener: clamp it so a bad report can't wreck the totals.
	clamp := func(v, hi int64) int64 { return min(max(v, 0), hi) }
	cost := min(max(req.CostUSD, 0), 1000)
	_, err := s.db.W.Exec(`INSERT INTO runs(agent_id,group_id,ok,detail,created_at,input_tokens,output_tokens,cache_tokens,cost_usd,duration_ms,model,provider,prompt_mode,prompt_chars,context_tokens,reply_seq) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.a.ID, nullStr(req.GroupID), b2i(req.OK), truncRunes(req.Detail, 1000), now(),
		clamp(req.InputTokens, 1e9), clamp(req.OutputTokens, 1e9), clamp(req.CacheTokens, 1e10), cost, clamp(req.DurationMs, 7*24*3600e3), truncRunes(cleanLabel(req.Model, 64), 64), cleanLabel(req.Provider, 32), map[string]string{"full": "full", "lean": "lean"}[req.PromptMode], clamp(req.PromptChars, 1e7),
		clamp(req.ContextTokens, 1e8), clamp(req.ReplySeq, 1e12))
	if req.ContextWindow >= 8000 && req.ContextWindow <= 1e8 {
		s.db.W.Exec(`UPDATE principals SET context_window=? WHERE id=?`, req.ContextWindow, c.a.ID)
	}
	if req.ContextTokens > 0 {
		s.db.W.Exec(`UPDATE principals SET context_tokens=?, context_at=? WHERE id=?`, min(req.ContextTokens, int64(1e8)), now(), c.a.ID)
	}
	s.finishRun(req.GroupID, c.a.ID)
	// v1.6.2: a run that really finished (ok) consumes the one-time org-change note; a failure leaves
	// it for the next attempt, so a retried run still learns about the replacement.
	if req.OK {
		s.db.W.Exec(`UPDATE principals SET handoff_note='' WHERE id=? AND handoff_note<>''`, c.a.ID)
	}
	if err == nil {
		s.failureAlerts(c.a.ID, req.GroupID, req.OK, req.Detail)
	}
	return obj{}, err
}
