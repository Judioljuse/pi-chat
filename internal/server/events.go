package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (s *Server) maxEventID() int64 {
	var id sql.NullInt64
	s.db.R.QueryRow(`SELECT MAX(id) FROM events`).Scan(&id)
	return id.Int64
}

// inboxGroups lists groups with unread messages for the caller.
func (s *Server) inboxGroups(a *actor) ([]obj, error) {
	// Held mentions first: they query the read pool, which must not happen while the cursor below is open.
	var held map[string][3]int64
	if a.isAgent() {
		var err error
		if held, err = s.heldMentions(a.ID); err != nil {
			return nil, err
		}
	}
	rows, err := s.db.R.Query(`SELECT g.id,g.kind,
		CASE WHEN g.kind='dm' THEN COALESCE((SELECT p.display_name FROM members m2 JOIN principals p ON p.id=m2.principal_id WHERE m2.group_id=g.id AND m2.principal_id<>?1 LIMIT 1),'') ELSE g.name END,
		g.last_seq,m.last_read_seq,
		(SELECT COUNT(*) FROM messages x WHERE x.group_id=g.id AND x.seq>m.last_read_seq AND (x.author_id IS NULL OR x.author_id<>?1)),
		(SELECT COUNT(*) FROM mentions t WHERE t.target_id=?1 AND t.group_id=g.id AND t.seq>m.last_read_seq AND t.reason IN ('mention','dm')),
		(SELECT COUNT(*) FROM mentions t WHERE t.target_id=?1 AND t.group_id=g.id AND t.seq>m.last_read_seq AND t.reason='reply'),
		(SELECT COUNT(*) FROM messages x WHERE x.group_id=g.id AND x.seq>m.last_read_seq AND x.author_id IS NOT NULL AND x.author_id<>?1 AND `+
		viaCommandsSQL("x")+` AND `+replaceArgs(canCommandSQL)+`)
		FROM members m JOIN groups g ON g.id=m.group_id WHERE m.principal_id=?1 AND g.last_seq>m.last_read_seq ORDER BY g.id`, a.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, kind, name string
		var lastSeq, lastRead, unread, ment, rep, cmd int64
		if err := rows.Scan(&id, &kind, &name, &lastSeq, &lastRead, &unread, &ment, &rep, &cmd); err != nil {
			return nil, err
		}
		if unread == 0 || !a.canGroup(id) {
			continue
		}
		if !a.isAgent() {
			cmd = 0
		}
		if h, ok := held[id]; ok {
			ment, rep, cmd = max(0, ment-h[0]), max(0, rep-h[1]), max(0, cmd-h[2])
		}
		out = append(out, obj{"id": id, "name": name, "kind": kind, "unread": unread, "mentionsMe": ment, "repliesToMe": rep, "fromCommander": cmd, "lastSeq": lastSeq})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// replaceArgs rewrites canCommandSQL for use inside the inbox query (author=x.author_id, agent=?1, group=g.id).
func replaceArgs(q string) string {
	r := []byte{}
	for i := 0; i < len(q); i++ {
		if q[i] == '?' && i+1 < len(q) {
			switch q[i+1] {
			case '1':
				r = append(r, "x.author_id"...)
				i++
				continue
			case '2':
				r = append(r, "?1"...)
				i++
				continue
			case '3':
				r = append(r, "g.id"...)
				i++
				continue
			}
		}
		r = append(r, q[i])
	}
	return string(r)
}

// relevantSince reports whether a message event newer than since exists in one of a's groups.
func (s *Server) relevantSince(a *actor, since int64) bool {
	var ok bool
	s.db.R.QueryRow(`SELECT EXISTS(SELECT 1 FROM events e JOIN members m ON m.group_id=e.group_id AND m.principal_id=?
		WHERE e.id>? AND e.type='message')`, a.ID, since).Scan(&ok)
	return ok
}

func (s *Server) inbox(c *ctx) (any, error) {
	since, hasSince, err := qInt(c, "since")
	if err != nil {
		return nil, err
	}
	wait, _, err := qInt(c, "wait")
	if err != nil {
		return nil, err
	}
	wait = min(wait, 25)
	// A terminal's `watch` long-polls with its long-lived token; listeners use SSE (v0.6.0).
	if c.a.isAgent() && c.a.TokenKind == "agent" && wait > 0 {
		s.sawWatch(c.a.ID)
		defer s.sawWatch(c.a.ID)
	}
	if hasSince && wait > 0 {
		ch := s.hub.wait(c.a.ID)
		if !s.relevantSince(c.a, since) {
			t := time.NewTimer(time.Duration(wait) * time.Second)
			select {
			case <-ch:
			case <-t.C:
			case <-c.r.Context().Done():
			}
			t.Stop()
		}
		s.hub.unwait(c.a.ID, ch)
	}
	cursor := s.maxEventID()
	groups, err := s.inboxGroups(c.a)
	if err != nil {
		return nil, err
	}
	out := obj{"you": obj{"id": c.a.ID, "name": c.a.DisplayName}, "cursor": cursor, "idle": len(groups) == 0, "groups": groups}
	if c.a.TokenKind == "agent" && wait == 0 {
		direct, err := s.directInbox(c.a)
		if err != nil {
			return nil, err
		}
		out["directRequests"] = direct
		var available bool
		if s.db.R.QueryRow("SELECT EXISTS(SELECT 1 FROM swarm_helpers WHERE agent_id=? AND state='queued')", c.a.ID).Scan(&available) == nil && available {
			out["swarmQueue"] = true
		}
		if s.db.R.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_tidy WHERE agent=? AND state='running')`, c.a.ID).Scan(&available) == nil && available {
			out["tidyQueue"] = true
		}
	}
	s.notePoll(c.a)
	return out, nil
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	a, err := s.authenticate(w, r)
	if err == nil && a == nil {
		err = errUnauthorized()
	}
	if err == nil && (a.TokenKind == "run") {
		err = errf(403, "forbidden", "run token 不能订阅事件")
	}
	if err != nil {
		s.writeErr(w, s.reqLang(r, nil), err)
		return
	}
	_, ok := w.(http.Flusher)
	if !ok {
		s.writeErr(w, s.reqLang(r, nil), errf(500, "internal", "不支持流式响应"))
		return
	}
	var lastID int64 = -1
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			lastID = n
		}
	}
	m := &s.metrics.streams
	m.active.Add(1)
	m.opened.Add(1)
	if lastID >= 0 || r.Header.Get("X-Pichat-Reconnect") == "1" {
		m.reconnects.Add(1)
	}
	defer func() { m.active.Add(-1); m.closed.Add(1) }()
	if a.isAgent() {
		// Online/offline changes the state clients see. Registered before the
		// unsubscribe defer so it runs after it (LIFO) and reports offline.
		defer func() { go s.broadcastAgent(a.ID) }()
	}
	sub := s.hub.subscribe(a.ID, a.isAgent())
	defer s.hub.unsubscribe(sub)
	if a.isAgent() {
		go s.broadcastAgent(a.ID)
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	write := func(b []byte) bool {
		rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		n, err := w.Write(b)
		if err != nil || n != len(b) || rc.Flush() != nil {
			m.writeErrors.Add(1)
			return false
		}
		return true
	}
	cursor := s.maxEventID()
	var you any
	if a.isHuman() {
		you, _ = s.loadUser(s.db.R, a.ID)
	} else {
		you, _ = s.agentMe(a)
	}
	hello := obj{"you": you, "cursor": cursor}
	if a.isAgent() {
		hello["listener"] = s.listenerInfo()
	}
	if !write(encodeEvent(0, "hello", hello).data) {
		return
	}
	// Replay stored events for humans resuming with Last-Event-ID.
	replayed := cursor
	if lastID >= 0 && a.isHuman() && lastID != cursor {
		var minID sql.NullInt64
		s.db.R.QueryRow(`SELECT MIN(id) FROM events`).Scan(&minID)
		var frames []frame
		ok := lastID < cursor && minID.Valid && minID.Int64 <= lastID+1
		if ok {
			const maxReplay = 5000
			const maxReplayBytes = 1 << 20
			rows, err := s.db.R.Query(`SELECT e.id,e.type,e.data FROM events e JOIN members m ON m.group_id=e.group_id AND m.principal_id=?
				WHERE e.id>? AND e.id<=? ORDER BY e.id LIMIT ?`, a.ID, lastID, cursor, maxReplay+1)
			if err != nil {
				ok = false
			} else {
				bytesTotal := 0
				for rows.Next() {
					var id int64
					var typ, data string
					if err := rows.Scan(&id, &typ, &data); err != nil {
						ok = false
						break
					}
					f := encodeEvent(id, typ, json.RawMessage(data))
					bytesTotal += len(f.data)
					if bytesTotal > maxReplayBytes {
						ok = false
						break
					}
					frames = append(frames, f)
				}
				rows.Close()
				ok = ok && rows.Err() == nil && len(frames) <= maxReplay
			}
		}
		if !ok {
			// Unknown, expired or too-far-behind cursor: the client must refetch.
			m.resyncs.Add(1)
			frames = []frame{encodeEvent(0, "resync", obj{})}
		}
		for _, f := range frames {
			if !write(f.data) {
				return
			}
			if ok {
				m.replayed.Add(1)
			}
		}
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case f := <-sub.ch:
			if f.id > 0 && f.id <= replayed {
				continue
			}
			if !write(f.data) {
				return
			}
		case <-sub.done:
			// Flush anything queued (replaced / deleted) before closing.
			for {
				select {
				case f := <-sub.ch:
					if !write(f.data) {
						return
					}
				default:
					return
				}
			}
		case <-ping.C:
			if !write([]byte(": ping\n\n")) {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}
