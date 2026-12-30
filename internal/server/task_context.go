package server

import (
	"cmp"
	"database/sql"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only job-local positions survive retrieval. A candidate is context, never
// an edit, a dependency, or proof that another task replaces this one.
type tidyRef struct {
	Pos int    `json:"pos"`
	Via string `json:"via"`
}

type tidyDocument struct {
	contextDigest              string // non-empty for read-only peers
	pos                        int
	id, line, subject, swarm   string
	source, delivery, updated  int64
	deps, refs, codes, periods []string
	review, rework             string
}

var tidyRefText = regexp.MustCompile(`\bt_[A-Za-z0-9_-]{8,}`)

// Preserve mixed identifiers even in an otherwise discarded title prefix.
// A bare year, a word shared by many tasks, or a run id is a poor match.
var tidyCaseCode = regexp.MustCompile(`(?i)\b[a-z]{1,12}[-/]?[0-9]{3,}[a-z]?\b`)

// Periods are separators, never a reason to associate unrelated work.
// Keep the order of the month and day even when other numbers are sorted.
// i18n-ignore: dates and explicit periods in task titles
var tidyPeriod = regexp.MustCompile(`(?i)\b(?:19|20)[0-9]{2}(?:[01][0-9][0-3][0-9]|[-/.年][01]?[0-9][-/月.][0-3]?[0-9])(?:日|\b)|\b[01]?[0-9]月[0-3]?[0-9]日|第?[一二三四五六七八九十]{1,3}(?:季度|期|周|月)|\b(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\b`)

// Avoid collapsing 1/11 and 11/1 into the same key. Named months are
// matched against a lowercase title, so Feb. and February agree.
func tidyPeriodKey(period string) string {
	if period[0] >= 'a' && period[0] <= 'z' {
		return period[:3]
	}
	parts := strings.FieldsFunc(period, func(r rune) bool { return r < '0' || r > '9' })
	if len(parts) == 0 {
		return period
	}
	for i, v := range parts {
		if len(v) == 1 {
			parts[i] = "0" + v
		}
	}
	return strings.Join(parts, "")
}

func tidySubject(title string) string {
	if _, depth := workstreamPrefix(title); depth > 0 {
		if i := strings.IndexAny(title, "】]"); i >= 0 { // i18n-ignore: brackets
			_, n := utf8.DecodeRuneInString(title[i:])
			if tail := strings.TrimSpace(title[i+n:]); tail != "" {
				return tail
			}
		}
	}
	return title
}

func tidyDoc(t *taskRow, pos int) tidyDocument {
	line, _ := workstreamPrefix(t.Title)
	title := tidySubject(t.Title)
	fields := t.BlockedBy + " " + t.Progress + " " + lastTaskNote(t.Note)
	codes := tidyCaseCode.FindAllString(strings.ToLower(maskTidySecrets(t.Title)), 4)
	if len(codes) == 0 {
		// Referenced work may put its order number only in the update.
		codes = tidyCaseCode.FindAllString(strings.ToLower(maskTidySecrets(fields)), 4)
	}
	prefix := tidyPeriod.ReplaceAllString(strings.ToLower(strings.TrimSuffix(t.Title, title)), " ")
	_, prefixCodes := tidyTerms(tidyCaseCode.ReplaceAllString(prefix, " "))
	codes = append(codes, prefixCodes...)
	periods := tidyPeriod.FindAllString(strings.ToLower(t.Title), 4)
	for i := range periods {
		periods[i] = tidyPeriodKey(periods[i])
	}
	return tidyDocument{pos: pos, id: t.ID, line: strings.ToLower(line),
		subject: strings.ToLower(tidyText(maskTidySecrets(title+" "+truncRunes(t.Goal, 80)), 200)),
		swarm:   t.SwarmID, source: t.SourceSeq.Int64, delivery: t.DeliverySeq, updated: t.UpdatedAt,
		deps: t.DependsOn, review: t.ReviewOf, rework: t.ReworkOf, codes: codes, periods: periods,
		refs: tidyRefText.FindAllString(t.Title+" "+fields, 8)}
}

// Use pairs of adjacent characters for unsegmented scripts and whole words
// elsewhere. Numeric and mixed identifiers distinguish repeated work. A shared
// project prefix by itself is not evidence that two records are interchangeable.
func tidyTerms(s string) (words, codes []string) {
	var token []rune
	var prev rune
	digit := false
	flush := func() {
		if digit {
			codes = append(codes, string(token))
		} else if len(token) > 1 {
			switch word := string(token); word {
			case "a", "an", "and", "as", "at", "by", "for", "from", "in", "of", "on", "or", "the", "to", "with":
			default:
				words = append(words, word)
			}
		}
		token, digit = token[:0], false
	}
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai) {
			flush()
			if prev != 0 {
				words = append(words, string([]rune{prev, r}))
			}
			prev = r
			continue
		}
		prev = 0
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			token = append(token, r)
			digit = digit || unicode.IsNumber(r)
		} else {
			flush()
		}
	}
	flush()
	slices.Sort(words)
	slices.Sort(codes)
	return slices.Compact(words), slices.Compact(codes)
}

// Search a whole room, including finished tasks ordered after the current
// batch. Cap posting lists for common terms to avoid an all-pairs scan.
// Only explicit links may cross conflicting identifiers.
func tidyCandidates(docs []tidyDocument) map[int][]tidyRef {
	type match struct {
		index, score int
		via          string
	}
	found := make(map[int]map[int]match)
	link := func(i, j, score int, via string) {
		if i == j || docs[i].contextDigest != "" {
			return
		}
		if found[i] == nil {
			found[i] = make(map[int]match)
		}
		if score > found[i][j].score {
			found[i][j] = match{j, score, via}
		}
	}
	ids := make(map[string]int)
	keys := make(map[string][]int)
	sources := make(map[int64][]int)
	deliveries := make(map[int64][]int)
	type terms struct{ words, codes []string }
	all := make([]terms, len(docs))
	for i, d := range docs {
		ids[d.id] = i
		if d.source > 0 {
			sources[d.source] = append(sources[d.source], i)
		}
		if d.delivery > 0 {
			deliveries[d.delivery] = append(deliveries[d.delivery], i)
		}
		subject := tidyPeriod.ReplaceAllString(d.subject, " ")
		words, codes := tidyTerms(tidyCaseCode.ReplaceAllString(subject, " "))
		codes = append(codes, d.codes...)
		slices.Sort(codes)
		codes = slices.Compact(codes)
		all[i] = terms{words, codes}
		for _, key := range slices.Concat(words, codes) {
			if len(keys[key]) <= 48 {
				keys[key] = append(keys[key], i)
			}
		}
	}
	result := make(map[int][]tidyRef)
	for i, d := range docs {
		add := func(id string, score int, kind, back string) {
			if j, ok := ids[id]; ok && id != "" {
				link(i, j, score, kind)
				link(j, i, score-3, back)
			}
		}
		add(d.review, 110, "reviews", "reviewedBy")
		add(d.rework, 110, "revises", "revisedBy")
		for _, id := range d.deps {
			add(id, 105, "prerequisite", "dependent")
		}
		for _, id := range d.refs {
			add(id, 98, "reference", "referencedBy")
		}
		for _, j := range deliveries[d.source][:min(8, len(deliveries[d.source]))] {
			link(i, j, 100, "usesDelivery")
			link(j, i, 97, "deliveryUsedBy")
		}
	}
	for i, d := range docs {
		if d.contextDigest != "" {
			continue
		}
		shared := make(map[int]int)
		codeMatches := make(map[int]bool)
		for _, word := range all[i].words {
			if len(keys[word]) <= 48 {
				for _, j := range keys[word] {
					shared[j]++
				}
			}
		}
		for _, code := range all[i].codes {
			if len(keys[code]) <= 48 && (tidyCaseCode.MatchString(code) || len(code) >= 5) {
				for _, j := range keys[code] {
					if _, ok := shared[j]; !ok {
						shared[j] = 0
					}
					codeMatches[j] = true
				}
			}
		}
		if group := sources[d.source]; len(group) <= 12 {
			for _, j := range group {
				if _, ok := shared[j]; !ok {
					shared[j] = 0
				}
			}
		}
		for j, n := range shared {
			if i == j {
				continue
			}
			other := docs[j]
			sameSource := d.source > 0 && d.source == other.source
			if len(d.periods) > 0 && len(other.periods) > 0 && !slices.Equal(d.periods, other.periods) {
				continue
			}
			if len(all[i].codes) > 0 && len(all[j].codes) > 0 && !slices.Equal(all[i].codes, all[j].codes) {
				continue
			}
			similarity := 100 * n / max(1, len(all[i].words)+len(all[j].words))
			common := d.line != "" && d.line == other.line || d.swarm != "" && d.swarm == other.swarm
			score := similarity
			via := "similar"
			switch {
			case sameSource:
				score, via = 72+similarity/5, "sameRequest"
			case d.subject == other.subject && utf8.RuneCountInString(d.subject) >= 2:
				score = 70
			case codeMatches[j]:
				score, via = 56+similarity/5, "identifier"
			case n >= 2 && (similarity >= 16 || common && similarity >= 9):
			default:
				continue
			}
			if common {
				score += 6
			}
			link(i, j, score, via)
		}
		matches := make([]match, 0, len(found[i]))
		for _, v := range found[i] {
			matches = append(matches, v)
		}
		slices.SortFunc(matches, func(a, b match) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(docs[b.index].updated, docs[a.index].updated), cmp.Compare(docs[a.index].pos, docs[b.index].pos))
		})
		for _, v := range matches[:min(3, len(matches))] {
			result[d.pos] = append(result[d.pos], tidyRef{docs[v.index].pos, v.via})
		}
		delete(found, i)
	}
	return result
}

func saveTidyContext(tx *sql.Tx, job string, groups map[string][]tidyDocument) error {
	stmt, err := tx.Prepare(`UPDATE task_tidy_items SET candidates=? WHERE job_id=? AND pos=?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, docs := range groups {
		if len(docs) < 2 {
			continue
		}
		peers := make(map[int]tidyDocument)
		for _, d := range docs {
			if d.contextDigest != "" {
				peers[d.pos] = d
			}
		}
		if len(peers) == len(docs) {
			continue
		}
		for pos, refs := range tidyCandidates(docs) {
			for _, ref := range refs {
				if d, ok := peers[ref.Pos]; ok {
					if _, err = tx.Exec(`INSERT INTO task_tidy_items(job_id,pos,task_id,digest,state) VALUES(?,?,?,?,'context')`, job, d.pos, d.id, d.contextDigest); err != nil {
						return err
					}
					delete(peers, ref.Pos)
				}
			}
			if _, err = stmt.Exec(mustJSON(refs), job, pos); err != nil {
				return err
			}
		}
	}
	return nil
}

type tidyPeer struct {
	tidyRef
	Title      string `json:"title"`
	Topic      string `json:"topic,omitempty"`
	Status     string `json:"status"`
	Updated    int64  `json:"updatedAt"`
	Progress   string `json:"progress,omitempty"`
	Blocked    string `json:"blockedBy,omitempty"`
	Note       string `json:"note,omitempty"`
	Delivery   string `json:"delivery,omitempty"`
	id, digest string
}

func (p tidyPeer) supports(quote string) bool {
	return !strings.Contains(quote, "[redacted]") && hasQuote(quote, p.Title, p.Progress, p.Blocked, p.Note, p.Delivery)
}

// Re-read only the bounded set of peers for this batch. Never use a cached
// copy of a message after recall, a revoked membership or a task change.
func loadTidyPeers(tx *sql.Tx, j *tidyJob, items []tidyItem, index map[string]*taskRow) error {
	var positions []int
	for _, item := range items {
		for _, ref := range item.refs {
			positions = append(positions, ref.Pos)
		}
	}
	if len(positions) == 0 {
		return nil
	}
	rows, err := tx.Query(`SELECT pos,task_id,digest,
 coalesce(json_extract(CASE WHEN state='ready' THEN content ELSE '{}' END,'$.topic'),'') FROM task_tidy_items WHERE job_id=? AND state<>'skipped' AND pos IN (SELECT value FROM json_each(?))`, j.ID, mustJSON(positions))
	if err != nil {
		return err
	}
	var ids []string
	refs := make(map[int]tidyItem)
	topics := map[int]string{}
	for rows.Next() {
		var a tidyItem
		var topic string
		if err = rows.Scan(&a.pos, &a.id, &a.digest, &topic); err != nil {
			rows.Close()
			return err
		}
		refs[a.pos] = a
		topics[a.pos] = topic
		if index[a.id] == nil {
			ids = append(ids, a.id)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if len(ids) > 0 {
		ts, err := scanTasks(tx.Query(taskSelect+tidyVisible+` AND t.id IN (SELECT value FROM json_each(?2))`, j.Owner, mustJSON(ids)))
		if err != nil {
			return err
		}
		for i := range ts {
			index[ts[i].ID] = &ts[i]
		}
	}
	cache := map[int]tidyPeer{}
	for i, item := range items {
		t := index[item.id]
		if t == nil {
			continue
		}
		for _, ref := range item.refs {
			a := refs[ref.Pos]
			other := index[a.id]
			if other == nil || other.GroupID != t.GroupID || a.id == item.id {
				continue
			}
			p, ok := cache[ref.Pos]
			if !ok {
				if !matchesTaskDigest(other, a.digest) {
					continue
				}
				excerpt := func(s string) string { return tidyExcerpt(maskTidySecrets(s), 140) }
				p = tidyPeer{id: a.id, digest: a.digest, Topic: topics[a.pos], Title: excerpt(other.Title), Status: other.Status, Updated: other.UpdatedAt, Progress: excerpt(other.Progress), Blocked: excerpt(other.BlockedBy), Note: excerpt(lastTaskNote(other.Note))}
				if other.DeliverySeq > 0 {
					x, err := readTaskExcerpts(tx, other)
					if err != nil {
						return err
					}
					p.Delivery = excerpt(x.delivery)
				}
				cache[ref.Pos] = p
			}
			p.tidyRef = ref
			items[i].peers = append(items[i].peers, p)
		}
	}
	return nil
}
