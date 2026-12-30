import { useId, useState, type ReactNode } from 'react'
import { CircleAlert, LoaderCircle, Pencil, X } from 'lucide-react'
import { useConfirm } from '@/components/pichat/confirm'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { authorityQuotes, decisionBrief, decisionCues, decisionHeadline } from '@/lib/decision-brief'
import { fmtTime, randId } from '@/lib/format'
import { answerDecision, cancelDecision, clarifyDecision, fail, loadDecisions, notify, setState, useStore } from '@/lib/store'
import type { Decision } from '@/lib/types'
import { t, tk } from '@/lib/t'
import { cn } from '@/lib/utils'

const FIELD: Record<string, string> = { title: tk('职位'), duty: tk('职责'), soul: tk('灵魂'), ownerNotes: tk('长期说明') }

/** v0.9.6: what an approval would change, per agent, each field folded until opened. */
function Changes({ changes }: { changes: NonNullable<Decision['changes']> }) {
  const agents = useStore((s) => s.agents) ?? []
  return (
    <div className="flex flex-col gap-1 rounded-control border border-border bg-background p-2 text-[12.5px]">
      <span className="text-muted-foreground">{t('要改的设置')}</span>
      {changes.map((c) => (
        <div key={c.agentId} className="flex flex-col gap-0.5">
          <span className="font-medium text-foreground">{agents.find((a) => a.id === c.agentId)?.displayName ?? c.agentId}</span>
          {(['title', 'duty', 'soul', 'ownerNotes'] as const)
            .filter((k) => c[k] !== undefined)
            .map((k) => (
              <details key={k} className="pl-2">
                <summary className="cursor-pointer text-body">
                  {c[k] === '' ? t('{field}：清空', { field: t(FIELD[k]) }) : t(FIELD[k])}
                </summary>
                {c[k] && <p className="mt-0.5 whitespace-pre-line text-muted-foreground">{c[k]}</p>}
              </details>
            ))}
          {(c.schedules ?? []).map((sc) => (
            <details key={sc.name} className="pl-2">
              <summary className="cursor-pointer text-body">{t('定时任务「{name}」的要求', { name: sc.name })}</summary>
              <p className="mt-0.5 whitespace-pre-line text-muted-foreground">{sc.prompt}</p>
            </details>
          ))}
        </div>
      ))}
    </div>
  )
}

// Only these two kinds of request have a fixed option order on the server.
function approvalEffects(d: Decision) {
  if (d.taskApproval === 'pending') {
    return [d.scope?.independentReview ? t('批准后仍需独立审核。') : t('批准后，Agent 还需将任务标为完成。'), t('已做的操作不会自动撤销。')]
  }
  if (d.changes?.length) {
    return [t('所有改动立即生效。'), t('保留原设置。')]
  }
}

type DecisionCardProps = {
  d: Decision
  canAnswer: boolean
  source?: ReactNode
  original?: ReactNode
}

// Let people understand an ambiguous old request before confronting
// technical details. The only option buttons are inside the full request.
function ReviewFirst({ d, children, explain, tag }: {
  d: Decision
  children: ReactNode
  explain: ReactNode
  tag: ReactNode
}) {
  if (!d.clarity || d.clarity === 'long') return children
  const authority = d.clarity === 'authority'
  const cues = decisionCues(d)
  const quotes = authority ? authorityQuotes(d.options, cues.revision) : []
  return (
    <>
      <div className="space-y-1.5">
        {tag}
        <h3 className="text-[15px] leading-snug font-semibold text-foreground">
          {decisionHeadline(d)}
        </h3>
        {quotes.length > 0 && <p>{quotes.map(({ quote, indices }) => (
          <span className="block" key={quote}>{t('第 {items} 项含「{quote}」。', { items: indices.join(t('、')), quote })}</span>
        ))}</p>}
        {authority && <p>{cues.release
          ? t('核实来源和同意发布要分开。还不确定就先追问。')
          : t('核实之前的操作和批准下一步要分开。还不确定就先追问。')}</p>}
        {!authority && <p>{t('请对方说明每个选择的实际后果，再决定。')}</p>}
        {(cues.plan || cues.silence) && <p className="font-medium text-foreground">
          {cues.plan && t('原计划 {plan}。', { plan: cues.plan })}
          {cues.silence && t('申请里写明「{text}」。', { text: cues.silence })}
        </p>}
        {(cues.rollback || cues.writers || cues.missingSource) && (
          <ul className="list-disc space-y-1 rounded-control bg-warning/10 py-2 pr-2 pl-6 text-foreground">
            {cues.rollback && <li>{t('如果网页退回旧版，大家就用不上现在的页面了。')}</li>}
            {cues.missingSource && <li>{t('缺少源代码，可能无法重新做出相同的版本。')}</li>}
            {cues.writers && <li>{t('两个程序同时改同一份数据，可能相互覆盖。')}</li>}
          </ul>
        )}
        {explain}
      </div>
      <details className="group">
        <summary className="cursor-pointer py-2 font-medium text-foreground">{t('查看完整申请、风险和 {n} 个选项', { n: d.options.length })}</summary>
        <div className="space-y-2">{children}</div>
      </details>
    </>
  )
}

export function DecisionCard({ d, canAnswer, source, original }: DecisionCardProps) {
  const id = useId()
  const [busy, setBusy] = useState<number | 'text' | 'question' | null>(null)
  const [note, setNote] = useState('')
  const [asking, setAsking] = useState(false)
  const [question, setQuestion] = useState('')
  const [key, newKey] = useState(randId)
  const [writing, setWriting] = useState(false)
  const { ask, dialog } = useConfirm()
  const meId = useStore((s) => s.me?.id)
  const myAgent = useStore((s) => (s.agents ?? []).some((a) => a.id === d.agent?.id))
  const open = d.status === 'open'
  const mayAnswer = canAnswer && ((!d.taskApproval && !d.changes?.length) || d.askTo.id === meId)
  const canDrop = open && (d.askTo.id === meId || myAgent)
  const clarify = async (text: string) => {
    if (busy !== null) return
    setBusy('question')
    try {
      await clarifyDecision(d, text, key)
      setQuestion('')
      setAsking(false)
      newKey(randId())
      notify(t('已发出追问，仍等你做决定。'))
    } catch (e) {
      fail(e)
      void loadDecisions()
    } finally {
      setBusy(null)
    }
  }

  const drop = async () => {
    if (busy !== null) return
    const ok = await ask({
      title: t('撤销申请'),
      description: t('撤销申请，不发送答复。'),
      confirmText: t('撤销申请'),
      destructive: true,
    })
    if (!ok) return
    setBusy('text')
    try {
      await cancelDecision(d)
      notify(t('已撤销申请'))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(null)
    }
  }

  const pick = async (i: number | null) => {
    if (busy !== null) return
    if (i === null && (!note.trim() || d.taskApproval || d.changes?.length || !await ask({
      title: t('确定用这段话作为最终答复吗？'),
      description: t('提交后将结束这项决定。如果想先问清楚，请点「追问」。'),
      confirmText: t('提交文字答复'),
    }))) return
    setBusy(i ?? 'text')
    try {
      await answerDecision(d, i, note.trim())
      setNote('')
    } catch (e) {
      fail(e)
      void loadDecisions()
    } finally {
      setBusy(null)
    }
  }

  const recipient = d.askTo.id === meId ? t('问你') : t('问 {name}', { name: d.askTo.name })
  if (!open) return <ClosedDecision d={d} recipient={recipient} original={original} />

  const brief = decisionBrief(d)
  const effects = approvalEffects(d)
  const compact = !!d.clarity && d.clarity !== 'long'
  const high = d.taskApproval === 'pending'
  const refs = [...new Set([d.scope?.deliverySeq, ...(d.refs ?? [])])].filter((n): n is number => !!n && Number.isSafeInteger(n) && n > 0)
  const choose = async (i: number) => {
    if (i === 0 && effects) {
      const confirmed = await ask({
        title: high ? t('确认批准本次任务吗？') : t('确认立即应用上面列出的全部设置吗？'),
        confirmText: t('确认批准'),
        destructive: true,
        description: (
          <span className="block max-h-[45dvh] space-y-2 overflow-y-auto text-left [overflow-wrap:anywhere]">
            <span className="block font-medium text-foreground">{brief.title}</span>
            {brief.task && <span className="block">{t('关联任务「{title}」', { title: brief.task })}</span>}
            {brief.choices[0]?.explanation && <span className="block">{brief.choices[0].explanation}</span>}
            <span className="block text-foreground">{brief.risk ? t('风险') + '  ' + brief.risk : t('请查看原文，确认风险。')}</span>
            <span className="block">{effects[0]}</span>
            {note.trim() && <span className="block">{t('补充说明')} {note.trim()}</span>}
          </span>
        ),
      })
      if (!confirmed) return
    } else if (d.clarity && !effects) {
      if (!await ask({
        title: t('确认按原文选择第 {n} 项吗？', { n: i + 1 }),
        confirmText: t('确认并回复'),
        destructive: true,
        description: (
          <span className="block max-h-[45dvh] space-y-2 overflow-y-auto text-left [overflow-wrap:anywhere]">
            <span className="block font-medium text-foreground">{d.options[i]}</span>
            <span className="block">{t('这会提交整项内容，不能只同意其中一部分。')}</span>
            {brief.risk && <span className="block">{t('风险')} {brief.risk}</span>}
            {note.trim() && <span className="block">{t('补充说明')} {note.trim()}</span>}
          </span>
        ),
      })) return
    }
    await pick(i)
  }
  const tag = (
    <span className={cn('rounded-chip px-1.5 py-px text-[11.5px] leading-4 font-medium whitespace-nowrap', high ? 'bg-destructive/10 text-destructive' : 'bg-tag text-brand')}>
      {high ? t('高风险任务') : d.changes?.length ? t('修改设置') : d.askTo.id === meId ? t('请你选择') : t('待决定')}
    </span>
  )
  return (
    <article className={cn('@container w-full min-w-0 rounded-card border border-border bg-card text-[13px] leading-5 text-body [overflow-wrap:anywhere]', !source && 'max-w-xl')}>
      <div className="space-y-2 p-2 @min-[270px]:px-3 @min-[480px]:px-4 @min-[480px]:py-3">
        {source && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
            {tag}
            <span>{d.agent.name}</span>
            <span className="font-mono tabular-nums">{fmtTime(d.createdAt)}</span>
            {source}
          </div>
        )}
        <ReviewFirst d={d} tag={!source && tag} explain={
          mayAnswer && !d.clarification && !asking && (
            <div className="space-y-1 pt-1">
              <Button type="button" size="sm" variant="outline" className="h-auto max-w-full whitespace-normal pointer-coarse:min-h-10" disabled={busy !== null}
                onClick={() => clarify(t('请一次只讲一件事。先说明需要我核实什么、依据在哪里。再用日常用语说明各选项的影响和不回复的后果。只解释，不执行。'))}>
                {t('请对方分开说明')}
              </Button>
              <p className="text-xs text-muted-foreground">{t('只向原对话发追问，不提交决定。')}</p>
            </div>
          )
        }>
        <div className="space-y-1">
          <h3 className="text-sm leading-[21px] font-semibold text-foreground">
            {!source && !compact && <span className="mr-1.5">{tag}</span>}
            {!source && d.askTo.id !== meId && <span className="mr-1.5 text-xs font-normal text-muted-foreground">{recipient}</span>}
            {compact && !effects ? <span className="whitespace-pre-wrap font-normal">{d.question}</span> : brief.title}
          </h3>
          {brief.task && <p>{t('关联任务「{title}」', { title: brief.task })}</p>}
          {d.scope?.assignee && <p>{t('负责人 {name}', { name: d.scope.assignee })}</p>}
          {d.scope?.goal && d.scope.goal !== brief.task && <p className="whitespace-pre-wrap">{t('任务目标 {goal}', { goal: d.scope.goal })}</p>}
          {(!compact || effects) && brief.context && (d.clarity === 'long' && brief.context.length > 100 ? (
            <details>
              <summary className="cursor-pointer py-1 text-xs text-muted-foreground">{t('查看申请背景')}</summary>
              <p className="whitespace-pre-wrap">{brief.context}</p>
            </details>
          ) : <p className="whitespace-pre-wrap">{brief.context}</p>)}
        </div>
        {!effects && d.brief?.impact && <p className="whitespace-pre-wrap"><span className="mr-2 font-medium text-foreground">{t('影响')}</span>{d.brief.impact}</p>}
        {!effects && d.brief?.alternative && <p className="whitespace-pre-wrap"><span className="mr-2 font-medium text-foreground">{t('其他选择')}</span>{d.brief.alternative}</p>}
        {brief.risk ? (
          <div className="flex items-start gap-1.5 rounded-control bg-warning/10 px-2 py-1.5 text-foreground">
            <CircleAlert className="mt-0.5 size-3.5 shrink-0 text-warning" />
            <div className="min-w-0">
              <span className="mr-2 font-medium text-mention-me">{t('风险')}</span>
              <span className="whitespace-pre-wrap">{brief.risk}</span>
            </div>
          </div>
        ) : effects && <p className="text-muted-foreground">{t('请查看原文，确认风险。')}</p>}
        {brief.advice && (
          <p className="whitespace-pre-wrap">
            <span className="mr-2 font-medium text-brand">{t('建议')}</span>{brief.advice}
          </p>
        )}
        {refs.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-muted-foreground">
            {t('相关消息')}
            {refs.map(seq => (
              <a key={seq} className="font-medium text-brand tabular-nums hover:underline" href={`#/g/${d.groupId}?seq=${seq}`}
                onClick={() => setState({ focus: { gid: d.groupId, seq } })}>
                {seq === d.scope?.deliverySeq && d.scope.author ? t('{name} 交付的 #{seq}', { name: d.scope.author, seq }) : '#' + seq}
              </a>
            ))}
          </div>
        )}
        {!!d.changes?.length && <Changes changes={d.changes} />}
        <div className="border-y border-border">
          {(mayAnswer || effects) && (
            <div className="flex flex-wrap justify-between gap-x-2 gap-y-1 pt-2 text-xs text-muted-foreground">
              {effects && <span>{t('只有 {name} 能批准，文字回复不算批准。', { name: d.askTo.name })}</span>}
              {mayAnswer && !effects && <span>{d.clarity ? t('选中后还需确认，才会发回原对话。') : t('点选后立即回复到原对话。')}</span>}
            </div>
          )}
          <ol className="divide-y divide-border">
            {brief.choices.map(({ title, detail, explanation }, i) => {
              // A short, unique action can label the button. Otherwise show the full
              // text next to a numbered button, preserving the original option index.
              const shortAction = (detail || explanation) && title.length <= 12 &&
                brief.choices.filter(c => c.title === title).length === 1
              const label = effects ? d.options[i] : shortAction && !d.clarity ? t('选「{action}」', { action: title }) : ''
              return (
                <li key={i} className="grid items-center gap-2 py-2 @min-[270px]:grid-cols-[minmax(0,1fr)_auto] @min-[480px]:gap-4">
                  <div id={`${id}-option-${i}`} className="min-w-0 space-y-0.5">
                    {(!label || !mayAnswer) && <strong className="text-foreground">{i + 1}. {title}</strong>}
                    {detail && <p>{detail}</p>}
                    {explanation && <p className="whitespace-pre-wrap">{explanation}</p>}
                    {effects?.[i] && <p className={cn(explanation && 'text-[12.5px] text-muted-foreground')}>{effects[i]}</p>}
                  </div>
                  {mayAnswer && (
                    <Button type="button" size="sm" variant="outline"
                      aria-describedby={`${id}-option-${i}`}
                      className="h-auto min-h-8 max-w-full min-w-24 justify-self-end rounded-control px-2 py-1 text-foreground whitespace-normal pointer-coarse:min-h-10 @min-[270px]:max-w-[42cqw]"
                      disabled={busy !== null} onClick={() => choose(i)}>
                      {busy === i && <LoaderCircle className="animate-spin" />}
                      {label || t('选第 {n} 项', { n: i + 1 })}
                    </Button>
                  )}
                </li>
              )
            })}
          </ol>
        </div>
        </ReviewFirst>
        {d.clarification && (
          <section className="space-y-1 rounded-control bg-muted/60 p-2">
            <p className="text-muted-foreground">
              <a className="mr-1 text-brand" href={`#/g/${d.groupId}?seq=${d.clarification.seq}`}>#{d.clarification.seq}</a>
              {d.clarification.question}
            </p>
            {d.clarification.replySeq ? (
              <p className="whitespace-pre-wrap">
                <a className="mr-1 text-brand" href={`#/g/${d.groupId}?seq=${d.clarification.replySeq}`}>
                  {d.agent.name} #{d.clarification.replySeq}
                </a>
                {d.clarification.reply}
              </p>
            ) : <p>{t('等 {name} 解释，尚未做决定。', {name: d.agent.name})}</p>}
          </section>
        )}
        {(mayAnswer || canDrop) && dialog}
        {mayAnswer && asking && (
          <div className="space-y-1">
            <p className="text-xs text-muted-foreground">{t('追问会发到原对话，所有成员可见。只请对方解释，不批准或执行。')}</p>
            <div className="flex gap-1.5">
              <Input autoFocus value={question} onChange={e => {setQuestion(e.target.value);newKey(randId())}} aria-label={t('追问')} className="md:text-[13px]" maxLength={1000} disabled={busy !== null} />
              <Button type="button" size="sm" variant="outline" onClick={() => clarify(question.trim())} disabled={!question.trim() || busy !== null}>
                {t('发送追问')}
              </Button>
            </div>
          </div>
        )}
        {mayAnswer && writing && (
          <div className="flex flex-wrap gap-1.5">
            <Input autoFocus value={note} onChange={e => setNote(e.target.value)} aria-label={t('补充说明')} placeholder={t('补充说明（可选）')} className="min-w-28 flex-1 md:text-[13px]" maxLength={1000} />
            {!effects && <Button type="button" onClick={() => pick(null)} size="sm" variant="outline" className="h-8" disabled={!note.trim() || busy !== null}>
              {busy === 'text' ? <LoaderCircle className="animate-spin" /> : t('提交文字答复')}
            </Button>}
          </div>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
          {(!compact || effects || original) && <details className="min-w-0">
            <summary className="w-max max-w-full cursor-pointer overflow-hidden leading-6 hover:text-foreground pointer-coarse:leading-8">{original ? t('查看原消息') : t('查看原申请')}</summary>
            <div className="mt-3 text-[13px] leading-relaxed text-body">
              {original ?? <>
                <p className="whitespace-pre-wrap">{d.question}</p>
                {d.taskId && <p className="text-xs">{d.taskId}</p>}
                {d.brief?.impact && <p>{t('影响')} {d.brief.impact}</p>}
                {d.brief?.alternative && <p>{t('其他选择')} {d.brief.alternative}</p>}
                {d.brief?.risk && <p>{t('风险')} {d.brief.risk}</p>}
                {d.brief?.recommendation && <p>{t('建议')} {d.brief.recommendation}</p>}
                <ol className="mt-2 list-decimal pl-4">{d.options.map((o, i) => <li key={i}>{o}</li>)}</ol>
              </>}
            </div>
          </details>}
          <div className="ml-auto flex max-w-full flex-wrap justify-end gap-x-1">
            {mayAnswer && (
              <>
                {!compact && !asking && !d.clarification && <Button type="button" size="xs" variant="ghost" className="px-1.5 text-brand pointer-coarse:min-h-10" disabled={busy !== null}
                  title={t('向原对话发送解释请求，不提交决定')} onClick={() => clarify('')}>
                  {t('请解释一下')}
                </Button>}
                <Button type="button" size="xs" variant="ghost" className="px-1.5 text-brand pointer-coarse:min-h-10"
                  aria-expanded={asking} disabled={busy !== null} onClick={() => setAsking(!asking)}>
                  {asking ? t('收起追问') : t('追问')}
                </Button>
              </>
            )}
            {/* A note that will be sent with an option must stay visible. */}
            {mayAnswer && !note && (
              <Button type="button" size="xs" variant="ghost" className="px-1.5 pointer-coarse:min-h-10 @max-[270px]:px-1"
                aria-expanded={writing} onClick={() => setWriting(v => !v)}>
                <Pencil className="@max-[270px]:hidden" />{writing ? t('收起说明') : t('补充说明')}
              </Button>
            )}
            {canDrop && (
              <Button type="button" size="xs" variant="ghost" className="px-1.5 pointer-coarse:min-h-10 @max-[270px]:px-1" disabled={busy !== null} onClick={drop} title={t('撤销申请，不发送答复。')}>
                <X className="@max-[270px]:hidden" />{t('撤销申请')}
              </Button>
            )}
          </div>
        </div>
      </div>
    </article>
  )
}

// Show the recorded action. A typed reply can literally say "approve" and
// older approvals may not have recorded an option. Never guess from the answer.
function outcome(d: Decision) {
  if (d.status !== 'answered') return t('已取消')
  if (d.taskApproval === 'approved') return t('已批准此任务')
  if (d.taskApproval === 'declined') return t('已拒绝')
  if (d.taskApproval === 'comment') return t('仅文字回复，未批准')
  if (d.changes?.length && d.answerOption != null)
    return d.answerOption === 0 ? t('已应用设置') : t('保留原设置。')
  return d.answerOption != null ? t('已决定') : t('已回复')
}

function ClosedDecision({ d, recipient, original }: { d: Decision; recipient: string; original?: ReactNode }) {
  return (
    <div className="w-full max-w-xl space-y-1.5 rounded-card border border-border bg-card p-3 text-[13px] text-body [overflow-wrap:anywhere]">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span className="rounded-chip bg-accent px-1.5 py-px text-[11.5px] font-medium text-foreground">{outcome(d)}</span>
        <span>{recipient} · {fmtTime(d.createdAt)}</span>
      </div>
      <p className="font-medium text-foreground">{decisionBrief(d).title}</p>
      {d.status === 'answered' && d.answer && (
        <p className="whitespace-pre-wrap">
          {t('回复：{answer}', { answer: d.answer })}
          {d.answeredAt ? <span className="ml-1.5 text-xs text-muted-foreground tabular-nums">{fmtTime(d.answeredAt)}</span> : null}
        </p>
      )}
      {!!d.changes?.length && <Changes changes={d.changes} />}
      {original && (
        <details>
          <summary className="cursor-pointer py-1 text-xs text-muted-foreground hover:text-foreground">{t('查看原消息')}</summary>
          {original}
        </details>
      )}
    </div>
  )
}
