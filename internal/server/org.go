package server

// v0.9.0 organisation: an agent can batch the wakes other agents cause (wake_batch_min) and limit
// which agents may wake it (wake_from = "chain": people, the bots it works for and its own helpers).
// Held or not-yet-due @s stay in the agent's inbox; the inbox hides them until they are due, so
// the listener's periodic inbox check doesn't run them early.

import (
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
)

const maxWakeBatchMin = 120

type wakePolicy struct {
	batch time.Duration
	chain map[string]bool // nil: anyone may wake it
}

func (s *Server) wakePolicy(agent string) wakePolicy {
	var batch int
	var from string
	s.db.R.QueryRow(`SELECT wake_batch_min,wake_from FROM principals WHERE id=?`, agent).Scan(&batch, &from)
	p := wakePolicy{batch: time.Duration(batch) * time.Minute}
	if from == "chain" {
		p.chain = map[string]bool{}
		ids, _ := scanStrings(s.db.R.Query(`SELECT bot_id FROM bot_helpers WHERE helper_id=? UNION SELECT helper_id FROM bot_helpers WHERE bot_id=?`, agent, agent))
		for _, id := range ids {
			p.chain[id] = true
		}
	}
	return p
}

// allows: whether an agent's message may wake this agent.
func (p wakePolicy) allows(agentAuthor string) bool { return p.chain == nil || p.chain[agentAuthor] }

// delayFor: people wake at once; other agents' @s and deliveries wait for the batch.
func (p wakePolicy) delayFor(author *actor, def time.Duration) time.Duration {
	if author.isAgent() && p.batch > 0 {
		return p.batch
	}
	return def
}

// held: a mention of this agent the inbox doesn't count (yet).
func (p wakePolicy) held(authorID, authorKind string, at int64) bool {
	if authorKind != "agent" {
		return false
	}
	if !p.allows(authorID) {
		return true
	}
	return p.batch > 0 && time.Since(time.UnixMilli(at)) < p.batch
}

// heldMentions: per group, how many of the agent's unread mentions and replies are held.
func (s *Server) heldMentions(agent string) (map[string][2]int64, error) {
	p := s.wakePolicy(agent)
	if p.batch == 0 && p.chain == nil && s.orgOf(agent) == "" {
		return nil, nil
	}
	rows, err := s.db.R.Query(`SELECT t.group_id,t.reason,COALESCE(x.author_id,''),COALESCE(a.kind,''),x.created_at FROM mentions t
		JOIN members m ON m.group_id=t.group_id AND m.principal_id=t.target_id
		JOIN messages x ON x.group_id=t.group_id AND x.seq=t.seq LEFT JOIN principals a ON a.id=x.author_id
		WHERE t.target_id=? AND t.seq>m.last_read_seq`, agent)
	if err != nil {
		return nil, err
	}
	// Read every row and close the cursor before orgBlocks queries again: the read pool is small,
	// and a query made while holding an open cursor deadlocks it when many agents poll at once.
	type mrow struct {
		gid, reason, author, kind string
		at                        int64
	}
	var list []mrow
	for rows.Next() {
		var r mrow
		if err := rows.Scan(&r.gid, &r.reason, &r.author, &r.kind, &r.at); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := map[string][2]int64{}
	blocked := map[string]bool{}
	for _, r := range list {
		gid, reason, author, kind, at := r.gid, r.reason, r.author, r.kind, r.at
		if kind == "agent" {
			if _, ok := blocked[author]; !ok {
				blocked[author] = s.orgBlocks(author, agent) != ""
			}
		}
		if !p.held(author, kind, at) && !(kind == "agent" && blocked[author]) {
			continue
		}
		c := out[gid]
		if reason == "reply" {
			c[1]++
		} else if reason != "dm" || kind == "agent" {
			c[0]++
		}
		out[gid] = c
	}
	return out, nil
}

func (s *Server) setWakeRules(id string, batch *int, from *string) error {
	if batch != nil {
		if *batch < 0 || *batch > maxWakeBatchMin {
			return badRequest("合并唤醒的间隔 0 到 %d 分钟（0 = 立刻叫醒）", maxWakeBatchMin)
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET wake_batch_min=? WHERE id=?`, *batch, id); err != nil {
			return err
		}
	}
	if from != nil {
		if *from != "" && *from != "chain" {
			return badRequest("wakeFrom 只能是空（谁都能叫醒）或 chain（只有人、上级和手下）")
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET wake_from=? WHERE id=?`, *from, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) wakeRules(id string) (int, string) {
	var batch int
	var from sql.NullString
	s.db.R.QueryRow(`SELECT wake_batch_min,wake_from FROM principals WHERE id=?`, id).Scan(&batch, &from)
	return batch, from.String
}

// ---- team_report (v0.9.0): the facts for a daily report, so a CEO doesn't read raw chat ----

// teamOf: the agent and everyone below it (its helpers, their helpers ...), breadth-first.
func (s *Server) teamOf(agent string) []string {
	out, seen := []string{agent}, map[string]bool{agent: true}
	for i := 0; i < len(out) && len(out) < 50; i++ {
		ids, _ := scanStrings(s.db.R.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=?`, out[i]))
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

func (s *Server) toolTeamReport(a *actor, args toolArgs) obj {
	if err := opsAllowed(a); err != nil {
		return toolErrFrom(s.actorLang(a), err)
	}
	hours := int(args.Hours)
	if hours <= 0 || hours > 7*24 {
		hours = 24
	}
	since := time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()
	team := s.teamOf(a.ID)
	var b strings.Builder
	lang := s.actorLang(a)
	b.WriteString(i18n.T(lang, "团队报告：最近 %d 小时（%s 起），你和你下面的 %d 个 agent。\n", hours, time.UnixMilli(since).In(s.loc).Format("01-02 15:04"), len(team)-1))
	var tokens int64
	for _, id := range team {
		var name string
		s.db.R.QueryRow(`SELECT display_name FROM principals WHERE id=?`, id).Scan(&name)
		var runs, failed int
		var tok int64
		s.db.R.QueryRow(`SELECT COUNT(*),COALESCE(SUM(ok=0),0),COALESCE(SUM(input_tokens+output_tokens+cache_tokens),0) FROM runs WHERE agent_id=? AND created_at>=?`, id, since).Scan(&runs, &failed, &tok)
		tokens += tok
		b.WriteString(i18n.T(lang, "\n## %s：运行 %d 次（失败 %d），%d token\n", name, runs, failed, tok))
		ts, err := scanTasks(s.db.R.Query(taskSelect+` WHERE t.assignee_id=? AND (t.status IN ('doing','blocked','todo') OR t.done_at>=?)`+taskOrder+` LIMIT 30`, id, since))
		if err != nil {
			continue
		}
		for _, t := range ts {
			label := i18n.T(lang, map[string]string{"done": i18n.K("完成"), "doing": i18n.K("在做"), "blocked": i18n.K("卡住"), "todo": i18n.K("待办")}[t.Status])
			line := i18n.T(lang, "- [%s] %s（%s）", label, t.Title, t.GroupName)
			if t.Status == "blocked" && t.Note != "" {
				line += i18n.T(lang, "：") + truncRunes(strings.ReplaceAll(t.Note, "\n", " "), 120)
			}
			b.WriteString(line + "\n")
		}
		if len(ts) == 0 {
			b.WriteString(i18n.T(lang, "- 没有任务\n"))
		}
	}
	b.WriteString(i18n.T(lang, "\n合计 %d token。任务以看板为准；完成的只算这段时间里标 done 的。", tokens))
	return toolText(capSnapshotIn(lang, b.String(), maxSnapshotBytes))
}

// maxSnapshotBytes (v1.0.0): a progress snapshot for a boss stays small, so checking on the team
// doesn't fill its context; it can ask about one agent or a shorter window for more.
const maxSnapshotBytes = 8 << 10

// capSnapshot keeps the first max bytes on a line boundary and says what was left out.
func capSnapshot(s string, max int) string { return capSnapshotIn("zh", s, max) }

// capSnapshotIn is capSnapshot with the note in lang.
func capSnapshotIn(lang, s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := strings.LastIndex(s[:max], "\n")
	if cut <= 0 {
		cut = max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
	}
	return s[:cut] + i18n.T(lang, "\n…（报告超过 %d KB，后面省略了；要看更多，把 hours 调小）", max>>10)
}

// ---- the org chart (v0.9.1): one boss per agent, a title and duties, set on the org page ----

const (
	maxOrgTitle = 20
	maxOrgDuty  = 1000
)

// bossOf: the bot this agent works for ("" = none). An agent has at most one boss since v0.9.1.
func (s *Server) bossOf(agent string) string {
	var b string
	s.db.R.QueryRow(`SELECT bot_id FROM bot_helpers WHERE helper_id=? ORDER BY created_at LIMIT 1`, agent).Scan(&b)
	return b
}

func (s *Server) orgInfo(id string) (string, string) {
	var title, duty string
	s.db.R.QueryRow(`SELECT org_title,org_duty FROM principals WHERE id=?`, id).Scan(&title, &duty)
	return title, duty
}

// PUT /agents/{id}/org {bossId?, title?, duty?}: move the agent under bossId ("" = top level) and
// set its title and duties. Moving it keeps the boss's other helpers.
func (s *Server) putOrg(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	var req struct {
		BossID *string `json:"bossId"`
		Title  *string `json:"title"`
		Duty   *string `json:"duty"`
		OrgID  *string `json:"orgId"` // v0.9.3: "" = none; ignored when it has a boss (it joins the boss's)
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if utf8.RuneCountInString(t) > maxOrgTitle {
			return nil, badRequest("职位最多 %d 字", maxOrgTitle)
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET org_title=? WHERE id=?`, t, id); err != nil {
			return nil, err
		}
	}
	if req.Duty != nil {
		d := strings.TrimSpace(*req.Duty)
		if utf8.RuneCountInString(d) > maxOrgDuty {
			return nil, badRequest("职责最多 %d 字", maxOrgDuty)
		}
		if _, err := s.db.W.Exec(`UPDATE principals SET org_duty=? WHERE id=?`, d, id); err != nil {
			return nil, err
		}
	}
	if req.BossID != nil {
		boss := strings.TrimSpace(*req.BossID)
		if boss == id {
			return nil, badRequest("不能做自己的上级")
		}
		if boss != "" {
			if err := s.ownAgent(s.db.R, c.a, boss); err != nil {
				return nil, badRequest("上级必须是你自己的 agent")
			}
			// No cycles: the new boss must not be below this agent.
			for _, x := range s.teamOf(id) {
				if x == boss {
					return nil, badRequest("%s 在它下面，不能做它的上级", s.principalName(s.db.R, "", boss))
				}
			}
		}
		if cur := s.bossOf(id); cur != boss {
			// Leave every old boss (older data may have more than one), then join the new one.
			olds, err := scanStrings(s.db.R.Query(`SELECT bot_id FROM bot_helpers WHERE helper_id=?`, id))
			if err != nil {
				return nil, err
			}
			for _, b := range olds {
				if b == boss {
					continue
				}
				hs, _ := scanStrings(s.db.R.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=? AND helper_id<>?`, b, id))
				if err := s.setHelpers(c.a, b, hs); err != nil {
					return nil, err
				}
			}
			if boss != "" {
				hs, _ := scanStrings(s.db.R.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=?`, boss))
				hasIt := false
				for _, h := range hs {
					hasIt = hasIt || h == id
				}
				if !hasIt {
					if err := s.setHelpers(c.a, boss, append(hs, id)); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	// v0.9.3: an agent with a boss is in its boss's organisation; a head picks its own.
	if b := s.bossOf(id); b != "" {
		if err := s.setAgentOrg(id, s.orgOf(b)); err != nil {
			return nil, err
		}
	} else if req.OrgID != nil {
		org := strings.TrimSpace(*req.OrgID)
		if org != "" {
			var owner string
			if s.db.R.QueryRow(`SELECT owner_id FROM orgs WHERE id=?`, org).Scan(&owner) != nil || owner != c.a.ID {
				return nil, badRequest("没有这个组织")
			}
		}
		if err := s.setAgentOrg(id, org); err != nil {
			return nil, err
		}
	}
	a, err := s.agentJSON(id)
	return obj{"agent": a}, err
}

// orgFor: what the agent's prompt says about its place: title, duties, boss and direct reports.
func (s *Server) orgFor(id string) obj {
	title, duty := s.orgInfo(id)
	o := obj{"title": title, "duty": duty, "boss": nil, "reports": []obj{}}
	// v1.6.2: the boss's own boss and title, so a replaced lead's next run can say whose place it took.
	if b := s.bossOf(id); b != "" {
		if bb := s.bossOf(b); bb != "" {
			bt, _ := s.orgInfo(bb)
			var bn string
			s.db.R.QueryRow(`SELECT display_name FROM principals WHERE id=?`, bb).Scan(&bn)
			o["bossBoss"] = obj{"id": bb, "name": bn, "title": bt}
		}
	}
	if org := s.orgOf(id); org != "" {
		name, goal, strict := s.orgBrief(org)
		o["org"] = obj{"name": name, "goal": goal, "strict": strict}
	}
	person := func(x string) obj {
		var name string
		s.db.R.QueryRow(`SELECT display_name FROM principals WHERE id=?`, x).Scan(&name)
		t, d := s.orgInfo(x)
		return obj{"id": x, "name": name, "title": t, "duty": truncRunes(d, 200)}
	}
	if b := s.bossOf(id); b != "" {
		bo := person(b)
		bo["workspaceId"] = s.workspaceOf(b)
		o["boss"] = bo
	}
	reps := []obj{}
	for _, h := range s.helpersOf(id) {
		reps = append(reps, person(h["id"].(string)))
	}
	o["reports"] = reps
	return o
}
