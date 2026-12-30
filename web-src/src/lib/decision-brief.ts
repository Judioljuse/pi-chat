import { t } from './t.ts'
import type { Decision } from './types'

type Request = Pick<Decision, 'question' | 'options' | 'changes' | 'taskApproval' | 'taskId' | 'brief' | 'scope' | 'clarity'>

// Presentation only. Keep the original option indices, never infer a system
// approval or a recommendation from free text, and preserve the full source.
function choice(text: string) {
  const parts = /^([^:：\n]{1,18})(?:：\s*|:\s+)(.+)$/.exec(text)
  return { title: parts?.[1].trim() || text, detail: parts?.[2] ?? '', explanation: '' }
}

// Only join an explanation to a unique, explicitly named option. The two
// approval types with server-defined buttons have a guaranteed order.
function attachExplanation(line: string, choices: ReturnType<typeof choice>[], fixed: boolean) {
  const match = /^(批准|不批准|同意|不同意|approve|decline|if approved|if declined)(后|或未回复)?[：:,，]\s*(.+)$/i.exec(line)
  if (!match) return false
  const approve = /^(批准|同意|approve|if approved)$/i.test(match[1])
  const label = match[1].toLowerCase().replace(/^if (approve|decline)d$/, '$1')
  const targets = fixed ? [choices[approve ? 0 : 1]] : choices.filter(c => c.title.toLowerCase() === label)
  const target = targets[0]
  if (targets.length !== 1 || !target || target.explanation) return false
  // Keep the qualification when the outcome also covers no response.
  const effect = match[2]?.startsWith('或') ? line : match[3] // i18n-ignore: input syntax
  if (target.detail !== effect) target.explanation = effect
  return true
}

// createDecision puts the task reference before the actual question. Only
// separate it when it matches the server's pending approval and task ID.
function taskPrefix(d: Request) {
  if (d.taskApproval !== 'pending' || !d.taskId) return
  const match = /^高风险任务 (\S+?)「([^」\n]+)」申请批准。/.exec(d.question)
    ?? /^Approval requested for high-risk task (\S+) “([^”\n]+)”\. /.exec(d.question)
  if (match && match[1] === d.taskId) return match
}

const caution = /可能|未确认|还不知道|尚不清楚|无法确认|\b(?:risk|might|could|unknown|unverified)\b/i

// Some older requests start with a long history and end with one
// explicit request. Keep the wording intact and leave conditional or
// quoted statements where they were. Never invent a shorter question.
function lead(line: string, legacy: boolean) {
  const first = line.match(/^.*?(?:[？。！]|[?!](?=\s|$))/)?.[0] || line
  if (legacy && first.length > 72 && !/[？?]/.test(first)) {
    const ask = /[。！；，]\s*(请[你您]?(?:单点|单独|明确)?(?:确认|选择|决定|选定)[^。！？“”「」]{2,96}[。！？]?)$/.exec(line)
    if (ask && !/请[你您]?(?:单点|单独|明确)?(?:确认|选择|决定|选定)/.test(line.slice(0, ask.index))) {
      const before = line.slice(0, ask.index + 1)
      const clause = before.split(/[。！；]/).at(-1) ?? ''
      if (!/(?:如果|若|除非|仅当|只有|待.*后|先.*再|条件|例如|[“「])/.test(clause))
        return { title: ask[1], rest: before.replace(/，$/, '。') } // i18n-ignore: original Chinese sentence punctuation
    }
  }
  return { title: first, rest: line.slice(first.length).trim() }
}

export function decisionBrief(d: Request) {
  const fixed = d.taskApproval === 'pending' || !!d.changes?.length
  const choices = d.options.map(choice)
  const prefix = !d.scope && taskPrefix(d)
  const source = d.scope?.question ?? (prefix ? d.question.slice(prefix[0].length) : d.question)
  const lines = source.trim().split(/\r?\n/).map(line => line.trim()).filter(Boolean)
  const first = lines.shift() || d.question
  const { title, rest } = lead(first, d.clarity === 'long' || (!d.brief && !d.scope))
  if (rest) lines.unshift(rest)
  const context: string[] = [], risks: string[] = [], advice: string[] = []
  for (const line of lines) {
    if (attachExplanation(line, choices, fixed)) continue
    if (fixed && /^(业务目标 |交付 #|Business goal |Delivery #)/.test(line)) {
      context.push(line)
      continue
    }
    const risk = /^(?:主要风险|最大风险|风险和影响|风险|risks?|main risk)[：:]\s*(.+)$/i.exec(line)
    const tip = /^(?:建议|我的建议|推荐|recommendation|advice)[：:]\s*(.+)$/i.exec(line)
    if (risk) risks.push(risk[1])
    else if (tip) advice.push(tip[1])
    else {
      // Earlier requests often put everything in one paragraph.
      const background: string[] = []
      for (const part of line.split(/(?<=[。！？])|(?<=[.!?])\s+/)) {
        const sentence = part.trim()
        if (!sentence) continue
        const suggested = /^(?:我?建议(?!书)|I recommend\s+|I suggest\s+)(.+)$/i.exec(sentence)
        if (suggested) advice.push(suggested[1])
        else if (caution.test(sentence)) risks.push(sentence)
        else background.push(sentence)
      }
      if (background.length) context.push(background.join(/[\u3400-\u9fff]/.test(line) ? '' : ' '))
    }
  }
  const extra = d.brief
  // Keep negatives and qualifications. Remove only a redundant field
  // heading or introductory “I recommend” under the same card heading.
  const risk = extra?.risk?.replace(/^(?:风险(?:和限制)?|risks?)\s*[：:]\s*(?=\S)/i, '')
  const suggestion = extra?.recommendation?.replace(/^(?:我?建议(?!书)(?:和理由)?[：:]?\s*|(?:recommendation\s*:|I recommend\b)\s*)(?=\S)/i, '')
  if (risk && !risks.includes(risk)) risks.push(risk)
  if (suggestion && !advice.includes(suggestion)) advice.push(suggestion)
  // Only server-defined actions have a known order. A custom first option
  // may mean "no", and prefix matching must never stand in for a click.
  if (fixed && extra) {
    for (const [i, text] of [extra.impact, extra.alternative].entries()) {
      const c = choices[i]
      if (c && text && text !== c.explanation && text !== c.detail)
        c.explanation = [c.explanation, text].filter(Boolean).join('\n')
    }
  }
  return { title, task: d.scope?.title ?? (prefix ? prefix[2] : undefined), context: context.join('\n'), risk: risks.join('\n'), advice: advice.join('\n'), choices }
}

// A reading aid for older cards. Only repeat an identifier if the original
// question unambiguously asks about that revision. Do not guess the answer,
// what silence means, or what any of the numbered choices will do.
export function decisionCues(d: Request) {
  const source = d.scope?.question ?? d.question
  const text = [source, ...Object.values(d.brief ?? {}), ...d.options].join('\n')
  const commits = [...source.matchAll(/(?:提交|commit)\s+([a-f\d]{7,40})\b(?:(?!提交|commit)[^。！？?\n]){0,70}?(?:(?:你|您)(?:本人)?(?:的)?(?:授权|批准)|authori[sz]ed by you)/gi)]
  const revision = commits.length === 1 ? commits[0][1] : undefined
  // An explicit opening schedule is useful. Other times can be past
  // builds, source timestamps or checks, and must never become deadlines.
  const plan = /^(?:@\S+\s+)?(?:原定|计划|定于)?\s*((?:(?:今天|明天|(?:\d{4}-)?\d{1,2}[-月]\d{1,2}日?)\s*)?(?:[01]?\d|2[0-3]):[0-5]\d\s*(?:发布|上线|发货|付款|停机|开会))(?:窗口?)?(?=$|[\s，,。（(：:])/.exec(source.trim())?.[1]
  const silence = /(?:^|[，,。；;\s])((?:未确认|不回复|未回复)(?:即|就|则)(?:顺延|延期|暂缓|不发布))(?=$|[，,。；;：:\s])/.exec(source)?.[1]
  return {
    revision,
    plan,
    silence,
    release: /发布|上线|部署|\b(?:release|deploy)\b/i.test(text),
    rollback: /(?:页面|网站|网页).{0,12}(?:回退|退回)|(?:page|site).{0,25}roll(?:s|ed)? back/i.test(text),
    missingSource: /源码(?:还没找到|未找到|找不到|缺失)|(?:找不到|没找到)(?:原始)?源码|missing source code/i.test(text),
    writers: /双写|第二\s*writer|two writers|concurrent writes/i.test(text),
  }
}

// Quote only self-contained clauses about the SAME identifier, including
// any negation. An unmatched or conditional option means no shortcut at all.
// Never derive a vote, default, or permission from these labels.
export function authorityQuotes(options: string[], revision?: string) {
  if (!revision || options.length < 2) return []
  const groups = new Map<string, number[]>()
  for (const [i, option] of options.entries()) {
    if (/如果|除非|假设|尚未|并非|若|待核|不确定|\b(?:if|unless|uncertain)\b/i.test(option)) return []
    const clauses = option.split(/[、，,；;：:。()（）\n]/).map(s => s.trim()).filter(s => s.includes(revision))
    if (clauses.length !== 1) return []
    const quote = clauses[0]
    const match = /^([a-f0-9]{7,40})\s*(?:(?:非我|不是我|我已|我|未|已)?授权|(?:not )?authori[zs]ed by me)$/i.exec(quote)
    if (match?.[1] !== revision) return []
    groups.set(quote, [...(groups.get(quote) ?? []), i + 1])
  }
  if (groups.size > 2) return []
  return Array.from(groups, ([quote, indices]) => ({ quote, indices }))
}

// A mixed question can also appear as the first line of a work goal.
// For ordinary decisions keep the agent's actual wording.
export function decisionHeadline(d: Request) {
  if (d.clarity === 'authority') {
    const { revision } = decisionCues(d)
    return revision
      ? t('这次改动是你授权的吗？（{id}）', { id: revision })
      : t('先核实之前的操作是谁做的、谁同意的')
  }
  const title = decisionBrief(d).title
  if (!d.clarity || d.clarity === 'long' || (title.length <= 78 && /[?？]$/.test(title))) return title
  return d.clarity === 'combined' ? t('这份申请把几件事放在了一起') : t('先问清这项操作会影响谁')
}
