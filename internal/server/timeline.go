package server

// v1.1.0 timelines: per day, what happened to tasks (task_events), decisions and agent runs, for
// one group or across all of the caller's groups. The tasks page lays the lanes out by
// organisation (orgChart).

import (
	"database/sql"
	"sort"
	"strconv"
	"strings"
	"time"
)

var timelineDays = map[int]bool{3: true, 7: true, 14: true, 30: true}

const maxTimelineEvents = 3000

type tlEvent struct {
	At                                   int64
	Kind, GroupID, TaskID, Title, Detail string
	Actor, Lane, Status                  string
	Seq                                  int64
	Approx                               bool
}

// GET /timeline?days=3|7|14|30&groupId=
func (s *Server) getTimeline(c *ctx) (any, error) {
	v := c.r.URL.Query()
	days := 7
	if d := v.Get("days"); d != "" {
		n, err := strconv.Atoi(d)
		if err != nil || !timelineDays[n] {
			return nil, badRequest("days 只能是 3、7、14 或 30")
		}
		days = n
	}
	var gids []string
	if gid := strings.TrimSpace(v.Get("groupId")); gid != "" {
		if _, err := s.role(s.db.R, c.a, gid); err != nil {
			return nil, err
		}
		gids = []string{gid}
	} else if c.a.TokenKind == "run" {
		gids = []string{c.a.RunLabel}
	} else {
		ids, err := scanStrings(s.db.R.Query(`SELECT group_id FROM members WHERE principal_id=?`, c.a.ID))
		if err != nil {
			return nil, err
		}
		gids = ids
	}
	nowT := time.Now().In(s.loc)
	today := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, s.loc)
	starts := make([]int64, days)
	for i := range starts {
		starts[i] = today.AddDate(0, 0, i-days+1).UnixMilli()
	}
	from := starts[0]
	dayOf := func(at int64) int { return sort.Search(len(starts), func(i int) bool { return starts[i] > at }) - 1 }

	var evs []tlEvent
	var spans []tlSpan
	if len(gids) > 0 {
		in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(gids)), ",") + ")"
		args := func(extra ...any) []any {
			a := make([]any, 0, len(gids)+len(extra))
			for _, g := range gids {
				a = append(a, g)
			}
			return append(a, extra...)
		}
		// Every cursor is read to the end and closed before the next query (read-pool deadlock, v1.0.3).
		rows, err := s.db.R.Query(`SELECT e.task_id,e.group_id,e.at,e.actor_id,e.kind,e.status,e.assignee_id,e.title,e.detail,COALESCE(t.source_seq,0)
			FROM task_events e LEFT JOIN live_tasks t ON t.id=e.task_id WHERE e.group_id IN `+in+` AND NOT EXISTS(SELECT 1 FROM task_trash b WHERE b.task_id=e.task_id) AND e.at>=? ORDER BY e.at LIMIT `+strconv.Itoa(maxTimelineEvents), args(from)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var e tlEvent
			var assignee string
			if err := rows.Scan(&e.TaskID, &e.GroupID, &e.At, &e.Actor, &e.Kind, &e.Status, &assignee, &e.Title, &e.Detail, &e.Seq); err != nil {
				rows.Close()
				return nil, err
			}
			e.Lane = assignee
			if e.Lane == "" {
				e.Lane = e.Actor
			}
			evs = append(evs, e)
		}
		rows.Close()
		// Tasks from before v1.1.0 have no events: their creation and completion times only.
		rows, err = s.db.R.Query(`SELECT t.id,t.group_id,t.created_at,t.created_by,t.updated_by,t.status,COALESCE(t.assignee_id,''),t.title,COALESCE(t.done_at,0),COALESCE(t.source_seq,0)
			FROM live_tasks t WHERE t.group_id IN `+in+` AND (t.created_at>=? OR t.done_at>=?) AND NOT EXISTS (SELECT 1 FROM task_events e WHERE e.task_id=t.id)`, args(from, from)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, gid, by, upd, st, assignee, title string
			var created, done, seq int64
			if err := rows.Scan(&id, &gid, &created, &by, &upd, &st, &assignee, &title, &done, &seq); err != nil {
				rows.Close()
				return nil, err
			}
			lane := func(actor string) string {
				if assignee != "" {
					return assignee
				}
				return actor
			}
			if created >= from {
				evs = append(evs, tlEvent{At: created, Kind: "created", GroupID: gid, TaskID: id, Title: title, Actor: by, Lane: lane(by), Status: "todo", Seq: seq, Approx: true})
			}
			if done >= from {
				evs = append(evs, tlEvent{At: done, Kind: "status", GroupID: gid, TaskID: id, Title: title, Actor: upd, Lane: lane(upd), Status: "done", Seq: seq, Approx: true})
			}
		}
		rows.Close()
		rows, err = s.db.R.Query(`SELECT group_id,seq,agent_id,question,COALESCE(answer,''),COALESCE(answered_by,''),COALESCE(answer_seq,0),created_at,COALESCE(answered_at,0)
			FROM decisions WHERE group_id IN `+in+` AND (created_at>=? OR answered_at>=?)`, args(from, from)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var gid, agent, q, ans, by string
			var seq, aseq, created, answered int64
			if err := rows.Scan(&gid, &seq, &agent, &q, &ans, &by, &aseq, &created, &answered); err != nil {
				rows.Close()
				return nil, err
			}
			if created >= from {
				evs = append(evs, tlEvent{At: created, Kind: "asked", GroupID: gid, Title: truncRunes(q, 120), Actor: agent, Lane: agent, Seq: seq})
			}
			if answered >= from && by != "" {
				evs = append(evs, tlEvent{At: answered, Kind: "answered", GroupID: gid, Title: truncRunes(q, 120), Detail: ans, Actor: by, Lane: agent, Seq: aseq})
			}
		}
		rows.Close()
		// v1.1.1 calendar: every task that was alive in the window, from creation to completion (or
		// deletion; open ones run to now).
		if spans, err = s.taskSpans(in, args, from, evs); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].At < evs[j].At })

	people := map[string]obj{}
	person := func(id string) {
		if id == "" || people[id] != nil {
			return
		}
		var name, kind string
		s.db.R.QueryRow(`SELECT display_name,kind FROM principals WHERE id=?`, id).Scan(&name, &kind)
		people[id] = obj{"id": id, "name": name, "kind": kind}
	}
	groups := map[string]string{}
	group := func(gid string) {
		if _, ok := groups[gid]; ok {
			return
		}
		var name, kind string
		s.db.R.QueryRow(`SELECT name,kind FROM groups WHERE id=?`, gid).Scan(&name, &kind)
		if kind == "dm" {
			s.db.R.QueryRow(`SELECT p.display_name FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND m.principal_id<>?`, gid, c.a.ID).Scan(&name)
		}
		groups[gid] = name
	}
	out := make([]obj, 0, len(evs))
	for _, e := range evs {
		d := dayOf(e.At)
		if d < 0 {
			continue
		}
		person(e.Actor)
		person(e.Lane)
		group(e.GroupID)
		o := obj{"at": e.At, "day": d, "kind": e.Kind, "groupId": e.GroupID, "title": e.Title, "actorId": e.Actor, "laneId": e.Lane}
		if e.TaskID != "" {
			o["taskId"] = e.TaskID
		}
		if e.Status != "" {
			o["status"] = e.Status
		}
		if e.Detail != "" {
			o["detail"] = e.Detail
		}
		if e.Seq > 0 {
			o["seq"] = e.Seq
		}
		if e.Approx {
			o["approx"] = true
		}
		out = append(out, o)
	}
	taskList := make([]obj, 0, len(spans))
	for _, t := range spans {
		person(t.Assignee)
		group(t.GroupID)
		o := obj{"id": t.ID, "groupId": t.GroupID, "title": t.Title, "status": t.Status, "assigneeId": t.Assignee,
			"start": t.Start, "rejects": t.Rejects}
		if t.End > 0 {
			o["end"] = t.End
		}
		if t.Seq > 0 {
			o["seq"] = t.Seq
		}
		if t.Risk != "" {
			o["risk"] = t.Risk
		}
		taskList = append(taskList, o)
	}
	res := obj{"days": days, "dayStarts": starts, "now": now(), "events": out, "tasks": taskList, "people": people, "groups": groups}
	if c.a.isHuman() {
		res["orgs"], res["chart"] = s.orgChart(c.a.ID)
	}
	return res, nil
}

type tlSpan struct {
	ID, GroupID, Title, Status, Assignee, Risk string
	Start, End, Seq                            int64
	Rejects                                    int
}

const maxTimelineTasks = 800

// taskSpans: the tasks of the groups (in, args) alive at some point since from: created before now
// and not finished (or deleted) before from. End is 0 while open. Deleted tasks come from their
// "deleted" event, with the time of their first event as the start.
func (s *Server) taskSpans(in string, args func(...any) []any, from int64, evs []tlEvent) ([]tlSpan, error) {
	var out []tlSpan
	rows, err := s.db.R.Query(`SELECT t.id,t.group_id,t.title,t.status,COALESCE(t.assignee_id,''),t.risk,t.created_at,COALESCE(t.done_at,0),COALESCE(t.source_seq,0),t.review_rounds
		FROM live_tasks t WHERE t.group_id IN `+in+` AND (t.done_at IS NULL OR t.done_at>=?) ORDER BY t.created_at DESC LIMIT `+strconv.Itoa(maxTimelineTasks), args(from)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t tlSpan
		if err := rows.Scan(&t.ID, &t.GroupID, &t.Title, &t.Status, &t.Assignee, &t.Risk, &t.Start, &t.End, &t.Seq, &t.Rejects); err != nil {
			rows.Close()
			return nil, err
		}
		if t.Status != "done" {
			t.End = 0
		}
		out = append(out, t)
	}
	rows.Close()
	for _, e := range evs {
		if e.Kind != "deleted" || e.TaskID == "" {
			continue
		}
		t := tlSpan{ID: e.TaskID, GroupID: e.GroupID, Title: e.Title, Status: "deleted", Assignee: e.Lane, Start: e.At, End: e.At}
		var first sql.NullInt64
		s.db.R.QueryRow(`SELECT MIN(at) FROM task_events WHERE task_id=?`, e.TaskID).Scan(&first)
		if first.Valid {
			t.Start = first.Int64
		}
		s.db.R.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id=? AND kind='rejected'`, e.TaskID).Scan(&t.Rejects)
		out = append(out, t)
	}
	return out, nil
}

// GET /orgs/chart: the caller's organisations and their agents in reporting order (depth-first
// from each organisation's top), for laying out the tasks page.
func (s *Server) getOrgChart(c *ctx) (any, error) {
	orgs, chart := s.orgChart(c.a.ID)
	return obj{"orgs": orgs, "chart": chart}, nil
}

func (s *Server) orgChart(owner string) ([]obj, []obj) {
	orgs := []obj{}
	chart := []obj{}
	type ag struct{ id, name, org, title string }
	var list []ag
	rows, err := s.db.R.Query(`SELECT id,display_name,COALESCE(org_id,''),org_title FROM principals WHERE kind='agent' AND owner_id=? AND deleted_at IS NULL ORDER BY created_at`, owner)
	if err != nil {
		return orgs, chart
	}
	for rows.Next() {
		var a ag
		if rows.Scan(&a.id, &a.name, &a.org, &a.title) == nil {
			list = append(list, a)
		}
	}
	rows.Close()
	var ids []string
	names := map[string]string{}
	if r, err := s.db.R.Query(`SELECT id,name FROM orgs WHERE owner_id=? ORDER BY created_at`, owner); err == nil {
		for r.Next() {
			var id, name string
			if r.Scan(&id, &name) == nil {
				ids = append(ids, id)
				names[id] = name
			}
		}
		r.Close()
	}
	boss := map[string]string{}
	kids := map[string][]ag{}
	for _, a := range list {
		boss[a.id] = s.bossOf(a.id)
	}
	byID := map[string]ag{}
	for _, a := range list {
		byID[a.id] = a
	}
	for _, a := range list {
		if b, ok := byID[boss[a.id]]; ok && b.org == a.org {
			kids[b.id] = append(kids[b.id], a)
		}
	}
	seen := map[string]bool{}
	var walk func(a ag, depth int)
	walk = func(a ag, depth int) {
		if seen[a.id] {
			return
		}
		seen[a.id] = true
		chart = append(chart, obj{"id": a.id, "name": a.name, "orgId": a.org, "bossId": boss[a.id], "title": a.title, "depth": depth})
		for _, k := range kids[a.id] {
			walk(k, depth+1)
		}
	}
	for _, oid := range append(ids, "") {
		if oid != "" {
			orgs = append(orgs, obj{"id": oid, "name": names[oid]})
		}
		for _, a := range list {
			if a.org != oid && !(oid == "" && names[a.org] == "" && a.org != "") {
				continue
			}
			if b, ok := byID[boss[a.id]]; ok && b.org == a.org {
				continue // not a top: reached from its boss
			}
			walk(a, 0)
		}
	}
	return orgs, chart
}
