import type { TaskComparison, TaskReading } from '@/lib/tasks'
import { t, tk } from '@/lib/t'

const relation = {
  checkReceipt: tk('核对交接'),
  dependency: tk('前后任务'),
  review: tk('审核与返工'),
  handoff: tk('可能已转交'),
  duplicate: tk('可能重复'),
  superseded: tk('可能已被替代'),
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
  const seen = new Set([reading.title, ...omit])
  const rows = [
    [t('主题'), reading.topic],
    [t('背景'), reading.background],
    [submitted ? t('要做什么') : t('原定要求'), reading.description],
    [t('最近进展'), reading.progress],
    [t('受阻原因'), reading.blocker],
    [submitted ? t('已提交') : t('完成事项'), reading.delivery],
    [t('下一步'), reading.next],
  ].filter((row): row is [string, string] => {
    if (!row[1] || seen.has(row[1])) return false
    seen.add(row[1])
    return true
  })
  if (!rows.length && !reading.related) return null
  return (
    <dl className="my-1.5 space-y-1 text-[13px] leading-[1.65] [overflow-wrap:anywhere]">
      {rows.map(([label, value]) => (
        <div key={label}>
          <dt className="mr-2 inline text-xs text-muted-foreground">{label}</dt>
          <dd className="inline text-body">{value}</dd>
        </div>
      ))}
      {reading.related && <Comparison item={reading.related} />}
    </dl>
  )
}
