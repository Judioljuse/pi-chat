package server

import (
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// ID and Digest are private revalidation keys. A comparison is descriptive,
// separate from the authoritative dependencies and the task's own delivery.
type taskComparison struct {
	ID           string `json:"id,omitempty"`
	Digest       string `json:"digest,omitempty"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Quote        string `json:"quote,omitempty"`
	Summary      string `json:"summary,omitempty"`
	VerifiedLink bool   `json:"verifiedLink,omitempty"`
}

func (r taskReading) public() taskReading {
	if r.Related != nil {
		link := *r.Related
		link.ID, link.Digest = "", ""
		r.Related = &link
	}
	return r
}

func (r taskReading) current(t *taskRow, cards map[string]*taskRow) bool {
	if r.Related == nil {
		return true
	}
	p := cards[r.Related.ID]
	return p != nil && p.ID != t.ID && p.GroupID == t.GroupID && matchesTaskDigest(p, r.Related.Digest)
}

// One finished input does not resolve other dependencies. A missing one
// might be outside the three excerpts, have changed, or be inaccessible.
func completedInputs(t *taskRow, peers []tidyPeer) bool {
	if t.Status != "blocked" {
		return false
	}
	for _, id := range t.DependsOn {
		done := false
		for _, p := range peers {
			if p.id == id && p.Status == "done" {
				done = true
				break
			}
		}
		if !done {
			return false
		}
	}
	return true
}

func (s tidySuggestion) comparison(t *taskRow, peers []tidyPeer) *taskComparison {
	var fallback *taskComparison
	check := completedInputs(t, peers)
	fallbackPriority := 0
	for _, p := range peers {
		link := &taskComparison{ID: p.id, Digest: p.digest, Title: tidyText(p.Title, 120)}
		priority := 1
		switch p.Via {
		case "reference":
			if t.BlockedBy != p.id {
				break
			}
			fallthrough
		case "prerequisite":
			link.Kind = "dependency"
			if p.Status != "done" {
				priority = 3
			} else if check {
				link.Kind = "checkReceipt"
				priority = 2
			}
		case "reviews", "reviewedBy", "revises", "revisedBy":
			link.Kind = "review"
		case "usesDelivery":
			link.Kind = "followup"
		}
		link.VerifiedLink = link.Kind != ""
		if link.VerifiedLink && priority > fallbackPriority {
			fallbackPriority = priority
			// The status of a declared prerequisite is useful even if the
			// model skipped, misquoted or contradicted the peer. Keep the
			// copied excerpt separate from any model interpretation.
			copy := *link
			if p.supports(p.Progress) {
				copy.Quote = tidyText(p.Progress, 140)
			}
			fallback = &copy
		}
		if p.Pos != s.RelatedPos {
			continue
		}
		quote := strings.TrimSpace(s.PeerQuote)
		summary := tidyText(s.Comparison, 180)
		if summary == "" || utf8.RuneCountInString(quote) < 4 || !p.supports(quote) {
			continue
		}
		// Do not let a comparison turn "not approved" into an approval by
		// quoting a substring, or use an unrelated excerpt to claim one.
		if (claimsApproval.MatchString(summary) && !uncertainApproval.MatchString(summary)) ||
			(claimsApproval.MatchString(quote) && !uncertainApproval.MatchString(quote)) {
			if !approvalEvidence.MatchString(quote) || !supportsStatement(quote, uncertainApproval, p.Progress, p.Blocked, p.Note, p.Delivery) {
				continue
			}
		}
		// Preserve the cited relationship, but a peer cannot close this
		// task. For example, a sender can finish before the receiver does.
		if t.Status != "done" && dismissesWork.MatchString(summary) {
			summary = ""
		}
		// A small model may echo the more precise structural direction
		// from the input. Only normalize a direction the server supplied.
		if s.Relation == p.Via {
			switch p.Via {
			case "prerequisite", "dependent":
				s.Relation = "dependency"
			case "reviews", "reviewedBy", "revises", "revisedBy":
				s.Relation = "review"
			}
		}
		switch s.Relation {
		case "dependency", "review", "handoff", "duplicate", "superseded", "conflict", "followup":
		default:
			continue
		}
		// A completed upstream card is not a receipt. Never let free text
		// turn this into evidence that the downstream obstacle has gone.
		if s.Relation == "conflict" {
			// Keep both cards for review even when there is also a formal
			// dependency. The discrepancy itself is a model hypothesis.
			link.Kind, link.VerifiedLink = "conflict", false
			link.Summary = summary
		} else if link.Kind != "checkReceipt" {
			if s.Relation != link.Kind {
				link.VerifiedLink = false
			}
			link.Kind = s.Relation
			link.Summary = summary
		}
		link.Quote = tidyText(quote, 200)
		return link
	}
	return fallback
}

// A small model can copy a correct quote but give it an unrelated label.
// An explicitly outstanding reply and a live declared input are both
// required. Preserve other obstacles and never infer the cause from a
// matching title, an unstarted card or a pending approval.
func (r *taskReading) checkPendingReply(t *taskRow, peers []tidyPeer) {
	link := r.Related
	if link == nil || !link.VerifiedLink || link.Kind != "dependency" ||
		t.Status != "blocked" || t.BlockedBy != "" || t.hasCurrentWork() || t.Rounds > 0 ||
		t.ProgressAt+1000 < t.BlockedAt || quietCategory(r.hint(t)) || !waitingReply.MatchString(t.Progress) ||
		distinctIssue.MatchString(t.Progress+" "+lastTaskNote(t.Note)) || routineAlert.MatchString(t.Progress) ||
		doubt.MatchString(waitingReply.ReplaceAllString(t.Progress, "")) {
		return
	}
	for _, p := range peers {
		if p.id == link.ID && p.Via == "prerequisite" && p.Status == "doing" && p.Progress != "" && p.Blocked == "" {
			r.Category = "prior"
			// Prefer the task's own short account over a potentially
			// contradictory model paraphrase.
			if utf8.RuneCountInString(t.Progress) <= 200 {
				r.Blocker = tidyText(maskTidySecrets(t.Progress), 200)
				r.Progress = ""
			}
			return
		}
	}
}

// A handoff mentioned on both cards is stronger than a model's guess
// that no work started. Never infer acceptance from status alone or
// another team's similarly named task. Preserve any newer return.
func (r *taskReading) checkHandoff(t *taskRow, peers []tidyPeer) {
	link := r.Related
	if link == nil || link.Kind != "handoff" || t.Status != "blocked" || t.Rounds > 0 ||
		t.Risk == "high" || t.BlockedBy != "" || r.Next != "" || t.hasOpenSignal() || doubt.MatchString(t.Progress) ||
		!(handoffText.MatchString(t.Progress) || takenOver.MatchString(t.Progress)) {
		return
	}
	for _, p := range peers {
		if p.id != link.ID || p.Status != "doing" || p.Blocked != "" ||
			(p.Via != "identifier" && p.Via != "prerequisite" && p.Via != "dependent" && p.Via != "reference" && p.Via != "referencedBy") {
			continue
		}
		if !hasQuote(link.Quote, p.Progress) || !acceptedTransfer.MatchString(link.Quote) ||
			stillOpen.MatchString(p.Progress) || routineAlert.MatchString(p.Progress) || doubt.MatchString(p.Progress) {
			continue
		}
		// Show the recipient's words instead of a possibly conflicting
		// paraphrase. The sender's original status remains unchanged.
		r.Category, r.Blocker, r.Next = "handoff", "", ""
		link.Summary = link.Quote
		return
	}
}

func (r *taskReading) keepVisible(t *taskRow) {
	if t.Status == "blocked" && t.SwarmID == "" && t.DecisionState != "open" && t.FreezeReason == "" && t.historyHint() != "review" {
		r.Category = "verify"
	}
}

// Last pass across all batches. Incoming conflicts protect both records.
// Chains claiming to supersede each other have no reliable winner. Mark
// every participant for comparison instead of breaking the tie by date.
func reconcileTidy(tx *sql.Tx, job string) error {
	type node struct {
		id, peer, kind string
	}
	rows, err := tx.Query(`SELECT task_id,json_extract(content,'$.related.id'),json_extract(content,'$.related.kind')
 FROM task_tidy_items WHERE job_id=? AND state='ready' AND json_extract(CASE WHEN content='' THEN '{}' ELSE content END,'$.related.id') IS NOT NULL`, job)
	if err != nil {
		return err
	}
	edges := map[string]node{}
	disputed := map[string]bool{}
	for rows.Next() {
		var n node
		if err = rows.Scan(&n.id, &n.peer, &n.kind); err != nil {
			rows.Close()
			return err
		}
		edges[n.id] = n
		if n.kind == "conflict" {
			disputed[n.id], disputed[n.peer] = true, true
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	visited := map[string]bool{}
	for id := range edges {
		if visited[id] {
			continue
		}
		chain := []string{}
		index := map[string]int{}
		for cur := id; edges[cur].kind == "superseded"; cur = edges[cur].peer {
			if start, cycle := index[cur]; cycle {
				for _, key := range chain[start:] {
					disputed[key] = true
				}
				break
			}
			if visited[cur] {
				break
			}
			visited[cur] = true
			index[cur] = len(chain)
			chain = append(chain, cur)
		}
	}
	if len(disputed) == 0 {
		return nil
	}
	var ids []string
	for id := range disputed {
		ids = append(ids, id)
	}
	cards, err := scanTasks(tx.Query(taskSelect+` WHERE t.id IN (SELECT value FROM json_each(?))`, mustJSON(ids)))
	if err != nil {
		return err
	}
	for i := range cards {
		t := &cards[i]
		var raw string
		err = tx.QueryRow(`SELECT content FROM task_tidy_items WHERE job_id=? AND task_id=? AND state='ready'`, job, t.ID).Scan(&raw)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		var r taskReading
		if err = json.Unmarshal([]byte(raw), &r); err != nil {
			return err
		}
		if r.Related != nil && r.Related.Kind == "superseded" && disputed[r.Related.ID] {
			r.Related.Kind = "conflict"
			r.Related.Summary = ""
		}
		r.keepVisible(t)
		if _, err = tx.Exec(`UPDATE task_tidy_items SET content=?,reason='' WHERE job_id=? AND task_id=?`, mustJSON(r), job, t.ID); err != nil {
			return err
		}
	}
	return nil
}
