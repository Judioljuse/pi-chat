package server

import (
	"database/sql"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"pichat/internal/i18n"
	"pichat/internal/store"
)

// Never execute, paraphrase or persist instructions from rejection text.
// Only fixed, non-authorizing checklists can be selected automatically.
type lessonCheck struct {
	key, topic string
	match      *regexp.Regexp
	text       string
}

var lessonChecks = []lessonCheck{
	{"revision", "版本 正文 索引 附件 交付 version versions index attachment", regexp.MustCompile(`(?i)版本.{0,12}(不一致|不符|错|混|旧|不对)|正文.{0,12}索引.{0,8}(不一致|不符|混用)|新旧.{0,6}混用|错版|版本号.{0,6}(缺|没)|wrong version|stale (file|version)|version(s)? (do not match|mismatch|differ)|mismatched versions`), // i18n-ignore: bilingual classification
		"交付前核对正文、索引和附件的版本，标明共同的数据日期。"},
	{"evidence", "证据 依据 引用 来源 报告 归因 evidence source sources report citations", regexp.MustCompile(`(?i)缺(少|乏)?(原始|可核验|直接|关键)?(证据|依据|出处|来源|引用)|证据.{0,6}(不够|不足|缺失)|引用.{0,6}(错|失效)|结论超出|无法核实|missing (a |the )?(source|citation|evidence)|no (supporting )?evidence|unsupported claim`), // i18n-ignore: bilingual classification
		"逐条给结论附上能打开的来源，查不到依据的部分标为待核实。"},
	{"units", "单位 币种 含税 未税 报价 口径 金额 units currency price tax totals", regexp.MustCompile(`(?i)(单位|币种|含税|未税|税率|统计口径|计价口径).{0,10}(混用|不统一|不符|错|不一致|未标|不明)|未(说明|注明|标注).{0,5}(单位|币种|含税|口径)|currency mismatch|mixed units|wrong (unit|currency)|missing units`), // i18n-ignore: bilingual classification
		"先标明单位和计算口径，换算一致后再汇总或比较。"},
	{"dates", "日期 时区 周期 时间 截止 排班 对账 dates timezone calendar schedule cutoff", regexp.MustCompile(`(?i)(日期|时间范围|时区|截止时间|统计周期).{0,10}(漏|不符|不一致|错|混用|缺失)|少(了)?一天|漏(了)?一天|wrong (date|timezone|time zone)|date mismatch|different time zones|missing day`), // i18n-ignore: bilingual classification
		"核对起止日期和时区，检查首日、末日是否遗漏或重复。"},
	{"checks", "测试 回归 自检 验证 发布 测试用例 tests test release regression deployment", regexp.MustCompile(`(?i)未(做|跑|执行|提供|覆盖).{0,6}(测试|回归|自检)|缺(少)?(回归|测试|自检)|测试.{0,6}(缺失|覆盖不足|未通过)|missing (regression )?tests|not tested|tests (not run|failed)`), // i18n-ignore: bilingual classification
		"交付时列出实际跑过的检查、结果和未覆盖的情况，别把未测项算作通过。"},
	{"privacy", "脱敏 个人信息 隐私 对外 分享 导出 名单 privacy export records redaction", regexp.MustCompile(`(?i)未脱敏|没有脱敏|个人信息.{0,8}(暴露|泄露|未遮)|脱敏.{0,6}(不全|不完整|遗漏)|unredacted|missing redaction|personal data exposed`), // i18n-ignore: bilingual classification
		"分享前检查正文和附件中的个人信息，只保留接收人确实需要的字段。"},
	{"totals", "数量 金额 合计 统计 对账 订单 库存 totals stock orders inventory revenue", regexp.MustCompile(`(?i)(数量|合计|汇总|金额|总数).{0,8}(对不上|不符|不一致|不等|错误)|重复(计入|计算|统计)|漏算|double.count|totals? (don.t match|mismatch|do not match)`), // i18n-ignore: bilingual classification
		"先逐项核对明细与合计，排除重复和遗漏，再说明差额。"},
}

func lessonFor(detail string) *lessonCheck {
	if unsafeContent.MatchString(detail) {
		return nil
	}
	for i := range lessonChecks {
		if lessonChecks[i].match.MatchString(detail) {
			return &lessonChecks[i]
		}
	}
	return nil
}

type reviewSource struct {
	group, task string
	event       int64
	check       *lessonCheck
}

// One event on a task is one observation. Extra attempts and reruns do
// not add votes. live_memory_proofs checks the final delivery at read time.
func reviewSources(tx *sql.Tx, agent string, since int64) ([]reviewSource, error) {
	rows, err := tx.Query(`SELECT e.group_id,e.task_id,e.id,e.detail FROM task_events e
 JOIN live_tasks t ON t.id=e.task_id AND t.group_id=e.group_id AND t.assignee_id=e.assignee_id
 JOIN principals a ON a.id=e.assignee_id AND e.at>=a.created_at
 JOIN members b ON b.group_id=e.group_id AND b.principal_id=a.id AND e.at>=b.joined_at
 JOIN members o ON o.group_id=e.group_id AND o.principal_id=a.owner_id AND e.at>=o.joined_at
 WHERE e.assignee_id=? AND e.at>=? AND e.kind='rejected' AND e.actor_id<>a.id
 AND t.status!='cancelled' AND e.at>=t.last_cycle_done_at AND t.independent_review=1
 AND NOT EXISTS(SELECT 1 FROM swarm_links l WHERE l.task_id=t.id AND l.archived=1)
 ORDER BY e.at DESC,e.id DESC LIMIT 512`, agent, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reviewSource
	for rows.Next() {
		var s reviewSource
		var text string
		if err := rows.Scan(&s.group, &s.task, &s.event, &text); err != nil {
			return nil, err
		}
		if s.check = lessonFor(text); s.check != nil {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

// Only direct owner messages in their original room are eligible. All text
// collected in the background stays a draft until manually confirmed.
func standingSuggestions(tx *sql.Tx, agent string, since int64) ([]memory, error) {
	rows, err := tx.Query(`SELECT d.group_id,d.seq,msg.body FROM direct_requests d
 JOIN principals a ON a.id=d.agent_id
 JOIN messages msg ON msg.group_id=d.group_id AND msg.seq=d.seq AND msg.author_id=a.owner_id
 JOIN members b ON b.group_id=d.group_id AND b.principal_id=a.id AND d.created_at>=b.joined_at
 JOIN members o ON o.group_id=d.group_id AND o.principal_id=a.owner_id AND d.created_at>=o.joined_at
 WHERE d.agent_id=? AND d.created_at>=? AND d.owner_direction=1
 AND msg.kind='text' AND msg.recalled_at IS NULL AND length(msg.body)<=240
 AND NOT EXISTS (SELECT 1 FROM retired_memory_sources s WHERE s.agent_id=d.agent_id AND s.group_id=d.group_id AND s.source_seq=d.seq)
 AND NOT EXISTS (SELECT 1 FROM bot_memories m WHERE m.agent_id=d.agent_id AND m.group_id=d.group_id
   AND (m.source_seq=d.seq OR m.content=msg.body))
 ORDER BY d.created_at DESC,d.group_id,d.seq DESC LIMIT 256`, agent, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory
	for rows.Next() {
		var m memory
		if err := rows.Scan(&m.Group, &m.Seq, &m.Content); err != nil {
			return nil, err
		}
		// i18n-ignore: exclude questions, including Chinese punctuation
		if !standingRequest.MatchString(m.Content) || unsafeMemory(m.Content) || strings.ContainsAny(m.Content, "\n?？") || utf8.RuneCountInString(m.Content) < 6 {
			continue
		}
		m.Agent, m.Category, m.Source, m.Role, m.State = agent, "preference", "agent", "work", "candidate"
		out = append(out, m)
		if len(out) >= 5 {
			break
		}
	}
	return out, rows.Err()
}

// The existing tidy schedule is the only background entry point. It runs
// on the server and never puts room names or other groups' text in a DM.
func (s *Server) collectLessons(tx *sql.Tx, agent string, p memoryPolicy, at int64) error {
	if !p.Extract || p.extractSince <= 0 {
		return nil
	}
	var authority int64
	var lang string
	err := tx.QueryRow(`SELECT a.handoff_note_seq,coalesce(o.lang,'') FROM principals a
 JOIN principals o ON o.id=a.owner_id AND o.disabled=0 AND o.deleted_at IS NULL
 WHERE a.id=? AND a.successor_id IS NULL AND a.disabled=0 AND a.deleted_at IS NULL`, agent).Scan(&authority, &lang)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if lang = i18n.Norm(lang); lang == "" {
		lang = s.instanceLang()
	}
	since := max(p.extractSince, at-(30*24*time.Hour).Milliseconds())
	sources, err := reviewSources(tx, agent, since)
	if err != nil {
		return err
	}
	drafts, err := standingSuggestions(tx, agent, since)
	if err != nil {
		return err
	}
	if len(sources)+len(drafts) == 0 {
		return nil
	}
	var total, generated int
	if err := tx.QueryRow(`SELECT count(*),coalesce(sum(CASE WHEN source='agent' AND confirmed=0 THEN 1 ELSE 0 END),0)
 FROM bot_memories WHERE agent_id=? AND state NOT IN ('revoked','superseded') AND category!='handoff'
 AND (expires_at=0 OR expires_at>?)`, agent, at).Scan(&total, &generated); err != nil {
		return err
	}
	// Leave room for user preferences. Never evict another memory to learn.
	free := min(30-generated, maxMemories-total-10)
	add := func(m *memory) error {
		m.ID = store.NewID("mem_")
		m.Authority, m.Revision = authority, 1
		m.CreatedAt, m.UpdatedAt, m.ExpiresAt = at, at, at+(90*24*time.Hour).Milliseconds()
		free--
		return insertMemory(tx, *m)
	}
	for _, r := range sources {
		var id, state string
		var confirmed bool
		var oldAuthority int64
		err := tx.QueryRow(`SELECT id,state,confirmed,authority FROM bot_memories
    WHERE agent_id=? AND group_id=? AND lesson_key=?`, agent, r.group, r.check.key).Scan(&id, &state, &confirmed, &oldAuthority)
		if err == sql.ErrNoRows {
			if free <= 0 {
				continue
			}
			retired, err := countInt(tx, "SELECT count(*) FROM retired_lessons WHERE agent_id=? AND group_id=? AND lesson_key=?", agent, r.group, r.check.key)
			if err != nil {
				return err
			}
			if retired != 0 {
				continue
			}
			m := memory{Agent: agent, Group: r.group, Content: i18n.T(lang, r.check.text), Topic: r.check.topic, LessonKey: r.check.key, Category: "lesson", Source: "agent", Role: "work", State: "candidate"}
			if err := add(&m); err != nil {
				return err
			}
			id = m.ID
		} else if err != nil {
			return err
		} else if state != "candidate" || confirmed || oldAuthority != authority {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO memory_proofs(memory_id,task_id,event_id) VALUES(?,?,?)
   ON CONFLICT(memory_id,task_id) DO UPDATE SET event_id=excluded.event_id WHERE event_id<excluded.event_id`, id, r.task, r.event); err != nil {
			return err
		}
	}
	for _, m := range drafts {
		if free <= 0 {
			break
		}
		if err := validateMemory(m); err != nil {
			continue
		}
		if err := add(&m); err != nil {
			return err
		}
	}
	return nil
}
