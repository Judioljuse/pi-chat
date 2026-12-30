package server

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A task reading is plain text for one viewer. It is never used for permissions,
// grouping, prompts to workers, checklists, edit forms or approval scope.
type taskReading struct {
	Title       string          `json:"title"`
	Line        string          `json:"line,omitempty"`
	Topic       string          `json:"topic,omitempty"`
	Next        string          `json:"next,omitempty"`
	Category    string          `json:"category,omitempty"`
	Background  string          `json:"background,omitempty"`
	Description string          `json:"description,omitempty"`
	Progress    string          `json:"progress,omitempty"`
	Blocker     string          `json:"blocker,omitempty"`
	Delivery    string          `json:"delivery,omitempty"`
	Related     *taskComparison `json:"related,omitempty"`
}
type tidySuggestion struct {
	taskReading
	Pos           int    `json:"pos"`
	BlockerQuote  string `json:"blockerQuote"`
	ProgressQuote string `json:"progressQuote"`
	DeliveryQuote string `json:"deliveryQuote"`
	ObsoleteQuote string `json:"obsoleteQuote"`
	CategoryQuote string `json:"categoryQuote"`
	RelatedPos    int    `json:"relatedPos"`
	Relation      string `json:"relation"`
	PeerQuote     string `json:"peerQuote"`
	Comparison    string `json:"comparison"`
}

func attachTaskReadings(q querier, user string, ts []taskRow, out []obj) {
	readings, err := currentTaskReadings(q, user, ts)
	if err != nil {
		return
	}
	for i, r := range readings {
		out[i]["reading"] = r.public()
		if r.Category != "" {
			out[i]["historyHint"] = r.Category
		}
	}
}

// The list and both sides of incremental cleanup must agree about freshness,
// including the evidence supplied by a second task.
func currentTaskReadings(q querier, user string, ts []taskRow) (map[int]taskReading, error) {
	if len(ts) == 0 {
		return nil, nil
	}
	rows, err := q.Query(`SELECT r.task_id,r.digest,r.content FROM task_readings r
 JOIN principals p ON p.id=r.user_id AND p.kind='human'
 JOIN tasks t ON t.id=r.task_id JOIN members m ON m.group_id=t.group_id AND m.principal_id=r.user_id
 WHERE r.user_id=? AND r.task_id IN (SELECT value FROM json_each(?))`, user, mustJSON(historyIDs(ts)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := map[string]int{}
	pending := map[int]taskReading{}
	var ids []string
	for i := range ts {
		index[ts[i].ID] = i
	}
	for rows.Next() {
		var id, digest, raw string
		if err = rows.Scan(&id, &digest, &raw); err != nil {
			return nil, err
		}
		i, ok := index[id]
		if ok && matchesTaskDigest(&ts[i], digest) {
			var reading taskReading
			if json.Unmarshal([]byte(raw), &reading) == nil && reading.Title != "" {
				pending[i] = reading
				if reading.Related != nil {
					ids = append(ids, reading.Related.ID)
				}
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	cards := map[string]*taskRow{}
	if len(ids) > 0 {
		peers, err := scanTasks(q.Query(taskSelect+tidyVisible+` AND t.id IN (SELECT value FROM json_each(?2))`, user, mustJSON(ids)))
		if err != nil {
			return nil, err
		}
		for i := range peers {
			cards[peers[i].ID] = &peers[i]
		}
	}
	for i, r := range pending {
		if !r.current(&ts[i], cards) {
			delete(pending, i)
		}
	}
	return pending, nil
}

func tidyText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, s)
	return truncRunes(strings.Join(strings.Fields(s), " "), n)
}

type taskExcerpts struct{ source, delivery, rejection string }

// Only same-group, unrecalled messages directly linked on the card. No
// conversation search, cross-group origins, links to files or attachment bytes.
func readTaskExcerpts(tx *sql.Tx, t *taskRow) (taskExcerpts, error) {
	var x taskExcerpts
	if !t.SourceSeq.Valid && t.DeliverySeq == 0 && t.Rounds == 0 {
		return x, nil
	}
	err := tx.QueryRow(`SELECT
 coalesce((SELECT substr(body,1,700) FROM messages WHERE group_id=?1 AND seq=?2 AND recalled_at IS NULL AND kind='text'),''),
 coalesce((SELECT substr(body,1,1000) FROM messages WHERE group_id=?1 AND seq=?3 AND recalled_at IS NULL AND kind='text'),''),
 coalesce((SELECT substr(detail,1,500) FROM task_events WHERE task_id=?4 AND group_id=?1 AND kind='rejected' ORDER BY id DESC LIMIT 1),'')`,
		t.GroupID, t.SourceSeq, t.DeliverySeq, t.ID).Scan(&x.source, &x.delivery, &x.rejection)
	return x, err
}

// Long notes are often copied instructions followed by dated updates. Preserve
// both ends and mark the gap. Never elide text for the deletion proof itself.
func tidyExcerpt(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	text := []rune(s)
	return string(text[:limit*2/5]) + "\n[…]\n" + string(text[len(text)-limit*3/5:]) // i18n-ignore: ellipsis
}

// Best-effort protection for keys pasted into old run logs. Do this before a
// single excerpt reaches the selected listener. It does not make arbitrary
// business data public or replace the owner's choice of a trusted provider.
var (
	tidyKeys       = regexp.MustCompile(`(?i)\b(?:pc_|whs_|js_|sk-|gh[pousr]_|github_pat_)[a-z0-9._-]{12,}|\bbearer\s+[^\s,"'<>]+|https?://[^/\s:@]+:[^\s/@]+@|(?:password|passwd|api[_-]?key|access[_-]?token|secret|token)["']?\s*[:=]\s*["']?[^\s"';&,]+`)
	tidyPrivateKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
)

func maskTidySecrets(s string) string {
	if strings.Contains(s, "PRIVATE KEY-----") {
		s = tidyPrivateKey.ReplaceAllString(s, "[redacted]")
	}
	return tidyKeys.ReplaceAllString(s, "[redacted]")
}

func tidySource(t *taskRow, pos int, x taskExcerpts) obj {
	line, _ := workstreamPrefix(t.Title)
	proof := t.removalProof()
	if maskTidySecrets(proof) != proof {
		proof = ""
	}
	input := obj{"pos": pos, "title": t.Title, "line": line, "goal": t.Goal, "summary": t.HumanSummary, "note": tidyExcerpt(maskTidySecrets(t.Note), 1000), "status": t.Status,
		"createdAt": t.CreatedAt, "updatedAt": t.UpdatedAt, "progress": t.Progress, "request": tidyExcerpt(maskTidySecrets(x.source), 480),
		"delivery": x.delivery, "hasDelivery": t.DeliverySeq > 0, "canSuggestRemoval": proof != "",
		"decision": t.DecisionState, "reviewed": t.ReviewedBy != "", "needsReview": t.IndependentReview,
		"lastRejection": x.rejection, "reviewRounds": t.Rounds, "frozen": t.FreezeReason != ""}
	// Avoid repeating the title/specification in the same prompt.
	for _, key := range []string{"note", "goal", "summary", "progress", "request", "delivery", "lastRejection", "decision", "line"} {
		if v, _ := input[key].(string); v == "" || (key == "request" && (v == t.Title || strings.Contains(t.Note, v))) {
			delete(input, key)
		}
	}
	for _, key := range []string{"hasDelivery", "canSuggestRemoval", "reviewed", "needsReview", "frozen"} {
		if input[key] == false {
			delete(input, key)
		}
	}
	if t.Rounds == 0 {
		delete(input, "reviewRounds")
	}
	if proof != "" {
		input["removalEvidence"] = proof
	}
	if t.Status == "blocked" {
		if t.BlockedBy != "" {
			input["blockedBy"] = t.BlockedBy
		}
		if t.BlockedAt > 0 {
			input["blockedAt"] = t.BlockedAt
		}
	}
	for _, key := range []string{"title", "line", "goal", "progress", "delivery", "lastRejection", "blockedBy"} {
		if value, ok := input[key].(string); ok {
			input[key] = maskTidySecrets(value)
		}
	}
	return input
}

// The model cannot obsolete a task by providing its own rationale. Require
// verbatim evidence from the card itself and show the quote for human review.
func hasQuote(quote string, fields ...string) bool {
	if utf8.RuneCountInString(quote) < 2 || utf8.RuneCountInString(quote) > 200 {
		return false
	}
	for _, f := range fields {
		if strings.Contains(f, quote) {
			return true
		}
	}
	return false
}

// Check the surrounding sentence, not just the model's selected
// substring. “Approved” can be a verbatim span of “not approved”.
func supportsStatement(quote string, contradicted *regexp.Regexp, fields ...string) bool {
	if !hasQuote(quote, fields...) {
		return false
	}
	for _, text := range fields {
		from := strings.Index(text, quote)
		if from < 0 {
			continue
		}
		const ends = "。；;！!\n" // i18n-ignore: punctuation
		to := from + len(quote)
		if left := strings.LastIndexAny(text[:from], ends); left >= 0 {
			_, size := utf8.DecodeRuneInString(text[left:])
			from = left + size
		} else {
			from = 0
		}
		if right := strings.IndexAny(text[to:], ends); right >= 0 {
			to += right
		} else {
			to = len(text)
		}
		if !contradicted.MatchString(text[from:to]) {
			return true
		}
	}
	return false
}

func approvalSupported(t *taskRow, x taskExcerpts, quote string) bool {
	// Only a cited source may reach further back into an old note.
	for _, text := range []string{t.Progress, lastTaskNote(t.Note), x.delivery} {
		if claimsApproval.MatchString(text) && !uncertainApproval.MatchString(text) {
			return true
		}
	}
	return approvalEvidence.MatchString(quote) && supportsStatement(quote, uncertainApproval, t.Progress, t.Note, x.delivery)
}

// Two orders can be rewritten in the same call even when they are not
// peers. A quoted reason for one is not evidence for another order number.
// Keep distinct references in the comparison, never in the task's own facts.
func (r *taskReading) checkIdentifiers(t *taskRow, x taskExcerpts) {
	var known map[string]bool
	for _, field := range []*string{&r.Title, &r.Topic, &r.Line, &r.Background, &r.Description, &r.Progress, &r.Blocker, &r.Delivery, &r.Next} {
		for _, id := range tidyCaseCode.FindAllString(*field, -1) {
			if known == nil {
				known = make(map[string]bool)
				for _, source := range []string{t.Title, t.Note, t.Progress, t.Goal, t.BlockedBy, x.source, x.delivery, x.rejection} {
					for _, actual := range tidyCaseCode.FindAllString(source, -1) {
						known[strings.ToLower(actual)] = true
					}
				}
			}
			if !known[strings.ToLower(id)] {
				*field = ""
				break
			}
		}
	}
}

func (suggestion tidySuggestion) validate(t *taskRow, x taskExcerpts) (taskReading, string, bool) {
	r := suggestion.taskReading
	// A listener or imported file must never supply a trusted link.
	r.Related = nil
	r.Title = tidyText(r.Title, 80)
	if _, depth := workstreamPrefix(t.Title); depth > 0 {
		r.Title = tidySubject(r.Title)
	}
	if r.Title == "" || strings.HasPrefix(r.Title, "{") || strings.Contains(r.Title, "```") {
		return taskReading{}, "", false
	}
	r.Line = tidyText(r.Line, 48)
	r.Topic = tidyText(r.Topic, 28)
	if taskLabel.MatchString(r.Topic) || taskReference.MatchString(r.Topic) {
		r.Topic = ""
	}
	r.Next = tidyText(r.Next, 180)
	// A literal "no action" placeholder is not an instruction. Match the
	// entire value so that any actual follow-up still vetoes a suggestion.
	switch strings.ToLower(strings.TrimRight(r.Next, ".。")) { // i18n-ignore: punctuation
	case "无", "无需处理", "无需跟进", "无下一步", "none", "n/a", "no action required", "no further action", "no action needed": // i18n-ignore: empty model field
		r.Next = ""
	}
	if t.Status == "done" || t.FreezeReason != "" || (t.DecisionState != "open" && awaitingDecision.MatchString(r.Next)) ||
		strings.IndexFunc(r.Next, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) }) < 0 {
		r.Next = ""
	}
	if _, depth := workstreamPrefix(t.Title); depth == 0 {
		r.Line = ""
	}
	r.Background = tidyText(r.Background, 220)
	r.Description = tidyText(r.Description, 300)
	r.Progress = tidyText(r.Progress, 180)
	if (t.Progress == "" && x.delivery == "" && x.rejection == "" && !hasQuote(strings.TrimSpace(suggestion.ProgressQuote), t.Note)) || (t.DecisionState != "open" && awaitingDecision.MatchString(r.Progress)) {
		r.Progress = ""
	}
	r.Blocker = tidyText(r.Blocker, 200)
	r.checkIdentifiers(t, x)
	if t.ApprovalID == "" {
		// A cited historical approval may be in an earlier line, while
		// today's decision (if any) still has its own separate status.
		for _, field := range []struct {
			text  *string
			quote string
		}{
			{&r.Title, ""}, {&r.Topic, ""}, {&r.Line, ""}, {&r.Description, ""}, {&r.Background, ""},
			{&r.Blocker, suggestion.BlockerQuote}, {&r.Progress, suggestion.ProgressQuote},
			{&r.Delivery, suggestion.DeliveryQuote}, {&r.Next, ""},
		} {
			if claimsApproval.MatchString(*field.text) && !uncertainApproval.MatchString(*field.text) &&
				!approvalSupported(t, x, field.quote) {
				*field.text = ""
			}
		}
	}
	if r.Title == "" {
		r.Title = tidyText(maskTidySecrets(tidySubject(t.Title)), 80)
		if r.Title == "" {
			return taskReading{}, "", false
		}
	}
	bq := strings.TrimSpace(suggestion.BlockerQuote)
	// Some small models return the exact reason only in the quote field.
	// Accept a short, current excerpt as-is instead of inventing a cause.
	// A handoff, a pause, or a fact from a peer is not a blocking reason.
	if r.Blocker == "" && suggestion.Blocker == "" && t.Status == "blocked" &&
		activeCategory(suggestion.Category) && !quietCategory(t.historyHint()) &&
		hasQuote(bq, t.Progress, t.BlockedBy, lastTaskNote(t.Note), x.rejection) &&
		(bq == t.BlockedBy || stillOpen.MatchString(bq) || routineAlert.MatchString(bq) ||
			accessText.MatchString(bq) || evidenceText.MatchString(bq) || upstreamText.MatchString(bq) || returnedText.MatchString(bq)) {
		r.Blocker = tidyText(maskTidySecrets(bq), 200)
	}
	// A verbatim obstacle is already its own citation. Do not guess a
	// citation for a paraphrase, even if the topic seems obvious.
	if bq == "" && hasQuote(r.Blocker, t.Progress, t.BlockedBy, lastTaskNote(t.Note), x.rejection) {
		bq = r.Blocker
	}
	if t.Status != "blocked" || invalidAgentCause(bq, true) || !hasQuote(bq, t.BlockedBy, t.Note, t.Progress, x.rejection) ||
		(t.DecisionState != "open" && awaitingDecision.MatchString(r.Blocker)) {
		r.Blocker = ""
	}
	// Quoting a transfer or a pause alone cannot substantiate a different
	// problem. A later return or a separately documented issue still wins.
	if r.Blocker != "" && t.BlockedBy == "" &&
		(holdText.MatchString(bq) || handoffText.MatchString(bq)) &&
		!accessText.MatchString(t.Progress) && !evidenceText.MatchString(t.Progress) &&
		!explicitObstacle.MatchString(t.Progress) {
		if h := t.historyHint(); h == "deferred" || (h == "handoff" && !distinctIssue.MatchString(t.Progress)) {
			r.Blocker = ""
			if r.Progress == "" && hasQuote(bq, t.Progress) {
				r.Progress = tidyText(maskTidySecrets(bq), 180)
			}
		}
	}
	// The model sees facts, never a suggested class. A traceable current
	// reason outranks the keyword fallback, but cannot change a formal gate.
	r.Category = suggestion.category(t, r, bq, x.rejection)
	// Some providers put the obstacle verbatim in progress and omit both
	// blocker fields. Preserve the complete, current sentence, including any
	// remaining action. It does not validate a guessed category by itself.
	if t.Status == "blocked" && t.BlockedBy == "" && suggestion.Blocker == "" && bq == "" &&
		!quietCategory(r.hint(t)) && t.ProgressAt+1000 >= t.BlockedAt &&
		hasQuote(r.Progress, t.Progress) && utf8.RuneCountInString(t.Progress) <= 200 &&
		!doubt.MatchString(explicitObstacle.ReplaceAllString(t.Progress, "")) && !invalidAgentCause(t.Progress, true) &&
		(accessText.MatchString(r.Progress) || returnedText.MatchString(r.Progress) ||
			evidenceText.MatchString(r.Progress) || upstreamText.MatchString(r.Progress) ||
			explicitObstacle.MatchString(r.Progress)) {
		r.Blocker = tidyText(maskTidySecrets(t.Progress), 200)
		r.Progress = ""
	}
	if quietCategory(r.Category) {
		r.Blocker, r.Next = "", ""
	}
	r.Delivery = tidyText(r.Delivery, 240)
	dq := strings.TrimSpace(suggestion.DeliveryQuote)
	// A formal submission often records its limits as well as the actual
	// result ("drawings sent, permit not submitted"). Preserve the limits.
	// A plan in an ordinary note alone cannot establish a delivery.
	submitted := t.DeliverySeq > 0 && hasQuote(dq, x.delivery) &&
		(!recordedOutcome.MatchString(r.Delivery) || unfinishedResult.MatchString(r.Delivery))
	if t.historyHint() == "closedRecord" || t.DeliverySeq == 0 && t.Status != "done" ||
		!submitted && !supportsStatement(dq, unfinishedResult, x.delivery, t.Note, t.Progress) {
		r.Delivery = ""
	}
	quote := strings.TrimSpace(suggestion.ObsoleteQuote)
	if quote != "" && (quote != t.removalProof() || r.Blocker != "" || r.Next != "" || (r.Category != "" && r.Category != "historical")) {
		quote = ""
	}
	return r, quote, true
}

// A shared identifier can describe different actions. Do not replace a
// distinct task with the exact title of a candidate in another batch.
func (r *taskReading) keepDistinctTitle(t *taskRow, peers []tidyPeer) {
	for _, peer := range peers {
		if !strings.EqualFold(r.Title, tidySubject(peer.Title)) {
			continue
		}
		original := tidyText(maskTidySecrets(tidySubject(t.Title)), 80)
		if original != "" && !strings.EqualFold(original, r.Title) {
			r.Title = original
		}
		return
	}
}

// On a sparse card, the latest update may say what is missing without
// saying who owes it or what the original request was. Do not let a model
// turn the gap into an invented assignment. A private, user-supplied draft
// is separate from model inference and goes through the same fact checks.
func (r *taskReading) restrictSparseInference(t *taskRow, x taskExcerpts) {
	if t.Note != "" || t.Goal != "" || (x.source != "" && x.source != t.Title) || x.rejection != "" || x.delivery != "" {
		return
	}
	// On a sparse record a model can reduce the only explanation to a
	// noun. Prefer a short, current sentence to a fragment when it costs
	// little space. Never recover an unverified reason or an older update.
	if r.Blocker != "" && t.BlockedBy == "" && t.ProgressAt+1000 >= t.BlockedAt &&
		!strings.ContainsAny(t.Progress, "\r\n") && !claimsApproval.MatchString(t.Progress) {
		short, full := utf8.RuneCountInString(r.Blocker), utf8.RuneCountInString(t.Progress)
		if short <= 8 && full <= 72 && full >= 3*short && !invalidAgentCause(t.Progress, true) {
			r.Blocker = tidyText(maskTidySecrets(t.Progress), 200)
		}
	}
	for _, text := range []*string{&r.Background, &r.Description, &r.Next} {
		if !hasQuote(*text, t.Title, t.Progress, t.BlockedBy) {
			*text = ""
		}
	}
}

func (s tidySuggestion) category(t *taskRow, r taskReading, bq, rejection string) string {
	if t.Status == "done" || t.SwarmID != "" || t.DecisionState == "open" || t.FreezeReason != "" || (t.DeliverySeq > 0 && t.IndependentReview && t.ReviewedBy == "") {
		return ""
	}
	switch {
	case activeCategory(s.Category):
		if r.Blocker != "" && hasQuote(bq, t.Progress, t.BlockedBy, lastTaskNote(t.Note), rejection) {
			return s.Category
		}
	case quietCategory(s.Category):
		q := strings.TrimSpace(s.CategoryQuote)
		if utf8.RuneCountInString(q) >= 4 && !t.hasOpenSignal() && t.Risk != "high" && r.Blocker == "" && r.Next == "" &&
			!doubt.MatchString(watchText.ReplaceAllString(t.Progress+" "+t.BlockedBy+" "+lastTaskNote(t.Note), "")) &&
			(hasQuote(q, t.Progress, t.BlockedBy) || (t.Progress == "" && t.BlockedBy == "" && hasQuote(q, lastTaskNote(t.Note)))) {
			return s.Category
		}
	}
	// A rewrite may repeat the reason for a pause without claiming any
	// new work. Do not turn that alone into a request for confirmation.
	if r.Blocker != "" {
		hint := t.historyHint()
		if quietCategory(hint) && !(s.Category == "" && (hint == "deferred" || t.archivedAfterProgress())) {
			return "verify"
		}
	}
	return ""
}

func (r taskReading) hint(t *taskRow) string {
	if r.Category != "" {
		return r.Category
	}
	return t.historyHint()
}
