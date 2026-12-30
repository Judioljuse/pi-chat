package server

// v0.8.2 recurring schedules: the owner sets "every day at HH:MM" or "every N minutes" for an
// agent with a prompt (e.g. "tidy your memory"). Each firing posts a message addressed to the
// agent in the chosen group and wakes it as a commander, like the owner asking.

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

const (
	maxSchedules      = 10
	minScheduleMin    = 30
	maxSchedulePrompt = 2000
)

type scheduleReq struct {
	ExceptionsOnly *bool   `json:"exceptionsOnly"`
	GroupID        *string `json:"groupId"`
	Name           *string `json:"name"`
	Prompt         *string `json:"prompt"`
	At             *string `json:"at"`       // "HH:MM" daily
	EveryMin       *int    `json:"everyMin"` // or every N minutes
	Enabled        *bool   `json:"enabled"`
	Model          *string `json:"model"` // v0.9.0: run this firing on another model ("" = the agent's own)
}

// nextFire: the next time after t for a daily HH:MM or every-N-minutes schedule.
func (s *Server) nextFire(at string, every int, t time.Time) int64 {
	t = t.In(s.loc)
	if at != "" {
		hm, _ := time.ParseInLocation("15:04", at, s.loc)
		n := time.Date(t.Year(), t.Month(), t.Day(), hm.Hour(), hm.Minute(), 0, 0, s.loc)
		if !n.After(t) {
			n = n.AddDate(0, 0, 1)
		}
		return n.UnixMilli()
	}
	return t.Add(time.Duration(every) * time.Minute).UnixMilli()
}

// lang is the caller's language (for the DM's name).
func (s *Server) scheduleJSON(q querier, id, lang string) (obj, error) {
	var agent, gid, name, prompt, model string
	var at sql.NullString
	var every, last sql.NullInt64
	var exceptionsOnly bool
	var enabled int
	var next, created int64
	if err := q.QueryRow(`SELECT agent_id,group_id,name,prompt,at_hhmm,every_min,enabled,next_at,last_at,created_at,run_model,exceptions_only FROM agent_schedules WHERE id=?`, id).
		Scan(&agent, &gid, &name, &prompt, &at, &every, &enabled, &next, &last, &created, &model, &exceptionsOnly); err != nil {
		return nil, notFoundIf(err)
	}
	var gname, gkind string
	q.QueryRow(`SELECT name,kind FROM groups WHERE id=?`, gid).Scan(&gname, &gkind)
	if gkind == "dm" {
		gname = i18n.T(lang, "私聊")
	}
	o := obj{"id": id, "agentId": agent, "groupId": gid, "groupName": gname, "name": name, "prompt": currentTidyPrompt(name, prompt), "at": nil, "everyMin": nil,
		"exceptionsOnly": exceptionsOnly, "enabled": enabled != 0, "nextAt": next, "lastAt": nil, "createdAt": created, "model": model}
	if at.Valid {
		o["at"] = at.String
	}
	if every.Valid {
		o["everyMin"] = every.Int64
	}
	if last.Valid {
		o["lastAt"] = last.Int64
	}
	return o, nil
}

func checkScheduleGroup(tx *sql.Tx, agent, gid string) error {
	n, err := countInt(tx, `SELECT COUNT(*) FROM members WHERE group_id=? AND principal_id=?`, gid, agent)
	if err != nil {
		return err
	}
	if n == 0 {
		return badRequest("agent 不在这个群里")
	}
	return nil
}

func cleanSchedule(name, prompt string) (string, string, error) {
	name, prompt = strings.TrimSpace(name), strings.TrimSpace(prompt)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return "", "", badRequest("名字 1 到 40 字")
	}
	if prompt == "" || utf8.RuneCountInString(prompt) > maxSchedulePrompt {
		return "", "", badRequest("要做的事 1 到 %d 字", maxSchedulePrompt)
	}
	return name, prompt, nil
}

func checkScheduleModel(m *string) (string, error) {
	if m == nil {
		return "", nil
	}
	v := strings.TrimSpace(*m)
	if v != "" && !modelRe.MatchString(v) {
		return "", badRequest("模型名只能用字母、数字和 . _ : / @ [ ] -，最多 100 个字符")
	}
	return v, nil
}

func checkWhen(at *string, every *int) (string, int, error) {
	a, e := "", 0
	if at != nil {
		a = strings.TrimSpace(*at)
	}
	if every != nil {
		e = *every
	}
	switch {
	case a != "" && e != 0:
		return "", 0, badRequest("「每天几点」和「每隔多久」只能选一个")
	case a != "":
		if _, err := time.Parse("15:04", a); err != nil {
			return "", 0, badRequest("时间格式是 HH:MM，比如 02:00")
		}
	case e != 0:
		if e < minScheduleMin || e > 7*24*60 {
			return "", 0, badRequest("间隔 %d 分钟到 7 天", minScheduleMin)
		}
	default:
		return "", 0, badRequest("给 at（每天几点）或 everyMin（每隔几分钟）")
	}
	return a, e, nil
}

func (s *Server) getSchedules(c *ctx) (any, error) {
	agent := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, agent); err != nil {
		return nil, err
	}
	ids, err := scanStrings(s.db.R.Query(`SELECT id FROM agent_schedules WHERE agent_id=? ORDER BY created_at`, agent))
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, id := range ids {
		o, err := s.scheduleJSON(s.db.R, id, c.lang)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return obj{"schedules": out}, nil
}

func (s *Server) postSchedule(c *ctx) (any, error) {
	agent := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, agent); err != nil {
		return nil, err
	}
	var r scheduleReq
	if err := c.decode(&r); err != nil {
		return nil, err
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	name, prompt, err := cleanSchedule(deref(r.Name), deref(r.Prompt))
	if err != nil {
		return nil, err
	}
	at, every, err := checkWhen(r.At, r.EveryMin)
	if err != nil {
		return nil, err
	}
	gid := strings.TrimSpace(deref(r.GroupID))
	if gid == ownerDMKey || gid == "" {
		if gid, err = s.ensureOwnerDM(agent); err != nil {
			return nil, err
		}
	}
	model, err := checkScheduleModel(r.Model)
	if err != nil {
		return nil, err
	}
	id := store.NewID("sc_")
	err = s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if err := checkScheduleGroup(tx, agent, gid); err != nil {
			return err
		}
		n, err := countInt(tx, `SELECT COUNT(*) FROM agent_schedules WHERE agent_id=?`, agent)
		if err != nil {
			return err
		}
		if n >= maxSchedules {
			return errf(409, "conflict", "每个 agent 最多 %d 个定时任务", maxSchedules)
		}
		_, err = tx.Exec(`INSERT INTO agent_schedules(id,agent_id,group_id,name,prompt,at_hhmm,every_min,next_at,created_at,run_model,exceptions_only) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			id, agent, gid, name, prompt, nullStr(at), nullPositive(every), s.nextFire(at, every, time.Now()), now(), model, b2i(boolOr(r.ExceptionsOnly, false)))
		return err
	})
	if err != nil {
		return nil, err
	}
	o, err := s.scheduleJSON(s.db.R, id, c.lang)
	return obj{"schedule": o}, err
}

func (s *Server) ownSchedule(c *ctx) (string, error) {
	id := c.r.PathValue("id")
	var agent string
	if err := s.db.R.QueryRow(`SELECT agent_id FROM agent_schedules WHERE id=?`, id).Scan(&agent); err != nil {
		return "", errf(404, "not_found", "没有这个定时任务")
	}
	if err := s.ownAgent(s.db.R, c.a, agent); err != nil {
		return "", errf(404, "not_found", "没有这个定时任务")
	}
	return agent, nil
}

func (s *Server) patchSchedule(c *ctx) (any, error) {
	agent, err := s.ownSchedule(c)
	if err != nil {
		return nil, err
	}
	id := c.r.PathValue("id")
	var r scheduleReq
	if err := c.decode(&r); err != nil {
		return nil, err
	}
	cur, err := s.scheduleJSON(s.db.R, id, c.lang)
	if err != nil {
		return nil, err
	}
	name, prompt := cur["name"].(string), cur["prompt"].(string)
	if r.Name != nil {
		name = *r.Name
	}
	if r.Prompt != nil {
		prompt = *r.Prompt
	}
	if name, prompt, err = cleanSchedule(name, prompt); err != nil {
		return nil, err
	}
	at, _ := cur["at"].(string)
	every := 0
	if v, ok := cur["everyMin"].(int64); ok {
		every = int(v)
	}
	if r.At != nil || r.EveryMin != nil {
		if at, every, err = checkWhen(r.At, r.EveryMin); err != nil {
			return nil, err
		}
	}
	gid := cur["groupId"].(string)
	if r.GroupID != nil {
		gid = strings.TrimSpace(*r.GroupID)
		if gid == ownerDMKey {
			if gid, err = s.ensureOwnerDM(agent); err != nil {
				return nil, err
			}
		}
	}
	enabled := cur["enabled"].(bool)
	if r.Enabled != nil {
		enabled = *r.Enabled
	}
	model := cur["model"].(string)
	if r.Model != nil {
		if model, err = checkScheduleModel(r.Model); err != nil {
			return nil, err
		}
	}
	err = s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if r.GroupID != nil {
			if err := checkScheduleGroup(tx, agent, gid); err != nil {
				return err
			}
		}
		// A concurrent handoff can change either the agent or the workspace.
		res, err := tx.Exec(`UPDATE agent_schedules SET group_id=?,name=?,prompt=?,at_hhmm=?,every_min=?,enabled=?,next_at=?,run_model=?,exceptions_only=?,exception_digest='' WHERE id=? AND agent_id=? AND group_id=?`,
			gid, name, prompt, nullStr(at), nullPositive(every), b2i(enabled), s.nextFire(at, every, time.Now()), model, b2i(boolOr(r.ExceptionsOnly, cur["exceptionsOnly"].(bool))), id, agent, cur["groupId"])
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return errf(404, "not_found", "没有这个定时任务")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	o, err := s.scheduleJSON(s.db.R, id, c.lang)
	return obj{"schedule": o}, err
}

func (s *Server) deleteSchedule(c *ctx) (any, error) {
	if _, err := s.ownSchedule(c); err != nil {
		return nil, err
	}
	_, err := s.db.W.Exec(`DELETE FROM agent_schedules WHERE id=?`, c.r.PathValue("id"))
	return obj{}, err
}

// POST /schedules/{id}/run: fire it now (the next regular time stays as it was).
func (s *Server) runScheduleNow(c *ctx) (any, error) {
	if _, err := s.ownSchedule(c); err != nil {
		return nil, err
	}
	if !s.rl.allow("schedrun:"+c.r.PathValue("id"), 10, time.Hour) {
		return nil, errf(429, "rate_limited", "手动运行太频繁，每小时最多 10 次")
	}
	return obj{}, s.fireSchedule(c.r.PathValue("id"), false)
}

// fireSchedules runs every due schedule once and moves it to its next time. A schedule missed
// while the server was down fires once, not once per missed slot.
func (s *Server) fireSchedules() {
	ids, err := scanStrings(s.db.R.Query(`SELECT id FROM agent_schedules WHERE enabled=1 AND next_at<=? ORDER BY next_at LIMIT 50`, now()))
	if err != nil {
		s.log.Error("schedules", "err", err)
		return
	}
	for _, id := range ids {
		if err := s.fireSchedule(id, true); err != nil {
			s.log.Error("fire schedule", "id", id, "err", err)
		}
	}
}

func (s *Server) fireSchedule(id string, advance bool) error {
	var agent, gid string
	var seq int64
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		// The poller's list is only a hint. Read the current assignee, prompt and
		// due time under the same write lock as the message and next firing.
		var name, prompt, model string
		var at sql.NullString
		var every, lastAt sql.NullInt64
		var created, next int64
		var skipIdle, enabled int
		var exceptionsOnly bool
		var previous string
		err := tx.QueryRow(`SELECT agent_id,group_id,name,prompt,at_hhmm,every_min,skip_idle,last_at,created_at,run_model,enabled,next_at,exceptions_only,exception_digest
			FROM agent_schedules WHERE id=?`, id).
			Scan(&agent, &gid, &name, &prompt, &at, &every, &skipIdle, &lastAt, &created, &model, &enabled, &next, &exceptionsOnly, &previous)
		if advance && err == sql.ErrNoRows {
			return nil // deleted after the poll
		}
		if err != nil {
			return notFoundIf(err)
		}
		t := time.Now()
		if advance {
			if enabled == 0 || next > t.UnixMilli() {
				return nil
			}
			due := s.nextFire(at.String, int(every.Int64), t)
			if exceptionsOnly {
				_, digest, err := s.checkExceptions(tx, agent, gid, t)
				if err != nil {
					return err
				}
				if digest == "" || digest == previous {
					_, err = tx.Exec(`UPDATE agent_schedules SET next_at=?,exception_digest=? WHERE id=?`, due, digest, id)
					return err
				}
				if _, err = tx.Exec(`UPDATE agent_schedules SET exception_digest=? WHERE id=?`, digest, id); err != nil {
					return err
				}
			}
			if skipIdle != 0 && !exceptionsOnly {
				since := created
				if lastAt.Valid {
					since = lastAt.Int64
				}
				var ran bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM runs WHERE agent_id=? AND created_at>? AND NOT `+silentRunSQL+`)`, agent, since).Scan(&ran); err != nil {
					return err
				}
				if !ran {
					_, err := tx.Exec(`UPDATE agent_schedules SET next_at=? WHERE id=?`, due, id)
					return err
				}
			}
			if _, err := tx.Exec(`UPDATE agent_schedules SET next_at=?,last_at=? WHERE id=?`, due, t.UnixMilli(), id); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`UPDATE agent_schedules SET last_at=? WHERE id=?`, t.UnixMilli(), id); err != nil {
			return err
		}
		var in int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND m.principal_id=? AND p.deleted_at IS NULL AND p.disabled=0`, gid, agent).Scan(&in); err != nil {
			return err
		}
		if in == 0 {
			return nil
		}
		if isTidyName(name) {
			p, err := loadMemoryPolicy(tx, agent)
			if err != nil {
				return err
			}
			if err := s.collectLessons(tx, agent, p, t.UnixMilli()); err != nil {
				return err
			}
			prompt = currentTidyPrompt(name, prompt)
			// Turning off recall must not force a session reset or make a
			// pointless model call. Never discard a user's custom schedule.
			if !p.Read && (prompt == defaultTidyPrompt || prompt == i18n.T("en", defaultTidyPrompt)) {
				return nil
			}
		}
		text := s.t("🗓 定时任务「%s」：%s\n%s", name, s.principalName(tx, gid, agent), s.dispatchSchedule(prompt))
		// The memory tidy ends the day: the listener starts a fresh session after it (v0.8.8).
		seq, err = s.systemMessageFor(tx, after, gid, text, obj{"type": "schedule", "exceptionsOnly": exceptionsOnly, "scheduleId": id, "name": name, "agentId": agent, "commander": true, "resetAfter": isTidyName(name), "runModel": model}, agent)
		return err
	})
	if err != nil {
		return err
	}
	if seq > 0 {
		s.wk.schedule(agent, gid, "mention", seq, 0, true)
	}
	return nil
}

// ---- v0.8.5: owner DM as a home for schedules, and the default nightly memory tidy ----

// ownerDMKey is the special groupId the web page sends for "the private chat with its owner".
const ownerDMKey = "owner-dm"

// ensureOwnerDM returns the DM between agent and its owner, creating it if needed: every agent has
// one, so schedules work for helpers that are in no group.
func (s *Server) ensureOwnerDM(agent string) (string, error) {
	var owner string
	if err := s.db.R.QueryRow(`SELECT COALESCE(owner_id,'') FROM principals WHERE id=? AND kind='agent'`, agent).Scan(&owner); err != nil || owner == "" {
		return "", errf(404, "not_found", "没有这个 agent")
	}
	ids := []string{agent, owner}
	if ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
	}
	key := ids[0] + "|" + ids[1]
	var gid string
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if tx.QueryRow(`SELECT id FROM groups WHERE dm_key=?`, key).Scan(&gid) == nil {
			return nil
		}
		gid = store.NewID("g_")
		if _, err := tx.Exec(`INSERT INTO groups(id,kind,dm_key,created_at) VALUES(?,?,?,?)`, gid, "dm", key, now()); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := s.addMember(tx, after, gid, id, "member"); err != nil {
				return err
			}
		}
		*after = append(*after, func() { s.hub.sendHumans(owner, encodeEvent(0, "groups", obj{})) })
		return nil
	})
	return gid, err
}

const defaultTidyName = "整理记忆" // i18n-ignore: key, English in i18n_en_work.go

// isTidyName: the default tidy is created in its owner's language, so its name is either version.
func isTidyName(name string) bool {
	return name == defaultTidyName || name == i18n.T("en", defaultTidyName)
}

// defaultTidyPrompt (a translation key, English in i18n_en_work.go): about what happened in pichat. Bots with their own memory (an external bot in
// forward mode) keep that; this is only about the groups. i18n-ignore
const defaultTidyPrompt = `仅为你和负责人的当前私聊做交接。不要读取、复制其他群的内容，不整理审批、凭据或个人资料。项目进度以任务卡为准。
用 memory_write 写一条以「交接：」开头的简短提示，指出下一步该查看什么。没有待办就写「交接：无待办」。不要将交接写成长期规则，也不要重写、清理已有记忆。保存成功后输出 [SILENT]。没有保存成功就说明原因。`

// Only upgrade the unmodified, bilingual built-in template. The saved
// schedule and any owner customisations are left untouched.
func currentTidyPrompt(name, prompt string) string {
	if isTidyName(name) {
		switch prompt {
		case previousTidyPrompt:
			return defaultTidyPrompt
		case i18n.T("en", previousTidyPrompt):
			return i18n.T("en", defaultTidyPrompt)
		}
	}
	return prompt
}

// i18n-ignore: v1.23.0 default template used for exact-match migration
const previousTidyPrompt = `每晚整理你在 pichat 的长期记忆（只管群里的事；你自己平台上的记忆不归这里管）：
1. 回顾今天你所在的群和工作区里发生的事：可以用 search_messages 按群查（群 id 用 api GET /groups 看）。
2. 把新定下的规矩、决定和原因、owner 和群里人的偏好、踩过的坑，用 memory_write 各记成一条。
3. 用 memory_list 看全部记忆：重复的合并成一条（先写新的，再用 memory_forget 删旧的），过时或记错的删掉。
4. 最后写一条交接记忆（memory_write，以「交接：」开头）：手上在做什么、做到哪一步、下一步是什么、要注意什么。做完这次整理后会换成新会话，明天靠这条接上。
5. 做完只回复一句：新记了几条、合并了几条、删了几条；什么都没变就输出 [SILENT]。`

// ensureDefaultSchedule gives agent the nightly memory tidy (02:00, in its owner DM) once.
func (s *Server) ensureDefaultSchedule(agent string) error {
	var done int
	if err := s.db.R.QueryRow(`SELECT default_sched FROM principals WHERE id=? AND kind='agent' AND deleted_at IS NULL`, agent).Scan(&done); err != nil || done != 0 {
		return nil
	}
	gid, err := s.ensureOwnerDM(agent)
	if err != nil {
		return err
	}
	lang := s.langOf(agent)
	return s.tx(func(tx *sql.Tx, _ *[]func()) error {
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM agent_schedules WHERE agent_id=? AND name IN (?,?)`, agent, defaultTidyName, i18n.T("en", defaultTidyName)).Scan(&n)
		if n == 0 {
			if _, err := tx.Exec(`INSERT INTO agent_schedules(id,agent_id,group_id,name,prompt,at_hhmm,next_at,created_at,skip_idle) VALUES(?,?,?,?,?,?,?,?,1)`,
				store.NewID("sc_"), agent, gid, i18n.T(lang, defaultTidyName), i18n.T(lang, defaultTidyPrompt), "02:00", s.nextFire("02:00", 0, time.Now()), now()); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE principals SET default_sched=1 WHERE id=?`, agent)
		return err
	})
}

// backfillDefaultSchedules runs once at start for agents created before v0.8.5.
func (s *Server) backfillDefaultSchedules(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	ids, err := scanStrings(s.db.R.QueryContext(ctx, `SELECT id FROM principals WHERE kind='agent' AND deleted_at IS NULL AND default_sched=0 AND owner_id IS NOT NULL`))
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("backfill schedules", "err", err)
		}
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := s.ensureDefaultSchedule(id); err != nil {
			s.log.Error("default schedule", "agent", id, "err", err)
		}
	}
}

// scheduleGroups: where agent's schedules may run, for the web page's picker.
func (s *Server) scheduleGroups(agent string) []obj {
	lang := s.langOf(agent)
	out := []obj{{"id": ownerDMKey, "name": i18n.T(lang, "和 owner 的私聊"), "kind": "dm"}}
	rows, err := s.db.R.Query(`SELECT g.id,g.kind,COALESCE(g.name,''),COALESCE(g.work_of,'') FROM members m JOIN groups g ON g.id=m.group_id
		WHERE m.principal_id=? ORDER BY g.work_of IS NULL, g.created_at`, agent)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind, name, workOf string
		rows.Scan(&id, &kind, &name, &workOf)
		if kind == "dm" {
			continue // the owner DM is the first entry; DMs with others aren't a place for schedules
		}
		o := obj{"id": id, "kind": kind, "name": name}
		if workOf != "" {
			o["workOf"] = workOf
			if workOf == agent {
				o["name"] = i18n.T(lang, "它的工作区")
			} else {
				o["name"] = i18n.T(lang, "%s（工作区）", name)
			}
		}
		out = append(out, o)
	}
	return out
}
