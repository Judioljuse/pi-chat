package server

// v0.9.0 organisation: an agent can batch the wakes other agents cause (wake_batch_min) and limit
// which agents may wake it (wake_from = "chain": people, the bots it works for and its own helpers).
// Held or not-yet-due @s stay in the agent's inbox; the inbox hides them until they are due, so
// the listener's periodic inbox check doesn't run them early.

import (
	"database/sql"
	"encoding/json"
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

// heldMentions: per group, counts of withheld mentions, replies and commander messages.
func (s *Server) heldMentions(agent string) (map[string][3]int64, error) {
	p := s.wakePolicy(agent)
	if p.batch == 0 && p.chain == nil && s.orgOf(agent) == "" {
		return nil, nil
	}
	rows, err := s.db.R.Query(`SELECT t.seq,t.group_id,t.reason,COALESCE(x.author_id,''),COALESCE(a.kind,''),x.created_at,
		 coalesce((`+viaCommandsSQL("x")+`),0),
		 EXISTS(SELECT 1 FROM swarm_intents i WHERE i.relay_seq>0 AND i.relay_group=t.group_id AND i.relay_seq=t.seq
		   AND i.lead_id=x.author_id AND i.recipient=t.target_id AND i.urgent=1) FROM mentions t
		JOIN members m ON m.group_id=t.group_id AND m.principal_id=t.target_id
		JOIN messages x ON x.group_id=t.group_id AND x.seq=t.seq LEFT JOIN principals a ON a.id=x.author_id
		WHERE t.target_id=? AND t.seq>m.last_read_seq`, agent)
	if err != nil {
		return nil, err
	}
	// Read every row and close the cursor before orgBlocks queries again: the read pool is small,
	// and a query made while holding an open cursor deadlocks it when many agents poll at once.
	type mrow struct {
		seq                       int64
		gid, reason, author, kind string
		canRelay, urgent          bool
		at                        int64
	}
	var list []mrow
	for rows.Next() {
		var r mrow
		if err := rows.Scan(&r.seq, &r.gid, &r.reason, &r.author, &r.kind, &r.at, &r.canRelay, &r.urgent); err != nil {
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
	out := map[string][3]int64{}
	blocked := map[string]bool{}
	for _, r := range list {
		gid, reason, author, kind, at := r.gid, r.reason, r.author, r.kind, r.at
		if kind == "agent" {
			if _, ok := blocked[author]; !ok {
				blocked[author] = s.orgBlocks(author, agent) != ""
			}
		}
		policy := p
		if r.urgent {
			policy.batch = 0
		} // Match the scheduler, including after a reconnect. Keep chain policy.
		stopped := kind == "agent" && pingPongStopAt(s.db.R, gid, author, agent, r.seq) > 0
		if !stopped && !policy.held(author, kind, at) && !(kind == "agent" && blocked[author]) {
			continue
		}
		c := out[gid]
		if stopped && r.canRelay && s.canCommand(s.db.R, author, agent, gid) {
			c[2]++
		}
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
	if args.ExceptionsOnly {
		return s.exceptionReport(a, args)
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
		ts, err := scanTasks(s.db.R.Query(taskSelect+` WHERE coalesce(sl.archived,0)=0 AND t.assignee_id=? AND (t.status IN ('doing','blocked','todo') OR t.done_at>=?)`+taskOrder+` LIMIT 30`, id, since))
		if err != nil {
			continue
		}
		for _, t := range ts {
			label := i18n.T(lang, map[string]string{"done": i18n.K("完成"), "doing": i18n.K("在做"), "blocked": i18n.K("卡住"), "todo": i18n.K("待办")}[t.Status])
			line := i18n.T(lang, "- [%s] %s（%s）", label, t.Title, t.GroupName)
			if t.Status == "blocked" && t.Note != "" {
				line += i18n.T(lang, "：") + truncRunes(strings.ReplaceAll(t.Note, "\n", " "), 120)
			}
			line += " " + t.ID
			if t.Goal != "" {
				line += i18n.T(lang, "｜目标 %s", truncRunes(t.Goal, 90))
			}
			if t.DeliverySeq != 0 {
				line += i18n.T(lang, "｜交付 #%d，作者 %s", t.DeliverySeq, t.DeliveredName)
			}
			if t.FreezeReason != "" {
				line += i18n.T(lang, "｜已冻结 %s", truncRunes(t.FreezeReason, 80))
			}
			if t.Progress != "" && t.Status != "done" {
				line += i18n.T(lang, "｜进展 %s", truncRunes(t.Progress, 80))
			}
			if t.Status == "blocked" && t.BlockedBy != "" {
				line += i18n.T(lang, "｜阻塞 %s（%d 次）", truncRunes(t.BlockedBy, 60), t.BlockCount)
			}
			if t.NextCheckAt > 0 {
				line += i18n.T(lang, "｜下次检查 %s", time.UnixMilli(t.NextCheckAt).In(s.loc).Format(time.RFC3339))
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
	// Removing a last report may dissolve a workspace. Commit that deletion only
	// if the destination accepts the report and the whole edit succeeds.
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if err := s.ownAgent(tx, c.a, id); err != nil {
			return err
		}
		if req.Title != nil {
			t := strings.TrimSpace(*req.Title)
			if utf8.RuneCountInString(t) > maxOrgTitle {
				return badRequest("职位最多 %d 字", maxOrgTitle)
			}
			if _, err := tx.Exec(`UPDATE principals SET org_title=? WHERE id=?`, t, id); err != nil {
				return err
			}
		}
		if req.Duty != nil {
			d := strings.TrimSpace(*req.Duty)
			if utf8.RuneCountInString(d) > maxOrgDuty {
				return badRequest("职责最多 %d 字", maxOrgDuty)
			}
			if _, err := tx.Exec(`UPDATE principals SET org_duty=? WHERE id=?`, d, id); err != nil {
				return err
			}
		}
		bosses, err := s.bossesTx(tx, id)
		if err != nil {
			return err
		}
		boss := ""
		if len(bosses) > 0 {
			boss = bosses[0]
		}
		if req.BossID != nil {
			next := strings.TrimSpace(*req.BossID)
			if next == id {
				return badRequest("不能做自己的上级")
			}
			if next != "" {
				if err := s.ownAgent(tx, c.a, next); err != nil {
					return badRequest("上级必须是你自己的 agent")
				}
				team, err := s.descendantsTx(tx, id)
				if err != nil {
					return err
				}
				for _, x := range team {
					if x == next {
						return badRequest("%s 在它下面，不能做它的上级", s.principalName(tx, "", next))
					}
				}
			}
			if boss != next || len(bosses) > 1 {
				for _, b := range bosses {
					if b == next {
						continue
					}
					hs, err := scanStrings(tx.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=? AND helper_id<>?`, b, id))
					if err != nil {
						return err
					}
					if err := s.setHelpers(tx, after, c.a, b, hs); err != nil {
						return err
					}
				}
				if next != "" {
					hs, err := scanStrings(tx.Query(`SELECT helper_id FROM bot_helpers WHERE bot_id=? AND helper_id<>?`, next, id))
					if err != nil {
						return err
					}
					if err := s.setHelpers(tx, after, c.a, next, append(hs, id)); err != nil {
						return err
					}
				}
				boss = next
			}
		}
		var org string
		if boss != "" {
			if err := tx.QueryRow(`SELECT COALESCE(org_id,'') FROM principals WHERE id=?`, boss).Scan(&org); err != nil {
				return err
			}
		} else if req.OrgID != nil {
			org = strings.TrimSpace(*req.OrgID)
			if org != "" {
				var owner string
				if tx.QueryRow(`SELECT owner_id FROM orgs WHERE id=?`, org).Scan(&owner) != nil || owner != c.a.ID {
					return badRequest("没有这个组织")
				}
			}
		} else {
			return nil
		}
		return s.setAgentOrg(tx, id, org)
	})
	if err != nil {
		return nil, err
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
	ws := s.workspaceOf(id)
	for _, h := range s.helpersOf(id) {
		hid := h["id"].(string)
		report := person(hid)
		report["route"] = s.helperRoute(id, hid, ws)
		reps = append(reps, report)
	}
	o["reports"] = reps
	return o
}

// Show only direct reports' current routing facts. A tier is a ceiling,
// never evidence that a particular tool, host or directory is accessible.
func (s *Server) helperRoute(boss, helper, ws string) obj {
	var disabled bool
	var state, tier, raw string
	var at int64
	err := s.db.R.QueryRow(`SELECT h.disabled,COALESCE(h.runtime_state,''),h.commander_tier,
		COALESCE(h.runtime_listener,''),COALESCE(h.runtime_at,0) FROM principals h
		JOIN bot_helpers b ON b.helper_id=h.id JOIN principals p ON b.bot_id=p.id AND p.owner_id=h.owner_id
		JOIN members m ON m.principal_id=h.id WHERE h.id=? AND p.id=? AND m.group_id=? AND h.deleted_at IS NULL`,
		helper, boss, ws).Scan(&disabled, &state, &tier, &raw, &at)
	if err != nil {
		return nil
	}
	state = s.effectiveState(helper, state)
	policy := s.wakePolicy(helper)
	r := obj{"state": state, "canCommand": s.canCommand(s.db.R, boss, helper, ws), "batchMin": int(policy.batch / time.Minute)}
	switch {
	case disabled:
		r["blocked"] = "disabled"
	case !policy.allows(boss):
		r["blocked"] = "wake_from"
	case s.orgBlocks(boss, helper) != "":
		r["blocked"] = "org"
	}
	var l listenerReport
	if state != "offline" && state != "attached" && now()-at < (24*time.Hour).Milliseconds() && json.Unmarshal([]byte(raw), &l) == nil {
		info := l.clean()
		r["os"] = info.OS
		if info.MaxTier != "" {
			if tierRank(info.MaxTier) < tierRank(tier) {
				tier = info.MaxTier
			}
			r["maxTier"] = tier
		}
	}
	return r
}
