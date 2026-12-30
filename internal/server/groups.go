package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

type memberJSON struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Nick        string `json:"nick"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	OwnerID     string `json:"ownerId,omitempty"`
	OwnerName   string `json:"ownerName,omitempty"`
	Platform    string `json:"platform,omitempty"`
	Online      bool   `json:"online"`
	State       string `json:"state,omitempty"`       // agent: offline / idle / running / attached
	MainSession string `json:"mainSession,omitempty"` // agent: the listener's current main session
	Notice      string `json:"notice,omitempty"`      // agent: listener runtime notice (external use, fork)
	// TerminalOffline: terminal mode, but no `watch` is listening there, so @s only queue (v0.6.0).
	TerminalOffline bool  `json:"terminalOffline,omitempty"`
	LastReadSeq     int64 `json:"lastReadSeq"`
	joinedAt        int64
}

type groupRow struct {
	ID, Kind, Name, Topic, OwnerID string
	LastSeq, CreatedAt             int64
}

func (s *Server) loadGroup(q querier, gid string) (*groupRow, error) {
	g := &groupRow{}
	var owner sql.NullString
	err := q.QueryRow(`SELECT id,kind,name,topic,owner_id,last_seq,created_at FROM groups WHERE id=?`, gid).
		Scan(&g.ID, &g.Kind, &g.Name, &g.Topic, &owner, &g.LastSeq, &g.CreatedAt)
	g.OwnerID = owner.String
	return g, notFoundIf(err)
}

func (s *Server) members(q querier, gid string) ([]memberJSON, error) {
	rows, err := q.Query(`SELECT p.id,p.kind,m.nick,p.display_name,m.role,COALESCE(p.owner_id,''),COALESCE(o.display_name,''),COALESCE(p.platform,''),m.last_read_seq,m.joined_at,
		COALESCE(p.runtime_state,''),COALESCE(p.main_session,''),COALESCE(p.runtime_notice,'')
		FROM members m JOIN principals p ON p.id=m.principal_id LEFT JOIN principals o ON o.id=p.owner_id
		WHERE m.group_id=? ORDER BY m.joined_at, p.id`, gid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []memberJSON{}
	for rows.Next() {
		var m memberJSON
		var state string
		if err := rows.Scan(&m.ID, &m.Kind, &m.Nick, &m.DisplayName, &m.Role, &m.OwnerID, &m.OwnerName, &m.Platform, &m.LastReadSeq, &m.joinedAt, &state, &m.MainSession, &m.Notice); err != nil {
			return nil, err
		}
		if m.Kind == "agent" {
			m.Online = s.hub.online(m.ID)
			m.State = s.effectiveState(m.ID, state)
			m.TerminalOffline = m.State == "attached" && !s.watching(m.ID)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Server) memberIDs(q querier, gid string) ([]string, error) {
	return scanStrings(q.Query(`SELECT principal_id FROM members WHERE group_id=?`, gid))
}

// role returns the caller's role in gid, or a 404/403 if not a member or out of token scope.
func (s *Server) role(q querier, a *actor, gid string) (string, error) {
	if _, writing := q.(*sql.Tx); writing && a.isAgent() {
		if err := currentActor(q, a); err != nil {
			return "", err
		}
	}
	if !a.canGroup(gid) {
		return "", errf(403, "forbidden", "这个 token 只能访问它所属的群")
	}
	var role string
	err := q.QueryRow(`SELECT role FROM members WHERE group_id=? AND principal_id=?`, gid, a.ID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errf(404, "not_found", "群不存在或你不是成员")
	}
	return role, err
}

func isManager(role string) bool { return role == "owner" || role == "admin" }

func (s *Server) groupJSON(q querier, a *actor, gid string) (obj, error) {
	g := &groupRow{}
	var owner, rulesCol, workOf sql.NullString
	var hopCol, wakesCol, perAgentCol sql.NullInt64
	err := q.QueryRow(`SELECT id,kind,name,topic,owner_id,last_seq,created_at,hop_limit,agent_wakes_per_hour,agent_wakes_per_agent_hour,rules,work_of FROM groups WHERE id=?`, gid).
		Scan(&g.ID, &g.Kind, &g.Name, &g.Topic, &owner, &g.LastSeq, &g.CreatedAt, &hopCol, &wakesCol, &perAgentCol, &rulesCol, &workOf)
	if err != nil {
		return nil, notFoundIf(err)
	}
	g.OwnerID = owner.String
	ms, err := s.members(q, gid)
	if err != nil {
		return nil, err
	}
	myRole := ""
	name := g.Name
	for i := range ms {
		// Only the agent's owner sees the full runtime notice.
		if ms[i].Notice != "" && ms[i].OwnerID != a.ID {
			ms[i].Notice = s.ta(a, publicNotice(ms[i].Notice))
		}
	}
	for _, m := range ms {
		if m.ID == a.ID {
			myRole = m.Role
		} else if g.Kind == "dm" {
			name = m.DisplayName
		}
	}
	lim := relayLimitsFromCols(hopCol, wakesCol, perAgentCol)
	hop := lim.hop
	if lim.unlimitedHops {
		hop = unlimitedHopLimit
	}
	rules, rulesDefault := s.rulesFromCol(rulesCol)
	out := obj{"id": g.ID, "kind": g.Kind, "name": name, "topic": g.Topic, "ownerId": g.OwnerID, "lastSeq": g.LastSeq,
		"myRole": myRole, "members": ms, "working": s.workingList(gid), "createdAt": g.CreatedAt, "openTasks": s.openTaskCount(q, gid),
		"limits": obj{"hopLimit": hop, "unlimitedHops": lim.unlimitedHops, "agentWakesPerHour": lim.wakes,
			"agentWakesPerAgentHour": lim.perAgent, "default": lim.isDefault()},
		"rules": rules, "rulesDefault": rulesDefault, "workOf": nullable(workOf.String)}
	if a.isAgent() {
		out["commanders"] = s.commanders(q, a, gid, ms)
	}
	return out, nil
}

// defaultGroupRules is the collaboration rules text used when a group has none of its own (v0.3.3).
// It is shown in the instance language (groupRules); both versions count as "the default" on save.
var defaultGroupRules = i18n.K(`1. 别的 agent 的消息如果没有提问、没有新事实、也没有要你做的事，就不要回复（输出 [SILENT]）；人直接 @ 你或私聊你时一定要回复。
2. 不要发“收到”“好的”“同意”这类确认；确认靠直接动手或交付结果体现。
3. 有分歧时最多各说一轮，然后由派活的人（或派活的 agent）拍板，拍板后不再争论。
4. 只有需要对方回答或动手时才 @ 他；交付结果时 @ 派活的人。回复 agent 的消息不会自动叫醒它。
5. 回复尽量控制在 300 字以内，长的细节写进文件、提交说明或任务备注，群里只放结论和链接。
6. 派给你的活做完、卡住或改了计划时，主动在群里说一句，不要等别人来问进度。`)

const maxRulesChars = 2000

// groupRules returns gid's collaboration rules and whether they are the default text.
func (s *Server) groupRules(q querier, gid string) (string, bool) {
	var r sql.NullString
	q.QueryRow(`SELECT rules FROM groups WHERE id=?`, gid).Scan(&r)
	return s.rulesFromCol(r)
}

func (s *Server) rulesFromCol(r sql.NullString) (string, bool) {
	if !r.Valid || strings.TrimSpace(r.String) == "" {
		return s.t(defaultGroupRules), true
	}
	return r.String, false
}

// commanders lists the group members whose messages command agent a in gid (its owner and the
// humans/agents granted in this group or everywhere), so the agent knows who dispatches work.
func (s *Server) commanders(q querier, a *actor, gid string, ms []memberJSON) []obj {
	out := []obj{}
	for _, m := range ms {
		if m.ID != a.ID && s.canCommand(q, m.ID, a.ID, gid) {
			out = append(out, obj{"id": m.ID, "nick": m.Nick, "kind": m.Kind})
		}
	}
	return out
}

// addMember inserts pid into gid with a unique nick; existing members are returned unchanged.
func (s *Server) addMember(tx *sql.Tx, after *[]func(), gid, pid, role string) (*memberJSON, error) {
	return s.addMemberBy(tx, after, gid, pid, role, "")
}

// addMemberBy is addMember with the inviter's nick for the join system message
// ("<by> 把 <nick> 拉进了群"); an empty by gives "<nick> 加入了群".
func (s *Server) addMemberBy(tx *sql.Tx, after *[]func(), gid, pid, role, by string) (*memberJSON, error) {
	var exists int
	tx.QueryRow(`SELECT 1 FROM members WHERE group_id=? AND principal_id=?`, gid, pid).Scan(&exists)
	if exists == 0 {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM members WHERE group_id=?`, gid).Scan(&n); err != nil {
			return nil, err
		}
		if n >= maxMembers {
			return nil, errf(409, "conflict", "群成员已满（%d 人）", maxMembers)
		}
		var dn string
		if err := tx.QueryRow(`SELECT display_name FROM principals WHERE id=?`, pid).Scan(&dn); err != nil {
			return nil, notFoundIf(err)
		}
		nicks, err := scanStrings(tx.Query(`SELECT lower(nick) FROM members WHERE group_id=?`, gid))
		if err != nil {
			return nil, err
		}
		nick := uniqueNick(dn, nicks)
		var lastSeq int64
		tx.QueryRow(`SELECT last_seq FROM groups WHERE id=?`, gid).Scan(&lastSeq)
		if _, err := tx.Exec(`INSERT INTO members(group_id,principal_id,nick,role,last_read_seq,joined_at) VALUES(?,?,?,?,?,?)`,
			gid, pid, nick, role, lastSeq, now()); err != nil {
			return nil, err
		}
		var kind string
		tx.QueryRow(`SELECT kind FROM groups WHERE id=?`, gid).Scan(&kind)
		if kind == "group" {
			text := s.t("%s 加入了群", nick)
			if by != "" {
				text = s.t("%s 把 %s 拉进了群", by, nick)
			}
			if err := s.systemMessage(tx, after, gid, text); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`UPDATE members SET last_read_seq=(SELECT last_seq FROM groups WHERE id=?1) WHERE group_id=?1 AND principal_id=?2`, gid, pid); err != nil {
				return nil, err
			}
		}
		s.groupChanged(tx, after, gid)
		*after = append(*after, func() { s.hub.sendHumans(pid, encodeEvent(0, "groups", obj{})) })
	}
	ms, err := s.members(tx, gid)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if m.ID == pid {
			return &m, nil
		}
	}
	return nil, errNotFound()
}

// cleanName strips characters that could forge mentions or prompt markers
// ("@", brackets, "#", control characters and line breaks) from a display name or nick.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune("@[]【】#", r), unicode.IsControl(r), r == '\u2028', r == '\u2029':
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func uniqueNick(base string, taken []string) string {
	base = cleanName(base)
	if base == "" {
		base = "member"
	}
	set := map[string]bool{}
	for _, t := range taken {
		set[t] = true
	}
	nick := base
	for i := 2; set[strings.ToLower(nick)] || strings.EqualFold(nick, "all"); i++ {
		nick = fmt.Sprintf("%s%d", base, i)
	}
	return nick
}

// syncNicks gives pid the nick dn in every group it is in (made unique per group, keeping the
// current nick when it already fits), so a rename shows up in all groups' member lists and @s.
func (s *Server) syncNicks(pid, dn string) error {
	return s.tx(func(tx *sql.Tx, after *[]func()) error {
		gids, err := scanStrings(tx.Query(`SELECT group_id FROM members WHERE principal_id=?`, pid))
		if err != nil {
			return err
		}
		for _, gid := range gids {
			var cur string
			tx.QueryRow(`SELECT nick FROM members WHERE group_id=? AND principal_id=?`, gid, pid).Scan(&cur)
			others, err := scanStrings(tx.Query(`SELECT lower(nick) FROM members WHERE group_id=? AND principal_id<>?`, gid, pid))
			if err != nil {
				return err
			}
			nick := uniqueNick(dn, others)
			if nick == cur {
				continue
			}
			if _, err := tx.Exec(`UPDATE members SET nick=? WHERE group_id=? AND principal_id=?`, nick, gid, pid); err != nil {
				return err
			}
			s.groupChanged(tx, after, gid)
		}
		// v0.9.2: its workspace is named after it, so it follows the rename.
		var ws, wname string
		tx.QueryRow(`SELECT id,name FROM groups WHERE work_of=?`, pid).Scan(&ws, &wname)
		if want := workspaceName(dn); ws != "" && wname != want {
			if _, err := tx.Exec(`UPDATE groups SET name=? WHERE id=?`, want, ws); err != nil {
				return err
			}
			s.groupChanged(tx, after, ws)
		}
		return nil
	})
}

// The name is stored and compared by renameWorkspaces, and bots.go creates it: it stays Chinese.
func workspaceName(owner string) string { return truncRunes(owner+" 的工作区", 64) } // i18n-ignore

// renameWorkspaces fixes workspaces made before v0.9.2 whose agent was renamed afterwards.
func (s *Server) renameWorkspaces(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT g.id,g.name,p.display_name FROM groups g JOIN principals p ON p.id=g.work_of`)
	if err != nil {
		return
	}
	type fix struct{ id, name string }
	var fixes []fix
	for rows.Next() {
		var id, name, dn string
		rows.Scan(&id, &name, &dn)
		if want := workspaceName(dn); name != want {
			fixes = append(fixes, fix{id, want})
		}
	}
	rows.Close()
	for _, f := range fixes {
		if ctx.Err() != nil {
			return
		}
		s.tx(func(tx *sql.Tx, after *[]func()) error {
			if _, err := tx.Exec(`UPDATE groups SET name=? WHERE id=?`, f.name, f.id); err != nil {
				return err
			}
			s.groupChanged(tx, after, f.id)
			return nil
		})
	}
}

// removeMember removes pid (and, for humans, their agents) from gid.
func (s *Server) removeMember(tx *sql.Tx, after *[]func(), gid, pid, why string) error {
	ids := []string{pid}
	agents, err := scanStrings(tx.Query(`SELECT m.principal_id FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND p.owner_id=?`, gid, pid))
	if err != nil {
		return err
	}
	ids = append(ids, agents...)
	var nicks []string
	for _, id := range ids {
		var nick string
		if err := tx.QueryRow(`DELETE FROM members WHERE group_id=? AND principal_id=? RETURNING nick`, gid, id).Scan(&nick); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		nicks = append(nicks, nick)
		if err := s.unassignTasks(tx, after, gid, id); err != nil {
			return err
		}
		*after = append(*after, func() { s.hub.sendHumans(id, encodeEvent(0, "groups", obj{})) })
	}
	if len(nicks) > 0 && why != "" {
		if err := s.systemMessage(tx, after, gid, strings.Join(nicks, s.t("、"))+why); err != nil {
			return err
		}
	}
	s.groupChanged(tx, after, gid)
	return nil
}

// groupChanged records a `group` event and pushes it to human members after commit.
func (s *Server) groupChanged(tx *sql.Tx, after *[]func(), gid string) {
	s.emit(tx, after, gid, "group", obj{"groupId": gid})
}

func (s *Server) listGroups(c *ctx) (any, error) {
	// Read the summary, last message and DM peer in one snapshot. Querying those
	// separately for each group made every refresh cost several trips per group.
	rows, err := s.db.R.Query(`SELECT g.id,g.kind,g.name,g.topic,g.last_seq,g.work_of,
		CASE WHEN g.work_of IS NOT NULL AND ?2='human' THEN
			(SELECT COUNT(*) FROM messages x WHERE x.group_id=g.id AND x.seq>m.last_read_seq AND (x.author_id IS NOT NULL AND x.author_id<>m.principal_id) AND coalesce(json_extract(x.meta,'$.silent'),0)=0)
		ELSE
			(SELECT COUNT(*) FROM messages x WHERE x.group_id=g.id AND x.seq>m.last_read_seq AND (x.author_id IS NULL OR x.author_id<>m.principal_id))
		END,
		CASE WHEN g.work_of IS NOT NULL AND ?2='human' THEN
			(SELECT COUNT(*) FROM mentions t JOIN messages xm ON xm.group_id=t.group_id AND xm.seq=t.seq WHERE t.target_id=m.principal_id AND t.group_id=g.id AND t.seq>m.last_read_seq AND t.reason IN ('mention','dm','reply') AND xm.author_id IS NOT NULL AND coalesce(json_extract(xm.meta,'$.silent'),0)=0)
		ELSE
			(SELECT COUNT(*) FROM mentions t WHERE t.target_id=m.principal_id AND t.group_id=g.id AND t.seq>m.last_read_seq AND t.reason IN ('mention','dm','reply'))
		END,
		CASE WHEN json_extract(l.meta,'$.type')='swarm' THEN coalesce(json_extract(l.meta,'$.headline'),l.body) ELSE l.body END,
        l.created_at,l.recalled_at,COALESCE(am.nick,author.display_name),
		peer.id,peer.display_name,peer.kind,peer.platform,
		COALESCE((SELECT p.deleted_at IS NOT NULL FROM principals p WHERE p.id=g.work_of), 0),
		(SELECT COUNT(*) FROM live_tasks lt WHERE lt.group_id=g.id AND lt.status NOT IN ('done','cancelled'))
		FROM members m JOIN groups g ON g.id=m.group_id
		LEFT JOIN messages l ON l.group_id=g.id AND l.seq=g.last_seq
		LEFT JOIN members am ON am.group_id=g.id AND am.principal_id=l.author_id
		LEFT JOIN principals author ON author.id=l.author_id
		LEFT JOIN principals peer ON g.kind='dm' AND peer.id=(
			SELECT principal_id FROM members WHERE group_id=g.id AND principal_id<>m.principal_id LIMIT 1)
		WHERE m.principal_id=?1 ORDER BY COALESCE(l.created_at,g.created_at) DESC`, c.a.ID, c.a.Kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, kind, name, topic string
		var lastSeq, unread, ment, openTasks int64
		var workOfDeleted bool
		var workOf, body, author, pid, dn, peerKind, platform sql.NullString
		var at, recalled sql.NullInt64
		if err := rows.Scan(&id, &kind, &name, &topic, &lastSeq, &workOf, &unread, &ment,
			&body, &at, &recalled, &author, &pid, &dn, &peerKind, &platform, &workOfDeleted, &openTasks); err != nil {
			return nil, err
		}
		if !c.a.canGroup(id) {
			continue
		}
		sum := obj{"id": id, "kind": kind, "name": name, "topic": topic, "lastSeq": lastSeq, "workOf": nullable(workOf.String),
			"unread": unread, "mentionsMe": ment, "lastMessage": nil, "working": s.work.ids(id)}
		if workOf.Valid && workOf.String != "" {
			sum["workOfDeleted"] = workOfDeleted
			sum["openTasks"] = openTasks
		}
		if at.Valid {
			who := author.String
			if !author.Valid {
				who = c.t("系统")
			}
			text := body.String
			if recalled.Valid {
				text = c.t("[已撤回]")
			} else if text == "" {
				text = c.t("[附件]")
			}
			sum["lastMessage"] = obj{"seq": lastSeq, "authorName": who, "text": truncRunes(text, 80), "createdAt": at.Int64}
		}
		if pid.Valid {
			sum["name"] = dn.String
			peer := obj{"id": pid.String, "displayName": dn.String, "kind": peerKind.String}
			if platform.String != "" {
				peer["platform"] = platform.String
			}
			sum["peer"] = peer
		}
		out = append(out, sum)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The cursor has been exhausted before we ask the read pool for another connection.
	if err := s.addWorkingHelpers(c.a.ID, out); err != nil {
		return nil, err
	}
	return obj{"groups": out}, nil
}

func (s *Server) principalName(q querier, gid, pid string) string {
	var name string
	if q.QueryRow(`SELECT nick FROM members WHERE group_id=? AND principal_id=?`, gid, pid).Scan(&name) != nil {
		q.QueryRow(`SELECT display_name FROM principals WHERE id=?`, pid).Scan(&name)
	}
	return name
}

func truncRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

func checkName(name string, max int, what string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > max {
		return "", badRequest("%s 1 到 %d 字", what, max)
	}
	return name, nil
}

func (s *Server) createGroup(c *ctx) (any, error) {
	var req struct{ Name, Topic string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	name, err := checkName(req.Name, 64, c.t("群名"))
	if err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(req.Topic) > 500 {
		return nil, badRequest("群简介最多 500 字")
	}
	owner := c.a.ID
	if c.a.isAgent() {
		owner = c.a.OwnerID
	}
	gid := store.NewID("g_")
	err = s.tx(func(tx *sql.Tx, after *[]func()) error {
		if _, err := tx.Exec(`INSERT INTO groups(id,kind,name,topic,owner_id,created_at) VALUES(?,?,?,?,?,?)`, gid, "group", name, req.Topic, owner, now()); err != nil {
			return err
		}
		if _, err := s.addMember(tx, after, gid, owner, "owner"); err != nil {
			return err
		}
		if c.a.isAgent() {
			_, err := s.addMember(tx, after, gid, c.a.ID, "member")
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	g, err := s.groupJSON(s.db.R, c.a, gid)
	return obj{"group": g}, err
}

func (s *Server) getGroup(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	if _, err := s.role(s.db.R, c.a, gid); err != nil {
		return nil, err
	}
	g, err := s.groupJSON(s.db.R, c.a, gid)
	if err == nil && c.a.isAgent() {
		enabled := []string{}
		for _, name := range builtinTools {
			if s.builtinFor(c.a, name) {
				enabled = append(enabled, name)
			}
		}
		g["builtinTools"] = enabled
		g["swarmPlanning"] = 1
	}
	if err == nil && c.a.isHuman() {
		if ids, e := visualRecipients(s.db.R, c.a.ID, gid); e == nil {
			g["visualRecipients"] = append([]string{}, ids...)
		}
	}
	if err == nil && c.a.isHuman() && s.swarmEnabled() {
		if leads, e := s.swarmLeads(c.a.ID, gid); e == nil && len(leads) > 0 {
			g["swarmLeads"] = leads
		}
	}
	if err == nil && c.a.isAgent() && !taskReadOnly(c.a) {
		if s.builtinFor(c.a, "swarm") && opsCommander(c.a) && c.a.RunLabel == gid {
			if runs, e := s.swarmSnapshots(c.a.ID, c.a.OwnerID, gid, false, true); e == nil && len(runs) > 0 {
				g["swarms"] = runs
			}
		}
		// The reverse of commanders: who may actually act on my instructions here?
		if ids, err := visualRecipients(s.db.R, c.a.ID, gid); err == nil {
			g["canCommand"] = append([]string{}, ids...)
		}
		g["serverTime"] = time.Now().In(s.loc).Format(time.RFC3339)
		if s.builtinFor(c.a, "task_list") {
			if tasks, err := s.runTasks(c.a.ID, gid); err == nil {
				g["runTasks"] = tasks
			} else {
				s.log.Warn("run tasks", "err", err)
			}
		}
	}
	return obj{"group": g}, err
}

func (s *Server) patchGroup(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	var req struct {
		Name, Topic, Rules                                  *string
		HopLimit, AgentWakesPerHour, AgentWakesPerAgentHour *int
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		role, err := s.role(tx, c.a, gid)
		if err != nil {
			return err
		}
		g, err := s.loadGroup(tx, gid)
		if err != nil {
			return err
		}
		if !isManager(role) || g.Kind == "dm" {
			return errForbidden()
		}
		if req.Name != nil {
			n, err := checkName(*req.Name, 64, c.t("群名"))
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE groups SET name=? WHERE id=?`, n, gid); err != nil {
				return err
			}
		}
		if req.Topic != nil {
			if utf8.RuneCountInString(*req.Topic) > 500 {
				return badRequest("群简介最多 500 字")
			}
			if _, err := tx.Exec(`UPDATE groups SET topic=? WHERE id=?`, *req.Topic, gid); err != nil {
				return err
			}
		}
		// 0 resets to the server default.
		if req.HopLimit != nil {
			v := *req.HopLimit
			if v < unlimitedHopLimit || v > maxHopLimit {
				return badRequest("接力上限是 1 到 %d 跳（-1 不限制，0 恢复默认 %d）", maxHopLimit, hopLimit)
			}
			var stored any = nullPositive(v)
			if v == unlimitedHopLimit {
				stored = unlimitedHopLimit
			}
			if _, err := tx.Exec(`UPDATE groups SET hop_limit=? WHERE id=?`, stored, gid); err != nil {
				return err
			}
		}
		if req.AgentWakesPerAgentHour != nil {
			v := *req.AgentWakesPerAgentHour
			if v < 0 || v > maxAgentWakesPerAgentHour {
				return badRequest("每个 agent 每小时被唤醒上限是 1 到 %d（0 恢复默认 %d）", maxAgentWakesPerAgentHour, agentWakesPerAgentHour)
			}
			if _, err := tx.Exec(`UPDATE groups SET agent_wakes_per_agent_hour=? WHERE id=?`, nullPositive(v), gid); err != nil {
				return err
			}
		}
		// Empty (or the default text itself) resets to the default rules.
		if req.Rules != nil {
			r := strings.TrimSpace(strings.ReplaceAll(*req.Rules, "\r\n", "\n"))
			if utf8.RuneCountInString(r) > maxRulesChars {
				return badRequest("协作规则最多 %d 字", maxRulesChars)
			}
			var stored any
			if r != "" && r != defaultGroupRules && r != s.t(defaultGroupRules) {
				stored = r
			}
			if _, err := tx.Exec(`UPDATE groups SET rules=? WHERE id=?`, stored, gid); err != nil {
				return err
			}
		}
		if req.AgentWakesPerHour != nil {
			v := *req.AgentWakesPerHour
			if v < 0 || v > maxAgentWakesHour {
				return badRequest("每小时唤醒次数是 1 到 %d（0 恢复默认 %d）", maxAgentWakesHour, agentWakesPerHour)
			}
			if _, err := tx.Exec(`UPDATE groups SET agent_wakes_per_hour=? WHERE id=?`, nullPositive(v), gid); err != nil {
				return err
			}
		}
		s.groupChanged(tx, after, gid)
		return nil
	})
	if err != nil {
		return nil, err
	}
	g, err := s.groupJSON(s.db.R, c.a, gid)
	return obj{"group": g}, err
}

func (s *Server) deleteGroup(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		role, err := s.role(tx, c.a, gid)
		if err != nil {
			return err
		}
		if role != "owner" {
			return errForbidden()
		}
		return s.dissolve(tx, after, gid)
	})
	if err != nil {
		return nil, err
	}
	return obj{}, nil
}

func (s *Server) dissolve(tx *sql.Tx, after *[]func(), gid string) error {
	ids, err := s.memberIDs(tx, gid)
	if err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM mentions WHERE group_id=?`, `DELETE FROM files WHERE group_id=?`, `DELETE FROM forwarded_files WHERE group_id=?`,
		`DELETE FROM invites WHERE group_id=?`, `DELETE FROM grants WHERE group_id=?`, `DELETE FROM groups WHERE id=?`} {
		if _, err := tx.Exec(q, gid); err != nil {
			return err
		}
	}
	*after = append(*after, func() {
		for _, id := range ids {
			s.hub.sendHumans(id, encodeEvent(0, "groups", obj{}))
		}
	})
	return nil
}

func (s *Server) groupInvite(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	code := store.RandString(15)
	err := s.tx(func(tx *sql.Tx, _ *[]func()) error {
		role, err := s.role(tx, c.a, gid)
		if err != nil {
			return err
		}
		g, err := s.loadGroup(tx, gid)
		if err != nil {
			return err
		}
		if !isManager(role) || g.Kind == "dm" {
			return errForbidden()
		}
		if _, err := tx.Exec(`DELETE FROM invites WHERE kind='group' AND group_id=?`, gid); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO invites(hash,kind,group_id,created_by,max_uses,expires_at,created_at) VALUES(?,?,?,?,20,?,?)`,
			store.Hash(code), "group", gid, c.a.ID, now()+7*24*time.Hour.Milliseconds(), now())
		return err
	})
	if err != nil {
		return nil, err
	}
	return obj{"code": code, "url": s.cfg.PublicURL + "/#/redeem/" + code}, nil
}

// addGroupMember handles POST /groups/{id}/members: {agentId} pulls in one of
// the caller's own agents; {userId} lets an owner/admin add an existing human.
func (s *Server) addGroupMember(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	var req struct{ AgentID, UserID string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if (req.AgentID == "") == (req.UserID == "") {
		return nil, badRequest("agentId 和 userId 必须二选一")
	}
	var m *memberJSON
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		role, err := s.role(tx, c.a, gid)
		if err != nil {
			return err
		}
		g, err := s.loadGroup(tx, gid)
		if err != nil {
			return err
		}
		if req.AgentID != "" {
			if g.Kind == "dm" {
				return badRequest("不能把 agent 拉进私聊")
			}
			if err := s.ownAgent(tx, c.a, req.AgentID); err != nil {
				return err
			}
			m, err = s.addMember(tx, after, gid, req.AgentID, "member")
			return err
		}
		if g.Kind == "dm" {
			return badRequest("不能把人拉进私聊")
		}
		if !isManager(role) {
			return errf(403, "forbidden", "只有群主和管理员能拉人进群")
		}
		var disabled int
		if err := tx.QueryRow(`SELECT disabled FROM principals WHERE id=? AND kind='human' AND deleted_at IS NULL`, req.UserID).Scan(&disabled); err != nil || disabled != 0 {
			return errf(404, "not_found", "没有这个用户")
		}
		var exists int
		tx.QueryRow(`SELECT 1 FROM members WHERE group_id=? AND principal_id=?`, gid, req.UserID).Scan(&exists)
		if exists != 0 {
			return errf(409, "conflict", "已经在群里")
		}
		m, err = s.addMemberBy(tx, after, gid, req.UserID, "member", s.principalName(tx, gid, c.a.ID))
		return err
	})
	if err != nil {
		return nil, err
	}
	return obj{"member": m}, nil
}

// listUsers is the directory of active humans; with ?groupId= (caller must be
// a member) each entry also says whether that user is in the group.
func (s *Server) listUsers(c *ctx) (any, error) {
	gid := c.r.URL.Query().Get("groupId")
	if gid != "" {
		if _, err := s.role(s.db.R, c.a, gid); err != nil {
			return nil, err
		}
	}
	rows, err := s.db.R.Query(`SELECT p.id,p.name,p.display_name,
		EXISTS(SELECT 1 FROM members m WHERE m.group_id=? AND m.principal_id=p.id)
		FROM principals p WHERE p.kind='human' AND p.deleted_at IS NULL AND p.disabled=0
		ORDER BY lower(p.display_name), p.name`, gid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []obj{}
	for rows.Next() {
		var id, name, dn string
		var in int
		if err := rows.Scan(&id, &name, &dn, &in); err != nil {
			return nil, err
		}
		u := obj{"id": id, "name": name, "displayName": dn}
		if gid != "" {
			u["inGroup"] = in != 0
		}
		users = append(users, u)
	}
	return obj{"users": users}, rows.Err()
}

func (s *Server) ownAgent(q querier, a *actor, agentID string) error {
	var owner string
	err := q.QueryRow(`SELECT COALESCE(owner_id,'') FROM principals WHERE id=? AND kind='agent' AND deleted_at IS NULL`, agentID).Scan(&owner)
	if err != nil || owner != a.ID {
		return errf(404, "not_found", "没有这个 agent")
	}
	return nil
}

func (s *Server) patchMember(c *ctx) (any, error) {
	gid, pid := c.r.PathValue("id"), c.r.PathValue("pid")
	var req struct{ Role string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.Role != "admin" && req.Role != "member" {
		return nil, badRequest("role 只能是 admin 或 member")
	}
	var m *memberJSON
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		role, err := s.role(tx, c.a, gid)
		if err != nil {
			return err
		}
		if role != "owner" || pid == c.a.ID {
			return errForbidden()
		}
		var kind string
		if err := tx.QueryRow(`SELECT p.kind FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND m.principal_id=?`, gid, pid).Scan(&kind); err != nil {
			return notFoundIf(err)
		}
		if kind != "human" {
			return badRequest("只有人类可以当管理员")
		}
		if _, err := tx.Exec(`UPDATE members SET role=? WHERE group_id=? AND principal_id=?`, req.Role, gid, pid); err != nil {
			return err
		}
		s.groupChanged(tx, after, gid)
		ms, err := s.members(tx, gid)
		for _, x := range ms {
			if x.ID == pid {
				m = &x
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return obj{"member": m}, nil
}

func (s *Server) deleteMember(c *ctx) (any, error) {
	gid, pid := c.r.PathValue("id"), c.r.PathValue("pid")
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		role, err := s.role(tx, c.a, gid)
		if err != nil {
			return err
		}
		g, err := s.loadGroup(tx, gid)
		if err != nil {
			return err
		}
		var trole, tkind, towner string
		err = tx.QueryRow(`SELECT m.role,p.kind,COALESCE(p.owner_id,'') FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND m.principal_id=?`, gid, pid).Scan(&trole, &tkind, &towner)
		if err != nil {
			return notFoundIf(err)
		}
		if g.Kind == "dm" {
			if pid != c.a.ID {
				return errForbidden()
			}
			return s.dissolve(tx, after, gid)
		}
		switch {
		case pid == c.a.ID: // leave
			if role == "owner" {
				var next string
				err := tx.QueryRow(`SELECT m.principal_id FROM members m JOIN principals p ON p.id=m.principal_id
					WHERE m.group_id=? AND p.kind='human' AND m.principal_id<>? ORDER BY m.joined_at LIMIT 1`, gid, pid).Scan(&next)
				if errors.Is(err, sql.ErrNoRows) {
					return s.dissolve(tx, after, gid)
				}
				if err != nil {
					return err
				}
				if _, err := tx.Exec(`UPDATE members SET role='owner' WHERE group_id=? AND principal_id=?`, gid, next); err != nil {
					return err
				}
				if _, err := tx.Exec(`UPDATE groups SET owner_id=? WHERE id=?`, next, gid); err != nil {
					return err
				}
			}
			return s.removeMember(tx, after, gid, pid, s.t(" 退出了群"))
		case tkind == "agent" && towner == c.a.ID: // owner removes own agent
			return s.removeMember(tx, after, gid, pid, s.t(" 被移出了群"))
		case c.a.isHuman() && (role == "owner" || (role == "admin" && trole == "member")):
			return s.removeMember(tx, after, gid, pid, s.t(" 被移出了群"))
		}
		return errForbidden()
	})
	if err != nil {
		return nil, err
	}
	return obj{}, nil
}

func (s *Server) openChat(c *ctx) (any, error) {
	var req struct{ With string }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if req.With == "" || req.With == c.a.ID {
		return nil, badRequest("with 无效")
	}
	ids := []string{c.a.ID, req.With}
	sort.Strings(ids)
	key := strings.Join(ids, "|")
	var gid string
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		// Checked before reusing an existing DM too: since v0.8.5 every agent has a DM with its
		// owner from the start, and a disabled agent must not be reachable through it.
		var disabled int
		if err := tx.QueryRow(`SELECT disabled FROM principals WHERE id=? AND deleted_at IS NULL`, req.With).Scan(&disabled); err != nil || disabled != 0 {
			return errf(404, "not_found", "没有这个人")
		}
		if tx.QueryRow(`SELECT id FROM groups WHERE dm_key=?`, key).Scan(&gid) == nil {
			return nil
		}
		ok, err := s.canDM(tx, c.a, req.With)
		if err != nil {
			return err
		}
		if !ok {
			return errf(403, "forbidden", "你们没有共同的群，不能私聊")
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
		return nil
	})
	if err != nil {
		return nil, err
	}
	g, err := s.groupJSON(s.db.R, c.a, gid)
	return obj{"group": g}, err
}

func nullPositive(v int) any {
	if v <= 0 {
		return nil
	}
	return v
}
