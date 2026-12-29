package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// canCommandSQL is true when author ?1 may command agent ?2 in group ?3: the author is the
// agent's (human) owner, or the owner granted the author (a human, '*' = every human, or an
// active agent) in that group or '*'. An agent never commands itself; '*' never covers agents.
const canCommandSQL = `EXISTS(SELECT 1 FROM principals ag JOIN principals au ON au.id=?1 WHERE ag.id=?2 AND au.id<>ag.id
	AND (au.kind='human' OR (au.disabled=0 AND au.deleted_at IS NULL)) AND ((au.kind='human' AND ag.owner_id=au.id)
	OR EXISTS(SELECT 1 FROM grants gr WHERE gr.agent_id=ag.id AND (gr.user_id=au.id OR (gr.user_id='*' AND au.kind='human'))
		AND gr.group_id IN (?3,'*') AND NOT (gr.user_id='*' AND gr.group_id='*'))))`

// viaCommandsSQL is true when message alias m was not written by a restricted run: a reply an
// agent wrote while running for a non-commander must not carry command authority onward.
func viaCommandsSQL(m string) string {
	return `COALESCE(json_extract(` + m + `.meta,'$.type'),'')<>'clarification' AND COALESCE(json_extract(` + m + `.via,'$.tier'),'')<>'restricted' AND ` + m + `.authority_version=(SELECT handoff_note_seq FROM principals WHERE id=` + m + `.author_id)`
}

// postCanCommand reports whether a message posted by a can carry command authority at all
// (see viaCommandsSQL): humans and agents on their own token yes, restricted runs no.
func postCanCommand(a *actor) bool {
	return !(a.isAgent() && a.TokenKind == "run" && a.RunTier == "restricted")
}

// viaRestricted reports whether a stored via JSON says the message came from a restricted run.
func viaRestricted(via any) bool {
	raw, ok := via.(json.RawMessage)
	if !ok || len(raw) == 0 {
		return false
	}
	var v struct {
		Tier string `json:"tier"`
	}
	json.Unmarshal(raw, &v)
	return v.Tier == "restricted"
}

func (s *Server) canCommand(q querier, authorID, agentID, gid string) bool {
	if authorID == "" {
		return false
	}
	var ok bool
	q.QueryRow(`SELECT `+canCommandSQL, authorID, agentID, gid).Scan(&ok)
	return ok
}

// emit stores an event and, after commit, pushes it to human members (and wakes inbox waiters for messages).
func (s *Server) emit(tx *sql.Tx, after *[]func(), gid, typ string, data any) error {
	b, _ := json.Marshal(data)
	var id int64
	if err := tx.QueryRow(`INSERT INTO events(group_id,type,data,created_at) VALUES(?,?,?,?) RETURNING id`, gid, typ, string(b), now()).Scan(&id); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT m.principal_id,p.kind FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=?`, gid)
	if err != nil {
		return err
	}
	var humans, agents []string
	for rows.Next() {
		var pid, kind string
		rows.Scan(&pid, &kind)
		if kind == "human" {
			humans = append(humans, pid)
		} else {
			agents = append(agents, pid)
		}
	}
	rows.Close()
	f := encodeEvent(id, typ, json.RawMessage(b))
	*after = append(*after, func() {
		for _, pid := range humans {
			s.hub.send(pid, f)
			if typ == "message" {
				s.hub.notify(pid)
			}
		}
		if typ == "message" {
			for _, pid := range agents {
				s.hub.notify(pid)
			}
		}
	})
	return nil
}

func (s *Server) systemMessage(tx *sql.Tx, after *[]func(), gid, text string) error {
	_, err := s.systemMessageFor(tx, after, gid, text, nil, "")
	return err
}

// systemMessageFor posts a system message; with forAgent set it is addressed to that agent
// (a mention row, so its inbox and `watch` see it) and meta (server-written, see migration 11)
// tells the listener what it is. It returns the new seq.
func (s *Server) systemMessageFor(tx *sql.Tx, after *[]func(), gid, text string, meta obj, forAgent string) (int64, error) {
	var seq int64
	if err := tx.QueryRow(`UPDATE groups SET last_seq=last_seq+1 WHERE id=? RETURNING last_seq`, gid).Scan(&seq); err != nil {
		return 0, err
	}
	t := now()
	var metaJSON any
	if meta != nil {
		b, _ := json.Marshal(meta)
		metaJSON = string(b)
	}
	if _, err := tx.Exec(`INSERT INTO messages(group_id,seq,kind,body,created_at,meta,authority_version) VALUES(?,?,?,?,?,?,coalesce((SELECT handoff_note_seq FROM principals WHERE id=?),0))`, gid, seq, "system", text, t, metaJSON, forAgent); err != nil {
		return 0, err
	}
	mentions := []string{}
	if forAgent != "" {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO mentions(target_id,group_id,seq,reason) VALUES(?,?,?,'mention')`, forAgent, gid, seq); err != nil {
			return 0, err
		}
		mentions = append(mentions, forAgent)
	}
	m := obj{"seq": seq, "groupId": gid, "kind": "system", "author": nil, "text": text,
		"mentions": mentions, "mentionAll": false, "replyTo": nil, "hop": 0, "files": []any{}, "createdAt": t, "recalled": false, "new": true}
	if meta != nil {
		m["meta"] = meta
	}
	return seq, s.emit(tx, after, gid, "message", m)
}

type fileJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	Size int64  `json:"size"`
}

// fetchMessages loads messages of gid matching cond (SQL over alias m) as seen by reader.
func (s *Server) fetchMessages(q querier, reader *actor, gid, cond string, args ...any) ([]obj, error) {
	rows, err := q.Query(`SELECT m.seq,m.kind,m.body,m.reply_to,m.hop,m.mention_all,m.created_at,m.recalled_at,
		COALESCE(m.author_id,''),COALESCE(p.kind,''),COALESCE(mb.nick,p.display_name,''),COALESCE(p.owner_id,''),COALESCE(o.display_name,''),COALESCE(p.platform,''),m.via,m.meta,m.authority_version,coalesce(p.handoff_note_seq,0)
		FROM messages m LEFT JOIN principals p ON p.id=m.author_id LEFT JOIN members mb ON mb.group_id=m.group_id AND mb.principal_id=m.author_id
		LEFT JOIN principals o ON o.id=p.owner_id WHERE m.group_id=?1 AND (`+cond+`) ORDER BY m.seq`, append([]any{gid}, args...)...)
	if err != nil {
		return nil, err
	}
	var out []obj
	cmd := map[string]bool{}
	for rows.Next() {
		var seq, hop, created, epoch, current int64
		var kind, body, aid, akind, aname, aowner, aownerName, aplatform string
		var replyTo, recalled sql.NullInt64
		var via, meta sql.NullString
		var mall int
		if err := rows.Scan(&seq, &kind, &body, &replyTo, &hop, &mall, &created, &recalled, &aid, &akind, &aname, &aowner, &aownerName, &aplatform, &via, &meta, &epoch, &current); err != nil {
			rows.Close()
			return nil, err
		}
		m := obj{"seq": seq, "groupId": gid, "kind": kind, "author": nil, "text": body, "mentions": []string{}, "mentionAll": mall != 0,
			"replyTo": nil, "hop": hop, "files": []fileJSON{}, "createdAt": created, "recalled": recalled.Valid, "new": true, "via": nil}
		if via.Valid && via.String != "" {
			m["via"] = json.RawMessage(via.String)
		}
		if replyTo.Valid {
			m["replyTo"] = replyTo.Int64
		}
		if meta.Valid && meta.String != "" && !recalled.Valid {
			var mo obj
			if json.Unmarshal([]byte(meta.String), &mo) == nil {
				if reader.isAgent() && aid == "" && mo["agentId"] == reader.ID && epoch != reader.AuthorityVersion {
					mo["commander"] = false
					mo["superseded"] = true
				}
				m["meta"] = mo
			}
		}
		if recalled.Valid {
			m["text"] = ""
		}
		if aid != "" {
			au := obj{"id": aid, "kind": akind, "name": aname, "ownerId": aowner, "ownerName": aownerName, "isYourOwner": false, "canCommandYou": false}
			if aplatform != "" {
				au["platform"] = aplatform
			}
			if epoch != current {
				au["superseded"] = true
			}
			m["author"] = au
		}
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	lo, hi := out[0]["seq"].(int64), out[len(out)-1]["seq"].(int64)
	bySeq := make(map[int64]obj, len(out))
	for _, m := range out {
		seq := m["seq"].(int64)
		bySeq[seq] = m
		// swarmCommand makes additional queries. Release the history cursor
		// first, even when every connection is busy serving a reconnect.
		if mo, ok := m["meta"].(obj); ok && reader.isAgent() && mo["type"] == "swarm" && mo["agentId"] == reader.ID {
			if m["author"] != nil || mo["commander"] != true || !s.swarmCommand(q, gid, seq, reader.ID) {
				mo["inactive"] = true
				mo["commander"] = false
			} else {
				// Unread v1.14 notices have an event ID but no protocol.
				mo["protocol"] = swarmProtocol
			}
		}
		if au, ok := m["author"].(obj); ok && reader.isAgent() {
			aid := au["id"].(string)
			au["isYourOwner"] = aid == reader.OwnerID
			v, seen := cmd[aid]
			if !seen {
				v = s.canCommand(q, aid, reader.ID, gid)
				cmd[aid] = v
			}
			meta, _ := m["meta"].(obj)
			au["canCommandYou"] = meta["type"] != "clarification" && v && au["superseded"] != true && !viaRestricted(m["via"])
		}
	}
	// mentions: who the message @s; replyWakes: whom its reply notified (v0.4.0: a human, or an
	// agent asked a question), so listeners know a reply was aimed at them.
	type address struct {
		seq            int64
		target, reason string
	}
	var addresses []address
	mrows, err := q.Query(`SELECT seq,target_id,reason FROM mentions WHERE group_id=? AND seq BETWEEN ? AND ?`, gid, lo, hi)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var a address
		if err := mrows.Scan(&a.seq, &a.target, &a.reason); err != nil {
			mrows.Close()
			return nil, err
		}
		addresses = append(addresses, a)
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return nil, err
	}
	// Close the cursor before querying peer history on the same pool.
	// A valid request can bring a stopped message along in a mixed batch.
	// Keep it as context, without letting it trigger this reader.
	for _, a := range addresses {
		m := bySeq[a.seq]
		if m == nil {
			continue
		}
		if a.target == reader.ID && reader.isAgent() {
			if au, ok := m["author"].(obj); ok && au["kind"] == "agent" && pingPongStopAt(q, gid, au["id"].(string), reader.ID, a.seq) > 0 {
				au["canCommandYou"] = false
				continue
			}
		}
		switch a.reason {
		case "mention":
			m["mentions"] = append(m["mentions"].([]string), a.target)
		case "reply":
			rw, _ := m["replyWakes"].([]string)
			m["replyWakes"] = append(rw, a.target)
		}
	}
	if err := fillRequests(q, reader, gid, lo, hi, bySeq); err != nil {
		return nil, err
	}
	if err := s.fillDecisions(q, out); err != nil {
		return nil, err
	}
	s.fillRatings(q, reader, gid, out)
	frows, err := q.Query(`SELECT seq,id,name,mime,size FROM files WHERE group_id=? AND seq BETWEEN ? AND ? ORDER BY created_at,id`, gid, lo, hi)
	if err != nil {
		return nil, err
	}
	for frows.Next() {
		var seq int64
		var f fileJSON
		if err := frows.Scan(&seq, &f.ID, &f.Name, &f.Mime, &f.Size); err != nil {
			frows.Close()
			return nil, err
		}
		if m := bySeq[seq]; m != nil && !m["recalled"].(bool) {
			m["files"] = append(m["files"].([]fileJSON), f)
		}
	}
	frows.Close()
	if err := frows.Err(); err != nil {
		return nil, err
	}
	if err := markExpiredForwards(q, gid, out); err != nil {
		return nil, err
	}
	return out, nil
}

func markNew(ms []obj, lastRead int64) {
	for _, m := range ms {
		m["new"] = m["seq"].(int64) > lastRead
	}
}

func (s *Server) advanceRead(tx *sql.Tx, after *[]func(), gid, pid string, seq int64) error {
	res, err := tx.Exec(`UPDATE members SET last_read_seq=? WHERE group_id=? AND principal_id=? AND last_read_seq<?`, seq, gid, pid, seq)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		at := now()
		if _, err := tx.Exec(`UPDATE direct_requests SET read_at=? WHERE group_id=? AND agent_id=? AND seq<=? AND read_at IS NULL`, at, gid, pid, seq); err != nil {
			return err
		}
		return s.emit(tx, after, gid, "read", obj{"groupId": gid, "memberId": pid, "seq": seq, "at": at})
	}
	return nil
}

func qInt(c *ctx, k string) (int64, bool, error) {
	v := c.r.URL.Query().Get(k)
	if v == "" {
		return 0, false, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, false, badRequest("%s 必须是非负整数", k)
	}
	return n, true, nil
}

func (s *Server) getMessages(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	until, hasUntil, err := qInt(c, "until")
	if err != nil {
		return nil, err
	}
	before, hasBefore, err := qInt(c, "before")
	if err != nil {
		return nil, err
	}
	afterSeq, hasAfter, err := qInt(c, "after")
	if err != nil {
		return nil, err
	}
	limit, hasLimit, err := qInt(c, "limit")
	if err != nil {
		return nil, err
	}
	if !hasLimit || limit == 0 || limit > 100 {
		limit = 50
	}
	if hasBefore || hasAfter {
		if _, err := s.role(s.db.R, c.a, gid); err != nil {
			return nil, err
		}
		var lastRead, lastSeq int64
		s.db.R.QueryRow(`SELECT m.last_read_seq,g.last_seq FROM members m JOIN groups g ON g.id=m.group_id WHERE m.group_id=? AND m.principal_id=?`, gid, c.a.ID).Scan(&lastRead, &lastSeq)
		var ms []obj
		if hasBefore {
			ms, err = s.fetchMessages(s.db.R, c.a, gid, `m.seq IN (SELECT seq FROM messages WHERE group_id=?1 AND seq<?2 ORDER BY seq DESC LIMIT ?3)`, before, limit)
		} else {
			ms, err = s.fetchMessages(s.db.R, c.a, gid, `m.seq IN (SELECT seq FROM messages WHERE group_id=?1 AND seq>?2 ORDER BY seq LIMIT ?3)`, afterSeq, limit)
		}
		if err != nil {
			return nil, err
		}
		markNew(ms, lastRead)
		if hasAfter && !hasBefore {
			s.notePoll(c.a)
		}
		return obj{"messages": nonNil(ms), "lastSeq": lastSeq, "skipped": 0}, nil
	}
	var res obj
	err = s.tx(func(tx *sql.Tx, after *[]func()) error {
		if _, err := s.role(tx, c.a, gid); err != nil {
			return err
		}
		var lastRead, lastSeq int64
		tx.QueryRow(`SELECT m.last_read_seq,g.last_seq FROM members m JOIN groups g ON g.id=m.group_id WHERE m.group_id=? AND m.principal_id=?`, gid, c.a.ID).Scan(&lastRead, &lastSeq)
		top := lastSeq
		if hasUntil && until < top {
			top = until
		}
		var total int64
		tx.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND seq>? AND seq<=?`, gid, lastRead, top).Scan(&total)
		skipped := int64(0)
		if total > 100 {
			skipped = total - 100
		}
		unread, err := s.fetchMessages(tx, c.a, gid, `m.seq IN (SELECT seq FROM messages WHERE group_id=?1 AND seq>?2 AND seq<=?3 ORDER BY seq DESC LIMIT 100)`, lastRead, top)
		if err != nil {
			return err
		}
		first := top + 1
		if len(unread) > 0 {
			first = unread[0]["seq"].(int64)
		}
		ctxMsgs, err := s.fetchMessages(tx, c.a, gid, `m.seq IN (SELECT seq FROM messages WHERE group_id=?1 AND seq<?2 ORDER BY seq DESC LIMIT 5)`, first)
		if err != nil {
			return err
		}
		markNew(unread, lastRead)
		for _, m := range ctxMsgs {
			m["new"] = false
		}
		if len(unread) > 0 {
			if err := s.advanceRead(tx, after, gid, c.a.ID, unread[len(unread)-1]["seq"].(int64)); err != nil {
				return err
			}
		}
		res = obj{"messages": nonNil(append(ctxMsgs, unread...)), "lastSeq": lastSeq, "skipped": skipped}
		return nil
	})
	if err == nil {
		s.notePoll(c.a)
	}
	return res, err
}

func nonNil(ms []obj) []obj {
	if ms == nil {
		return []obj{}
	}
	return ms
}

func (s *Server) markRead(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	var req struct{ Seq *int64 }
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	var seq int64
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		if _, err := s.role(tx, c.a, gid); err != nil {
			return err
		}
		tx.QueryRow(`SELECT last_seq FROM groups WHERE id=?`, gid).Scan(&seq)
		if req.Seq != nil && *req.Seq < seq {
			seq = *req.Seq
		}
		return s.advanceRead(tx, after, gid, c.a.ID, seq)
	})
	if err != nil {
		return nil, err
	}
	return obj{"seq": seq}, nil
}

func (s *Server) recall(c *ctx) (any, error) {
	gid := c.r.PathValue("id")
	seq, err := strconv.ParseInt(c.r.PathValue("seq"), 10, 64)
	if err != nil {
		return nil, badRequest("seq 无效")
	}
	err = s.tx(func(tx *sql.Tx, after *[]func()) error {
		if _, err := s.role(tx, c.a, gid); err != nil {
			return err
		}
		var author sql.NullString
		var created int64
		var recalled sql.NullInt64
		if err := tx.QueryRow(`SELECT author_id,created_at,recalled_at FROM messages WHERE group_id=? AND seq=?`, gid, seq).Scan(&author, &created, &recalled); err != nil {
			return notFoundIf(err)
		}
		if author.String != c.a.ID {
			return errf(403, "forbidden", "只能撤回自己的消息")
		}
		if recalled.Valid {
			return nil
		}
		if now()-created > 2*time.Minute.Milliseconds() {
			return errf(400, "recall_expired", "超过 2 分钟，不能撤回")
		}
		affected, err := requests(tx, `d.group_id=? AND d.agent_id=? AND EXISTS
		 (SELECT 1 FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id AND r.reply_seq=?)`, gid, c.a.ID, seq)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE messages SET recalled_at=? WHERE group_id=? AND seq=?`, now(), gid, seq); err != nil {
			return err
		}
		s.updateClarification(tx, after, gid, seq)
		for _, question := range affected {
			s.updateClarification(tx, after, gid, question.Seq)
		}
		if err := s.recallDelivery(tx, after, gid, seq, c.a.ID); err != nil {
			return err
		}
		for _, r := range affected {
			if err := s.emitRequests(tx, after, gid, r.Seq); err != nil {
				return err
			}
		}
		// A recalled message no longer @s or replies to anyone (badges, inbox, wake commander check).
		if _, err := tx.Exec(`DELETE FROM mentions WHERE group_id=? AND seq=?`, gid, seq); err != nil {
			return err
		}
		// v1.5.0: a recalled chat-history card no longer opens its attachments to this group.
		if _, err := tx.Exec(`DELETE FROM forwarded_files WHERE group_id=? AND seq=?`, gid, seq); err != nil {
			return err
		}
		return s.emit(tx, after, gid, "recall", obj{"groupId": gid, "seq": seq})
	})
	if err != nil {
		return nil, err
	}
	return obj{}, nil
}

// ---- sending ----

type sendReq struct {
	AuthorityVersion *int64   `json:"authorityVersion"`
	Text             string   `json:"text"`
	Mentions         []string `json:"mentions"`
	ReplyTo          *int64   `json:"replyTo"`
	Covers           []int64  `json:"covers"`
	Response         string   `json:"response"`
	OpKey            string   `json:"opKey"`
	Files            []string `json:"files"`
	FileTaskID       string   `json:"fileTaskId"`
	FileSeries       string   `json:"fileSeries"`
	IgnoreNew        bool     `json:"ignoreNew"`
	Until            *int64   `json:"until"`
	MentionAll       bool     `json:"mentionAll"`
	ExpectedAgents   []string `json:"expectedAgents"`
	VisualTarget     string   `json:"visualTarget"`
	// noPush (v1.3.0, server-side only): a non-urgent decision; the digest pushes it later.
	noPush bool
	brief  bool // set only by the agent-token quick status path
	// Save the decision in the same transaction as its message and membership check.
	saveDecision func(*sql.Tx, int64) error
	// Never wake a helper for an invalid task. Roll both writes back together.
	saveDelegation func(*sql.Tx, *[]func(), int64) error
	// meta (v1.5.0, server-side only): stored with the message, e.g. a forwarded chat history;
	// fwdFiles: attachments of that history the target group may open.
	meta     obj
	fwdFiles []string
	fwdSeqs  []int64
}

type gm struct {
	id, kind, nick, owner string
	disabled              bool
}

// target is one principal the message is addressed to.
type target struct {
	id, nick, reason string
}

func isNickEnd(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// prefixFold reports the byte length of the prefix of s that case-insensitively
// equals p, or 0 when s does not start with p.
func prefixFold(s, p string) int {
	if p == "" {
		return 0
	}
	n := 0
	for _, pr := range p {
		if n >= len(s) {
			return 0
		}
		sr, w := utf8.DecodeRuneInString(s[n:])
		if sr != pr && !strings.EqualFold(string(sr), string(pr)) {
			return 0
		}
		n += w
	}
	return n
}

// parseMentions resolves explicit mentions and @nick in text against group members.
// Returns matched member ids (in order), whether @all appeared, and unmatched names.
func parseMentions(text string, explicit []string, ms []gm) (ids []string, all bool, unmatched []string) {
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, e := range explicit {
		e = strings.TrimPrefix(strings.TrimSpace(e), "@")
		if e == "" {
			continue
		}
		if strings.EqualFold(e, "all") {
			all = true
			continue
		}
		found := false
		for _, m := range ms {
			if m.id == e || strings.EqualFold(m.nick, e) {
				add(m.id)
				found = true
				break
			}
		}
		if !found {
			unmatched = append(unmatched, e)
		}
	}
	text = addressableText(text)
	// Longest nick first so "CC2" wins over "CC".
	sorted := append([]gm(nil), ms...)
	sort.Slice(sorted, func(i, j int) bool {
		return utf8.RuneCountInString(sorted[i].nick) > utf8.RuneCountInString(sorted[j].nick)
	})
	for i := 0; i < len(text); i++ {
		if text[i] != '@' {
			continue
		}
		if i > 0 {
			if c := text[i-1]; c < 0x80 && (unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))) {
				continue // looks like an email address
			}
		}
		rest := text[i+1:]
		boundary := func(n int) bool {
			if n == len(rest) {
				return true
			}
			r, _ := utf8.DecodeRuneInString(rest[n:])
			return isNickEnd(r)
		}
		matched := false
		for _, m := range sorted {
			if n := prefixFold(rest, m.nick); n > 0 && boundary(n) {
				add(m.id)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if n := prefixFold(rest, "all"); n > 0 && boundary(n) {
			all = true
			continue
		}
		end := strings.IndexFunc(rest, isNickEnd)
		if end < 0 {
			end = len(rest)
		}
		if end > 0 {
			unmatched = append(unmatched, rest[:end])
		}
	}
	return
}

func (s *Server) sendMessage(c *ctx) (any, error) {
	var req sendReq
	if err := c.decode(&req); err != nil {
		return nil, err
	}
	return s.postMessage(c.a, c.r, c.r.PathValue("id"), req)
}

// postMessage posts req to gid as a (also used by the server itself on a member's behalf, e.g.
// answering a decision); r only supplies the provenance headers of direct agent tokens.
func (s *Server) postMessage(a *actor, r *http.Request, gid string, req sendReq) (obj, error) {
	brief := req.Response == "brief" && a.TokenKind == "agent" && req.ReplyTo != nil && !req.MentionAll && len(req.Covers)+len(req.Files)+len(req.Mentions) == 0
	if brief {
		req.brief = true
		req.Text = strings.ReplaceAll(req.Text, "@", "＠")
		req.Response = "progress"
	}
	if (req.Response != "" && req.Response != "progress" && req.Response != "notice") || (a.isHuman() && (len(req.Covers) != 0 || req.Response != "")) {
		return nil, badRequest("回复类型无效")
	}
	n := utf8.RuneCountInString(req.Text)
	if n > 10000 || req.meta == nil && ((n == 0 && len(req.Files) == 0) || strings.TrimSpace(req.Text) == "" && len(req.Files) == 0) {
		return nil, badRequest("消息内容 1 到 10000 字")
	}
	if a.isAgent() && !strings.Contains(req.Text, visualStart) {
		req.Text = unescapeNewlines(req.Text)
	}
	if a.isAgent() && req.meta == nil && isSilentText(req.Text) {
		return nil, errf(400, "silent", "以 [SILENT] 开头的回复不会发出")
	}
	if (req.FileTaskID != "" || req.FileSeries != "") && len(req.Files) == 0 {
		return nil, badRequest("缺少 file 字段")
	}
	if len(req.Files) > 8 {
		return nil, badRequest("一条消息最多 8 个附件")
	}
	if len(req.OpKey) > 128 {
		return nil, badRequest("opKey 太长")
	}
	if !s.rl.allow("send:"+string(a.TokenHash), 30, time.Minute) {
		return nil, errf(429, "rate_limited", "发送太频繁，每分钟最多 30 条")
	}
	routingText := req.Text
	if a.isAgent() && req.meta == nil && req.saveDecision == nil && req.saveDelegation == nil {
		routingText = s.compileVisuals(&req)
	}
	if req.Response != "" && req.meta == nil {
		req.meta = obj{"type": req.Response}
	}
	var (
		msg       obj
		dup       bool
		conflict  *apiError
		seq, hop  int64
		targets   []target
		mentioned = []obj{}
		hint      string
		ms        []gm
		role      string
		gkind     string
	)
	err := s.tx(func(tx *sql.Tx, after *[]func()) error {
		var err error
		if role, err = s.role(tx, a, gid); err != nil {
			return err
		}
		if req.AuthorityVersion != nil && *req.AuthorityVersion != a.AuthorityVersion {
			return authorityChanged()
		}
		if req.OpKey != "" {
			var oseq int64
			if tx.QueryRow(`SELECT seq FROM messages WHERE group_id=? AND author_id=? AND op_key=?`, gid, a.ID, req.OpKey).Scan(&oseq) == nil {
				list, err := s.fetchMessages(tx, a, gid, `m.seq=?2`, oseq)
				if err != nil {
					return err
				}
				if len(list) == 0 {
					return errNotFound()
				}
				if len(req.Files) > 0 || len(list[0]["files"].([]fileJSON)) > 0 {
					if err := verifyAttachmentReplay(tx, a, gid, oseq, req, list[0]); err != nil {
						return err
					}
				}
				if req.meta["type"] == "clarification" {
					var matches bool
					err := tx.QueryRow(`SELECT coalesce(json_extract(meta,'$.decisionId')=? AND json_extract(meta,'$.type')='clarification' AND body=? AND recalled_at IS NULL,0)
					  FROM messages WHERE group_id=? AND seq=?`, req.meta["decisionId"], req.Text, gid, oseq).Scan(&matches)
					if err != nil {
						return err
					}
					if !matches {
						return errf(409, "decision_changed", "这条追问已更改或撤回，请刷新后查看")
					}
				}
				msg, dup = list[0], true
				msg["new"] = false
				return nil
			}
		}
		if len(req.fwdSeqs) != 0 {
			if err := s.checkForward(tx, a, req); err != nil {
				return err
			}
		}
		var lastRead, lastSeq int64
		tx.QueryRow(`SELECT m.last_read_seq,g.last_seq,g.kind FROM members m JOIN groups g ON g.id=m.group_id WHERE m.group_id=? AND m.principal_id=?`, gid, a.ID).Scan(&lastRead, &lastSeq, &gkind)
		var replyHop int64 = -1
		var replyAuthor, replyKind string
		if req.ReplyTo != nil {
			var rh int64
			var ra, rk sql.NullString
			var rec sql.NullInt64
			err := tx.QueryRow(`SELECT m.hop,m.author_id,p.kind,m.recalled_at FROM messages m LEFT JOIN principals p ON p.id=m.author_id WHERE m.group_id=? AND m.seq=?`, gid, *req.ReplyTo).Scan(&rh, &ra, &rk, &rec)
			if errors.Is(err, sql.ErrNoRows) {
				return errf(400, "reply_not_found", "要回复的消息不存在").with("reason", "not_found")
			} else if err != nil {
				return err
			}
			if rec.Valid {
				return errf(400, "reply_not_found", "要回复的消息已撤回").with("reason", "recalled")
			}
			replyHop, replyAuthor, replyKind = rh, ra.String, rk.String
			// v1.4.6: an agent may answer a person only if that message was aimed at it (an @, a reply
			// to it, a DM, or @all). An agent that read the group on its own and answered a question put
			// to someone else (QuantCockpit, 12-09) is refused; the person is not left with two answers.
			if a.isAgent() && replyKind == "human" {
				var aimed int
				tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM mentions WHERE target_id=? AND group_id=? AND seq=?)`, a.ID, gid, *req.ReplyTo).Scan(&aimed)
				if aimed == 0 {
					return errf(403, "not_addressed", "#%d 没有 @ 你，你不能回复它；只回复 @ 你、回复你或私聊你的消息", *req.ReplyTo)
				}
			}
		}
		if brief {
			// A substantive reply or a recall may have raced the snapshot.
			var pending bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM direct_requests d JOIN messages m ON m.group_id=d.group_id AND m.seq=d.seq WHERE d.group_id=? AND d.seq=? AND d.agent_id=?
			  AND m.recalled_at IS NULL AND `+viaCommandsSQL("m")+` AND NOT EXISTS(SELECT 1 FROM request_replies r WHERE r.group_id=d.group_id AND r.seq=d.seq AND r.agent_id=d.agent_id))`,
				gid, *req.ReplyTo, a.ID).Scan(&pending); err != nil {
				return err
			}
			if !pending || !s.canCommand(tx, replyAuthor, a.ID, gid) {
				return errf(409, "handled", "请求已处理或失效")
			}
		}
		if a.isAgent() && !req.IgnoreNew {
			top := lastSeq
			if req.Until != nil && *req.Until < top {
				top = *req.Until
			}
			var cnt int
			tx.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND seq>? AND seq<=? AND (author_id IS NULL OR author_id<>?)`, gid, lastRead, top, a.ID).Scan(&cnt)
			if cnt > 0 {
				var upto int64
				tx.QueryRow(`SELECT MAX(seq) FROM (SELECT seq FROM messages WHERE group_id=? AND seq>? AND seq<=? AND (author_id IS NULL OR author_id<>?) ORDER BY seq LIMIT 20)`, gid, lastRead, top, a.ID).Scan(&upto)
				list, err := s.fetchMessages(tx, a, gid, `m.seq IN (SELECT seq FROM messages WHERE group_id=?1 AND seq>?2 AND seq<=?3 AND (author_id IS NULL OR author_id<>?4) ORDER BY seq LIMIT 20)`, lastRead, top, a.ID)
				if err != nil {
					return err
				}
				if err := s.advanceRead(tx, after, gid, a.ID, upto); err != nil {
					return err
				}
				conflict = errf(409, "new_messages", "发送前群里有 %d 条你还没读的新消息，请先看完再决定是否发送（或带 ignoreNew:true 强制发送）", cnt).
					with("messages", list).with("lastSeq", lastSeq)
				return nil
			}
		}
		// Members for mention resolution.
		rows, err := tx.Query(`SELECT p.id,p.kind,m.nick,COALESCE(p.owner_id,''),p.disabled FROM members m JOIN principals p ON p.id=m.principal_id WHERE m.group_id=?`, gid)
		if err != nil {
			return err
		}
		for rows.Next() {
			var x gm
			var dis int
			rows.Scan(&x.id, &x.kind, &x.nick, &x.owner, &dis)
			x.disabled = dis != 0
			ms = append(ms, x)
		}
		rows.Close()
		byID := map[string]gm{}
		for _, m := range ms {
			byID[m.id] = m
		}
		if req.VisualTarget != "" {
			if !a.isHuman() || gkind != "group" || !(strings.HasPrefix(routingText, "[Visualize] ") || routingText == "[Visualize]" && len(req.Files) > 0) || req.ExpectedAgents == nil {
				return badRequest("请重新选择交互视图的接收人")
			}
			member := byID[req.VisualTarget]
			if member.kind != "agent" || member.disabled || !s.canCommand(tx, a.ID, member.id, gid) {
				return errf(409, "target_changed", "接收人或权限有变化，请核对后再发")
			}
			req.Mentions = append(req.Mentions, member.id)
		}
		ids, all, unmatched := parseMentions(routingText, req.Mentions, ms)
		allOK := (all || req.MentionAll) && a.isHuman() && isManager(role) && gkind == "group"
		seen := map[string]bool{a.ID: true}
		addT := func(id, reason string) {
			if !seen[id] {
				seen[id] = true
				targets = append(targets, target{id: id, nick: byID[id].nick, reason: reason})
			}
		}
		for _, id := range ids {
			if id != a.ID {
				mentioned = append(mentioned, obj{"id": id, "nick": byID[id].nick})
			}
			addT(id, "mention")
		}
		if allOK {
			for _, m := range ms {
				if m.kind == "agent" {
					addT(m.id, "mention")
				}
			}
		}
		// Replies notify the replied-to author (addT skips self-replies). Since v0.3.3 an agent's
		// reply to another agent's message does not wake it: agents @ explicitly to hand work on.
		// v0.4.0: unless the reply asks it something (isQuestionText), so a question isn't left hanging.
		// v0.7.0: in a bot's workspace every reply wakes the one replied to (a helper's delivery wakes the bot).
		if replyAuthor != "" && (replyKind == "human" || (replyKind == "agent" && (a.isHuman() || isQuestionText(routingText) || s.workspaceBot(tx, gid) != ""))) {
			addT(replyAuthor, "reply")
		}
		if gkind == "dm" {
			for _, m := range ms {
				addT(m.id, "dm")
			}
		}
		if a.isHuman() && req.ExpectedAgents != nil && !sameRecipients(req.ExpectedAgents, targets, byID) {
			return errf(409, "target_changed", "接收人或权限有变化，请核对后再发")
		}
		// An explicitly selected Swarm lead must be the only agent woken.
		// Text pasted after choosing the lead can still contain real @nicks.
		if a.isHuman() && len(req.Mentions) > 0 && (strings.HasPrefix(routingText, "[Swarm] ") || strings.HasPrefix(routingText, "[Visualize] [Swarm] ")) {
			if len(req.Mentions) != 1 || byID[req.Mentions[0]].kind != "agent" || all || req.MentionAll {
				return badRequest("请只点名一名主管，由主管统一派工")
			}
			for _, recipient := range targets {
				if byID[recipient.id].kind == "agent" && recipient.id != req.Mentions[0] {
					return badRequest("请只点名一名主管，由主管统一派工")
				}
			}
		}
		if len(unmatched) > 0 {
			var nicks []string
			for _, m := range ms {
				if m.id != a.ID {
					nicks = append(nicks, m.nick)
				}
			}
			sep := s.ta(a, "、")
			hint = s.ta(a, "没有找到成员：%s。可用的昵称：%s", strings.Join(unmatched, sep), strings.Join(nicks, sep))
		}
		if req.saveDecision != nil && a.isAgent() {
			if err := checkDirections(tx, a); err != nil {
				return err
			}
		}
		if a.TokenKind == "run" && a.Commander {
			for _, t := range targets {
				if byID[t.id].kind == "agent" && s.canCommand(tx, a.ID, t.id, gid) {
					if err := checkDirections(tx, a); err != nil {
						return err
					}
					break
				}
			}
		}
		// hop
		if a.isAgent() {
			base := int64(-1)
			var ch sql.NullInt64
			if a.RunWake != "" {
				tx.QueryRow(`SELECT cause_hop FROM wakes WHERE id=? AND agent_id=?`, a.RunWake, a.ID).Scan(&ch)
			}
			if !ch.Valid {
				tx.QueryRow(`SELECT MAX(cause_hop) FROM wakes WHERE agent_id=? AND created_at>?`, a.ID, now()-10*time.Minute.Milliseconds()).Scan(&ch)
			}
			if ch.Valid {
				base = ch.Int64
			}
			hop = 1 + max(base, replyHop)
		}
		if err := tx.QueryRow(`UPDATE groups SET last_seq=last_seq+1 WHERE id=? RETURNING last_seq`, gid).Scan(&seq); err != nil {
			return err
		}
		var replyTo any
		if req.ReplyTo != nil {
			replyTo = *req.ReplyTo
		}
		if err := s.stampRelay(tx, a, gid, seq, &req, ids, all || req.MentionAll); err != nil {
			return err
		}
		var metaJSON any
		if req.meta != nil {
			b, _ := json.Marshal(req.meta)
			metaJSON = string(b)
		}
		at := now()
		if _, err := tx.Exec(`INSERT INTO messages(group_id,seq,author_id,kind,body,reply_to,hop,mention_all,op_key,created_at,via,meta,authority_version) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			gid, seq, a.ID, "text", req.Text, replyTo, hop, b2i(allOK), nullStr(req.OpKey), at, viaFor(a, r), metaJSON, a.AuthorityVersion); err != nil {
			return err
		}
		if req.saveDecision != nil {
			if err := req.saveDecision(tx, seq); err != nil {
				return err
			}
		}
		for _, f := range req.fwdFiles {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO forwarded_files(file_id,group_id,seq) SELECT id,?,? FROM files WHERE id=?`, gid, seq, f); err != nil {
				return err
			}
		}
		for _, t := range targets {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO mentions(target_id,group_id,seq,reason) VALUES(?,?,?,?)`, t.id, gid, seq, t.reason); err != nil {
				return err
			}
		}
		if err := messageEffect(tx, a, gid, seq, req); err != nil {
			return err
		}
		if err := s.recordRequests(tx, after, a, gid, seq, at, req, targets, byID, ids, allOK); err != nil {
			return err
		}
		scoped := false
		for _, f := range req.Files {
			var scope string
			err := tx.QueryRow(`UPDATE files SET group_id=?1,seq=?2,file_task_id=?3,series=coalesce(nullif(?4,''),name),
 version=1+coalesce((SELECT max(v.version) FROM files v WHERE v.group_id=?1 AND v.file_task_id=?3 AND v.series=coalesce(nullif(?4,''),files.name)),0)
 WHERE id=?5 AND uploader_id=?6 AND group_id IS NULL AND upload_group IN ('',?1) RETURNING upload_group`, gid, seq, req.FileTaskID, req.FileSeries, f, a.ID).Scan(&scope)
			if errors.Is(err, sql.ErrNoRows) {
				return badRequest("附件 %s 不存在或已被使用", f)
			}
			if err != nil {
				return err
			}
			scoped = scoped || scope != ""
		}
		if len(req.Files) > 0 {
			if err := s.validateFilePost(tx, a, gid, req, scoped); err != nil {
				return err
			}
		}
		// Sending is not evidence that intervening messages were visible.
		advance := true
		if lastRead+1 < seq {
			var others int
			tx.QueryRow(`SELECT COUNT(*) FROM messages WHERE group_id=? AND seq>? AND seq<? AND (author_id IS NULL OR author_id<>?)`, gid, lastRead, seq, a.ID).Scan(&others)
			advance = others == 0
		}
		if advance {
			if _, err := tx.Exec(`UPDATE members SET last_read_seq=? WHERE group_id=? AND principal_id=?`, seq, gid, a.ID); err != nil {
				return err
			}
		}
		list, err := s.fetchMessages(tx, a, gid, `m.seq=?2`, seq)
		if err != nil {
			return err
		}
		msg = list[0]
		human := cloneMsg(msg)
		if err := s.emit(tx, after, gid, "message", human); err != nil {
			return err
		}
		if req.saveDelegation != nil {
			return req.saveDelegation(tx, after, seq)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if conflict != nil {
		return nil, conflict
	}
	if dup {
		return obj{"message": msg, "duplicate": true, "mentioned": []obj{}, "woken": []string{}, "notWoken": []obj{}}, nil
	}
	if a.isHuman() {
		s.rl.reset(budgetKey(a.ID, gid))
	}
	woken, notWoken := s.wk.dispatch(a, gid, seq, hop, targets, ms, req.meta["type"] == "clarification")
	if !req.noPush {
		pushText := routingText
		if req.meta != nil && req.meta["type"] == "forward" && strings.TrimSpace(pushText) == "" {
			pushText = s.t("[聊天记录]")
		}
		s.schedulePush(a, gid, seq, pushText, targets, ms)
	}
	res := obj{"message": msg, "mentioned": mentioned, "woken": woken, "notWoken": notWoken}
	if hint != "" {
		res["mentionHint"] = hint
	}
	return res, nil
}

// cloneMsg returns the human-perspective copy stored in events.
func cloneMsg(m obj) obj {
	out := obj{}
	for k, v := range m {
		out[k] = v
	}
	if au, ok := m["author"].(obj); ok {
		cp := obj{}
		for k, v := range au {
			cp[k] = v
		}
		cp["isYourOwner"], cp["canCommandYou"] = false, false
		out["author"] = cp
	}
	out["new"] = true
	return out
}

// questionWords mark a request for an answer even without a question mark.
// i18n-ignore: matched against Chinese message text.
var questionWords = []string{"请确认", "请回复", "请决定", "请拍板", "请答复", "请告知", "是否", "要不要", "能不能", "可不可以", "行不行"}

// isQuestionText reports whether text asks something: a question mark or a question word
// outside code (fenced blocks and inline `code` are skipped, they often hold "?" in URLs or regexes).
func isQuestionText(text string) bool {
	var b strings.Builder
	parts := strings.Split(text, "```")
	for i := 0; i < len(parts); i += 2 {
		inl := strings.Split(parts[i], "`")
		for j := 0; j < len(inl); j += 2 {
			b.WriteString(inl[j])
			b.WriteByte('\n')
		}
	}
	t := b.String()
	// URLs carry "?" in query strings.
	for _, f := range strings.Fields(t) {
		if strings.Contains(f, "://") {
			t = strings.Replace(t, f, " ", 1)
		}
	}
	if strings.ContainsAny(t, "?？") { // i18n-ignore
		return true
	}
	for _, w := range questionWords {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// silentPrefixes mark an agent's "no reply" answer (v0.3.3); matched after trimming and after
// stripping leading "（回复 #n）" prefixes. The listener applies the same rule before posting.
var silentPrefixes = []string{"[SILENT]", "[silent]", "[静默]", "【静默】"} // i18n-ignore: protocol markers

// isSilentText reports whether text is an agent's silent marker rather than a real message.
// unescapeNewlines (v1.2.3): an agent that sends with `send "a\n\nb"` from a shell gets the two
// characters backslash and n, not a line break (double quotes don't translate them), and the whole
// message shows as one line. When the text has a literal \n but no real line break at all, turn
// them into line breaks, leaving `code` spans alone (a \n there is meant literally). Text that
// already has real line breaks is left as written.
func unescapeNewlines(text string) string {
	if strings.Contains(text, "\n") || !strings.Contains(text, `\n`) {
		return text
	}
	parts := strings.Split(text, "`")
	for i := 0; i < len(parts); i += 2 { // even parts are outside backticks
		p := strings.ReplaceAll(parts[i], `\r\n`, "\n")
		parts[i] = strings.ReplaceAll(p, `\n`, "\n")
	}
	return strings.Join(parts, "`")
}

func isSilentText(text string) bool {
	t := strings.TrimSpace(text)
	for {
		rest, ok := stripReplyPrefix(t)
		if !ok {
			break
		}
		t = rest
	}
	if t == "SILENT" {
		return true
	}
	for _, p := range silentPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// stripReplyPrefix removes one leading "（回复 #n）" (full- or half-width parentheses, optional
// spaces) and the whitespace after it.
func stripReplyPrefix(t string) (string, bool) {
	var close string
	switch {
	case strings.HasPrefix(t, "（"): // i18n-ignore: protocol prefix
		t, close = t[len("（"):], "）" // i18n-ignore
	case strings.HasPrefix(t, "("):
		t, close = t[1:], ")"
	default:
		return "", false
	}
	t = strings.TrimLeft(t, " ")
	switch {
	case strings.HasPrefix(t, "回复"): // i18n-ignore
		t = t[len("回复"):] // i18n-ignore
	case len(t) >= 8 && strings.EqualFold(t[:8], "reply to"): // the English prompt's "(reply to #N)"
		t = t[8:]
	default:
		return "", false
	}
	t = strings.TrimLeft(t, " ")
	if !strings.HasPrefix(t, "#") {
		return "", false
	}
	t = t[1:]
	n := 0
	for n < len(t) && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	if n == 0 {
		return "", false
	}
	t = strings.TrimLeft(t[n:], " ")
	if !strings.HasPrefix(t, close) {
		return "", false
	}
	return strings.TrimSpace(t[len(close):]), true
}
