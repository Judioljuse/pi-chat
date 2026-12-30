package server

import (
	"database/sql"
	"slices"
	"sort"
	"sync"
	"time"
)

// workingTTL bounds how long a run is shown as in progress without a /runs report. A listener
// that sends heartbeats (v0.8.3, POST /runs/beat) keeps it alive instead: each beat moves the
// expiry to beatTTL from then, so a long run stays visible and a dead one clears in minutes.
const (
	workingTTL = 65 * time.Minute
	beatTTL    = 15 * time.Minute
)

type workEntry struct {
	startedAt  int64
	timer      *time.Timer
	activity   string // what the agent is doing now ("运行：make build"), from beats
	activityAt int64
}

// working tracks in-memory "agent is running" state per group; it is not persisted.
type working struct {
	mu sync.Mutex
	m  map[string]map[string]*workEntry // group -> agent -> entry
}

func newWorking() *working { return &working{m: map[string]map[string]*workEntry{}} }

// start marks agent as working in gid; onExpire runs if no finish arrives within workingTTL.
func (w *working) start(gid, agent string, at int64, onExpire func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	g := w.m[gid]
	if g == nil {
		g = map[string]*workEntry{}
		w.m[gid] = g
	}
	if old := g[agent]; old != nil {
		old.timer.Stop()
	}
	e := &workEntry{startedAt: at}
	e.timer = time.AfterFunc(workingTTL, func() {
		if w.finishEntry(gid, agent, e) {
			onExpire()
		}
	})
	g[agent] = e
}

// finish clears the entry and reports whether there was one.
func (w *working) finish(gid, agent string) bool { return w.finishEntry(gid, agent, nil) }

func (w *working) finishEntry(gid, agent string, only *workEntry) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	e := w.m[gid][agent]
	if e == nil || (only != nil && e != only) {
		return false
	}
	e.timer.Stop()
	delete(w.m[gid], agent)
	if len(w.m[gid]) == 0 {
		delete(w.m, gid)
	}
	return true
}

// beat keeps agent's entry in gid alive (creating it from startedAt if the server lost it, e.g. after
// a restart) and records the current activity. It reports whether the entry is new.
func (w *working) beat(gid, agent string, startedAt int64, activity string, onExpire func()) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	g := w.m[gid]
	if g == nil {
		g = map[string]*workEntry{}
		w.m[gid] = g
	}
	e, isNew := g[agent], false
	if e == nil {
		e, isNew = &workEntry{startedAt: startedAt}, true
		g[agent] = e
	} else {
		e.timer.Stop()
		// Stop cannot cancel a callback already waiting for the lock. Give the
		// renewed heartbeat its own identity for finishEntry's pointer check.
		renewed := *e
		e = &renewed
		g[agent] = e
	}
	if activity != "" && activity != e.activity {
		e.activity, e.activityAt = activity, time.Now().UnixMilli()
	}
	cur := e
	e.timer = time.AfterFunc(beatTTL, func() {
		if w.finishEntry(gid, agent, cur) {
			onExpire()
		}
	})
	return isNew
}

func (w *working) get(gid, agent string) (workEntry, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	e := w.m[gid][agent]
	if e == nil {
		return workEntry{}, false
	}
	return *e, true
}

func (e workEntry) json(id string) obj {
	o := obj{"agentId": id, "startedAt": e.startedAt, "activity": nil, "activityAt": nil}
	if e.activity != "" {
		o["activity"], o["activityAt"] = e.activity, e.activityAt
	}
	return o
}

// list returns the working agents of gid ordered by start time.
func (w *working) list(gid string) []obj {
	w.mu.Lock()
	out := []obj{}
	for id, e := range w.m[gid] {
		out = append(out, e.json(id))
	}
	w.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i]["startedAt"].(int64), out[j]["startedAt"].(int64)
		return a < b || (a == b && out[i]["agentId"].(string) < out[j]["agentId"].(string))
	})
	return out
}

func (w *working) ids(gid string) []string {
	l := w.list(gid)
	out := make([]string, len(l))
	for i, x := range l {
		out[i] = x["agentId"].(string)
	}
	return out
}

func (w *working) isAgentBusy(agentID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, g := range w.m {
		if g[agentID] != nil {
			return true
		}
	}
	return false
}

func (w *working) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, g := range w.m {
		for _, e := range g {
			e.timer.Stop()
		}
	}
	w.m = map[string]map[string]*workEntry{}
}

// broadcastWorking pushes a `working` event to the human members of gid (startedAt 0 = finished),
// with the current activity. Work in a bot's workspace is also shown in the bot's other groups
// ("Lead 的手下 Dev 正在处理", v0.8.3).
func (s *Server) broadcastWorking(gid, agent string, startedAt int64) {
	data := obj{"groupId": gid, "agentId": agent, "startedAt": startedAt}
	if e, ok := s.work.get(gid, agent); ok && startedAt > 0 {
		data = e.json(agent)
		data["groupId"] = gid
	}
	s.sendWorking(gid, data)
	if bot := s.workspaceBot(s.db.R, gid); bot != "" && agent != bot {
		botName, name := s.principalName(s.db.R, gid, bot), s.principalName(s.db.R, gid, agent)
		for _, g := range s.groupsOf(bot) {
			if g == gid {
				continue
			}
			d := obj{}
			for k, v := range data {
				d[k] = v
			}
			d["groupId"], d["name"], d["viaBot"], d["viaBotId"] = g, name, botName, bot
			s.sendWorking(g, d)
		}
	}
}

func (s *Server) sendWorking(gid string, data obj) {
	humans, err := scanStrings(s.db.R.Query(`SELECT m.principal_id FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=? AND p.kind='human'`, gid))
	if err != nil {
		s.log.Error("working broadcast", "err", err)
		return
	}
	f := encodeEvent(0, "working", data)
	for _, pid := range humans {
		s.hub.sendHumans(pid, f)
	}
}

// workingList is gid's working agents plus the helpers working in the workspaces of bots in gid.
func (s *Server) workingList(gid string) []obj {
	out := s.work.list(gid)
	if s.workspaceBot(s.db.R, gid) != "" {
		return out
	}
	rows, err := s.db.R.Query(`SELECT g.id,g.work_of FROM groups g JOIN members m ON m.principal_id=g.work_of AND m.group_id=? WHERE g.work_of IS NOT NULL`, gid)
	if err != nil {
		return out
	}
	type ws struct{ id, bot string }
	var list []ws
	for rows.Next() {
		var w ws
		rows.Scan(&w.id, &w.bot)
		list = append(list, w)
	}
	rows.Close()
	seen := map[string]bool{}
	for _, o := range out {
		seen[o["agentId"].(string)] = true
	}
	for _, w := range list {
		for _, o := range s.work.list(w.id) {
			id := o["agentId"].(string)
			if id == w.bot || seen[id] {
				continue
			}
			seen[id] = true
			o["name"], o["viaBot"], o["viaBotId"] = s.principalName(s.db.R, w.id, id), s.principalName(s.db.R, w.id, w.bot), w.bot
			out = append(out, o)
		}
	}
	return out
}

// addWorkingHelpers mirrors workingList for the whole sidebar. Summaries need
// only IDs, so there is no need to load each helper's name and activity.
func (s *Server) addWorkingHelpers(pid string, groups []obj) error {
	s.work.mu.Lock()
	idle := len(s.work.m) == 0
	s.work.mu.Unlock()
	if idle || len(groups) == 0 {
		return nil
	}
	byID := make(map[string]obj, len(groups))
	for _, g := range groups {
		if g["workOf"] == nil {
			byID[g["id"].(string)] = g
		}
	}
	rows, err := s.db.R.Query(`SELECT m.group_id,w.id,w.work_of FROM members m
		JOIN members bot ON bot.group_id=m.group_id
		JOIN groups w ON w.work_of=bot.principal_id WHERE m.principal_id=?`, pid)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, ws, bot string
		if err := rows.Scan(&gid, &ws, &bot); err != nil {
			return err
		}
		g := byID[gid]
		if g == nil {
			continue
		}
		ids := g["working"].([]string)
		for _, id := range s.work.ids(ws) {
			if id != bot && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		g["working"] = ids
	}
	return rows.Err()
}

// POST /runs/beat {groupId, activity?, startedAt?}: the agent is still working (v0.8.3).
func (s *Server) beatRun(c *ctx) (any, error) {
	var req struct {
		GroupID   string `json:"groupId"`
		Activity  string `json:"activity"`
		StartedAt int64  `json:"startedAt"`
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if _, err := s.role(s.db.R, c.a, req.GroupID); err != nil {
		return nil, err
	}
	at := req.StartedAt
	if at <= 0 || at > now() || now()-at > 24*time.Hour.Milliseconds() {
		at = now()
	}
	act := truncRunes(cleanNotice(req.Activity), 120)
	gid, agent := req.GroupID, c.a.ID
	prev, had := s.work.get(gid, agent)
	s.work.beat(gid, agent, at, act, func() { s.broadcastWorking(gid, agent, 0) })
	if !had || prev.activity != act {
		e, _ := s.work.get(gid, agent)
		s.broadcastWorking(gid, agent, e.startedAt)
	}
	return obj{}, nil
}

func (s *Server) startRun(c *ctx) (any, error) {
	var req struct {
		GroupID    string
		RequestSeq int64
	}
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	if _, err := s.role(s.db.R, c.a, req.GroupID); err != nil {
		return nil, err
	}
	gid, agent, at := req.GroupID, c.a.ID, now()
	if req.RequestSeq > 0 {
		if err := s.tx(func(tx *sql.Tx, after *[]func()) error {
			res, err := tx.Exec(`UPDATE direct_requests SET started_at=? WHERE group_id=? AND agent_id=? AND seq=? AND started_at IS NULL`, at, gid, agent, req.RequestSeq)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				return s.emitRequests(tx, after, gid, req.RequestSeq)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	// v1.6.2: the one-time org-change note is NOT cleared here: a run that fails (or a 503 retry)
	// must still see it next time. It is cleared when a run reports success (reportRun), like the
	// CLI-switch note that also waits for a real run.
	s.work.start(gid, agent, at, func() { s.broadcastWorking(gid, agent, 0) })
	s.broadcastWorking(gid, agent, at)
	return obj{"startedAt": at}, nil
}

// finishRun clears the working state of the caller in gid, if any.
func (s *Server) finishRun(gid, agent string) {
	if gid != "" && s.work.finish(gid, agent) {
		s.broadcastWorking(gid, agent, 0)
	}
}
