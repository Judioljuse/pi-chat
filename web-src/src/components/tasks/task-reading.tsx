import type { TaskComparison, TaskReading } from '@/lib/tasks'
import { t, tk } from '@/lib/t'

const relation = {
  checkReceipt: tk('核对交接'),
  dependency: tk('前后任务'),
  review: tk('审核与返工'),
  handoff: tk('可能已转交'),
  duplicate: tk('可能重复'),
  superseded: tk('与另一项工作的关系'),
  conflict: tk('两处记录不一致'),
  followup: tk('后续工作'),
}

function Comparison({ item }: { item: TaskComparison }) {
  const label = t(relation[item.kind])
  const summary =
    item.kind === 'checkReceipt'
      ? t('「{item}」已标记完成，请确认是否收到了需要的结果。', { item: item.title })
      : item.summary || t('请对照「{item}」的记录。', { item: item.title })
  return (
    <div>
      <dt className="mr-2 inline text-xs text-muted-foreground">{label}</dt>
      <dd className="inline text-body">
        {summary}
        {item.quote && (
          <details className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
            <summary className="cursor-pointer">{item.verifiedLink ? t('查看关联任务原文') : t('查看模型比对的原文')}</summary>
            <p className="mt-1 font-medium">{item.title}</p>
            <blockquote className="my-1 border-l-2 border-border pl-2">{item.quote}</blockquote>
          </details>
        )}
      </dd>
    </div>
  )
}

/** One explanation per fact. The status and link to evidence come from the card. */
export function ReadingDetails({
  reading,
  omit = [],
  submitted = false,
}: {
  reading: TaskReading
  omit?: string[]
  submitted?: boolean
}) {
  const key = (s: string) => s.trim().replace(/[。.!！]+$/, '')
  const seen = new Set([reading.title, ...omit].map(key))
  const unique = (entries: [string, string | undefined][]) => entries.filter((row): row is [string, string] => {
    if (!row[1] || seen.has(key(row[1]))) return false
    seen.add(key(row[1]))
    return true
  })
  // Show what changed and what someone can act on. Keep source material
  // accessible, without making people read topic, background and scope first.
  const primary = unique([
    [t('受阻原因'), reading.blocker],
    [submitted ? t('已提交') : t('完成事项'), reading.delivery],
    [t('目前知道什么'), reading.progress],
    [t('下一步'), reading.next],
  ])
  const background = unique([
    [t('为什么做'), reading.background],
    [submitted ? t('要做什么') : t('原定要求'), reading.description],
    [t('主题'), reading.topic],
  ])
  if ((!primary.length || !reading.progress) && background.length && background[0][0] !== t('主题'))
    primary.push(background.shift()!)
  const related = reading.related
  const important = related?.kind === 'checkReceipt' || related?.kind === 'conflict'
  if (!primary.length && !background.length && !related) return null
  const rows = (items: [string, string][]) => items.map(([label, value]) => (
    <div key={label}>
      <dt className="mr-2 inline text-xs text-muted-foreground">{label}</dt>
      <dd className="inline text-body">{value}</dd>
    </div>
  ))
  return (
    <div className="my-1.5 space-y-1 text-[13px] leading-[1.65] [overflow-wrap:anywhere]">
      <dl className="space-y-1">
        {rows(primary)}
        {important && <Comparison item={related} />}
      </dl>
      {(!!background.length || (related && !important)) && (
        <details className="text-muted-foreground">
          <summary className="cursor-pointer py-1 text-xs">{t('查看背景和关联记录')}</summary>
          <dl className="space-y-1">
            {rows(background)}
            {related && !important && <Comparison item={related} />}
          </dl>
        </details>
      )}
    </div>
  )
}
