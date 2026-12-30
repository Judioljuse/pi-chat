package server

// v1.6.2 (julio, dev group #541): replace a lead. Moving a project's owner used to mean editing
// every direct report's boss one by one. POST /org/replace {from,to,...} hands from's whole position
// to to in one transaction: the same boss, organisation, title and duties; from's reports; from's
// workspace (renamed, members and grants moved; open tasks kept); open tasks assigned to from;
// optionally joining from's groups and taking over from's schedules; from ends up as to's report or
// outside the org chart. Everything or nothing.

import (
	"database/sql"
	"strings"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

type replaceReq struct {
	From          string `json:"from"`
	To            string `json:"to"`
	JoinGroups    *bool  `json:"joinGroups"`    // default true
	MoveSchedules *bool  `json:"moveSchedules"` // default true
	FromFate      string `json:"fromFate"`      // "leave" (default) | "report"
	ReturnTasksTo string `json:"returnTasksTo"` // optional: the successor's previous boss, never an arbitrary assignee
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

type replaceOut struct {
	From, To       string
	joinedGroups   []string
	reassigned     int
	returnedTasks  int
	movedSchedules int
}

// replacePlan is what the transaction decided before it changes anything.
type replacePlan struct {
	fromBoss    string
	groups      []string // ordinary groups where the position changes hands
	fromHelpers []string
	toHelpers   []string // retained reports, including any without a workspace
	toBosses    []string // to's other bosses (not fromBoss), left when to takes over
	fromWS      string
	toWS        string
	bossWS      string // fromBoss's workspace ("" = none)
	fromTitle   string
	fromDuty    string
	fromOrg     string
	joinable    []string // ordinary groups to is not in yet and the caller may add it to
}

// replaceLead validates the request and does the work inside one write transaction.
func (s *Server) replaceLead(c *ctx) (any, error) {
	var req replaceReq
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	from, to := strings.TrimSpace(req.From), strings.TrimSpace(req.To)
	if from == "" || to == "" {
		return nil, badRequest("from 和 to 都要填")
	}
	if from == to {
		return nil, badRequest("不能替换成自己")
	}
	fate := strings.TrimSpace(req.FromFate)
	if fate == "" {
		fate = "leave"
	}
	if fate != "leave" && fate != "report" {
		return nil, badRequest("fromFate 只能是 leave（离开组织）或 report（成为 to 的手下）")
	}
	joinGroups := boolOr(req.JoinGroups, true)
	moveSchedules := boolOr(req.MoveSchedules, true)

	out := replaceOut{From: from, To: to}
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		// --- the owner and the hierarchy are checked again against this transaction's state ---
		if err := s.ownAgent(tx, c.a, from); err != nil {
			return errf(403, "forbidden", "from 必须是你自己的 agent")
		}
		if err := s.ownAgent(tx, c.a, to); err != nil {
			return errf(403, "forbidden", "to 必须是你自己的 agent")
		}
		plan, err := s.planReplace(tx, c, from, to, fate, joinGroups)
		if err != nil {
			return err
		}

		fromName, toName := s.principalName(tx, "", from), s.principalName(tx, "", to)
		if plan.fromBoss != "" {
			// INSERT OR IGNORE: to may already report to the same boss (a same-level swap).
			if _, err := tx.Exec(`INSERT OR IGNORE INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, plan.fromBoss, to, now()); err != nil {
				return err
			}
		}
		// to keeps one boss: it leaves the others (and their workspaces) as putOrg would.
		for _, b := range plan.toBosses {
			if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE bot_id=? AND helper_id=?`, b, to); err != nil {
				return err
			}
			ws, err := workspaceID(tx, c.a.ID, b)
			if err != nil {
				return err
			}
			if ws == "" {
				continue
			}
			if req.ReturnTasksTo == b {
				// workspaceID checked ownership. A stale dialog must not assign work to a departed or disabled boss.
				var bossName string
				err := tx.QueryRow(`SELECT p.display_name FROM members m JOIN principals p ON p.id=m.principal_id
					WHERE m.group_id=? AND p.id=? AND p.kind='agent' AND p.disabled=0 AND p.deleted_at IS NULL`, ws, b).Scan(&bossName)
				if err == sql.ErrNoRows {
					return errf(409, "conflict", "原上级已停用或不在工作区，不能接收任务，请先手动改派")
				}
				if err != nil {
					return err
				}
				n, err := s.handOverTasks(tx, after, ws, to, b, c.a.ID, s.t("%s 调岗，未完成任务交还给原上级 %s", toName, bossName))
				if err != nil {
					return err
				}
				out.returnedTasks += n
			}
			if err := checkDeparture(tx, ws, to); err != nil {
				return err
			}
			if err := s.leaveWorkspace(tx, after, ws, to); err != nil {
				return err
			}
			if _, err := s.dissolveIfEmpty(tx, after, b, ws); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE principals SET org_title=?,org_duty=? WHERE id=?`, plan.fromTitle, plan.fromDuty, to); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE principals SET org_title='',org_duty='' WHERE id=?`, from); err != nil {
			return err
		}

		// --- from's reports go to to, and from leaves every boss it had ---
		for _, h := range plan.fromHelpers {
			if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE bot_id=? AND helper_id=?`, from, h); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, to, h, now()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE helper_id=?`, from); err != nil {
			return err
		}
		if fate == "report" {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, to, from, now()); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`UPDATE principals SET org_id=NULL WHERE id=?`, from); err != nil {
			return err
		}

		// --- the organisation follows the new head of the tree ---
		if err := s.setAgentOrg(tx, to, plan.fromOrg); err != nil {
			return err
		}

		// --- from's old boss's workspace: to takes over from's place there too ---
		if plan.fromBoss != "" && plan.bossWS == "" {
			boss := plan.fromBoss
			plan.bossWS, err = s.newWorkspace(tx, after, c.a.ID, boss, s.principalName(tx, "", boss))
			if err != nil {
				return err
			}
			helpers, err := scanStrings(tx.Query(`SELECT helper_id FROM bot_helpers JOIN principals ON id=helper_id WHERE bot_id=? AND deleted_at IS NULL`, boss))
			if err != nil {
				return err
			}
			for _, h := range helpers {
				if err := s.joinReport(tx, after, plan.bossWS, boss, h); err != nil {
					return err
				}
			}
		} else if ws := plan.bossWS; ws != "" {
			if err := s.joinReport(tx, after, ws, plan.fromBoss, to); err != nil {
				return err
			}
			if err := s.transferPositionWork(tx, after, ws, c.a.ID, fromName, toName, moveSchedules, &out); err != nil {
				return err
			}
			if err := checkDeparture(tx, ws, from); err != nil {
				return err
			}
			if err := s.leaveWorkspace(tx, after, ws, from); err != nil {
				return err
			}
		}

		// --- the workspace: to takes it over (one workspace per bot) ---
		switch {
		case plan.fromWS != "" && plan.toWS == "":
			// Rename only after checking departures, so errors name the workspace as the owner sees it.
			plan.toWS = plan.fromWS
		case plan.fromWS != "" && plan.toWS != "" && plan.fromWS != plan.toWS:
			// A message number is local to one group. Never orphan a pending assignment.
			if err := mergeWorkspaces(tx, plan.fromWS, plan.toWS); err != nil {
				return err
			}
			if err := s.dissolve(tx, after, plan.fromWS); err != nil {
				return err
			}
		case plan.fromWS == "" && plan.toWS == "" && (fate == "report" || len(plan.fromHelpers)+len(plan.toHelpers) > 0):
			// Now to is a lead with a report but has nowhere to work with it: make its workspace.
			ws, err := s.newWorkspace(tx, after, c.a.ID, to, toName)
			if err != nil {
				return err
			}
			plan.toWS = ws
		}
		wsID := plan.toWS
		if wsID != "" {
			if _, err := s.addMemberBy(tx, after, wsID, to, "member", ""); err != nil {
				return err
			}
			// Rebuild only the workspace's reporting grants, not arbitrary privileges of the old lead.
			if _, err := tx.Exec(`DELETE FROM grants WHERE group_id=? AND (agent_id=? OR user_id=?)`, wsID, from, from); err != nil {
				return err
			}
			for _, h := range append(plan.fromHelpers, plan.toHelpers...) {
				if err := s.joinReport(tx, after, wsID, to, h); err != nil {
					return err
				}
			}
			if err := s.transferPositionWork(tx, after, wsID, c.a.ID, fromName, toName, moveSchedules, &out); err != nil {
				return err
			}
			if fate == "report" {
				if err := s.joinReport(tx, after, wsID, to, from); err != nil {
					return err
				}
			} else {
				if err := checkDeparture(tx, wsID, from); err != nil {
					return err
				}
				if err := s.removeMember(tx, after, wsID, from, ""); err != nil {
					return err
				}
			}
		}
		if wsID != "" && wsID == plan.fromWS {
			if _, err := tx.Exec(`UPDATE groups SET work_of=?,name=? WHERE id=?`, to, workspaceName(toName), wsID); err != nil {
				return err
			}
		}
		return s.replaceFinish(tx, after, c, from, to, fromName, toName, fate, moveSchedules, plan, &out, wsID)
	})
	if err != nil {
		return nil, err
	}
	return out.obj(), nil
}

// planReplace reads the position and checks every constraint against the transaction's state:
// the owner (the caller did that above), the hierarchy in both directions, the helper cap and the
// caller's right to add to to each group. No display cap is involved.
func (s *Server) planReplace(tx *sql.Tx, c *ctx, from, to, fate string, joinGroups bool) (*replacePlan, error) {
	p := &replacePlan{}
	fromName, toName := s.principalName(tx, "", from), s.principalName(tx, "", to)
	bosses, err := s.bossesTx(tx, from)
	if err != nil {
		return nil, err
	}
	if len(bosses) > 1 {
		return nil, errf(409, "conflict", "原负责人有多个上级，请先整理汇报关系")
	}
	if len(bosses) > 0 {
		p.fromBoss = bosses[0]
	}
	if toBosses, err := s.bossesTx(tx, to); err != nil {
		return nil, err
	} else {
		for _, b := range toBosses {
			if b != p.fromBoss {
				p.toBosses = append(p.toBosses, b)
			}
		}
	}
	// No cycles, in either direction: to must not be below from (a report of a report ...), and
	// not above it either (from's boss or further up): to joins fromBoss's place, and an agent
	// that already rules fromBoss would end up under itself.
	down, err := s.descendantsTx(tx, from)
	if err != nil {
		return nil, err
	}
	for _, x := range down {
		if x == to {
			return nil, badRequest("%s 在 %s 下面，不能接替它", toName, fromName)
		}
	}
	up, err := s.ancestorsTx(tx, from)
	if err != nil {
		return nil, err
	}
	for _, x := range up {
		if x == to {
			return nil, badRequest("%s 在 %s 上面，不能接替它", toName, fromName)
		}
	}
	p.fromHelpers, err = scanStrings(tx.Query(`SELECT h.helper_id FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL ORDER BY h.created_at`, from))
	if err != nil {
		return nil, err
	}
	if p.fromWS, err = workspaceID(tx, c.a.ID, from); err != nil {
		return nil, err
	}
	if p.toWS, err = workspaceID(tx, c.a.ID, to); err != nil {
		return nil, err
	}
	if p.fromBoss != "" {
		if p.bossWS, err = workspaceID(tx, c.a.ID, p.fromBoss); err != nil {
			return nil, err
		}
	}
	// Do not expose a private team's work to guests of the other workspace.
	if p.fromWS != "" && p.toWS != "" {
		var guest bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM groups g JOIN members m ON m.group_id=g.id
   WHERE g.id IN (?,?) AND m.principal_id NOT IN (g.owner_id,g.work_of) AND NOT EXISTS(
   SELECT 1 FROM bot_helpers WHERE bot_id=g.work_of AND helper_id=m.principal_id))`, p.fromWS, p.toWS).Scan(&guest); err != nil {
			return nil, err
		}
		if guest {
			return nil, errf(409, "conflict", "工作区里还有团队以外的成员，请先处理再合并")
		}
	}
	if err := tx.QueryRow(`SELECT org_title,org_duty,COALESCE(org_id,'') FROM principals WHERE id=?`, from).Scan(&p.fromTitle, &p.fromDuty, &p.fromOrg); err != nil {
		return nil, err
	}
	// The cap counts the agents to will have afterwards: its own reports, from's, plus from itself
	// when it stays as a report — duplicates (inconsistent older data) count once.
	have := map[string]bool{}
	for _, h := range p.fromHelpers {
		have[h] = true
	}
	if fate == "report" {
		have[from] = true
	}
	toHelpers, err := scanStrings(tx.Query(`SELECT h.helper_id FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL`, to))
	if err != nil {
		return nil, err
	}
	p.toHelpers = toHelpers
	for _, h := range toHelpers {
		have[h] = true
	}
	if len(have) > maxHelpers {
		return nil, badRequest("接替后 %s 会有 %d 个手下，超过上限 %d；先减掉它现有的手下", toName, len(have), maxHelpers)
	}
	if joinGroups {
		groups, err := scanStrings(tx.Query(`SELECT g.id FROM members m JOIN groups g ON g.id=m.group_id WHERE m.principal_id=? AND COALESCE(g.work_of,'')='' AND g.kind='group'`, from))
		if err != nil {
			return nil, err
		}
		for _, gid := range groups {
			// The same rule as POST /groups/{id}/members {agentId} (addGroupMember): any member may
			// pull in an agent it owns, but someone who has left the group may not. Checked inside
			// the transaction, so a replacement never becomes a way around a group's membership.
			var name string
			var member, exists bool
			if err := tx.QueryRow(`SELECT name, EXISTS(SELECT 1 FROM members WHERE group_id=? AND principal_id=?), EXISTS(SELECT 1 FROM members WHERE group_id=? AND principal_id=?) FROM groups WHERE id=?`, gid, c.a.ID, gid, to, gid).Scan(&name, &member, &exists); err != nil {
				return nil, err
			}
			if !member {
				return nil, errf(403, "forbidden", "你不在群「%s」里了，不能把 %s 加进去", name, toName)
			}
			p.groups = append(p.groups, gid)
			if !exists {
				p.joinable = append(p.joinable, gid)
			}
		}
	}
	return p, nil
}

// bossesTx lists an agent's live bosses (an agent normally has one; older data may have more).
func (s *Server) bossesTx(tx *sql.Tx, id string) ([]string, error) {
	return scanStrings(tx.Query(`SELECT h.bot_id FROM bot_helpers h JOIN principals p ON p.id=h.bot_id WHERE h.helper_id=? AND p.deleted_at IS NULL ORDER BY h.created_at`, id))
}

// descendantsTx: the agent and everyone below it, width-first, with no display limit (the old
// 50-agent cap belongs to the team report only). A pass over inconsistent data cannot loop.
func (s *Server) descendantsTx(tx *sql.Tx, id string) ([]string, error) {
	out, seen := []string{id}, map[string]bool{id: true}
	for i := 0; i < len(out); i++ {
		ids, err := scanStrings(tx.Query(`SELECT h.helper_id FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL`, out[i]))
		if err != nil {
			return nil, err
		}
		for _, x := range ids {
			if !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}

	}
	return out, nil
}

// ancestorsTx: every boss above the agent, however the chain is shaped.
func (s *Server) ancestorsTx(tx *sql.Tx, id string) ([]string, error) {
	out, seen := []string{}, map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		ids, err := s.bossesTx(tx, cur)
		if err != nil {
			return nil, err
		}
		for _, x := range ids {
			if !seen[x] {
				seen[x] = true
				out = append(out, x)
				queue = append(queue, x)
			}
		}
	}
	return out, nil
}

func (o replaceOut) obj() obj {
	if o.joinedGroups == nil {
		o.joinedGroups = []string{}
	}
	return obj{"from": o.From, "to": o.To, "joinedGroups": o.joinedGroups, "reassignedTasks": o.reassigned, "returnedTasks": o.returnedTasks, "movedSchedules": o.movedSchedules}
}

// replaceFinish does the rest of the replacement once the position and the workspace are settled:
// to joins the groups it should, open tasks handed to to, schedules moved, the one-time handoff
// notes, and the notice in the groups the people work in. wsID "" = no workspace.
func (s *Server) replaceFinish(tx *sql.Tx, after *[]func(), c *ctx, from, to, fromName, toName, fate string, moveSchedules bool,
	plan *replacePlan, out *replaceOut, wsID string) error {
	// --- to joins from's ordinary groups, and takes over from's open tasks there ---
	joined := []string{}
	for _, gid := range plan.joinable {
		if _, err := s.addMemberBy(tx, after, gid, to, "member", fromName); err != nil {
			return err
		}
		joined = append(joined, gid)
	}
	out.joinedGroups = joined
	for _, gid := range plan.groups {
		if err := s.transferPositionWork(tx, after, gid, c.a.ID, fromName, toName, moveSchedules, out); err != nil {
			return err
		}
	}
	if out.movedSchedules > 0 {
		n, err := countInt(tx, `SELECT COUNT(*) FROM agent_schedules WHERE agent_id=?`, to)
		if err != nil {
			return err
		}
		if n > maxSchedules {
			return errf(409, "conflict", "每个 agent 最多 %d 个定时任务", maxSchedules)
		}
	}
	if err := retireLead(tx, from, to, plan); err != nil {
		return err
	}
	// --- one-time notes for each one's next run ---
	if _, err := tx.Exec(`UPDATE principals SET handoff_note=?,handoff_note_seq=handoff_note_seq+1 WHERE id=?`, s.handoffNote(fate, fromName, toName, len(plan.fromHelpers)), from); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE principals SET handoff_note=?,handoff_note_seq=handoff_note_seq+1 WHERE id=?`, s.handoffNoteLead(fromName, len(plan.fromHelpers)), to); err != nil {
		return err
	}
	for _, h := range plan.fromHelpers {
		note := s.t("组织变动：你的直接上级从 %s 变为 %s。请在新上级的工作区领取任务、交付并汇报，遇到分歧由新上级拍板。", fromName, toName)
		if _, err := tx.Exec(`UPDATE principals SET handoff_note=?,handoff_note_seq=handoff_note_seq+1 WHERE id=?`, note, h); err != nil {
			return err
		}
	}
	// --- tell the people who work there (a system message wakes nobody; orgBlock carries the rest) ---
	notice := s.t("组织变动：@%s 接替 @%s 担任负责人，以后向 @%s 汇报、找 @%s 拍板。", toName, fromName, toName, toName)
	if wsID != "" {
		if err := s.systemMessage(tx, after, wsID, notice); err != nil {
			return err
		}
	}
	for _, gid := range plan.groups {
		if err := s.systemMessage(tx, after, gid, notice); err != nil {
			return err
		}
	}
	*after = append(*after, func() {
		s.hub.sendHumans(c.a.ID, encodeEvent(0, "groups", obj{}))
		s.hub.sendHumans(c.a.ID, encodeEvent(0, "agents", obj{}))
	})
	return nil
}

// newWorkspace makes a bot's workspace the way setHelpers does (owner, bot, unlimited hops).
func (s *Server) newWorkspace(tx *sql.Tx, after *[]func(), owner, bot, botName string) (string, error) {
	ws := store.NewID("g_")
	if _, err := tx.Exec(`INSERT INTO groups(id,kind,name,topic,owner_id,created_at,work_of) VALUES(?,?,?,?,?,?,?)`,
		ws, "group", workspaceName(botName), s.t("上级和下属私下干活的地方：下属在这里接活、交付，上级验收后把结论发回原来的群。"), owner, now(), bot); err != nil {
		return "", err
	}
	if _, err := s.addMember(tx, after, ws, owner, "owner"); err != nil {
		return "", err
	}
	if _, err := s.addMember(tx, after, ws, bot, "member"); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE groups SET hop_limit=? WHERE id=?`, unlimitedHopLimit, ws); err != nil {
		return "", err
	}
	return ws, nil
}

// handOverTasks reassigns gid's unfinished tasks assigned to from to to, logging and emitting each.
func (s *Server) handOverTasks(tx *sql.Tx, after *[]func(), gid, from, to, actor, why string) (int, error) {
	ids, err := scanStrings(tx.Query(`SELECT id FROM live_tasks t WHERE group_id=? AND assignee_id=? AND status NOT IN ('done','cancelled') AND NOT EXISTS(SELECT 1 FROM swarm_links WHERE task_id=t.id)`, gid, from))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE tasks SET assignee_id=?,updated_at=?,updated_by=? WHERE id=?`, to, now(), actor, id); err != nil {
			return n, err
		}
		t, err := s.loadTask(tx, id)
		if err != nil {
			return n, err
		}
		if err := logTaskEvent(tx, t, actor, "assigned", why); err != nil {
			return n, err
		}
		if err := s.emitTask(tx, after, t, false); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// A workspace may have changed hands when its owner left the group. The
// work_of link alone is not permission to change its membership or delete it.
func workspaceID(tx *sql.Tx, owner, bot string) (string, error) {
	var id string
	var owned bool
	err := tx.QueryRow(`SELECT g.id, g.owner_id=?1 AND p.owner_id=?1 AND EXISTS(
  SELECT 1 FROM members WHERE group_id=g.id AND principal_id=?1 AND role='owner')
  FROM groups g JOIN principals p ON p.id=g.work_of WHERE g.work_of=?2`, owner, bot).Scan(&id, &owned)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !owned {
		return "", errf(403, "forbidden", "你不是该工作区的群主，不能调整它的成员或解散它")
	}
	return id, nil
}

func (s *Server) joinReport(tx *sql.Tx, after *[]func(), ws, boss, report string) error {
	if _, err := s.addMemberBy(tx, after, ws, report, "member", ""); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO grants(agent_id,user_id,group_id,created_at) VALUES(?,?,?,?),(?,?,?,?)`, boss, report, ws, now(), report, boss, ws, now())
	return err
}

func (s *Server) leaveWorkspace(tx *sql.Tx, after *[]func(), ws, id string) error {
	if _, err := tx.Exec(`DELETE FROM grants WHERE group_id=? AND (agent_id=? OR user_id=?)`, ws, id, id); err != nil {
		return err
	}
	return s.removeMember(tx, after, ws, id, "")
}

func (s *Server) transferPositionWork(tx *sql.Tx, after *[]func(), gid, actor, fromName, toName string, move bool, out *replaceOut) error {
	n, err := s.handOverTasks(tx, after, gid, out.From, out.To, actor, s.t("负责人由 %s 改成 %s", fromName, toName))
	if err != nil {
		return err
	}
	out.reassigned += n
	if err := s.transferTaskControl(tx, after, gid, out.From, out.To, actor); err != nil {
		return err
	}
	if move {
		res, err := tx.Exec(`UPDATE agent_schedules SET agent_id=? WHERE group_id=? AND agent_id=?`, out.To, gid, out.From)
		if err != nil {
			return err
		}
		moved, err := res.RowsAffected()
		if err != nil {
			return err
		}
		out.movedSchedules += int(moved)
	}
	return nil
}

// A pending job, decision or alarm belongs to its original group and agent.
const (
	pendingJob       = `EXISTS(SELECT 1 FROM jobs WHERE group_id=?1 AND status='running' AND (?2='' OR agent_id=?2))`
	pendingDecision  = `EXISTS(SELECT 1 FROM decisions WHERE group_id=?1 AND status='open' AND (?2='' OR agent_id=?2))`
	pendingAlarm     = `EXISTS(SELECT 1 FROM alarms WHERE group_id=?1 AND (?2='' OR agent_id=?2))`
	pendingHook      = `EXISTS(SELECT 1 FROM group_hooks WHERE group_id=?1 AND (?2='' OR wake_agent=?2))`
	pendingTask      = `EXISTS(SELECT 1 FROM live_tasks t WHERE group_id=?1 AND status NOT IN ('done','cancelled') AND NOT EXISTS(SELECT 1 FROM swarm_links WHERE task_id=t.id AND archived=1) AND (?2='' OR assignee_id=?2))`
	pendingSchedule  = `EXISTS(SELECT 1 FROM agent_schedules WHERE group_id=?1 AND (?2='' OR agent_id=?2))`
	pendingWorkspace = pendingJob + ` OR ` + pendingDecision + ` OR ` + pendingAlarm + ` OR ` + pendingHook
)

// Leaving a workspace must not strand work bound to this member. Prefer the
// identity-bound items first: reassigning tasks alone cannot resolve them.
func checkDeparture(tx *sql.Tx, gid, id string) error {
	var workspace, agent string
	var job, decision, alarm, hook, task, schedule bool
	err := tx.QueryRow(`SELECT g.name,p.display_name,`+pendingJob+`,`+pendingDecision+`,`+pendingAlarm+`,`+pendingHook+`,`+pendingTask+`,`+pendingSchedule+`
		FROM groups g, principals p WHERE g.id=?1 AND p.id=?2`, gid, id).Scan(&workspace, &agent, &job, &decision, &alarm, &hook, &task, &schedule)
	if err != nil {
		return err
	}
	switch {
	case job:
		return errf(409, "conflict", "「%s」中 %s 的后台作业尚未结束，请等作业结束后重试", workspace, agent)
	case decision:
		return errf(409, "conflict", "「%s」中 %s 还有待决定事项，请先答复或取消", workspace, agent)
	case alarm:
		return errf(409, "conflict", "「%s」中 %s 还有一次性提醒，请等待触发或让该 agent 取消", workspace, agent)
	case hook:
		return errf(409, "conflict", "「%s」的接入仍会唤醒 %s，请先调整接入目标", workspace, agent)
	case schedule:
		return errf(409, "conflict", "「%s」中 %s 还有定时任务，请先转交或调整任务所在群", workspace, agent)
	case task:
		return errf(409, "conflict", "「%s」中 %s 还有未完成任务，请先改派或完成", workspace, agent)
	}
	return nil
}

func mergeWorkspaces(tx *sql.Tx, src, dst string) error {
	var blocked bool
	// The approval used to close a high-risk task also references messages in src.
	if err := tx.QueryRow(`SELECT `+pendingWorkspace+` OR EXISTS(
		SELECT 1 FROM live_tasks t WHERE t.group_id=?1 AND NOT EXISTS(SELECT 1 FROM swarm_links WHERE task_id=t.id AND archived=1) AND (t.freeze_reason<>'' OR (t.status NOT IN ('done','cancelled') AND (
			t.source_seq IS NOT NULL OR t.delivery_seq>0 OR EXISTS(SELECT 1 FROM decisions d
			WHERE d.group_id=?1 AND d.task_id=t.id AND d.status='answered'))))
	)`, src, "").Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return errf(409, "conflict", "原工作区有未完成的关联任务、待处理事项或接入，不能安全合并，请先处理")
	}
	// Preserve the historical assignee on every event, including events for deleted tasks.
	for _, q := range []string{`UPDATE tasks SET group_id=?,source_seq=NULL,delivery_seq=0,rejected_seq=0,delivered_by=NULL WHERE group_id=?`, `UPDATE task_events SET group_id=? WHERE group_id=?`, `UPDATE agent_schedules SET group_id=? WHERE group_id=?`} {
		if _, err := tx.Exec(q, dst, src); err != nil {
			return err
		}
	}
	return nil
}

// countInt runs a COUNT query inside tx.
func countInt(tx *sql.Tx, q string, args ...any) (int, error) {
	var n int
	err := tx.QueryRow(q, args...).Scan(&n)
	return n, err
}

// The sweep's read-side shortlist can go stale before it acquires the writer.
func (s *Server) dissolveIfEmpty(tx *sql.Tx, after *[]func(), bot, ws string) (bool, error) {
	var empty bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM groups g JOIN principals b ON b.id=g.work_of
  WHERE g.id=? AND g.work_of=? AND g.owner_id=b.owner_id
  AND NOT EXISTS(SELECT 1 FROM members m JOIN principals p ON p.id=m.principal_id
		WHERE m.group_id=g.id AND m.principal_id<>g.owner_id AND COALESCE(p.owner_id,'')<>g.owner_id)
  AND NOT EXISTS(SELECT 1 FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=g.work_of AND p.deleted_at IS NULL))`, ws, bot).Scan(&empty); err != nil || !empty {
		return false, err
	}
	// Cleanup is optional. Work belonging to the remaining members keeps the
	// workspace alive, but does not veto the departing member's new position.
	var pending bool
	if err := tx.QueryRow(`SELECT `+pendingWorkspace+` OR `+pendingTask+` OR `+pendingSchedule, ws, "").Scan(&pending); err != nil || pending {
		return false, err
	}
	return true, s.dissolve(tx, after, ws)
}

// handoffNote: the one-time note from's next run carries (it was replaced; it may still be running).
func (s *Server) handoffNote(fate, fromName, toName string, reports int) string {
	lang := s.instanceLang()
	if fate == "report" {
		return i18n.T(lang, "组织变动：你在组织架构里的位置变了：%s 接替了你的负责人位置，你原来的 %d 个下属、工作区、职位和职责都交给了它，现在你是它的下属。以后按新的上下级关系工作；这次运行会带上这条说明，运行成功后就不再出现。", toName, reports)
	}
	return i18n.T(lang, "组织变动：你在组织架构里的位置变了：%s 接替了你的负责人位置，你原来的 %d 个下属、工作区、职位和职责都交给了它，你不再属于原来的组织。以后按新的关系工作；这次运行会带上这条说明，运行成功后就不再出现。", toName, reports)
}

// handoffNoteLead: the one-time note to's next run carries (it took over from's position).
func (s *Server) handoffNoteLead(fromName string, reports int) string {
	return i18n.T(s.instanceLang(), "组织变动：你接替了 %s 担任负责人。它的上级、组织、职位和职责、工作区以及手上的任务都交给了你，原来的 %d 个直接下属现在由你派活和验收。以后按新的上下级关系工作；这次运行会带上这条说明，运行成功后就不再出现。", fromName, reports)
}

// handoffNoteOf: the agent's pending one-time note ("" = none).
func (s *Server) handoffNoteOf(id string) string {
	var note string
	s.db.R.QueryRow(`SELECT COALESCE(handoff_note,'') FROM principals WHERE id=?`, id).Scan(&note)
	return strings.TrimSpace(note)
}
