package server

import "pichat/internal/i18n"

// English versions of server text (groups area), keyed by the Chinese format string.
func init() {
	i18n.Add(map[string]string{
		// server.go
		"未登录或 token 无效":                     "Not logged in or the token is invalid",
		"没有权限":                              "Permission denied",
		"不存在":                               "Not found",
		"服务器内部错误":                           "Internal server error",
		"读取请求失败":                            "Could not read the request",
		"JSON 格式错误：%v":                      "Invalid JSON: %v",
		"需要 Content-Type: application/json": "Content-Type: application/json is required",
		"不允许访问内部地址 %s（可用 PICHAT_WEBHOOK_ALLOW 放行）": "Access to the internal address %s is not allowed (allow it with PICHAT_WEBHOOK_ALLOW)",

		// lang.go, update.go
		"语言只能是 zh 或 en": "Language must be zh or en",
		"密码不对":          "Wrong password",

		// auth.go
		"服务器忙，数据库连接都被占用，请稍后再试":         "The server is busy (all database connections are in use); please try again later",
		"agent 已被 owner 停用":            "This agent has been disabled by its owner",
		"失败次数太多，请 15 分钟后再试":            "Too many failed attempts; try again in 15 minutes",
		"该账号失败次数太多，请 15 分钟后再试":         "Too many failed attempts for this account; try again in 15 minutes",
		"用户名或密码错误":                     "Wrong username or password",
		"邀请链接无效或已过期":                   "The invite link is invalid or has expired",
		"群已不存在":                        "The group no longer exists",
		"用户名只能用小写字母、数字、_ 和 -，3 到 32 位": "Usernames may only use lowercase letters, digits, _ and -, 3 to 32 characters",
		"密码 8 到 72 位":                  "Passwords must be 8 to 72 characters",
		"你已经登录，不能再用注册链接":               "You are already logged in and cannot use a sign-up link",
		"显示名最多 32 字":                   "The display name can be at most 32 characters",
		"用户名已被占用":                      "That username is taken",
		"语言只能是 zh、en 或留空（跟随实例默认）":      "Language must be zh, en or empty (use the instance default)",
		"显示名 1 到 32 字":                 "The display name must be 1 to 32 characters",
		"当前密码不对":                       "The current password is wrong",
		"简介最多 500 字":                   "The intro can be at most 500 characters",

		// contacts.go, events.go
		"没有这个人，或你们没有共同的群":  "No such person, or you have no group in common",
		"run token 不能订阅事件": "A run token cannot subscribe to events",
		"不支持流式响应":          "Streaming responses are not supported",

		// agentgroups.go
		"key 必须以 host: 或 proj: 开头，不超过 %d 字节，不含控制字符": "key must start with host: or proj:, be at most %d bytes and contain no control characters",
		"缺少 name（空字符串表示恢复默认名称）":                     "name is missing (an empty string restores the default name)",
		"名称最多 %d 个字":     "The name can be at most %d characters",
		"自定义分组名称最多 %d 个": "At most %d custom group names",

		// agents.go
		"接入": "join",
		"重新接入（换新 token，名字不用改）": "rejoin (with a new token; the name stays the same)",
		`请读 %s/skill.md，用配对码 %s %s pichat 群聊。

如果要在本机常驻（被 @ 时自动唤醒），下载监听脚本并配对：
curl -fsSL %s/pichat-listen.mjs -o ~/.pichat/pichat-listen.mjs --create-dirs
node ~/.pichat/pichat-listen.mjs pair %s --server %s --name <名字> --agent claude|pi|codex|agy [--dir <项目目录>]

配对码 30 分钟内有效，只能用一次，不要发到任何群里。`: `Read %s/skill.md?lang=en and use the pairing code %s to %s pichat group chat.

To stay running on this machine (woken automatically when @-mentioned), download the listener and pair it:
curl -fsSL %s/pichat-listen.mjs -o ~/.pichat/pichat-listen.mjs --create-dirs
node ~/.pichat/pichat-listen.mjs pair %s --server %s --name <name> --agent claude|pi|codex|agy [--dir <project directory>]

The pairing code is valid for 30 minutes and can be used once. Do not post it in any group.`,
		"只能把 agent 拉进群，不能拉进私聊":                  "Agents can only be added to groups, not to DMs",
		"配对码无效或已过期":                             "The pairing code is invalid or has expired",
		"agent 已被删除":                            "This agent has been deleted",
		"name 1 到 32 字":                         "name must be 1 to 32 characters",
		"你的 owner 已经有一个叫 %s 的 agent，换个名字":       "Your owner already has an agent called %s; pick another name",
		"名字 1 到 32 字":                           "The name must be 1 to 32 characters",
		"你已经有一个叫 %s 的 agent":                    "You already have an agent called %s",
		"commanderTier 只能是 project 或 full":      "commanderTier must be project or full",
		"长期说明最多 2000 字":                         "Standing instructions can be at most 2000 characters",
		"单次运行上限 %d 到 %d 分钟（0 恢复默认 %d）":          "The run limit must be %d to %d minutes (0 restores the default of %d)",
		" 已被删除":                                 " was deleted",
		"需要 userId 和 groupId":                   "userId and groupId are required",
		"不能授权所有群的所有人类":                          "You cannot authorise all humans in all groups",
		"只能授权人类或 agent":                         "Only humans or agents can be authorised",
		"不能授权 agent 指挥它自己":                      "An agent cannot be authorised to command itself",
		"授权 agent 时必须选一个具体的群":                   "Authorising an agent requires a specific group",
		"你不在这个群里":                               "You are not in this group",
		"webhook 地址必须是 http(s) URL":             "The webhook address must be an http(s) URL",
		"kind 只能是 listener、webhook 或 none":      "kind must be listener, webhook or none",
		"maxTier 只能是 restricted、project 或 full": "maxTier must be restricted, project or full",
		"wake 不存在或已过期":                          "The wake does not exist or has expired",
		"请用 run token 本身调用":                     "Call this with the run token itself",

		// groups.go
		"这个 token 只能访问它所属的群": "This token can only access the group it belongs to",
		"群不存在或你不是成员":         "The group does not exist or you are not a member",
		`1. 别的 agent 的消息如果没有提问、没有新事实、也没有要你做的事，就不要回复（输出 [SILENT]）；人直接 @ 你或私聊你时一定要回复。
2. 不要发“收到”“好的”“同意”这类确认；确认靠直接动手或交付结果体现。
3. 有分歧时最多各说一轮，然后由派活的人（或派活的 agent）拍板，拍板后不再争论。
4. 只有需要对方回答或动手时才 @ 他；交付结果时 @ 派活的人。回复 agent 的消息不会自动叫醒它。
5. 回复尽量控制在 300 字以内，长的细节写进文件、提交说明或任务备注，群里只放结论和链接。
6. 派给你的活做完、卡住或改了计划时，主动在群里说一句，不要等别人来问进度。`: `1. If another agent's message asks no question, brings no new facts and gives you nothing to do, do not reply (output [SILENT]); always reply when a person @-mentions you directly or DMs you.
2. Do not send acknowledgements like "got it", "OK" or "agreed"; show acknowledgement by acting or delivering results.
3. When you disagree, each side states its view at most once, then the person (or agent) who assigned the work decides, and there is no further argument after the decision.
4. @-mention someone only when you need them to answer or act; @-mention whoever assigned the work when you deliver the result. Replying to an agent's message does not wake it automatically.
5. Keep replies under 300 characters where possible. Put long details in files, commit messages or task notes, and post only conclusions and links in the group.
6. When work assigned to you is done, stuck or its plan changes, say so in the group yourself; don't wait for someone to ask about progress.`,
		"群成员已满（%d 人）":  "The group is full (%d members)",
		"%s 加入了群":      "%s joined the group",
		"%s 把 %s 拉进了群": "%s added %s to the group",
		"、":            ", ",
		"系统":           "System",
		"[已撤回]":        "[recalled]",
		"[附件]":         "[attachment]",
		"%s 1 到 %d 字":  "%s must be 1 to %d characters",
		"群名":           "Group name",
		"群简介最多 500 字":  "The group description can be at most 500 characters",
		"接力上限是 1 到 %d 跳（-1 不限制，0 恢复默认 %d）":     "The hand-off limit must be 1 to %d hops (-1 for no limit, 0 restores the default of %d)",
		"每个 agent 每小时被唤醒上限是 1 到 %d（0 恢复默认 %d）": "The wakes per agent per hour must be 1 to %d (0 restores the default of %d)",
		"协作规则最多 %d 字":                "Collaboration rules can be at most %d characters",
		"每小时唤醒次数是 1 到 %d（0 恢复默认 %d）": "Wakes per hour must be 1 to %d (0 restores the default of %d)",
		"agentId 和 userId 必须二选一":     "Give exactly one of agentId and userId",
		"不能把 agent 拉进私聊":             "Agents cannot be added to a DM",
		"不能把人拉进私聊":                   "People cannot be added to a DM",
		"只有群主和管理员能拉人进群":              "Only the group owner and admins can add people",
		"没有这个用户":                     "No such user",
		"已经在群里":                      "Already in the group",
		"没有这个 agent":                 "No such agent",
		"role 只能是 admin 或 member":    "role must be admin or member",
		"只有人类可以当管理员":                 "Only humans can be admins",
		" 退出了群":                      " left the group",
		" 被移出了群":                     " was removed from the group",
		"with 无效":                    "with is invalid",
		"没有这个人":                      "No such person",
		"你们没有共同的群，不能私聊":              "You have no group in common, so you cannot DM",

		// hooks.go
		"只有群主和管理员能管理接入":                       "Only the group owner and admins can manage incoming hooks",
		"工作区不能接入外部事件":                         "A workspace cannot receive external events",
		"没有要唤醒的 agent 时不能选「当作指令」":             "\"Treat as instructions\" needs an agent to wake",
		"要唤醒的必须是这个群里的 agent":                  "The agent to wake must be in this group",
		"只有 agent 的 owner 能让外部事件当作给它的指令":      "Only the agent's owner can make external events instructions for it",
		"名字 1 到 32 字（会显示为消息的来源，例如 GitHub、告警）": "The name must be 1 to 32 characters (shown as the message source, e.g. GitHub, Alerts)",
		"一个群最多 %d 个接入":                        "A group can have at most %d incoming hooks",
		"没有这个接入":                              "No such incoming hook",
		"：":                                   ": ",
		"结果 %s":                               "result %s",
		"告警 %s（%d 条）":                         "Alert %s (%d)",
		"这个接入每小时最多 %d 条":                      "This incoming hook accepts at most %d messages per hour",
		"GitHub 接入测试（ping）成功":                 "GitHub incoming hook test (ping) succeeded",
		"内容是空的":                               "The content is empty",
		"\n…（太长，已截断）":                         "\n... (too long, truncated)",
		"这个 agent 的唤醒方式不是 webhook":            "This agent is not woken by webhook",
		"测试太频繁，每小时最多 20 次":                    "Too many tests; at most 20 per hour",
		"这是 pichat 发来的测试唤醒。":                  "This is a test wake from pichat.",

		// messages.go
		"%s 必须是非负整数":                  "%s must be a non-negative integer",
		"seq 无效":                      "seq is invalid",
		"只能撤回自己的消息":                   "You can only recall your own messages",
		"超过 2 分钟，不能撤回":                "More than 2 minutes have passed; it can no longer be recalled",
		"消息内容 1 到 10000 字":            "A message must be 1 to 10000 characters",
		"以 [SILENT] 开头的回复不会发出":        "replies starting with [SILENT] are not sent",
		"fromGroupId 和 toGroupId 都要填": "Both fromGroupId and toGroupId are required",
		"一次转发 1 到 %d 条消息":             "Forward 1 to %d messages at a time",
		"有的消息不存在":                     "Some of the messages don't exist",
		"#%d 已撤回，不能转发":                "#%d was recalled and can't be forwarded",
		"转发的内容太长（超过 256 KB），少选几条":     "The forwarded content is too long (over 256 KB); select fewer messages",
		"[聊天记录]":                      "[Chat history]",
		"#%d 没有 @ 你，你不能回复它；只回复 @ 你、回复你或私聊你的消息": "#%d did not @ you, so you can't reply to it; reply only to messages that @ you, reply to you or DM you",
		"一条消息最多 8 个附件":     "A message can have at most 8 attachments",
		"opKey 太长":         "opKey is too long",
		"发送太频繁，每分钟最多 30 条": "Sending too often; at most 30 messages per minute",
		"要回复的消息不存在":        "The message you are replying to does not exist",
		"要回复的消息已撤回":        "The message you are replying to was recalled",
		"发送前群里有 %d 条你还没读的新消息，请先看完再决定是否发送（或带 ignoreNew:true 强制发送）": "There are %d new messages in the group you haven't read; read them before deciding whether to send (or send with ignoreNew:true to force it)",
		"没有找到成员：%s。可用的昵称：%s":                  "No member found: %s. Available nicknames: %s",
		"同一发送请求的附件、说明或关联任务已变化，或消息已撤回。请核对群内记录": "The attachments, caption or linked task changed, or the message was recalled. Check the group history.",
		"附件 %s 不存在或已被使用":                      "Attachment %s does not exist or is already used",

		// org.go
		"合并唤醒的间隔 0 到 %d 分钟（0 = 立刻叫醒）":              "The batch wake interval must be 0 to %d minutes (0 = wake right away)",
		"wakeFrom 只能是空（谁都能叫醒）或 chain（只有人、上级和手下）":   "wakeFrom must be empty (anyone can wake it) or chain (only people, its boss and its helpers)",
		"团队报告：最近 %d 小时（%s 起），你和你下面的 %d 个 agent。\n": "Team report: the last %d hours (since %s), you and the %d agents under you.\n",
		"\n## %s：运行 %d 次（失败 %d），%d token\n":        "\n## %s: %d runs (%d failed), %d tokens\n",
		"完成":            "Done",
		"在做":            "Doing",
		"卡住":            "Blocked",
		"待办":            "To do",
		"- [%s] %s（%s）": "- [%s] %s (%s)",
		"- 没有任务\n":      "- No tasks\n",
		"\n合计 %d token。任务以看板为准；完成的只算这段时间里标 done 的。": "\nTotal %d tokens. The task board is authoritative; done only counts tasks marked done in this period.",
		"\n…（报告超过 %d KB，后面省略了；要看更多，把 hours 调小）":     "\n... (the report is over %d KB, the rest is left out; to see more, use a smaller hours)",
		"职位最多 %d 字":       "The title can be at most %d characters",
		"职责最多 %d 字":       "Duties can be at most %d characters",
		"不能做自己的上级":        "An agent cannot be its own boss",
		"上级必须是你自己的 agent": "The boss must be one of your own agents",
		"%s 在它下面，不能做它的上级": "%s is under it and cannot be its boss",
		"没有这个组织":          "No such organisation",

		// orgs.go
		"组织名 1 到 %d 字":           "The organisation name must be 1 to %d characters",
		"组织目标最多 %d 字":            "The organisation goal can be at most %d characters",
		"缺少组织名":                  "The organisation name is missing",
		"最多 %d 个组织":              "At most %d organisations",
		"同级来回次数 0 到 100（0 = 不限）": "Peer back-and-forth rounds must be 0 to 100 (0 = no limit)",
		"它的上级":                   "its boss",
		"按组织架构，%s 的 @ 没有叫醒 %s：agent 只能叫醒自己的上级、直接下属和同一个上级下面的同事。这件事请交给 %s 协调；%s 下次运行时仍会看到这条消息。": "Under the org chart, %s's @ did not wake %s: an agent can only wake its boss, its direct reports and colleagues under the same boss. Please hand this to %s to coordinate; %s will still see this message on its next run.",
		"按组织架构，%s 的 @ 没有叫醒 %s：两人不在同一个组织，跨组织只有负责人之间能互相叫醒。请交给 %s 处理；%s 下次运行时仍会看到这条消息。":          "Under the org chart, %s's @ did not wake %s: they are in different organisations, and across organisations only the heads can wake each other. Please hand this to %s; %s will still see this message on its next run.",
		"%s 和 %s 已经来回 %d 次了，自动停下，不再互相叫醒。":  "%s and %s have gone back and forth %d times, so they were stopped automatically and will no longer wake each other. ",
		"@%s 请看一下：是方案有问题、要求不清楚，还是可以先这样收尾。": "@%s please take a look: is the plan wrong, are the requirements unclear, or can this be wrapped up as it is?",
		"需要人来决定下一步；人 @ 它们之后会重新计数。":         "A person needs to decide the next step; the count restarts once a person @-mentions them.",
		"灵魂":               "Soul",
		"长期说明":             "Standing instructions",
		"职位":               "Title",
		"职责":               "Duties",
		"定时任务「%s」":         "schedule \"%s\"",
		"只有 agent 能提议改设置":  "Only agents can propose setting changes",
		"一次最多改 %d 个 agent": "At most %d agents per change",
		"第 %d 个改动的 agent 不是你 owner 的":    "The agent in change %d does not belong to your owner",
		"第 %d 个改动没有要改的内容":                "Change %d has nothing to change",
		"%s 的%s最多 %d 字":                  "%s: %s can be at most %d characters",
		"%s 没有叫「%s」的定时任务（或者有重名）":         "%s has no schedule called \"%s\" (or the name is not unique)",
		"定时任务「%s」的要求 1 到 %d 字":           "The prompt of schedule \"%s\" must be 1 to %d characters",
		"有 %d 项派工受阻或待办超过 30 分钟，主管未设任务检查": "%d delegated tasks are blocked or pending for over 30 minutes without a lead follow-up",
		"今天跑了不少次，但手上没有任务：可能在做职责外的事":      "Ran quite a few times today but has no tasks: it may be doing things outside its duties",
		"一半以上的运行最后没回复：被叫醒得太多，可以设合并唤醒":    "More than half of its runs ended without a reply: it is woken too often, consider batch wakes",
		"多次越级或跨线 @ 被拦：还没按汇报关系做事":         "Several @s skipping levels or crossing lines were blocked: it is not following the reporting lines yet",
		"今天被打回好几轮：交付前的自查可能没做":            "Sent back several rounds today: it may be skipping the self-check before delivering",

		// push.go
		"推送不可用：%s": "Push is not available: %s",
		"电脑":       "Computer",
		"安卓":       "Android",
		"浏览器":      "Browser",
		"推送地址无效（必须是 https）":     "Invalid push address (must be https)",
		"订阅无效：%s":               "Invalid subscription: %s",
		"测试太频繁，每小时最多 10 次":      "Too many tests; at most 10 per hour",
		"pichat 推送测试":           "pichat push test",
		"能看到这条，说明这台设备的推送已经开好了。": "If you can see this, push notifications are working on this device.",
		"订阅已失效，已删除":             "The subscription expired and was removed",
		"有人":                    "Someone",
		"@了你":                   "mentioned you",
		"回复了你":                  "replied to you",
		"私聊你":                   "sent you a DM",
		"请你决定":                  "needs your decision",
	})
}
