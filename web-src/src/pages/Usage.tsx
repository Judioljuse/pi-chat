import { useEffect, useMemo, useState } from 'react'
import { BarChart3 } from 'lucide-react'
import { Empty, Page, Section } from '@/components/pichat/page'
import { Segmented } from '@/components/pichat/segmented'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { getAndKeep, lastGet } from '@/lib/api'
import { useStore } from '@/lib/store'
import { getLang, t, tp } from '@/lib/t'

interface Stat {
  runs: number
  failed: number
  durationMs: number
  inputTokens: number
  outputTokens: number
  cacheTokens: number
  costUsd: number
}
interface Usage {
  days: number
  total: Stat
  agents: (Stat & { id: string; name: string })[]
  groups: (Stat & { id: string; name: string })[]
  byDay: (Stat & { day: string })[]
  scope: 'mine' | 'all'
}

// English uses compact numbers (12.3K, 1.2B); Chinese keeps 万 / 亿.
const compact = (n: number) => new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(n)
const num = (n: number) =>
  n >= 1e4 && getLang() === 'en'
    ? compact(n)
    : n >= 1e8
      ? `${(n / 1e8).toFixed(1)} 亿` // i18n-ignore
      : n >= 1e4
        ? `${(n / 1e4).toFixed(1)} 万` // i18n-ignore
        : String(Math.round(n))
const dur = (ms: number) => {
  if (ms < 60000) return t('{n} 秒', { n: Math.round(ms / 1000) })
  const m = Math.round(ms / 60000)
  return m < 60 ? t('{n} 分钟', { n: m }) : t('{n} 小时', { n: (m / 60).toFixed(1) })
}
const usd = (v: number) => (v > 0 ? `$${v < 1 ? v.toFixed(3) : v.toFixed(2)}` : '—')

function Tile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 rounded-control border border-border bg-card px-3 py-2.5">
      <span className="text-[12px] text-muted-foreground">{label}</span>
      <span className="text-[20px] font-medium text-foreground tabular-nums">{value}</span>
      {sub && <span className="text-[11.5px] text-muted-foreground">{sub}</span>}
    </div>
  )
}

/** Tokens per day as bars (input + output), with run counts under each day. */
function DayBars({ days }: { days: Usage['byDay'] }) {
  const max = Math.max(1, ...days.map((d) => d.inputTokens + d.outputTokens))
  const step = days.length > 10 ? 6 : 1
  return (
    <div className={`flex h-36 px-3 ${step > 1 ? 'gap-0.5' : 'gap-1.5'}`} role="img" aria-label={t('每天的 token 用量')}>
      {days.map((d, i) => {
        const sum = d.inputTokens + d.outputTokens
        const showLabel = step === 1 || i % step === 0 || i === days.length - 1
        return (
          <div key={d.day} className="flex min-w-0 flex-1 flex-col items-center gap-1" title={tp('{day}：{tokens} token，{n} 次运行', d.runs, { day: d.day, tokens: num(sum) })}>
            <div className="flex w-full flex-1 items-end">
              <div className="w-full rounded-t-[4px] bg-brand/70" style={{ height: `${Math.max(2, (sum / max) * 100)}%` }} />
            </div>
            <span className="h-4 shrink-0 text-[11px] whitespace-nowrap text-muted-foreground tabular-nums">{showLabel ? d.day.slice(5) : ''}</span>
          </div>
        )
      })}
    </div>
  )
}

function Table({ rows, first }: { rows: (Stat & { id: string; name: string })[]; first: string }) {
  const sorted = [...rows].sort((a, b) => b.inputTokens + b.outputTokens - (a.inputTokens + a.outputTokens) || b.runs - a.runs)
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-[13px] whitespace-nowrap tabular-nums">
        <thead className="text-left text-[12px] text-muted-foreground">
          <tr>
            <th className="py-1.5 pr-3 font-normal">{first}</th>
            <th className="py-1.5 pr-3 text-right font-normal">{t('运行')}</th>
            <th className="py-1.5 pr-3 text-right font-normal">{t('失败')}</th>
            <th className="py-1.5 pr-3 text-right font-normal">{t('时长')}</th>
            <th className="py-1.5 pr-3 text-right font-normal">{t('输入 token')}</th>
            <th className="py-1.5 pr-3 text-right font-normal">{t('输出 token')}</th>
            <th className="py-1.5 text-right font-normal">{t('费用')}</th>
          </tr>
        </thead>
        <tbody>
          {sorted.map((r) => (
            <tr key={r.id || r.name} className="border-t border-border">
              <td className="max-w-48 truncate py-1.5 pr-3 text-foreground">{r.name || t('（无群）')}</td>
              <td className="py-1.5 pr-3 text-right">{r.runs}</td>
              <td className="py-1.5 pr-3 text-right">{r.failed || '—'}</td>
              <td className="py-1.5 pr-3 text-right">{dur(r.durationMs)}</td>
              <td className="py-1.5 pr-3 text-right">{num(r.inputTokens + r.cacheTokens)}</td>
              <td className="py-1.5 pr-3 text-right">{num(r.outputTokens)}</td>
              <td className="py-1.5 text-right">{usd(r.costUsd)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/** #/usage: runs, time and tokens of my agents (admins can switch to all agents) — v0.5.0. */
export function Usage() {
  const isAdmin = useStore((s) => !!s.me?.isAdmin)
  const [days, setDays] = useState('7')
  const [scope, setScope] = useState<'mine' | 'all'>('mine')
  const path = `/usage?days=${days}&scope=${scope}`
  const [result, setResult] = useState<{ path: string; data: Usage | null }>()
  const [reload, setReload] = useState(0)
  // Never pair a new range or scope with the previous selection's numbers.
  const u = result?.path === path ? result.data : lastGet<Usage>(path)
  const err = u === null
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    getAndKeep<Usage>(path, { signal }).then(
      (data) => { if (!signal.aborted) setResult({ path, data }) },
      () => { if (!signal.aborted) setResult({ path, data: null }) },
    )
    return () => controller.abort()
  }, [path, reload])
  const tot = u?.total
  const daysFilled = useMemo(() => {
    if (!u) return []
    const by = new Map(u.byDay.map((d) => [d.day, d]))
    const out: Usage['byDay'] = []
    for (let i = u.days - 1; i >= 0; i--) {
      const d = new Date(Date.now() - i * 864e5)
      const k = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
      out.push(by.get(k) ?? { day: k, runs: 0, failed: 0, durationMs: 0, inputTokens: 0, outputTokens: 0, cacheTokens: 0, costUsd: 0 })
    }
    return out
  }, [u])

  return (
    <Page
      title={t('用量')}
      back="#/"
      actions={
        <div className="flex items-center gap-2">
          {isAdmin && (
            <Segmented
              value={scope}
              onValueChange={(v) => setScope(v as 'mine' | 'all')}
              options={[
                { value: 'mine', label: t('我的 agent') },
                { value: 'all', label: t('全部') },
              ]}
            />
          )}
          <Select value={days} onValueChange={setDays}>
            <SelectTrigger className="h-8 w-28">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="1">{t('今天')}</SelectItem>
              <SelectItem value="7">{t('最近 7 天')}</SelectItem>
              <SelectItem value="30">{t('最近 30 天')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
      }
    >
      {!u || !tot ? (
        err ? (
          <div className="flex flex-col items-center gap-2 rounded-card border border-border bg-card p-6 text-center text-sm text-muted-foreground">
            <p role="alert">{t('用量加载失败。')}</p>
            <Button type="button" size="sm" variant="outline" onClick={() => { setResult(undefined); setReload((n) => n + 1) }}>{t('重试')}</Button>
          </div>
        ) : (
          <div className="h-24 animate-pulse rounded-card bg-muted/60" aria-busy="true" />
        )
      ) : tot.runs === 0 ? (
        <Empty icon={<BarChart3 />} title={t('这段时间没有运行记录')}>
          {t('agent 每次被叫醒运行后，listener 会上报时长和 token。listener 0.5.0 以上才上报 token。')}
        </Empty>
      ) : (
        <div className="flex flex-col gap-4">
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            <Tile label={t('运行次数')} value={String(tot.runs)} sub={tot.failed ? tp('失败 {n} 次', tot.failed) : t('全部成功')} />
            <Tile label={t('运行时长')} value={dur(tot.durationMs)} />
            <Tile label="token" value={num(tot.inputTokens + tot.cacheTokens + tot.outputTokens)} sub={t('输出 {out}，缓存 {cache}', { out: num(tot.outputTokens), cache: num(tot.cacheTokens) })} />
            <Tile label={t('费用（估算）')} value={usd(tot.costUsd)} sub={t('按模型官方价格估算，不是网关实际账单')} />
          </div>
          {u.days > 1 && (
            <Section title={t('每天的 token')}>
              <DayBars days={daysFilled} />
            </Section>
          )}
          <Section title={t('按 agent')}>
            <Table rows={u.agents} first="agent" />
          </Section>
          <Section title={t('按群')}>
            <Table rows={u.groups} first={t('群')} />
          </Section>
          <p className="text-[12px] text-muted-foreground">
            {t('数据来自各台机器的 listener 上报：Claude 和 Codex 有 token，pi 视模型而定；终端模式下在终端里处理的消息不计入。')}
          </p>
        </div>
      )}
    </Page>
  )
}
