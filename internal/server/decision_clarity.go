package server

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Describe why a request is hard to act on. Never infer which option to
// select or whether an action is authorized. The same check is used when
// posting and when reading old cards. Old records stay byte-for-byte intact.
var (
	pastAuthority = regexp.MustCompile(`(?i)(?:是否|是|由|经|得到|有)(?:你|您)(?:本人|亲自)?(?:的)?(?:授权|批准|同意)|(?:你|您)(?:本人|亲自)?(?:授权|批准|同意)过|(?:是|由)(?:你|您)(?:本人)?(?:发起|操作|提交)的|did you (?:personally )?(?:authori[sz]e|approve|submit)|(?:was|were) [^?\n]{1,64}(?:authori[sz]ed|approved) by you`) // i18n-ignore: input pattern
	bundledAction = regexp.MustCompile(`(?i)(?:确认|认可|同意|授权|批准)(?:并|同时|且)(?:发布|执行|授权|付款|打款|发货|部署|上线|删除|转账|开通)|(?:confirm|approve|authori[sz]e) and (?:release|pay|deploy|publish|delete)\b`)                                                                                             // i18n-ignore: input pattern
	// In an origin check, "Yes, pay now" also bundles a new action.
	// Keep the affirmative prefix next to the action. A phrase like
	// "yes, still do not pay" must not be treated as permission.
	afterConfirmation = regexp.MustCompile(`(?i)(?:^|[。；;，,：:\s])(?:是|是?(?:我|本人)?(?:批准|同意|授权)(?:过|的)?|确认后)[，,：:\s]*(?:继续|请|现在|直接|立即|马上|可以|按计划|就)?(?:付款|打款|转账|发货|执行|发布|上线|部署|删除|开通)|\b(?:yes|once confirmed|if approved)[,:\s]+(?:please |now |go ahead and )?(?:pay|transfer|ship|release|publish|deploy|delete)\b`) // i18n-ignore: input pattern
	blanketChoice     = regexp.MustCompile(`(?i)^(?:[0-9①-⑥][.、) ]*)?(?:全按建议|全都?按推荐|全部(?:按建议|批准|同意|授权)|一并批准|一键批准|approve (?:everything|all)|accept all recommendations)(?:$|[ ,，:：。；;（(])`)                                                                                                                          // i18n-ignore: input pattern
	technicalMarker   = regexp.MustCompile(`(?i)\b(?:[a-z0-9][-a-z0-9]*_[a-z0-9_]+|[\w.-]+\.(?:py|js|json|tsx?|yaml|sql|go|sh|env|toml)|(?:[a-z][\w.-]*/)+[\w.-]+|[a-f0-9]{7,40})\b|==|!=|--[a-z][a-z0-9-]+`)
	numberedPoint     = regexp.MustCompile(`[①-⑩]|(?:^|\s)[1-9][、.)]`) // i18n-ignore: input pattern
)

// One order number, file name or revision can be essential identification.
// Only flag clusters of implementation details. Ignore dates, amounts and
// ordinary words that happen to match a hex alphabet.
func technicalDecision(s string) bool {
	n := 0
	for _, m := range technicalMarker.FindAllString(s, -1) {
		if !strings.ContainsAny(m, "./_!=-") && (!strings.ContainsAny(m, "0123456789") || !strings.ContainsAny(m, "ABCDEFabcdef")) {
			continue
		}
		n++
		if n >= 3 {
			return true
		}
	}
	return false
}

func decisionClarity(question string, options []string, b *decisionBrief) string {
	header, _, _ := strings.Cut(question, "\n")
	// Allow older clients' separate risk and recommendation lines.
	long := utf8.RuneCountInString(header) > 220 ||
		(utf8.RuneCountInString(header) > 100 && strings.IndexFunc(header, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0)
	multi := len(numberedPoint.FindAllString(question, 2)) > 1 || strings.Count(question, "？")+strings.Count(question, "?") > 1 // i18n-ignore: input pattern
	checksOrigin := pastAuthority.MatchString(question)
	technical := technicalDecision(question)
	blanket, linked := false, bundledAction.MatchString(question)
	if b != nil {
		linked = linked || (checksOrigin && afterConfirmation.MatchString(b.Impact))
		technical = technical || technicalDecision(b.Impact) || technicalDecision(b.Alternative) || technicalDecision(b.Risk) || technicalDecision(b.Recommendation)
	}
	for _, opt := range options {
		blanket = blanket || blanketChoice.MatchString(opt)
		linked = linked || bundledAction.MatchString(opt) || (checksOrigin && afterConfirmation.MatchString(opt))
		technical = technical || technicalDecision(opt)
	}
	if checksOrigin && (blanket || linked || multi || long || technical) {
		return "authority"
	}
	if blanket || (multi && (technical || long || linked)) {
		return "combined"
	}
	if technical {
		return "technical"
	}
	if long {
		return "long"
	}
	return ""
}

func checkDecisionClarity(question string, options []string, b *decisionBrief) error {
	switch decisionClarity(question, options, b) {
	case "authority":
		return badRequest("请改写后重新提交。先单独问先前的操作是否经本人授权，提供暂不确定、先核实的选项。不要同时申请执行下一步。")
	case "combined":
		return badRequest("请改写后重新提交。一张卡只问一件事。每个选项写明具体动作和后果，不用「全按建议」。先解决影响后续操作的前提。")
	case "technical":
		return badRequest("请改写后重新提交。问题、选项和 brief 用日常用语讲清谁会受影响、会失去什么、不选会怎样。只保留必要的识别信息，代码、路径和参数放到相关消息，用 refs 引用。")
	case "long":
		return badRequest("请改写后重新提交。第一段只写一个简短问题，中文不超过 100 字，英文不超过 220 个字符。影响、风险和不回复的后果写在 brief，详细依据用 refs 引用。")
	}
	return nil
}
