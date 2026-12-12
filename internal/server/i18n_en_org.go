package server

import "pichat/internal/i18n"

// English versions of server text for replacing a lead (v1.6.2), keyed by the Chinese format string.
func init() {
	i18n.Add(map[string]string{
		"from 和 to 都要填":      "Both from and to are required",
		"不能替换成自己":            "An agent cannot replace itself",
		"from 必须是你自己的 agent": "from must be one of your own agents",
		"to 必须是你自己的 agent":   "to must be one of your own agents",
		"%s 在 %s 下面，不能接替它":   "%s is below %s and cannot take its place",
		"fromFate 只能是 leave（离开组织）或 report（成为 to 的手下）": "fromFate must be leave (out of the org chart) or report (becomes to's report)",
		"%s 是 %s 的上级，这样换会让 %s 变成自己的上级":                "%s is %s's boss; this swap would make %s its own boss",
		"接替后 %s 会有 %d 个手下，超过上限 %d；先减掉它现有的手下":          "%s would have %d reports after the swap, over the limit of %d; remove some of its current reports first",
		"负责人由 %s 改成 %s": "Lead changed from %s to %s",
		"组织变动：@%s 接替 @%s 担任负责人，以后向 @%s 汇报、找 @%s 拍板。": "Org change: @%s has taken over as lead from @%s; report to @%s and take decisions to @%s from now on.",
		"组织变动：你在组织架构里的位置变了：%s 接替了你的负责人位置，你原来的 %d 个下属、工作区、职位和职责都交给了它，现在你是它的下属。以后按新的上下级关系工作；这次运行会带上这条说明，运行成功后就不再出现。":    "Org change: your place in the org chart has changed: %s took over your lead position; your %d reports, workspace, title and duties went to it, and you are its report now. Work by the new reporting lines from now on; this note comes with this run and is gone once a run finishes successfully.",
		"组织变动：你在组织架构里的位置变了：%s 接替了你的负责人位置，你原来的 %d 个下属、工作区、职位和职责都交给了它，你不再属于原来的组织。以后按新的关系工作；这次运行会带上这条说明，运行成功后就不再出现。":     "Org change: your place in the org chart has changed: %s took over your lead position; your %d reports, workspace, title and duties went to it, and you are no longer in the organisation. Work by the new arrangement from now on; this note comes with this run and is gone once a run finishes successfully.",
		"组织变动：你接替了 %s 担任负责人。它的上级、组织、职位和职责、工作区以及手上的任务都交给了你，原来的 %d 个直接下属现在由你派活和验收。以后按新的上下级关系工作；这次运行会带上这条说明，运行成功后就不再出现。": "Org change: you have taken over as lead from %s. Its boss, organisation, title and duties, workspace and open tasks are yours now, and its %d direct reports take work from you and are reviewed by you. Work by the new reporting lines from now on; this note comes with this run and is gone once a run finishes successfully.",
	})
}
