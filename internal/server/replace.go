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
)

type replaceReq struct {
	From          string `json:"from"`
	To            string `json:"to"`
	JoinGroups    *bool  `json:"joinGroups"`    // default true
	MoveSchedules *bool  `json:"moveSchedules"` // default true
	FromFate      string `json:"fromFate"`      // "leave" (default) | "report"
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
	movedSchedules int
}

// replaceLead does the work inside one write transaction.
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
	// Only the owner may move its own agents (the route is already human-only).
	if err := s.ownAgent(s.db.R, c.a, from); err != nil {
		return nil, errf(403, "forbidden", "from 必须是你自己的 agent")
	}
	if err := s.ownAgent(s.db.R, c.a, to); err != nil {
		return nil, errf(403, "forbidden", "to 必须是你自己的 agent")
	}
	// No cycles: to must not be below from.
	for _, x := range s.teamOf(from) {
		if x == to {
			return nil, badRequest("%s 在 %s 下面，不能接替它", s.principalName(s.db.R, "", to), s.principalName(s.db.R, "", from))
		}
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
	fromName, toName := s.principalName(s.db.R, "", from), s.principalName(s.db.R, "", to)

	out := replaceOut{From: from, To: to}
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		// --- the position as it is now (read inside the transaction) ---
		var fromBoss sql.NullString
		tx.QueryRow(`SELECT bot_id FROM bot_helpers h JOIN principals p ON p.id=h.bot_id WHERE h.helper_id=? AND p.deleted_at IS NULL ORDER BY h.created_at LIMIT 1`, from).Scan(&fromBoss)
		if fromBoss.String == to {
			return badRequest("%s 是 %s 的上级，这样换会让 %s 变成自己的上级", toName, fromName, toName)
		}
		fromHelpers, err := scanStrings(tx.Query(`SELECT h.helper_id FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL ORDER BY h.created_at`, from))
		if err != nil {
			return err
		}
		toCount, err := countInt(tx, `SELECT COUNT(*) FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL`, to)
		if err != nil {
			return err
		}
		add := len(fromHelpers)
		if fate == "report" {
			add++
		}
		if toCount+add > maxHelpers {
			return badRequest("接替后 %s 会有 %d 个手下，超过上限 %d；先减掉它现有的手下", toName, toCount+add, maxHelpers)
		}
		var fromWS, toWS sql.NullString
		tx.QueryRow(`SELECT id FROM groups WHERE work_of=?`, from).Scan(&fromWS)
		tx.QueryRow(`SELECT id FROM groups WHERE work_of=?`, to).Scan(&toWS)
		var fromTitle, fromDuty, fromOrg string
		tx.QueryRow(`SELECT org_title,org_duty,COALESCE(org_id,'') FROM principals WHERE id=?`, from).Scan(&fromTitle, &fromDuty, &fromOrg)

		// --- to takes from's place: same boss, title and duties ---
		if fromBoss.String != "" {
			if _, err := tx.Exec(`INSERT INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, fromBoss.String, to, now()); err != nil {
				return err
			}
		}
		olds, err := scanStrings(tx.Query(`SELECT bot_id FROM bot_helpers WHERE helper_id=? AND bot_id<>?`, to, fromBoss.String))
		if err != nil {
			return err
		}
		for _, b := range olds {
			if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE bot_id=? AND helper_id=?`, b, to); err != nil {
				return err
			}
			var ws sql.NullString
			tx.QueryRow(`SELECT id FROM groups WHERE work_of=?`, b).Scan(&ws)
			if ws.String != "" {
				tx.Exec(`DELETE FROM grants WHERE group_id=? AND ((agent_id=? AND user_id=?) OR (agent_id=? AND user_id=?))`, ws.String, to, b, b, to)
				if err := s.removeMember(tx, after, ws.String, to, ""); err != nil {
					return err
				}
				if err := s.dissolveIfEmpty(tx, after, b, ws.String); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`UPDATE principals SET org_title=?,org_duty=? WHERE id=?`, fromTitle, fromDuty, to); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE principals SET org_title='',org_duty='' WHERE id=?`, from); err != nil {
			return err
		}

		// --- from's reports and from's own place ---
		for _, h := range fromHelpers {
			if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE bot_id=? AND helper_id=?`, from, h); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, to, h, now()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM bot_helpers WHERE helper_id=?`, from); err != nil {
			return err
		}
		if fromBoss.String != "" {
			var ws sql.NullString
			tx.QueryRow(`SELECT id FROM groups WHERE work_of=?`, fromBoss.String).Scan(&ws)
			if ws.String != "" {
				tx.Exec(`DELETE FROM grants WHERE group_id=? AND ((agent_id=? AND user_id=?) OR (agent_id=? AND user_id=?))`, ws.String, from, fromBoss.String, fromBoss.String, from)
				if err := s.removeMember(tx, after, ws.String, from, ""); err != nil {
					return err
				}
				if err := s.dissolveIfEmpty(tx, after, fromBoss.String, ws.String); err != nil {
					return err
				}
			}
		}
		if fate == "report" {
			if _, err := tx.Exec(`INSERT INTO bot_helpers(bot_id,helper_id,created_at) VALUES(?,?,?)`, to, from, now()); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`UPDATE principals SET org_id=NULL WHERE id=?`, from); err != nil {
			return err
		}

		// --- the organisation follows the new head of the tree ---
		team, err := s.teamOfTx(tx, to)
		if err != nil {
			return err
		}
		for _, x := range team {
			if _, err := tx.Exec(`UPDATE principals SET org_id=? WHERE id=?`, nullStr(fromOrg), x); err != nil {
				return err
			}
		}

		// --- the workspace: to takes it over (one workspace per bot) ---
		switch {
		case fromWS.String != "" && toWS.String == "":
			if _, err := tx.Exec(`UPDATE groups SET work_of=?,name=? WHERE id=?`, to, workspaceName(toName), fromWS.String); err != nil {
				return err
			}
			toWS = fromWS
		case fromWS.String != "" && toWS.String != "" && fromWS.String != toWS.String:
			// to already has one: keep the open work, then the old workspace goes.
			n, err := s.moveOpenTasks(tx, after, fromWS.String, toWS.String, from, to, c.a.ID)
			if err != nil {
				return err
			}
			out.reassigned += n
			if err := s.dissolve(tx, after, fromWS.String); err != nil {
				return err
			}
		}
		wsID := toWS.String
		if wsID == "" {
			// No workspace at all: the position moved but there is nowhere to hand over to helpers.
			return s.replaceFinish(tx, after, c, from, to, fromName, toName, fate, joinGroups, moveSchedules, fromHelpers, &out, "")
		}
		// to joins the workspace as its lead; the grants that point at from now point at to.
		if _, err := s.addMemberBy(tx, after, wsID, to, "member", ""); err != nil {
			return err
		}
		tx.Exec(`UPDATE grants SET user_id=? WHERE group_id=? AND user_id=?`, to, wsID, from)
		tx.Exec(`UPDATE grants SET agent_id=? WHERE group_id=? AND agent_id=?`, to, wsID, from)
		// to commands each of its new reports there and their deliveries wake it, as a bot always did.
		reports := append([]string{}, fromHelpers...)
		if fate == "report" {
			reports = append(reports, from)
		}
		for _, h := range reports {
			for _, g := range [][2]string{{h, to}, {to, h}} {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO grants(agent_id,user_id,group_id,created_at) VALUES(?,?,?,?)`, g[0], g[1], wsID, now()); err != nil {
					return err
				}
			}
		}
		if fate == "report" {
			if _, err := s.addMemberBy(tx, after, wsID, from, "member", ""); err != nil {
				return err
			}
		} else {
			tx.Exec(`DELETE FROM grants WHERE group_id=? AND (agent_id=? OR user_id=?)`, wsID, from, from)
			// Hand over from's open work before it leaves: removeMember would unassign it instead.
			n, err := s.handOverTasks(tx, after, wsID, from, to, c.a.ID, s.t("负责人由 %s 改成 %s", fromName, toName))
			if err != nil {
				return err
			}
			out.reassigned += n
			if err := s.removeMember(tx, after, wsID, from, ""); err != nil {
				return err
			}
		}
		return s.replaceFinish(tx, after, c, from, to, fromName, toName, fate, joinGroups, moveSchedules, fromHelpers, &out, wsID)
	})
	if err != nil {
		return nil, err
	}
	return out.obj(), nil
}

func (o replaceOut) obj() obj {
	if o.joinedGroups == nil {
		o.joinedGroups = []string{}
	}
	return obj{"from": o.From, "to": o.To, "joinedGroups": o.joinedGroups, "reassignedTasks": o.reassigned, "movedSchedules": o.movedSchedules}
}

// replaceFinish does the rest of the replacement once the position and the workspace are settled:
// open tasks handed to to, schedules moved, the one-time handoff notes, and the notice in the
// groups the people work in. wsID "" = no workspace (nothing to notify there).
func (s *Server) replaceFinish(tx *sql.Tx, after *[]func(), c *ctx, from, to, fromName, toName, fate string, joinGroups, moveSchedules bool,
	fromHelpers []string, out *replaceOut, wsID string) error {
	// --- to joins from's ordinary groups, and takes over from's open tasks there ---
	var joined []string
	if joinGroups {
		groups, err := scanStrings(tx.Query(`SELECT g.id FROM members m JOIN groups g ON g.id=m.group_id WHERE m.principal_id=? AND COALESCE(g.work_of,'')='' AND g.kind='group'`, from))
		if err != nil {
			return err
		}
		for _, gid := range groups {
			if _, err := s.addMemberBy(tx, after, gid, to, "member", fromName); err != nil {
				return err
			}
			joined = append(joined, gid)
		}
	}
	out.joinedGroups = joined
	// Open tasks assigned to from follow to into the groups to just joined (the workspace's own
	// work was handed over above, or by moveOpenTasks when to already had a workspace).
	for _, gid := range joined {
		n, err := s.handOverTasks(tx, after, gid, from, to, c.a.ID, s.t("负责人由 %s 改成 %s", fromName, toName))
		if err != nil {
			return err
		}
		out.reassigned += n
	}
	// --- from's schedules go to to, where to is in the group too ---
	if moveSchedules {
		gids := append([]string{}, joined...)
		if wsID != "" {
			gids = append(gids, wsID)
		}
		for _, gid := range gids {
			res, err := tx.Exec(`UPDATE agent_schedules SET agent_id=? WHERE agent_id=? AND group_id=?`, to, from, gid)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				out.movedSchedules += int(n)
			}
		}
	}
	// --- one-time notes for each one's next run ---
	if _, err := tx.Exec(`UPDATE principals SET handoff_note=? WHERE id=?`, s.handoffNote(fate, fromName, toName, len(fromHelpers)), from); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE principals SET handoff_note=? WHERE id=?`, s.handoffNoteLead(fromName, len(fromHelpers)), to); err != nil {
		return err
	}
	// --- tell the people who work there (a system message wakes nobody; orgBlock carries the rest) ---
	notice := s.t("组织变动：@%s 接替 @%s 担任负责人，以后向 @%s 汇报、找 @%s 拍板。", toName, fromName, toName, toName)
	if wsID != "" {
		if err := s.systemMessage(tx, after, wsID, notice); err != nil {
			return err
		}
	}
	for _, gid := range joined {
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

// countInt runs a COUNT query inside tx.
func countInt(tx *sql.Tx, q string, args ...any) (int, error) {
	var n int
	err := tx.QueryRow(q, args...).Scan(&n)
	return n, err
}

// teamOfTx is teamOf inside a transaction (only helpers that still exist).
func (s *Server) teamOfTx(tx *sql.Tx, agent string) ([]string, error) {
	out, seen := []string{agent}, map[string]bool{agent: true}
	for i := 0; i < len(out) && len(out) < 50; i++ {
		ids, err := scanStrings(tx.Query(`SELECT h.helper_id FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL`, out[i]))
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// handOverTasks reassigns gid's unfinished tasks assigned to from to to, logging and emitting each.
func (s *Server) handOverTasks(tx *sql.Tx, after *[]func(), gid, from, to, actor, why string) (int, error) {
	ids, err := scanStrings(tx.Query(`SELECT id FROM tasks WHERE group_id=? AND assignee_id=? AND status<>'done'`, gid, from))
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

// moveOpenTasks moves the workspace's unfinished tasks to another workspace (the one to keep): the
// task rows and their history change group, and any task from/to was assigned to goes to to.
func (s *Server) moveOpenTasks(tx *sql.Tx, after *[]func(), fromGid, toGid, from, to, actor string) (int, error) {
	ids, err := scanStrings(tx.Query(`SELECT id FROM tasks WHERE group_id=? AND status<>'done'`, fromGid))
	if err != nil {
		return 0, err
	}
	// Source messages stay in the old workspace: drop the links, the tasks themselves are kept.
	if _, err := tx.Exec(`UPDATE tasks SET source_seq=NULL WHERE group_id=? AND source_seq IS NOT NULL`, fromGid); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		var assignee sql.NullString
		tx.QueryRow(`SELECT assignee_id FROM tasks WHERE id=?`, id).Scan(&assignee)
		if _, err := tx.Exec(`UPDATE tasks SET group_id=? WHERE id=?`, toGid, id); err != nil {
			return n, err
		}
		if _, err := tx.Exec(`UPDATE task_events SET group_id=? WHERE task_id=?`, toGid, id); err != nil {
			return n, err
		}
		if assignee.String == from {
			if _, err := tx.Exec(`UPDATE tasks SET assignee_id=?,updated_at=?,updated_by=? WHERE id=?`, to, now(), actor, id); err != nil {
				return n, err
			}
			if _, err := tx.Exec(`UPDATE task_events SET assignee_id=? WHERE task_id=? AND assignee_id=?`, to, id, from); err != nil {
				return n, err
			}
			// The move is logged as any other change of the task.
			if t, err := s.loadTask(tx, id); err != nil {
				return n, err
			} else if err := logTaskEvent(tx, t, actor, "assigned", s.t("负责人由 %s 改成 %s", s.principalName(s.db.R, toGid, from), s.principalName(s.db.R, toGid, to))); err != nil {
				return n, err
			}
			n++
		}
		// The new group's people hear about the moved task.
		if t, err := s.loadTask(tx, id); err != nil {
			return n, err
		} else if err := s.emitTask(tx, after, t, false); err != nil {
			return n, err
		}
	}
	return n, nil
}

// dissolveIfEmpty removes a boss's workspace once it has no helper left (same rule as setHelpers).
func (s *Server) dissolveIfEmpty(tx *sql.Tx, after *[]func(), bot, ws string) error {
	n, err := countInt(tx, `SELECT COUNT(*) FROM bot_helpers h JOIN principals p ON p.id=h.helper_id WHERE h.bot_id=? AND p.deleted_at IS NULL`, bot)
	if err != nil {
		return err
	}
	if n == 0 {
		return s.dissolve(tx, after, ws)
	}
	return nil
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
