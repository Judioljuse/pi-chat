package server

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strconv"

	"pichat/internal/store"
)

// A local draft is an alternative source of *proposals*, never a migration,
// an approval or a request to remove a task. It cannot invoke a listener.
type readingDraft struct {
	Format  string
	OwnerID string
	Entries []draftEntry
}
type draftEntry struct {
	ID, Version                 string
	Reading                     taskReading
	Progress, Blocker, Delivery draftSpan
	Obsolete                    bool
}

// Reference the original in place. The draft need not contain copies of
// private messages. Offsets and lengths are Unicode code points.
type draftSpan [3]int

func (span draftSpan) extract(t *taskRow, x taskExcerpts) string {
	fields := [...]string{"", t.Note, t.Progress, t.BlockedBy, x.rejection, x.delivery}
	field, offset, n := span[0], span[1], span[2]
	if field <= 0 || field >= len(fields) || offset < 0 || n < 2 || n > 200 {
		return ""
	}
	text := []rune(fields[field])
	if offset > len(text)-n {
		return ""
	}
	return string(text[offset : offset+n])
}

// Portable fingerprint of the exported record, including the visible
// linked excerpts. This is a staleness check, never a credential. Import
// also checks current membership and pins the usual full task digest.
func draftVersion(t *taskRow, x taskExcerpts) string {
	h := sha256.New()
	for _, s := range []string{t.ID, t.GroupID, t.Status, t.Title, t.Goal, t.Note, t.Progress, t.BlockedBy,
		strconv.FormatInt(t.CreatedAt, 10), strconv.FormatInt(t.UpdatedAt, 10), strconv.FormatInt(t.ScopeVersion, 10),
		strconv.FormatInt(t.SourceSeq.Int64, 10), strconv.FormatInt(t.DeliverySeq, 10), strconv.FormatInt(t.RejectedSeq, 10),
		t.DecisionState, x.source, x.delivery, x.rejection} {
		fmt.Fprintf(h, "%d:%s", len(s), s)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (s *Server) importTidy(tx *sql.Tx, c *ctx, draft *readingDraft) error {
	user := c.a.ID
	invalid := func() error { return badRequest("请选择与当前账号匹配的 PiChat 整理稿") }
	if draft == nil || draft.Format != "pichat-readings/1" || draft.OwnerID != user || len(draft.Entries) == 0 || len(draft.Entries) > 2000 {
		return invalid()
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(draft.Entries))
	for _, v := range draft.Entries {
		if v.ID == "" || len(v.ID) > 100 || seen[v.ID] || len(v.Version) != 64 {
			return invalid()
		}
		seen[v.ID] = true
		ids = append(ids, v.ID)
	}
	if _, err := tx.Exec("DELETE FROM task_tidy WHERE owner=?", user); err != nil {
		return err
	}
	id, at := store.NewID("tidy_"), now()
	if _, err := tx.Exec(`INSERT INTO task_tidy(id,owner,epoch,model,instruction,lang,state,created_at,updated_at,total)
 VALUES(?,?,0,'','',?,'review',?,?,?)`, id, user, c.lang, at, at, len(ids)); err != nil {
		return err
	}
	insert, err := tx.Prepare(`INSERT INTO task_tidy_items(job_id,pos,task_id,digest,state,content,reason) VALUES(?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	ready := 0
	for start := 0; start < len(ids); start += 300 {
		end := min(start+300, len(ids))
		ts, err := scanTasks(tx.Query(taskSelect+tidyVisible+` AND t.id IN (SELECT value FROM json_each(?2))`, user, mustJSON(ids[start:end])))
		if err != nil {
			return err
		}
		tasks := map[string]*taskRow{}
		for i := range ts {
			tasks[ts[i].ID] = &ts[i]
		}
		for i := start; i < end; i++ {
			v := &draft.Entries[i]
			digest, state, content, reason := "", "skipped", "", ""
			if t := tasks[v.ID]; t != nil {
				x, err := readTaskExcerpts(tx, t)
				if err != nil {
					return err
				}
				if v.Version == draftVersion(t, x) {
					proposal := tidySuggestion{taskReading: v.Reading, ProgressQuote: v.Progress.extract(t, x), BlockerQuote: v.Blocker.extract(t, x), DeliveryQuote: v.Delivery.extract(t, x)}
					if v.Obsolete {
						proposal.ObsoleteQuote = t.removalProof()
					}
					reading, proof, ok := proposal.validate(t, x)
					if !ok {
						return invalid()
					}
					digest, state, content, reason = taskDigest(t), "ready", mustJSON(reading), proof
					ready++
				}
			}
			if _, err = insert.Exec(id, i+1, v.ID, digest, state, content, reason); err != nil {
				return err
			}
		}
	}
	if ready == 0 {
		return historyChanged()
	}
	return nil
}
