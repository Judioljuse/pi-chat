package server

import (
	"regexp"
	"strings"
)

// Historical cards used "blocked" for everything from routine watches to
// retired assignments. These are display hints only. Neither execution nor
// authorization may read them as a state transition. Evaluate on current
// fields, never an arbitrary substring of the whole append-only note.
var (
	// A peer can document a transfer, not release the current assignee.
	// i18n-ignore: statements dismissing outstanding work in a comparison
	dismissesWork = regexp.MustCompile(`(?i)(?:无[须需]|不[用必]|不再需要)(?:再|继续|进一步|额外|任何|后续|进行){0,3}(?:处理|操作|跟进|行动|工作|推进|执行)|(?:本任务|本卡|这项工作)(?:已经|已|可以)(?:完成|结束|关闭|结案)|\b(?:no (?:more |further |additional )?(?:action|work|follow[- ]?up|steps?) (?:is |are )?(?:needed|required|necessary)|nothing (?:else |left )?to do|this (?:task|item|assignment) (?:is |can be |has been )?(?:done|completed?|closed|finished))\b`)
	// i18n-ignore: matches facts written in task fields
	invalidated = regexp.MustCompile(`(?i)(?:^|[。；;！!]\s*)(?:(?:本任务|本卡|该任务|本方案)(?:已|已经)?(?:作废|取消|撤销|废弃)|(?:本任务|本卡)(?:已)?停止[，,]\s*不再(?:修改|执行|提交|处理)[^。；！？\n]{0,64}|取消原[^，。；！？\n]{1,28}(?:核验|检查|复核)安排|已取消[，,]\s*禁止执行|(?:this )?task (?:was |is |has been )?(?:cancelled|canceled|withdrawn|superseded))([，。；;,.！!:：\s]|$)`)
	// i18n-ignore: conditional, negated, contradicted or historical
	doubt = regexp.MustCompile(`(?i)[?？]|是否|如果|假如|若|假设|拟取消|并非|并未|撤销取消|尚未取消|改为继续|重开|重新(?:启动|启用|安排|执行|打开|接单|提交|派工)|继续(?:处理|执行|推进|跟进|开发|验收|生效)|恢复(?:执行|处理|派工|任务)|待确认|待批准|仅示例|举例|原话|(?:^|\W)(?:if|unless|example|pending|re-?open(?:ed|ing)?|resum(?:e|ed|ing)|restart(?:ed|ing)?|continu(?:e|ed|ing)|not|never)\b`)
	// Done normally means keep. A few old systems used it to clear
	// non-executed placeholders. Only match an explicit no-work notice in
	// the current record. A failed study/test is still a result to preserve.
	// i18n-ignore: whole-task non-execution notices
	placeholder = regexp.MustCompile(`(?i)^(?:(?:取消|作废)[（(]非完成[）)]|(?:本卡|本任务)(?:已)?作废[：:，,][^。；\n]{0,32}未执行|(?:\[作废\]\s*)?重复建(?:立)?的空(?:壳|任务)|重复卡[：:]\s*已(?:合并至|并入)|(?:测试建卡|建卡测试)[^，。]{0,12}[，,]立即关闭[，,]无内容|(?:duplicate|test) (?:placeholder|task)[,:] no work (?:needed|performed))(?:[，。；;,.！!:：\s]|$)`)
	// i18n-ignore: closing an unneeded or duplicate card is not a delivery
	noExecution = regexp.MustCompile(`(?i)前提.{0,28}(?:没有成立|不成立)|(?:本任务|本条|这一单|本决定|审查)(?:不再需要|不用做|作废|取消)|^(?:已(?:被.{1,36}取代|作废[：:])|关结[（(]过期|过期 .{0,12}归档结卡|(?:关闭[：:]\s*)?(?:已)?并入\s*t_[a-z0-9_-]+)|仅结束重复跟踪|作废结案|重复[：，,].{0,80}(?:关掉|关闭)|(?:closed as duplicate|no longer needed|closed without execution)`)
	// i18n-ignore: explicit inactive or reassigned work
	watchText = regexp.MustCompile(`(?i)常态值班[（(]非阻塞[）)]|例行值守[（(]非阻塞[）)]|^routine watch \(not blocked\)`)
	// i18n-ignore: explicitly recurring work, without a reported incident
	routineTitle = regexp.MustCompile(`(?i)(?:^|[（(【])(?:每日|每周|定时|例行|常态)(?:扫描|巡检|复查|值守|监控)|^(?:daily|weekly|scheduled) (?:monitoring|inspection|watch)\b`)
	// i18n-ignore: a concrete problem in a quoted progress report
	explicitObstacle = regexp.MustCompile(`(?i)无法(?:继续|提交|开始|访问|打开|办理|确认)|未能(?:完成|启动|提交)|没(?:有)?收到|尚未收到|还缺|不足以|缺少|\b(?:(?:is|are|was|were) (?:missing|unavailable|denied|rejected)|(?:cannot|unable to) (?:proceed|start|submit|access|confirm|receive|open)|(?:has|have) not (?:confirmed|received))\b`)
	// i18n-ignore: a problem in a routine check stays visible
	routineAlert = regexp.MustCompile(`(?i)受阻|失败|缺少|异常|告警|故障|超时|待处理|blocked|failed|incident|timeout`)
	// i18n-ignore: evidence that the owner still has work, despite a past handoff
	stillOpen = regexp.MustCompile(`(?i)退回|打回|驳回|退还|需返工|未接手|没人接|仍(?:然)?[需缺待要须]|待我|我(?:需要|得|必须|负责)|还(?:需|缺|得|没|要)|待补|请补|补交|尚未|未解决|无法|不通过|未通过|没有收到|没收到|未收到|待处理|[?？]|\b(?:but|however|returned|rejected|reopened|still|must|need to|unable|cannot|missing|unresolved|hasn.t|haven.t|didn.t)\b`)
	// i18n-ignore: terminal statements, not requests for a hand-off
	handoffText = regexp.MustCompile(`(?i)(?:^|[，。；,]\s*|已经|已|现有(?:修改|工作|改动)|后续(?:修改|工作|操作)(?:均|全部|都)?)由[^，。\n]{1,24}(?:亲自)?接手|已(?:转交|移交|并入)[^，。]{1,32}|已由.{1,24}本人执行并经|^handed (?:over|off) to `)
	// i18n-ignore: an old card retained as evidence
	archiveText = regexp.MustCompile(`(?i)^(?:archived_old_card|archived as blocked\b|(?:本任务|本卡)?已归档(?:[，,。；;：:]|$)|已停止[，,]|已取消[，,]|作废[（(])|归档为\s*blocked|停止原方案返工|原任务已停|本卡(?:改派)?已作废|^(?:原卡|本卡)(?:已)?(?:作废|留档)`)
	// The state name in an archival explanation is metadata. A note
	// about not being able to close the record is not an incident.
	// i18n-ignore: administrative closure wording
	archiveMetadata = regexp.MustCompile(`(?i)归档为\s*blocked|(?:无法|不能)(?:直接)?(?:标记为?)?\s*(?:结卡|关闭|完成|done)|archived as blocked`)
	// i18n-ignore: both parties must explicitly describe a transfer
	takenOver = regexp.MustCompile(`(?i)已(?:经)?(?:接手|接管|接收)|\b(?:has taken over|took over|assumed responsibility)\b`)
	// i18n-ignore: a present receipt, not just a dispatch or a request
	acceptedTransfer = regexp.MustCompile(`(?i)已(?:经)?(?:收到|接收|接手|接管|签收)|\b(?:received|took over|accepted the handoff)\b`)
	// i18n-ignore: explicitly paused work
	holdText = regexp.MustCompile(`(?i)^(?:暂缓|已暂缓|暂停执行|on hold\b)|维持停拉|维持冻结|暂停向[^，。]{1,24}派发`)
	// i18n-ignore: permission barriers
	accessText = regexp.MustCompile(`(?i)权限不足|无(?:创建|写入|读取)?权限|访问受限|缺少权限|cross-group-access|尚未获[^，。]{0,24}授权|(?:github|返回|HTTP)[ 拒绝（(]{0,6}403\b|access denied|permission denied`)
	// i18n-ignore: historical action requested, reply now recorded
	awaitingDecision = regexp.MustCompile(`(?i)(?:等待?|待)[^，。；\n]{0,20}(?:审批|批准|拍板|决定)|awaiting approval|pending approval`)
	// i18n-ignore: positive approval language must have a source
	claimsApproval = regexp.MustCompile(`(?i)已获批|^获批|已批准|审批通过|\bapproved\b`)
	// i18n-ignore: a quoted decision may use a different verb than its summary
	approvalEvidence = regexp.MustCompile(`(?i)批准|获批|审批通过|\bapproved\b`)
	// i18n-ignore: a planned or denied approval is not consent
	uncertainApproval = regexp.MustCompile(`(?i)(?:尚未|未获|没有|不予|未|并未|如果|一旦|需要|等待|申请|待)[^，。；;\n]{0,14}(?:批准|获批|审批通过)|(?:获批|批准|审批通过)(?:后才|后再|之前|前不得|了吗|[?？])|\b(?:if|unless|once|not|never|isn.t|wasn.t|hasn.t)\b[^,.;\n]{0,24}\bapproved\b`)
	// i18n-ignore: old status fields may contradict a no-work notice
	recordedOutcome = regexp.MustCompile(`(?i)已(?:经)?(?:交付|提交|发布|验收|上线|付款|支付|放行)|验收通过|审核通过|\b(?:submitted|delivered|approved|published|paid)\b`)
	// i18n-ignore: a plan or an absence of a result is not a delivery
	unfinishedResult = regexp.MustCompile(`(?i)未(?:曾|实际)?(?:交付|提交|发布|完成|提供|验收)|(?:尚未|并未|未能|还没|等待|没有|计划|打算|预计)[^，。；;\n]{0,18}(?:交付|提交|发布|完成|提供|验收)|\b(?:not|never|plan to|waiting to|scheduled to|hasn.t|haven.t|wasn.t)\b[^,.;\n]{0,24}\b(?:deliver(?:ed)?|submit(?:ted)?|publish(?:ed)?|complete[d]?|approve[d]?|accept(?:ed)?)\b`)
	// i18n-ignore: a reviewer returned work
	returnedText = regexp.MustCompile(`(?i)(?:首审|复审|审核|审查)退回|(?:被)?退回[^。；;\n]{0,32}(?:修改|重做|补交|仍需|需补|请补)|\breturned for (?:revision|corrections?|changes?)\b`)
	// i18n-ignore: missing evidence, not just any mention of an artifact
	evidenceText = regexp.MustCompile(`(?i)(?:仍缺证|缺口未补|待补采样|待确认观测)|(?:尚缺|仍缺|还缺|缺少|待补|需补|未拿到|缺指定|缺失)[^，。\n]{0,40}(?:输入|复算|依据|证据|回执|证明|样本|原件|结果|数据|凭证|清单|记录)|(?:缺|待补)[^，。\n]{0,20}(?:文件|清单|回执|原件|输入|依据|凭证|预测|预测值|[.](?:csv|npz|xlsx|parquet))|(?:依据|证据|回执|证明|原件|基准来源|凭证)(?:仍)?待核|(?:evidence|receipt)-(?:gap|unverified)`)
	// i18n-ignore: a dependency or an old approval claim, never an actual decision
	upstreamText = regexp.MustCompile(`(?i)^(?:等(?:待)?[^，。]{1,28}(?:结果|复算|交付|证明)|[a-z0-9-]+-release-pending$)|只等.{1,28}回执`)
	// i18n-ignore: a response is outstanding, separate from a permission request
	waitingReply = regexp.MustCompile(`(?i)(?:尚未|还未|还没|没有|未能)(?:给出|收到|得到)?(?:回复|答复|回信|回函|确认)|(?:仍在等|等待|等候)[^，。；;]{0,24}(?:回复|答复|回信|回函|确认)|\b(?:(?:(?:has|have) not|hasn.t|haven.t|not yet) (?:confirmed|replied|responded)|(?:waiting for|awaiting) (?:a |the )?(?:reply|response|confirmation))\b`)
	// i18n-ignore: a separate obstacle in the source record
	distinctIssue = regexp.MustCompile(`(?i)权限|许可|授权|批准|审批|缺少|退回|驳回|返工|暂缓|\b(?:access|permissions?|approval|approved|authorization|credentials?|missing|returned|rejected|on hold)\b`)
	// i18n-ignore: result or approval mentioned without a corresponding task transition
	needsCheck = regexp.MustCompile(`(?i)(?:等待|待).{0,12}(?:确认后归档|结卡批准)|审批限制|逐任务审批|owner-decision-open|无待执行`)
	// i18n-ignore: task ids are not explanations
	taskReference = regexp.MustCompile(`^t_[A-Za-z0-9_-]{8,}$`)
	opaqueCause   = regexp.MustCompile(`^[A-Za-z0-9]+(?:[_-][a-zA-Z0-9]+)+$`)
	noteStamp     = regexp.MustCompile(`^(?:\[\d{4}-\d\d-\d\d \d\d:\d\d [^]]{1,80}\]\s*)+`)
)

func lastTaskNote(note string) string {
	note = strings.TrimSpace(note)
	return noteStamp.ReplaceAllString(note[strings.LastIndexByte(note, '\n')+1:], "")
}

// An unambiguous, complete sentence is the only deletion suggestion a model
// can return. Never accept a fragment such as "cancelled" in "not cancelled".
// Even this proof is advisory: the owner confirms and the server rechecks
// permissions, dependency closure and live jobs in the writer transaction.
func (t *taskRow) removalProof() string {
	if (t.Status != "todo" && t.Status != "blocked" && t.Status != "done") || t.Risk == "high" || t.FreezeReason != "" ||
		t.SwarmID != "" || t.NextCheckAt > 0 || t.DeliverySeq > 0 || t.IndependentReview || t.Rounds > 0 ||
		t.DecisionState != "" || t.ReviewedBy != "" || t.ReviewerID != "" || t.ApprovalID != "" || t.RejectedSeq > 0 || t.ReviewOf != "" || t.ReworkOf != "" {
		return ""
	}
	note := lastTaskNote(t.Note)
	current := t.Progress + " " + t.BlockedBy + " " + note
	if doubt.MatchString(current) || stillOpen.MatchString(current) || recordedOutcome.MatchString(current) {
		return ""
	}
	rule := invalidated
	if t.Status == "done" {
		rule = placeholder
	}
	for _, field := range []string{t.Progress, t.BlockedBy, note} {
		if loc := rule.FindStringIndex(field); loc != nil {
			text := strings.TrimLeft(field[loc[0]:], "。；;！! \t") // i18n-ignore: punctuation
			// i18n-ignore: punctuation
			if i := strings.IndexAny(text, "。；;！!\n"); i > 0 {
				text = text[:i]
			}
			if n := len([]rune(text)); n >= 4 && n <= 160 {
				return text
			}
		}
	}
	return ""
}

func activeCategory(category string) bool {
	switch category {
	case "access", "evidence", "prior", "verify", "rework":
		return true
	}
	return false
}

func quietCategory(category string) bool {
	switch category {
	case "watch", "handoff", "historical", "deferred":
		return true
	}
	return false
}

// Never use an old handoff, a pause or a recurring title to bury a
// subsequent incident. Missing context costs less than a missed action.
func (t *taskRow) hasCurrentWork() bool {
	return t.FreezeReason != "" || t.DecisionState == "open" || t.SwarmID != "" ||
		t.DeliverySeq > 0 || t.NextCheckAt > 0 || t.RejectedSeq > 0
}

func (t *taskRow) hasOpenSignal() bool {
	if t.hasCurrentWork() {
		return true
	}
	for _, field := range []string{t.Progress, t.BlockedBy, lastTaskNote(t.Note)} {
		if stillOpen.MatchString(field) || routineAlert.MatchString(watchText.ReplaceAllString(field, "")) {
			return true
		}
	}
	return false
}

// Old imports may encode an archive as a fresh status change while
// retaining the previous progress verbatim. A later update or a fresh
// obstacle takes precedence. This label cannot authorize a removal.
func (t *taskRow) archivedAfterProgress() bool {
	if t.Status != "blocked" || t.hasCurrentWork() || t.BlockedAt <= t.ProgressAt || t.ProgressAt == 0 {
		return false
	}
	note := lastTaskNote(t.Note)
	if !archiveText.MatchString(t.BlockedBy) && (t.BlockedBy != "" || !archiveText.MatchString(note)) {
		return false
	}
	current := archiveMetadata.ReplaceAllString(t.BlockedBy+" "+note, "")
	return !stillOpen.MatchString(current) && !routineAlert.MatchString(current) && !doubt.MatchString(current)
}

func (t *taskRow) historyHint() string {
	if t.Status == "done" && t.DeliverySeq == 0 && t.SwarmID == "" && t.FreezeReason == "" && t.DecisionState != "open" && t.ReviewedBy == "" &&
		(noExecution.MatchString(t.Progress) || noExecution.MatchString(lastTaskNote(t.Note)) ||
			placeholder.MatchString(t.Progress) || placeholder.MatchString(lastTaskNote(t.Note))) {
		return "closedRecord"
	}
	if t.Status == "done" || t.Status == "cancelled" || t.SwarmID != "" || t.FreezeReason != "" || t.DecisionState == "open" {
		return ""
	}
	if t.DeliverySeq > 0 && t.IndependentReview && t.ReviewedBy == "" {
		return "review"
	}
	if t.Status == "doing" && routineTitle.MatchString(t.Title) && t.Rounds == 0 && !t.hasOpenSignal() {
		return "watch"
	}
	if t.Status == "todo" && holdText.MatchString(t.Progress) && !t.hasOpenSignal() {
		return "deferred"
	}
	if t.Status != "blocked" {
		return ""
	}
	note := lastTaskNote(t.Note)
	latest := t.BlockedBy + "\n" + t.Progress
	// Discard only the contradicted label. A newer rejection or other
	// specific obstacle in the same record can still explain the delay.
	quiet := !t.hasOpenSignal()
	handoff := latest + note
	if t.ProgressAt > t.BlockedAt && t.UpdatedAt >= t.ProgressAt && t.UpdatedAt-t.ProgressAt < 1000 && t.BlockedAt > 0 {
		// A single update can stamp progress and the row a few ms
		// apart. An old conditional plan need not negate the handoff.
		handoff = latest
	}
	switch {
	case t.archivedAfterProgress():
		return "historical"
	case quiet && (watchText.MatchString(t.BlockedBy) || (t.BlockedBy == "" && watchText.MatchString(t.Progress))):
		return "watch"
	case quiet && (archiveText.MatchString(t.BlockedBy) || archiveText.MatchString(t.Progress) || (strings.TrimSpace(latest) == "" && archiveText.MatchString(note))) && !doubt.MatchString(latest+note):
		return "historical"
	case t.Rounds >= 3 || returnedText.MatchString(t.Progress):
		return "rework"
	case quiet && (handoffText.MatchString(t.Progress) || (strings.TrimSpace(latest) == "" && handoffText.MatchString(note))) && !doubt.MatchString(handoff):
		return "handoff"
	case quiet && t.removalProof() != "":
		return "historical"
	case quiet && holdText.MatchString(t.Progress):
		return "deferred"
	case taskReference.MatchString(t.BlockedBy) || upstreamText.MatchString(t.BlockedBy) || upstreamText.MatchString(t.Progress):
		return "prior"
	case accessText.MatchString(latest):
		return "access"
	case needsCheck.MatchString(latest) || awaitingDecision.MatchString(t.Progress):
		return "verify"
	case evidenceText.MatchString(latest):
		return "evidence"
	}
	return ""
}

func missingTaskCause() error {
	return badRequest("请用 blockedBy 写明缺什么或哪一步失败，不能只写编号或代号。例行值守、取消和移交请记入进度。")
}

// Long-lived API clients may still omit the optional field. New model turns
// must state a reason, and machine-only keys are never useful to a reader.
func invalidAgentCause(cause string, required bool) bool {
	if cause == "" {
		return required
	}
	switch strings.ToLower(cause) {
	// i18n-ignore: common placeholders in old records
	case "blocked", "n/a", "unknown", "none", "tbd", "受阻", "阻塞", "卡住", "无", "待定", "未知", "已取消", "已移交", "已作废", "值守":
		return true
	}
	return taskReference.MatchString(cause) || opaqueCause.MatchString(cause) || watchText.MatchString(cause) || archiveText.MatchString(cause) || refOnly.MatchString(cause) || linkOnly.MatchString(cause)
}

var refOnly = regexp.MustCompile(`(?i)^(?:#|item\s*)?\d+(?:\s*[,/、#]\s*\d+)*$`) // i18n-ignore: references

var linkOnly = regexp.MustCompile(`(?i)^(?:https?://\S+|/[^\s]+|[a-z]:\\[^\s]+)$`)

var (
	// Dense engineering tokens that should live in note/progress, not in a human-facing summary or decision prompt.
	// i18n-ignore: code/git/file tokens
	jargonCommitHash = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	jargonCodeFlag   = regexp.MustCompile(`(?:==|!=)\s*["'][^"'\s]{1,16}["']|\b[A-Z][A-Z0-9_]{5,}\b|[A-Za-z0-9_/-]+\.(?:py|go|ts|tsx|js|mjs|json|yaml|yml|csv|parquet|tar\.gz)\b|\b(?:sha256|SHA256SUMS|dseq|premerge|worktree)\b`)
)

func countJargonTokens(s string) int {
	n := len(jargonCodeFlag.FindAllString(s, 8))
	for _, h := range jargonCommitHash.FindAllString(s, 8) {
		hasLetter, hasDigit := false, false
		for _, r := range h {
			if r >= 'a' && r <= 'f' {
				hasLetter = true
			} else if r >= '0' && r <= '9' {
				hasDigit = true
			}
		}
		if hasLetter && hasDigit {
			n++
		}
	}
	return n
}

func invalidHumanSummary(s string) bool {
	if s == "" {
		return false
	}
	if taskReference.MatchString(s) || opaqueCause.MatchString(s) || refOnly.MatchString(s) || linkOnly.MatchString(s) {
		return true
	}
	return countJargonTokens(s) >= 3
}

func badHumanSummary() error {
	return badRequest("summary 是给人看的白话摘要，请用日常语言写清目的、进展和影响，不要堆砌提交号、代码路径或内部代号（技术细节请写到 progress 或 note）")
}
