package server

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// A project is an existing PiChat group/workspace. A memory grants no
// access to its source and is never an approval, command or task state.
type memory struct {
	ID, Agent, Content, Source, Category, Group, Topic, State string
	Task, Role, SupersededBy, LessonKey, GroupName            string
	CreatedAt, UpdatedAt, Seq, ExpiresAt, Revision, Authority int64
	Confirmed, Shared, Live                                   bool
	Uses, Proofs                                              int
	Reference, Title                                          string
}

func (m memory) status(at int64) string {
	if m.State == "superseded" || m.State == "revoked" {
		return m.State
	}
	if !m.Live {
		return "revoked"
	}
	if m.ExpiresAt > 0 && m.ExpiresAt <= at {
		return "expired"
	}
	return m.State
}

func (m memory) json() obj {
	return obj{"id": m.ID, "content": m.Content, "source": m.Source, "createdAt": m.CreatedAt, "updatedAt": m.UpdatedAt,
		"category": m.Category, "topic": m.Topic, "groupId": m.Group, "groupName": m.GroupName, "state": m.status(now()),
		"sourceSeq": m.Seq, "taskId": m.Task, "expiresAt": m.ExpiresAt, "revision": m.Revision, "confirmed": m.Confirmed,
		"shared": m.Shared, "supersededBy": m.SupersededBy, "role": m.Role, "selections": m.Uses, "derived": m.LessonKey != "", "verifiedTasks": m.Proofs, "exampleTaskId": m.Reference, "taskTitle": m.Title}
}

const memorySelect = `SELECT m.id,m.agent_id,m.content,m.source,m.created_at,m.updated_at,m.category,m.group_id,m.source_seq,
    m.source_task,m.topic,m.state,m.expires_at,m.revision,m.superseded_by,m.memory_role,m.authority,m.confirmed,m.shared,m.lesson_key,
    coalesce(g.name,''), (SELECT count(*) FROM memory_selections ms WHERE ms.memory_id=m.id AND ms.revision=m.revision),
    coalesce(p.disabled=0 AND p.deleted_at IS NULL AND p.successor_id IS NULL
      AND (m.group_id='' OR EXISTS(SELECT 1 FROM members b WHERE b.principal_id=p.id AND b.group_id=m.group_id))
      AND (m.source='owner' OR m.authority=p.handoff_note_seq)
      AND (m.source_seq=0 OR EXISTS(SELECT 1 FROM messages msg WHERE msg.group_id=m.group_id AND msg.seq=m.source_seq AND msg.recalled_at IS NULL))
      AND (m.source_task='' OR EXISTS(SELECT 1 FROM live_tasks t WHERE t.id=m.source_task AND t.group_id=m.group_id AND t.status!='cancelled')),0)
    , CASE WHEN m.lesson_key!='' THEN (SELECT count(*) FROM live_memory_proofs f WHERE f.memory_id=m.id AND f.verified) ELSE 0 END,
    CASE WHEN m.lesson_key!='' THEN coalesce((SELECT f.task_id FROM live_memory_proofs f WHERE f.memory_id=m.id ORDER BY f.verified DESC,f.event_id DESC LIMIT 1),'') ELSE m.source_task END,
    CASE WHEN m.lesson_key!='' THEN coalesce((SELECT f.title FROM live_memory_proofs f WHERE f.memory_id=m.id ORDER BY f.verified DESC,f.event_id DESC LIMIT 1),'')
     ELSE coalesce((SELECT title FROM live_tasks t WHERE t.id=m.source_task AND t.group_id=m.group_id),'') END
    FROM bot_memories m JOIN principals p ON p.id=m.agent_id LEFT JOIN groups g ON g.id=m.group_id `

func readMemories(q querier, clause string, args ...any) ([]memory, error) {
	rows, err := q.Query(memorySelect+clause+" ORDER BY m.updated_at DESC,m.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory
	for rows.Next() {
		var m memory
		if err := rows.Scan(&m.ID, &m.Agent, &m.Content, &m.Source, &m.CreatedAt, &m.UpdatedAt, &m.Category, &m.Group, &m.Seq, &m.Task,
			&m.Topic, &m.State, &m.ExpiresAt, &m.Revision, &m.SupersededBy, &m.Role, &m.Authority, &m.Confirmed, &m.Shared,
			&m.LessonKey, &m.GroupName, &m.Uses, &m.Live, &m.Proofs, &m.Reference, &m.Title); err != nil {
			return nil, err
		}
		if m.LessonKey != "" {
			m.Live = m.Live && m.Reference != ""
			// Never promote a free-form suggestion or the author's own opinion.
			if m.State == "candidate" && m.Proofs >= 2 && !m.Confirmed {
				m.State = "active"
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Server) getAgentMemories(c *ctx) (any, error) {
	id := c.r.PathValue("id")
	if err := s.ownAgent(s.db.R, c.a, id); err != nil {
		return nil, err
	}
	p, err := loadMemoryPolicy(s.db.R, id)
	if err != nil {
		return nil, err
	}
	ms, err := readMemories(s.db.R, "WHERE m.agent_id=?", id)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, m := range ms {
		out = append(out, m.json())
	}
	rows, err := s.db.R.Query(`SELECT g.id,g.name,g.kind FROM groups g
        JOIN members a ON a.group_id=g.id AND a.principal_id=? JOIN members o ON o.group_id=g.id AND o.principal_id=?
        ORDER BY g.name,g.id`, id, c.a.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []obj{}
	for rows.Next() {
		var gid, name, kind string
		if err := rows.Scan(&gid, &name, &kind); err != nil {
			return nil, err
		}
		groups = append(groups, obj{"id": gid, "name": name, "kind": kind})
	}
	return obj{"memories": out, "groups": groups, "policy": p}, rows.Err()
}

func memoryRole(q querier, a *actor) (string, error) {
	if a.DispatchRole == "reviewer" {
		return "reviewer", nil
	}
	if a.ExecutionID != "" {
		var review bool
		if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_task_briefs b LEFT JOIN tasks t ON t.id=b.task_id
          WHERE b.agent_id=? AND b.execution_id=? AND b.group_id=? AND (b.role='reviewer' OR coalesce(t.review_of,'')<>''))`,
			a.ID, a.ExecutionID, a.RunLabel).Scan(&review); err != nil {
			return "", err
		}
		if review {
			return "reviewer", nil
		}
	}
	return "work", nil
}

func (s *Server) roomMemories(q querier, a *actor, includeCandidates bool) ([]memory, error) {
	if opsAllowed(a) != nil {
		return nil, nil
	}
	if ok, err := canUseMemory(q, a, false); err != nil || !ok {
		return nil, err
	}
	gid := ""
	if a.TokenKind == "run" {
		gid = a.RunLabel
		if _, err := s.role(q, a, gid); err != nil {
			return nil, err
		}
	}
	role, err := memoryRole(q, a)
	if err != nil {
		return nil, err
	}
	ms, err := readMemories(q, `WHERE (m.agent_id=?1 AND (m.group_id=?2 OR m.group_id='' AND m.source='owner')
        OR m.shared=1 AND m.group_id=?2 AND ?2<>'' AND p.owner_id=?3 AND m.confirmed=1
           AND NOT EXISTS(SELECT 1 FROM memory_policies pol WHERE pol.agent_id=m.agent_id AND pol.read_enabled=0))
        AND m.state IN ('active','candidate')`, a.ID, gid, a.OwnerID)
	if err != nil {
		return nil, err
	}
	at := now()
	out := ms[:0]
	for _, m := range ms {
		state := m.status(at)
		if m.Category == "legacy" || state != "active" && !(includeCandidates && state == "candidate" && m.Agent == a.ID && role != "reviewer") {
			continue
		}
		if m.Role != "" && m.Role != role {
			continue
		}
		if role == "reviewer" && (!m.Confirmed || m.Category == "handoff" || m.Category == "lesson" && m.Source != "owner") {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

const maxRecall = 3
const recallBudget = 600

func memoryTerms(s string) []string {
	words, codes := tidyTerms(strings.ToLower(truncRunes(s, 2000)))
	return append(words, codes...)
}

// Rank after permission checks, across the entire allowed collection. Omit
// an oversized rule rather than truncating away a caveat or a negation.
func selectMemories(ms []memory, subject string, at int64) []memory {
	terms := map[string]bool{}
	for _, w := range memoryTerms(subject) {
		terms[w] = true
	}
	type scored struct {
		m     memory
		score int
	}
	var pool []scored
	for _, m := range ms {
		if m.status(at) != "active" || m.Category == "handoff" || m.Category == "legacy" || unsafeMemory(m.Content) {
			continue
		}
		score := 0
		for _, w := range memoryTerms(m.Content) {
			if terms[w] {
				score++
			}
		}
		topic := 0
		for _, w := range memoryTerms(m.Topic) {
			if terms[w] {
				topic++
			}
		}
		if m.Topic != "" && topic == 0 || score+topic == 0 && m.Category == "lesson" {
			continue
		}
		score = min(score, 10) + min(topic, 5)*4
		if m.Confirmed {
			score += 24
		}
		if m.Source == "owner" {
			score += 5
		}
		if m.Category == "preference" {
			score += 3
		}
		if m.Group != "" {
			score += 2
		}
		pool = append(pool, scored{m, score})
	}
	slices.SortStableFunc(pool, func(a, b scored) int { return b.score - a.score })
	seen := map[string]bool{}
	out := []memory{}
	left := recallBudget
	for _, x := range pool {
		m := x.m
		k := strings.ToLower(strings.Join(strings.Fields(m.Content), ""))
		n := utf8.RuneCountInString(m.Content)
		if n > left || seen[k] {
			continue
		}
		out = append(out, m)
		seen[k] = true
		left -= n
		if len(out) >= maxRecall {
			break
		}
	}
	return out
}

// Topic is an optional, explicit convention key. Different live values
// for the same key are ambiguous. Never let recency resolve a contradiction.
func consistentMemories(ms []memory) ([]memory, bool) {
	at := now()
	values := map[string]string{}
	conflicts := map[string]bool{}
	key := func(m memory) string {
		if m.Category != "rule" && m.Category != "preference" {
			return ""
		}
		return strings.ToLower(strings.Join(strings.Fields(m.Topic), " "))
	}
	for _, m := range ms {
		k := key(m)
		if k == "" || m.status(at) != "active" {
			continue
		}
		if v, ok := values[k]; ok && v != m.Content {
			conflicts[k] = true
		}
		values[k] = m.Content
	}
	if len(conflicts) == 0 {
		return ms, false
	}
	out := ms[:0]
	for _, m := range ms {
		if !conflicts[key(m)] {
			out = append(out, m)
		}
	}
	return out, true
}

func promptMemory(m memory) obj {
	return obj{"id": m.ID, "content": m.Content, "category": m.Category, "source": m.Source, "confirmed": m.Confirmed, "updatedAt": m.UpdatedAt}
}

// /me is also called by old listeners, terminals and probes. Never send a
// room's context there. Only return an explicit all-room preference, and
// this execution's own handoff so old clients can verify a session reset.
func (s *Server) legacyMemories(a *actor) []obj {
	out := []obj{}
	if opsAllowed(a) != nil {
		return out
	}
	if ok, err := canUseMemory(s.db.R, a, false); err != nil || !ok {
		return out
	}
	ms, err := readMemories(s.db.R, `WHERE m.agent_id=?1 AND m.state='active' AND
      ((m.group_id='' AND m.source='owner' AND m.category='preference') OR
       (m.group_id=?2 AND m.category='handoff' AND EXISTS(SELECT 1 FROM run_effects e WHERE
        e.agent_id=?1 AND e.execution_id=?3 AND e.kind='memory' AND e.ref=m.id)))`, a.ID, a.RunLabel, a.ExecutionID)
	if err != nil {
		return out
	}
	ms, _ = consistentMemories(ms)
	for _, m := range selectMemories(ms, "", now()) {
		out = append(out, promptMemory(m))
	}
	for _, m := range ms {
		if m.Category == "handoff" && m.status(now()) == "active" {
			out = append(out, promptMemory(m))
			break
		}
	}
	return out
}

func (s *Server) recallWork(tx *sql.Tx, a *actor, x workTrigger, task *taskRow, role string, out obj, external bool) error {
	var dm bool
	var joined int64
	if err := tx.QueryRow(`SELECT coalesce(g.dm_key IN (?3||'|'||?2,?2||'|'||?3),0),m.joined_at
         FROM groups g JOIN members m ON g.id=m.group_id WHERE g.id=?1 AND m.principal_id=?2`, a.RunLabel, a.ID, a.OwnerID).Scan(&dm, &joined); err != nil {
		return err
	}
	p, err := loadMemoryPolicy(tx, a.ID)
	if err != nil {
		return err
	}
	out["adaptive"], out["showBrief"], out["memoryRead"], out["memoryExtract"] = p.Brief, p.Brief, p.Read && !external, p.Extract && !external
	if !dm || task != nil || external || a.RunTier == "restricted" {
		if _, err := tx.Exec("UPDATE tokens SET run_session=NULL WHERE principal_id=? AND kind='run' AND label=? AND execution_id=? AND run_session IS NOT NULL", a.ID, a.RunLabel, a.ExecutionID); err != nil {
			return err
		}
	}
	// Include the visible set rather than the selected three: changing the
	// question should not reset a session. Expiry/revocation must reset it.
	policy := sha256.New()
	fmt.Fprintf(policy, "%s/%s/%d/%d/%s/%s", a.ID, a.RunLabel, joined, a.AuthorityVersion, a.RunTier, role)
	fmt.Fprintf(policy, "/%d/%t", p.generation, external)
	if task != nil {
		fmt.Fprintf(policy, "/%s/%d/%d/%d", task.ID, task.CycleCount, task.ScopeVersion, task.DeliverySeq)
	}
	selected := []obj{}
	if !external && opsAllowed(a) == nil {
		ms, err := s.roomMemories(tx, a, false)
		if err != nil {
			return err
		}
		var handoff bool
		for _, m := range ms {
			fmt.Fprintf(policy, "/%s.%d", m.ID, m.Revision)
			if m.Category == "handoff" && dm && task == nil && !handoff {
				out["previousHandoff"] = m.Content
				handoff = true
			}
		}
		ms, conflict := consistentMemories(ms)
		if conflict {
			out["memoryConflict"] = true
		}
		subject := x.body
		if task != nil {
			subject = task.Title + " " + task.Goal + " " + task.Note + " " + task.BlockedBy + " " + subject
		}
		for _, m := range selectMemories(ms, subject, now()) {
			selected = append(selected, promptMemory(m))
			if _, err := tx.Exec(`INSERT INTO memory_selections(memory_id,agent_id,execution_id,revision,selected_at)
                 VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, m.ID, a.ID, a.ExecutionID, m.Revision, now()); err != nil {
				return err
			}
		}
	}
	out["memories"] = selected
	out["contextKey"] = fmt.Sprintf("%x", policy.Sum(nil))[:24]
	out["ownerDM"] = dm
	return nil
}
