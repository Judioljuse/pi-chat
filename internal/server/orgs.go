package server

// v0.9.3 named organisations. An owner groups agents (from any machine) into organisations such as
// "产品开发" and "量化研究". Inside one, reporting lines (bot_helpers) decide who may wake whom
// when strict is on (the default): an agent's @ wakes only its boss and its direct reports; across
// organisations only the heads (agents with no boss) wake each other. People are never limited.
// The message is always posted; a blocked @ just doesn't wake, and the group is told why.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

const (
	maxOrgs      = 20
	maxOrgName   = 30
	maxOrgGoal   = 1000
	orgNoticeKey = "org|"
)

func (s *Server) orgJSON(id string) (obj, error) {
	var owner, name, goal string
	var strict, highOwner, peerLimit int
	var created int64
	if err := s.db.R.QueryRow(`SELECT owner_id,name,goal,strict,created_at,high_owner,peer_limit FROM orgs WHERE id=?`, id).Scan(&owner, &name, &goal, &strict, &created, &highOwner, &peerLimit); err != nil {
		return nil, notFoundIf(err)
	}
	ids, _ := scanStrings(s.db.R.Query(`SELECT id FROM principals WHERE org_id=? AND deleted_at IS NULL ORDER BY created_at`, id))
	if ids == nil {
		ids = []string{} // JSON [] not null: the page reads .length
	}
	return obj{"id": id, "name": name, "goal": goal, "strict": strict != 0, "highOwner": highOwner != 0, "peerLimit": peerLimit, "createdAt": created, "agentIds": ids}, nil
}

func (s *Server) getOrgs(c *ctx) (any, error) {
	ids, err := scanStrings(s.db.R.Query(`SELECT id FROM orgs WHERE owner_id=? ORDER BY created_at`, c.a.ID))
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, id := range ids {
		o, err := s.orgJSON(id)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return obj{"orgs": out}, nil
}

type orgReq struct {
	Name   *string `json:"name"`
	Goal   *string `json:"goal"`
	Strict *bool   `json:"strict"`
	// HighOwner (v0.9.5): a high-risk task needs the owner's approval before an agent closes it.
	HighOwner *bool `json:"highOwner"`
	// PeerLimit (v0.9.8): rounds two peers may wake each other; 0 = no limit.
	PeerLimit *int `json:"peerLimit"`
}

func cleanOrg(r orgReq) (name, goal *string, err error) {
	if r.Name != nil {
		n := strings.TrimSpace(*r.Name)
		if n == "" || utf8.RuneCountInString(n) > maxOrgName {
			return nil, nil, badRequest("组织名 1 到 %d 字", maxOrgName)
		}
		name = &n
	}
	if r.Goal != nil {
		g := strings.TrimSpace(*r.Goal)
		if utf8.RuneCountInString(g) > maxOrgGoal {
			return nil, nil, badRequest("组织目标最多 %d 字", maxOrgGoal)
		}
		goal = &g
	}
	return name, goal, nil
}

func (s *Server) postOrg(c *ctx) (any, error) {
	var r orgReq
	if err := c.decode(&r); err != nil {
		return nil, err
	}
	if r.Name == nil {
		return nil, badRequest("缺少组织名")
	}
	name, goal, err := cleanOrg(r)
	if err != nil {
		return nil, err
	}
	var n int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM orgs WHERE owner_id=?`, c.a.ID).Scan(&n)
	if n >= maxOrgs {
		return nil, errf(409, "conflict", "最多 %d 个组织", maxOrgs)
	}
	g := ""
	if goal != nil {
		g = *goal
	}
	strict := true
	if r.Strict != nil {
		strict = *r.Strict
	}
	id := store.NewID("org_")
	if _, err := s.db.W.Exec(`INSERT INTO orgs(id,owner_id,name,goal,strict,created_at) VALUES(?,?,?,?,?,?)`, id, c.a.ID, *name, g, b2i(strict), now()); err != nil {
		return nil, err
	}
	o, err := s.orgJSON(id)
	return obj{"org": o}, err
}

func (s *Server) ownOrg(c *ctx) (string, error) {
	id := c.r.PathValue("id")
	var owner string
	if err := s.db.R.QueryRow(`SELECT owner_id FROM orgs WHERE id=?`, id).Scan(&owner); err != nil || owner != c.a.ID {
		return "", errf(404, "not_found", "没有这个组织")
	}
	return id, nil
}

func (s *Server) patchOrg(c *ctx) (any, error) {
	id, err := s.ownOrg(c)
	if err != nil {
		return nil, err
	}
	var r orgReq
	if err := c.decode(&r); err != nil {
		return nil, err
	}
	name, goal, err := cleanOrg(r)
	if err != nil {
		return nil, err
	}
	if name != nil {
		s.db.W.Exec(`UPDATE orgs SET name=? WHERE id=?`, *name, id)
	}
	if goal != nil {
		s.db.W.Exec(`UPDATE orgs SET goal=? WHERE id=?`, *goal, id)
	}
	if r.Strict != nil {
		s.db.W.Exec(`UPDATE orgs SET strict=? WHERE id=?`, b2i(*r.Strict), id)
	}
	if r.HighOwner != nil {
		s.db.W.Exec(`UPDATE orgs SET high_owner=? WHERE id=?`, b2i(*r.HighOwner), id)
	}
	if r.PeerLimit != nil {
		if *r.PeerLimit < 0 || *r.PeerLimit > 100 {
			return nil, badRequest("同级来回次数 0 到 100（0 = 不限）")
		}
		s.db.W.Exec(`UPDATE orgs SET peer_limit=? WHERE id=?`, *r.PeerLimit, id)
	}
	o, err := s.orgJSON(id)
	return obj{"org": o}, err
}

// DELETE /orgs/{id}: the agents stay, outside any organisation (reporting lines are kept).
func (s *Server) deleteOrg(c *ctx) (any, error) {
	id, err := s.ownOrg(c)
	if err != nil {
		return nil, err
	}
	err = s.tx(func(tx *sql.Tx, _ *[]func()) error {
		if _, err := tx.Exec(`UPDATE principals SET org_id=NULL WHERE org_id=?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM orgs WHERE id=?`, id)
		return err
	})
	return obj{}, err
}

// setAgentOrg puts the agent and everyone below it into org ("" = none).
func (s *Server) setAgentOrg(tx *sql.Tx, id, org string) error {
	team, err := s.descendantsTx(tx, id)
	if err != nil {
		return err
	}
	for _, x := range team {
		if _, err := tx.Exec(`UPDATE principals SET org_id=? WHERE id=?`, nullStr(org), x); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) orgOf(id string) string {
	var o sql.NullString
	s.db.R.QueryRow(`SELECT org_id FROM principals WHERE id=?`, id).Scan(&o)
	return o.String
}

// orgBrief: name, goal and strictness of an organisation (zero values when none).
func (s *Server) orgBrief(org string) (name, goal string, strict bool) {
	if org == "" {
		return "", "", false
	}
	var st int
	s.db.R.QueryRow(`SELECT name,goal,strict FROM orgs WHERE id=?`, org).Scan(&name, &goal, &st)
	return name, goal, st != 0
}

// orgBlocks reports why an agent's @ of target must not wake it ("" = it may). Same organisation:
// only boss and direct reports. Different organisations (either strict): only heads of both.
func (s *Server) orgBlocks(author, target string) string {
	ao, to := s.orgOf(author), s.orgOf(target)
	if ao == "" || to == "" {
		return ""
	}
	_, _, aStrict := s.orgBrief(ao)
	_, _, tStrict := s.orgBrief(to)
	if ao == to {
		// v0.9.8: boss, direct report, or a peer (same boss) may be woken; peers have a round limit.
		if !aStrict || s.bossOf(author) == target || s.bossOf(target) == author || s.peers(author, target) {
			return ""
		}
		return "same"
	}
	if !aStrict && !tStrict {
		return ""
	}
	if s.bossOf(author) == "" && s.bossOf(target) == "" {
		return ""
	}
	return "cross"
}

// orgBlockNotice tells the group once per 30 minutes per pair why an @ didn't wake.
func (s *Server) orgBlockNotice(gid, author, target, why string) {
	s.db.W.Exec(`INSERT INTO agent_events(agent_id,kind,at) VALUES(?,?,?)`, author, "org_blocked", now()) // v0.9.6 check-up
	key := orgNoticeKey + gid + "|" + author + "|" + target
	s.hopMu.Lock()
	if last, ok := s.agentNotice[key]; ok && time.Since(last) < agentNoticeEvery {
		s.hopMu.Unlock()
		return
	}
	s.agentNotice[key] = time.Now()
	s.hopMu.Unlock()
	an, tn := s.principalName(s.db.R, gid, author), s.principalName(s.db.R, gid, target)
	via := s.t("它的上级")
	if b := s.bossOf(author); b != "" {
		via = s.principalName(s.db.R, gid, b)
	}
	var text string
	if why == "same" {
		text = s.t("按组织架构，%s 的 @ 没有叫醒 %s：agent 只能叫醒自己的上级、直接下属和同一个上级下面的同事。这件事请交给 %s 协调；%s 下次运行时仍会看到这条消息。", an, tn, via, tn)
	} else {
		text = s.t("按组织架构，%s 的 @ 没有叫醒 %s：两人不在同一个组织，跨组织只有负责人之间能互相叫醒。请交给 %s 处理；%s 下次运行时仍会看到这条消息。", an, tn, via, tn)
	}
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error { return s.systemMessage(tx, after, gid, text) }); err != nil {
		s.log.Error("org notice", "err", err)
	}
}

// highNeedsOwner: whether a high-risk task of these agents needs the owner's approval to close:
// on when the organisation of the assignee (or else of the closing agent) has high_owner on.
// Agents outside any organisation: on.
func (s *Server) highNeedsOwner(q querier, assignee, closer string) bool {
	var on bool
	err := q.QueryRow(`SELECT high_owner FROM orgs WHERE id=COALESCE(
		(SELECT org_id FROM principals WHERE id=?),(SELECT org_id FROM principals WHERE id=?))`, assignee, closer).Scan(&on)
	return err != nil || on
}

// ---- back-and-forth limit (v0.9.5) ----

// maxPingPong: the default peer_limit. Since the last message from a person, two agents may wake
// each other this many times in a group; then the next @ between them doesn't wake, and a boss is
// asked. v0.9.8: boss and direct report are never limited; the organisation sets the number.
const maxPingPong = 6

// peers: two different agents with the same boss.
func (s *Server) peers(a, b string) bool {
	ba := s.bossOf(a)
	return a != b && ba != "" && ba == s.bossOf(b)
}

// pingPongLimit: how many rounds a and b may wake each other (0 = no limit).
func (s *Server) pingPongLimit(a, b string) int {
	if s.bossOf(a) == b || s.bossOf(b) == a {
		return 0
	}
	org := s.orgOf(a)
	if org == "" || org != s.orgOf(b) {
		return maxPingPong
	}
	n := maxPingPong
	s.db.R.QueryRow(`SELECT peer_limit FROM orgs WHERE id=?`, org).Scan(&n)
	return n
}

func (s *Server) pingPong(gid, a, b string) int {
	var since int64
	s.db.R.QueryRow(`SELECT COALESCE(MAX(x.seq),0) FROM messages x JOIN principals p ON p.id=x.author_id WHERE x.group_id=? AND p.kind='human'`, gid).Scan(&since)
	var n int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM mentions t JOIN messages x ON x.group_id=t.group_id AND x.seq=t.seq
		WHERE t.group_id=? AND t.seq>? AND t.reason IN ('mention','reply') AND ((x.author_id=? AND t.target_id=?) OR (x.author_id=? AND t.target_id=?))`,
		gid, since, a, b, b, a).Scan(&n)
	return n
}

// pingPongStopAt returns the exceeded limit or zero. Use the same cutoff
// for dispatch, inbox recovery and exact retries. Later exchanges cannot
// invalidate an earlier turn, and a later human reset only opens new turns.
// Use the caller's connection, including inside the run-token transaction.
func pingPongStopAt(q querier, gid, from, to string, seq int64) int {
	if from == "" || from == to {
		return 0
	}
	var limit int
	err := q.QueryRow(`SELECT CASE WHEN a.org_id=b.org_id THEN o.peer_limit ELSE ?3 END
		FROM principals a JOIN principals b ON b.id=?2 JOIN orgs o ON o.id=a.org_id
		WHERE a.id=?1 AND a.kind='agent' AND b.org_id IS NOT NULL
		AND coalesce((SELECT bot_id FROM bot_helpers WHERE helper_id=a.id ORDER BY created_at LIMIT 1),'')<>b.id
		AND coalesce((SELECT bot_id FROM bot_helpers WHERE helper_id=b.id ORDER BY created_at LIMIT 1),'')<>a.id`,
		from, to, maxPingPong).Scan(&limit)
	if err == sql.ErrNoRows {
		return 0
	}
	if err != nil {
		return maxPingPong
	}
	if limit <= 0 {
		return 0
	}
	var over bool
	err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM mentions t JOIN messages m ON m.group_id=t.group_id AND m.seq=t.seq
		WHERE t.group_id=?1 AND t.target_id IN (?2,?3) AND t.seq<=?4 AND t.reason IN ('mention','reply')
		AND t.seq>COALESCE((SELECT MAX(h.seq) FROM messages h JOIN principals p ON p.id=h.author_id
			WHERE h.group_id=?1 AND h.seq<=?4 AND p.kind='human'),0)
		AND ((m.author_id=?2 AND t.target_id=?3) OR (m.author_id=?3 AND t.target_id=?2))
		LIMIT 1 OFFSET ?5)`, gid, from, to, seq, limit).Scan(&over)
	if err != nil || over {
		return limit
	}
	return 0
}

// pingPongStop tells the group (once per pair per 30 minutes) and wakes a boss of either side to decide.
func (s *Server) pingPongStop(gid, a, b string, limit int) {
	key := "pp|" + gid + "|" + min(a, b) + "|" + max(a, b)
	s.hopMu.Lock()
	if last, ok := s.agentNotice[key]; ok && time.Since(last) < agentNoticeEvery {
		s.hopMu.Unlock()
		return
	}
	s.agentNotice[key] = time.Now()
	s.hopMu.Unlock()
	boss := ""
	for _, x := range []string{s.bossOf(a), s.bossOf(b)} {
		if x == "" || x == a || x == b {
			continue
		}
		var in int
		s.db.R.QueryRow(`SELECT COUNT(*) FROM members WHERE group_id=? AND principal_id=?`, gid, x).Scan(&in)
		if in > 0 {
			boss = x
			break
		}
	}
	an, bn := s.principalName(s.db.R, gid, a), s.principalName(s.db.R, gid, b)
	text := s.t("%s 和 %s 已经来回 %d 次了，自动停下，不再互相叫醒。", an, bn, limit)
	if boss != "" {
		text += s.t("@%s 请看一下：是方案有问题、要求不清楚，还是可以先这样收尾。", s.principalName(s.db.R, gid, boss))
	} else {
		text += s.t("需要人来决定下一步；人 @ 它们之后会重新计数。")
	}
	var seq int64
	if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		var err error
		seq, err = s.systemMessageFor(tx, after, gid, text, obj{"type": "ping_pong", "agentId": nullable(boss), "commander": boss != ""}, boss)
		return err
	}); err != nil {
		s.log.Error("ping-pong notice", "err", err)
		return
	}
	if boss != "" {
		s.wk.schedule(boss, gid, "mention", seq, 0, true)
	}
}

// ---- proposed settings (v0.9.6) ----

// settingChange: new values for one agent's settings; nil fields stay as they are.
type settingChange struct {
	AgentID    string  `json:"agentId"`
	Soul       *string `json:"soul,omitempty"`
	OwnerNotes *string `json:"ownerNotes,omitempty"`
	Title      *string `json:"title,omitempty"`
	Duty       *string `json:"duty,omitempty"`
	// Schedules (v1.0.2): new prompts for the agent's existing scheduled tasks, found by name.
	Schedules []scheduleChange `json:"schedules,omitempty"`
}

type scheduleChange struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
}

func (c settingChange) fields() []string { return c.fieldsIn("zh") }

// fieldsIn names the changed settings in lang (for the decision message).
func (c settingChange) fieldsIn(lang string) []string {
	var f []string
	for _, x := range []struct {
		v    *string
		name string
	}{{c.Soul, i18n.K("灵魂")}, {c.OwnerNotes, i18n.K("长期说明")}, {c.Title, i18n.K("职位")}, {c.Duty, i18n.K("职责")}} {
		if x.v != nil {
			f = append(f, i18n.T(lang, x.name))
		}
	}
	for _, sc := range c.Schedules {
		f = append(f, i18n.T(lang, "定时任务「%s」", sc.Name))
	}
	return f
}

// Keep a snapshot fingerprint on the proposal in storage only. The API reads
// []settingChange, so neither old private settings nor fingerprints are shared.
type proposedSetting struct {
	settingChange
	Base []byte `json:"base"`
}

func changeConflict() error {
	return errf(409, "settings_changed", "设置或定时任务已更改，请核对后重新申请")
}

// Include only fields being replaced. Runs change next_at/last_at routinely,
// while a same-name replacement or a changed prompt needs a new decision.
func settingsBase(q querier, c settingChange) ([]byte, error) {
	var fields string
	err := q.QueryRow(`SELECT json_array(owner_id, successor_id,
		CASE WHEN ? THEN soul END,CASE WHEN ? THEN owner_notes END,
		CASE WHEN ? THEN org_title END,CASE WHEN ? THEN org_duty END)
		FROM principals WHERE id=? AND deleted_at IS NULL`, c.Soul != nil, c.OwnerNotes != nil, c.Title != nil, c.Duty != nil, c.AgentID).Scan(&fields)
	if err != nil {
		return nil, err
	}
	state := []string{fields}
	for _, sc := range c.Schedules {
		targets, err := scanStrings(q.Query(`SELECT json_array(id,group_id,prompt,at_hhmm,every_min,enabled,run_model,skip_idle,exceptions_only)
			FROM agent_schedules WHERE agent_id=? AND name=?`, c.AgentID, sc.Name))
		if err != nil {
			return nil, err
		}
		if len(targets) != 1 {
			return nil, changeConflict()
		}
		state = append(state, targets[0])
	}
	return store.Hash(mustJSON(state)), nil
}

const maxChangedAgents = 30

// checkChanges: every target is an agent of the proposer's owner, values within limits.
func (s *Server) checkChanges(a *actor, cs []settingChange) (string, error) {
	if len(cs) == 0 {
		return "", nil
	}
	if !a.isAgent() {
		return "", badRequest("只有 agent 能提议改设置")
	}
	if len(cs) > maxChangedAgents {
		return "", badRequest("一次最多改 %d 个 agent", maxChangedAgents)
	}
	owner := &actor{ID: a.OwnerID, Kind: "human"}
	proposals := make([]proposedSetting, 0, len(cs))
	for i, c := range cs {
		if err := s.ownAgent(s.db.R, owner, c.AgentID); err != nil {
			return "", badRequest("第 %d 个改动的 agent 不是你 owner 的", i+1)
		}
		if len(c.fields()) == 0 {
			return "", badRequest("第 %d 个改动没有要改的内容", i+1)
		}
		lim := []struct {
			v    *string
			max  int
			name string
		}{{c.Soul, maxSoulChars, i18n.K("灵魂")}, {c.OwnerNotes, 2000, i18n.K("长期说明")}, {c.Title, maxOrgTitle, i18n.K("职位")}, {c.Duty, maxOrgDuty, i18n.K("职责")}}
		for _, l := range lim {
			if l.v != nil && utf8.RuneCountInString(strings.TrimSpace(*l.v)) > l.max {
				return "", badRequest("%s 的%s最多 %d 字", s.principalName(s.db.R, "", c.AgentID), s.ta(a, l.name), l.max)
			}
		}
		for _, sc := range c.Schedules {
			var n int
			s.db.R.QueryRow(`SELECT COUNT(*) FROM agent_schedules WHERE agent_id=? AND name=?`, c.AgentID, sc.Name).Scan(&n)
			if n != 1 {
				return "", badRequest("%s 没有叫「%s」的定时任务（或者有重名）", s.principalName(s.db.R, "", c.AgentID), sc.Name)
			}
			if p := strings.TrimSpace(sc.Prompt); p == "" || utf8.RuneCountInString(p) > maxSchedulePrompt {
				return "", badRequest("定时任务「%s」的要求 1 到 %d 字", sc.Name, maxSchedulePrompt)
			}
		}
		base, err := settingsBase(s.db.R, c)
		if err != nil {
			return "", err
		}
		proposals = append(proposals, proposedSetting{settingChange: c, Base: base})
	}
	b, _ := json.Marshal(proposals)
	return string(b), nil
}

func (s *Server) applyChanges(tx *sql.Tx, owner *actor, id string) error {
	var raw string
	if err := tx.QueryRow(`SELECT changes FROM decisions WHERE id=? AND status='open'`, id).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return changeConflict()
		}
		return err
	}
	var cs []proposedSetting
	if json.Unmarshal([]byte(raw), &cs) != nil || len(cs) == 0 {
		return changeConflict()
	}
	for _, c := range cs {
		if err := s.ownAgent(tx, owner, c.AgentID); err != nil {
			return errf(403, "forbidden", "只有这些 agent 的 owner 能批准改它们的设置")
		}
		base, err := settingsBase(tx, c.settingChange)
		if err != nil {
			return err
		}
		// A legacy proposal by name alone cannot identify a replacement.
		if len(c.Base) == 0 && len(c.Schedules) > 0 || len(c.Base) > 0 && !bytes.Equal(base, c.Base) {
			return changeConflict()
		}
	}
	for _, c := range cs {
		for _, x := range []struct {
			v   *string
			col string
		}{{c.Soul, "soul"}, {c.OwnerNotes, "owner_notes"}, {c.Title, "org_title"}, {c.Duty, "org_duty"}} {
			if x.v == nil {
				continue
			}
			if _, err := tx.Exec(`UPDATE principals SET `+x.col+`=? WHERE id=?`, strings.TrimSpace(*x.v), c.AgentID); err != nil {
				return err
			}
		}
		for _, sc := range c.Schedules {
			if _, err := tx.Exec(`UPDATE agent_schedules SET prompt=? WHERE agent_id=? AND name=?`, strings.TrimSpace(sc.Prompt), c.AgentID, sc.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- role check-up (v0.9.6): is each agent doing its job? ----

// checkup: today's numbers for one agent, and the warnings they suggest.
func (s *Server) checkup(id string, dayStart int64) obj {
	var runs, silent int
	s.db.R.QueryRow(`SELECT COUNT(*),COALESCE(SUM(`+silentRunSQL+`),0) FROM runs WHERE agent_id=? AND created_at>=?`, id, dayStart).Scan(&runs, &silent)
	var delegated, done, open, rejected, blocked int
	s.db.R.QueryRow(`SELECT COUNT(*) FROM live_tasks WHERE created_by=? AND assignee_id IS NOT NULL AND assignee_id<>? AND created_at>=?`, id, id, dayStart).Scan(&delegated)
	s.db.R.QueryRow(`SELECT COUNT(*) FROM live_tasks WHERE assignee_id=? AND done_at>=?`, id, dayStart).Scan(&done)
	s.db.R.QueryRow(`SELECT COUNT(*) FROM live_tasks WHERE assignee_id=? AND status IN ('todo','doing','blocked')`, id).Scan(&open)
	s.db.R.QueryRow(`SELECT COALESCE(SUM(review_rounds),0) FROM live_tasks WHERE assignee_id=? AND updated_at>=?`, id, dayStart).Scan(&rejected)
	s.db.R.QueryRow(`SELECT COUNT(*) FROM agent_events WHERE agent_id=? AND kind='org_blocked' AND at>=?`, id, dayStart).Scan(&blocked)
	reports := len(s.helpersOf(id))
	warn := []string{}
	lang := s.langOf(id) // shown to the agent's owner
	if reports > 0 {
		// Measure unattended work, not whether the lead did the work personally.
		var n int
		err := s.db.R.QueryRow(`SELECT COUNT(*) FROM live_tasks t WHERE t.created_by=? AND t.assignee_id<>t.created_by
			AND (t.status='blocked' OR (t.status='todo' AND t.updated_at<?))
			AND NOT EXISTS (SELECT 1 FROM alarms a WHERE a.task_id=t.id AND a.agent_id=t.created_by)
			AND NOT EXISTS (SELECT 1 FROM decisions d WHERE d.task_id=t.id AND d.status='open')`, id, time.Now().Add(-30*time.Minute).UnixMilli()).Scan(&n)
		if err == nil && n > 0 {
			warn = append(warn, i18n.T(lang, "有 %d 项派工受阻或待办超过 30 分钟，主管未设任务检查", n))
		}
	}
	if reports == 0 && runs >= 5 && done == 0 && open == 0 {
		warn = append(warn, i18n.T(lang, "今天跑了不少次，但手上没有任务：可能在做职责外的事"))
	}
	if runs >= 6 && silent*2 > runs {
		warn = append(warn, i18n.T(lang, "一半以上的运行最后没回复：被叫醒得太多，可以设合并唤醒"))
	}
	if blocked >= 3 {
		warn = append(warn, i18n.T(lang, "多次越级或跨线 @ 被拦：还没按汇报关系做事"))
	}
	if rejected >= 3 {
		warn = append(warn, i18n.T(lang, "今天被打回好几轮：交付前的自查可能没做"))
	}
	return obj{"runs": runs, "silentRuns": silent, "delegated": delegated, "doneToday": done, "openTasks": open,
		"rejectedRounds": rejected, "orgBlocked": blocked, "warnings": warn}
}
