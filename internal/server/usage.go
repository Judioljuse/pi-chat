package server

import (
	"sort"
	"strconv"
	"time"
)

// GET /usage?days=7: runs, time and tokens of my agents (admins: all agents), per agent, per
// group and per day, from the listener's run reports (v0.5.0). Days are in the alarm time zone.
func (s *Server) getUsage(c *ctx) (any, error) {
	days := 7
	if v, err := strconv.Atoi(c.r.URL.Query().Get("days")); err == nil && v > 0 {
		days = min(v, 30)
	}
	all := c.r.URL.Query().Get("scope") == "all" && c.a.IsAdmin
	nowT := time.Now().In(s.loc)
	start := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, s.loc).AddDate(0, 0, -(days - 1))
	_, off := nowT.Zone()
	cond, args := `r.created_at>=?`, []any{start.UnixMilli()}
	if !all {
		cond, args = cond+` AND p.owner_id=?`, append(args, c.a.ID)
	}
	type counters struct {
		runs, failed, dur, in, out, cache int64
		cost                              float64
	}
	add := func(dst *counters, x counters) {
		dst.runs += x.runs
		dst.failed += x.failed
		dst.dur += x.dur
		dst.in += x.in
		dst.out += x.out
		dst.cache += x.cache
		dst.cost += x.cost
	}
	toObj := func(x counters) obj {
		return obj{"runs": x.runs, "failed": x.failed, "durationMs": x.dur, "inputTokens": x.in, "outputTokens": x.out, "cacheTokens": x.cache, "costUsd": x.cost}
	}
	// i18n-ignore: translated below
	rows, err := s.db.R.Query(`SELECT r.agent_id, p.display_name, COALESCE(r.group_id,''),
		COALESCE(CASE WHEN g.kind='dm' THEN '私聊' ELSE g.name END,''),
		strftime('%Y-%m-%d', (r.created_at/1000)+`+strconv.Itoa(off)+`, 'unixepoch'),
		COUNT(*),COALESCE(SUM(1-r.ok),0),COALESCE(SUM(r.duration_ms),0),COALESCE(SUM(r.input_tokens),0),COALESCE(SUM(r.output_tokens),0),COALESCE(SUM(r.cache_tokens),0),COALESCE(SUM(r.cost_usd),0)
		FROM runs r JOIN principals p ON p.id=r.agent_id LEFT JOIN groups g ON g.id=r.group_id
		WHERE `+cond+` GROUP BY r.agent_id, r.group_id, 5`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type named struct {
		name string
		c    counters
	}
	var total counters
	agentsMap := map[string]*named{}
	groupsMap := map[string]*named{}
	daysMap := map[string]*counters{}
	for rows.Next() {
		var aid, aname, gid, gname, day string
		var x counters
		if err := rows.Scan(&aid, &aname, &gid, &gname, &day, &x.runs, &x.failed, &x.dur, &x.in, &x.out, &x.cache, &x.cost); err != nil {
			return nil, err
		}
		add(&total, x)
		if e := agentsMap[aid]; e != nil {
			add(&e.c, x)
		} else {
			agentsMap[aid] = &named{name: aname, c: x}
		}
		if e := groupsMap[gid]; e != nil {
			add(&e.c, x)
		} else {
			if gname == "私聊" { // i18n-ignore
				gname = c.t("私聊")
			}
			groupsMap[gid] = &named{name: gname, c: x}
		}
		if e := daysMap[day]; e != nil {
			add(e, x)
		} else {
			cp := x
			daysMap[day] = &cp
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortedNamed := func(m map[string]*named) []obj {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]obj, 0, len(keys))
		for _, k := range keys {
			o := toObj(m[k].c)
			o["id"], o["name"] = k, m[k].name
			out = append(out, o)
		}
		return out
	}
	dayKeys := make([]string, 0, len(daysMap))
	for k := range daysMap {
		dayKeys = append(dayKeys, k)
	}
	sort.Strings(dayKeys)
	byDay := make([]obj, 0, len(dayKeys))
	for _, k := range dayKeys {
		o := toObj(*daysMap[k])
		o["day"] = k
		byDay = append(byDay, o)
	}
	return obj{"days": days, "since": start.UnixMilli(), "total": toObj(total), "agents": sortedNamed(agentsMap), "groups": sortedNamed(groupsMap), "byDay": byDay, "scope": map[bool]string{true: "all", false: "mine"}[all]}, nil
}
