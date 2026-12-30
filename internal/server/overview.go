package server

// v0.6.0: terminal-mode liveness, per-agent model and effort chosen on the web page, and the
// overview (dashboard + today's timeline) of the owner's agents.

import (
	"database/sql"
	"regexp"
	"strings"
	"time"
)

// watchGrace: a terminal's `watch` re-polls /inbox every <=25 s while it listens; after this
// long without a poll nobody is listening in the terminal (and an @ only queues).
const watchGrace = 90 * time.Second

func (s *Server) sawWatch(id string) {
	s.watchMu.Lock()
	s.watchAt[id] = time.Now()
	s.watchMu.Unlock()
}

// watching: a `watch` polled recently. Right after a server start nobody has had the chance to
// re-poll yet, so the first watchGrace counts as listening.
func (s *Server) watching(id string) bool {
	if time.Since(s.started) < watchGrace {
		return true
	}
	s.watchMu.Lock()
	t, ok := s.watchAt[id]
	s.watchMu.Unlock()
	return ok && time.Since(t) < watchGrace
}

// terminalOfflineNotice tells the group once per 30 minutes per agent that an agent in terminal
// mode has no terminal listening: the @ is queued, not handled.
func (s *Server) terminalOfflineNotice(gid, agentID, nick string) {
	var state string
	s.db.R.QueryRow(`SELECT COALESCE(runtime_state,'') FROM principals WHERE id=?`, agentID).Scan(&state)
	if s.effectiveState(agentID, state) != "attached" || s.watching(agentID) {
		return
	}
	key := "term|" + gid + "|" + agentID
	if !s.noticeDue(key, agentNoticeEvery) {
		return
	}
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		return s.systemMessage(tx, after, gid, s.t("%s 在终端模式，但终端现在没有在监听，消息已排队；终端开始监听或关掉终端后才会处理", nick))
	}); err != nil {
		s.log.Error("terminal offline notice", "err", err)
	}
}

// ---- model and effort (v0.6.0) ----

var (
	modelRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`)
	effortOK = map[string]bool{"": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}
)

func (s *Server) setRunModel(id string, model, effort *string) error {
	if model != nil {
		m := strings.TrimSpace(*model)
		if m != "" && !modelRe.MatchString(m) {
			return badRequest("模型名只能用字母、数字和 . _ : / @ [ ] -，最多 100 个字符")
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET run_model=? WHERE id=?`, nullStr(m), id); err != nil {
			return err
		}
	}
	if effort != nil {
		e := strings.TrimSpace(*effort)
		if !effortOK[e] {
			return badRequest("推理档位只能是 minimal、low、medium、high、xhigh、max，或留空用默认")
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET run_effort=? WHERE id=?`, nullStr(e), id); err != nil {
			return err
		}
	}
	var m, e sql.NullString
	s.db.R.QueryRow(`SELECT run_model,run_effort FROM principals WHERE id=?`, id).Scan(&m, &e)
	s.hub.send(id, encodeEvent(0, "config", obj{"runModel": m.String, "runEffort": e.String}))
	return nil
}

// ---- CLI (v1.6.0) ----

// runAgents lists the CLIs an owner can select. An empty string uses the local
// config.agent setting. agy is Google's Antigravity CLI.
var runAgents = map[string]bool{"": true, "claude": true, "codex": true, "pi": true, "agy": true}

// setRunAgent stores the CLI and tells the listener (config event). The model is cleared: model
// names don't carry over between CLIs.
func (s *Server) setRunAgent(id, agent string) error {
	a := strings.TrimSpace(agent)
	if !runAgents[a] {
		return badRequest("agent 只能是 claude、codex、pi、agy，或留空用本机的设置")
	}
	var old sql.NullString
	s.db.R.QueryRow(`SELECT run_agent FROM principals WHERE id=?`, id).Scan(&old)
	if old.String == a {
		return nil
	}
	if _, err := s.db.W.Exec(`UPDATE principals SET run_agent=?, run_model=NULL, routing='{}' WHERE id=?`, nullStr(a), id); err != nil {
		return err
	}
	var m, e sql.NullString
	s.db.R.QueryRow(`SELECT run_model,run_effort FROM principals WHERE id=?`, id).Scan(&m, &e)
	s.hub.send(id, encodeEvent(0, "config", obj{"routing": routingPolicy{}, "runAgent": a, "runModel": m.String, "runEffort": e.String}))
	return nil
}

// ---- overview (v0.6.0) ----

// GET /agents/overview: per agent of mine, what it is doing now and today's runs as timeline
// segments, plus its open tasks, jobs and alarms.
func (s *Server) agentsOverview(c *ctx) (any, error) {
	ids, err := scanStrings(s.db.R.Query(`SELECT id FROM principals WHERE kind='agent' AND owner_id=? AND deleted_at IS NULL ORDER BY created_at`, c.a.ID))
	if err != nil {
		return nil, err
	}
	nowT := time.Now().In(s.loc)
	dayStart := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, s.loc).UnixMilli()
	out := []obj{}
	for _, id := range ids {
		var name, platform, state string
		var model, runAgent sql.NullString
		var seen int64
		var disabled bool
		s.db.R.QueryRow(`SELECT display_name,COALESCE(platform,''),COALESCE(runtime_state,''),run_model,run_agent,COALESCE(last_seen_at,0),disabled FROM principals WHERE id=?`, id).Scan(&name, &platform, &state, &model, &runAgent, &seen, &disabled)
		eff := s.effectiveState(id, state)
		a := obj{"id": id, "name": name, "platform": platform, "state": eff, "presence": s.ownerPresence(id, eff != "offline", disabled, seen), "lastSeenAt": seen, "model": model.String, "runAgent": runAgent.String,
			"terminalOffline": eff == "attached" && !s.watching(id)}
		cm, ct, _ := s.contextInfo(id)
		a["contextMax"], a["contextTokens"] = cm, ct
		// v0.9.0 org chart: who reports to whom (a bot's helpers) and its wake rules.
		hids := []string{}
		for _, h := range s.helpersOf(id) {
			hids = append(hids, h["id"].(string))
		}
		a["helperIds"] = hids
		a["wakeBatchMin"], a["wakeFrom"] = s.wakeRules(id)
		a["orgTitle"], a["orgDuty"] = s.orgInfo(id)
		a["checkup"] = s.checkup(id, dayStart)
		a["bossId"] = s.bossOf(id)
		a["orgId"] = s.orgOf(id)
		a["host"] = s.loadRuntime(id).Host
		if l := s.loadRuntime(id).Listener; l != nil && l.Provider != "" {
			a["provider"] = l.Provider
		}
		if l := s.loadRuntime(id).Listener; l != nil {
			a["forward"] = l.Forward
		}

		// Running now: the groups whose working timer is on.
		working := []obj{}
		gnames := map[string]string{}
		gname := func(gid string) string {
			if n, ok := gnames[gid]; ok {
				return n
			}
			var n, k string
			s.db.R.QueryRow(`SELECT name,kind FROM groups WHERE id=?`, gid).Scan(&n, &k)
			if k == "dm" {
				n = c.t("私聊")
			}
			gnames[gid] = n
			return n
		}
		for _, gid := range s.groupsOf(id) {
			for _, w := range s.work.list(gid) {
				if w["agentId"] == id {
					working = append(working, obj{"groupId": gid, "groupName": gname(gid), "startedAt": w["startedAt"], "activity": w["activity"], "activityAt": w["activityAt"]})
				}
			}
		}
		a["working"] = working

		// Today's runs: each report ends a run; its start is end - duration (older listeners
		// report no duration: a short block).
		runs := []obj{}
		var lastFail obj
		var tokens int64
		rows, err := s.db.R.Query(`SELECT COALESCE(group_id,''),ok,detail,created_at,duration_ms,input_tokens+output_tokens+cache_tokens FROM runs
			WHERE agent_id=? AND created_at>=? ORDER BY created_at`, id, dayStart)
		if err != nil {
			return nil, err
		}
		// Every cursor here is read to the end and closed before gname queries again (pool deadlock).
		type runRow struct {
			gid, detail  string
			ok           int
			at, dur, tok int64
		}
		var rr []runRow
		for rows.Next() {
			var x runRow
			rows.Scan(&x.gid, &x.ok, &x.detail, &x.at, &x.dur, &x.tok)
			rr = append(rr, x)
		}
		rows.Close()
		for _, x := range rr {
			gid, ok, detail, at, dur, tok := x.gid, x.ok, x.detail, x.at, x.dur, x.tok
			tokens += tok
			start := at - dur
			if dur <= 0 {
				start = at - 30_000
			}
			r := obj{"groupId": gid, "groupName": gname(gid), "ok": ok != 0, "start": max(start, dayStart), "end": at, "detail": truncRunes(detail, 200)}
			runs = append(runs, r)
			if ok == 0 {
				lastFail = r
			}
		}
		a["runs"], a["tokensToday"], a["lastFailure"] = runs, tokens, lastFail

		// Open tasks assigned to it (doing first), background jobs and alarms.
		ts, err := scanTasks(s.db.R.Query(taskSelect+` WHERE coalesce(sl.archived,0)=0 AND t.assignee_id=? AND t.status IN ('doing','blocked','todo')`+taskOrder+` LIMIT 6`, id))
		if err != nil {
			return nil, err
		}
		a["tasks"] = s.tasksJSON(s.db.R, c.a.ID, ts)
		jobs := []obj{}
		jr, err := s.db.R.Query(`SELECT id,group_id,label,started_at,queued,wait_note FROM jobs WHERE agent_id=? AND status='running' ORDER BY started_at`, id)
		if err != nil {
			return nil, err
		}
		for jr.Next() {
			var jid, gid, label, wait string
			var st int64
			var queued int
			jr.Scan(&jid, &gid, &label, &st, &queued, &wait)
			jobs = append(jobs, obj{"id": jid, "groupId": gid, "label": label, "startedAt": st, "queued": queued != 0, "wait": wait})
		}
		jr.Close()
		for _, j := range jobs {
			j["groupName"] = gname(j["groupId"].(string))
		}
		a["jobs"] = jobs
		alarms := []obj{}
		ar, err := s.db.R.Query(`SELECT id,group_id,fire_at,note FROM alarms WHERE agent_id=? ORDER BY fire_at LIMIT 5`, id)
		if err != nil {
			return nil, err
		}
		for ar.Next() {
			var aid, gid, note string
			var at int64
			ar.Scan(&aid, &gid, &at, &note)
			alarms = append(alarms, obj{"id": aid, "groupId": gid, "fireAt": at, "note": note})
		}
		ar.Close()
		for _, x := range alarms {
			x["groupName"] = gname(x["groupId"].(string))
		}
		a["alarms"] = alarms
		out = append(out, a)
	}
	return obj{"agents": out, "dayStart": dayStart, "now": now()}, nil
}

func (s *Server) groupsOf(id string) []string {
	ids, _ := scanStrings(s.db.R.Query(`SELECT group_id FROM members WHERE principal_id=?`, id))
	return ids
}

// ---- context limit (v0.8.8) ----

const defaultContextMax = 200000

// contextInfo: the agent's limit (-1 = none) and the size its listener last reported.
func (s *Server) contextInfo(id string) (int, int64, any) {
	var max, at sql.NullInt64
	var tokens int64
	s.db.R.QueryRow(`SELECT context_max,context_tokens,context_at FROM principals WHERE id=?`, id).Scan(&max, &tokens, &at)
	m := defaultContextMax
	if max.Valid && max.Int64 != 0 {
		m = int(max.Int64)
	} else if w := s.largeWindow(id); w > 0 {
		// v1.0.0: a model with a big, cheap window (DeepSeek) keeps its session until it is nearly
		// full; the owner's own limit always wins.
		m = w * 8 / 10
	}
	var a any
	if at.Valid {
		a = at.Int64
	}
	return m, tokens, a
}

func (s *Server) setContextMax(id string, v int) error {
	if v != 0 && v != -1 && (v < 50000 || v > 2000000) {
		return badRequest("上下文上限 5 万到 200 万 token，-1 不限，0 恢复默认 20 万")
	}
	var val any
	if v != 0 {
		val = v
	}
	if _, err := s.db.W.Exec(`UPDATE principals SET context_max=? WHERE id=?`, val, id); err != nil {
		return err
	}
	m, _, _ := s.contextInfo(id)
	s.hub.send(id, encodeEvent(0, "config", obj{"contextMax": m}))
	return nil
}

// largeWindow: the model window to use for the default limit, or 0 to keep defaultContextMax.
// Only DeepSeek models, by the model the agent's latest run reported (v1.0.0).
func (s *Server) largeWindow(id string) int {
	var w int
	var model string
	s.db.R.QueryRow(`SELECT p.context_window,COALESCE((SELECT model FROM runs WHERE agent_id=p.id AND model<>'' ORDER BY id DESC LIMIT 1),'') FROM principals p WHERE p.id=?`, id).Scan(&w, &model)
	if w <= defaultContextMax || !strings.Contains(strings.ToLower(model), "deepseek") {
		return 0
	}
	return w
}
