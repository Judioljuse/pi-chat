import { Activity, AlertTriangle, CheckCircle2, Clock3, Terminal, XCircle } from 'lucide-react'
import { fmtDateTime } from '@/lib/format'
import {
  classifyJob,
  fmtAgeShort,
  fmtDurationShort,
  lastOutputLine,
  type MatchedExecution,
  type WorkJob,
} from '@/lib/live-execution'
import { t, tp } from '@/lib/t'
import { cn } from '@/lib/utils'

export function ExecutionNodePill({ exec, now = Date.now() }: { exec: MatchedExecution; now?: number }) {
  const runningJob = exec.jobs.find((j) => j.status === 'running')
  if (runningJob) {
    const phase = classifyJob(runningJob, now)
    const dur = fmtDurationShort(now - (runningJob.startedAt || now))
    if (phase === 'queued') {
      return (
        <span className="inline-flex max-w-full items-center gap-1 rounded-sm bg-muted px-1.5 py-0.5 text-[11px] font-medium leading-4 text-body whitespace-nowrap tabular-nums">
          <Clock3 className="size-3 shrink-0" />
          <span className="truncate">{t('排队中')}</span>
        </span>
      )
    }
    if (phase === 'stalled') {
      const idle = fmtDurationShort(now - (runningJob.lastOutputAt || runningJob.startedAt || now))
      return (
        <span className="inline-flex max-w-full items-center gap-1 rounded-sm bg-warning/15 px-1.5 py-0.5 text-[11px] font-medium leading-4 text-warning whitespace-nowrap tabular-nums">
          <AlertTriangle className="size-3 shrink-0" />
          <span className="truncate">{t('{dur}无新输出', { dur: idle })}</span>
        </span>
      )
    }
    const outAge = runningJob.lastOutputAt ? fmtAgeShort(runningJob.lastOutputAt, now) : ''
    return (
      <span className="inline-flex max-w-full items-center gap-1 rounded-sm bg-success/12 px-1.5 py-0.5 text-[11px] font-medium leading-4 text-success whitespace-nowrap tabular-nums">
        <span className="size-1.5 shrink-0 rounded-full bg-current" />
        <span className="truncate">
          {outAge ? t('后台 {dur} · {age}前输出', { dur, age: outAge }) : t('后台运行 {dur}', { dur })}
        </span>
      </span>
    )
  }

  if (exec.liveTurn) {
    const text = exec.liveTurn.activity
      ? t('执行中：{text}', { text: exec.liveTurn.activity })
      : t('正在执行 {dur}', { dur: fmtDurationShort(now - (exec.liveTurn.startedAt || now)) })
    return (
      <span className="inline-flex max-w-full items-center gap-1 rounded-sm bg-brand-light px-1.5 py-0.5 text-[11px] font-medium leading-4 text-brand whitespace-nowrap tabular-nums">
        <Activity className="size-3 shrink-0" />
        <span className="truncate">{text}</span>
      </span>
    )
  }

  const latestFailed = exec.jobs.find((j) => j.status === 'failed' || j.status === 'lost')
  if (latestFailed && exec.jobs[0]?.id === latestFailed.id) {
    return (
      <span className="inline-flex max-w-full items-center gap-1 rounded-sm bg-destructive/12 px-1.5 py-0.5 text-[11px] font-medium leading-4 text-destructive whitespace-nowrap tabular-nums">
        <XCircle className="size-3 shrink-0" />
        <span className="truncate">
          {latestFailed.exitCode != null ? t('退出码 {code}', { code: latestFailed.exitCode }) : t('后台异常退出')}
        </span>
      </span>
    )
  }
  return null
}

function JobCard({ job, now }: { job: WorkJob; now: number }) {
  const phase = classifyJob(job, now)
  const tone =
    phase === 'running'
      ? 'border-success/30 bg-success/8'
      : phase === 'stalled'
        ? 'border-warning/40 bg-warning/10'
        : phase === 'failed'
          ? 'border-destructive/35 bg-destructive/8'
          : 'border-border bg-muted/45'
  const badgeTone =
    phase === 'running'
      ? 'bg-success/15 text-success'
      : phase === 'stalled'
        ? 'bg-warning/20 text-warning'
        : phase === 'failed'
          ? 'bg-destructive/15 text-destructive'
          : 'bg-muted text-body'
  const label =
    phase === 'running'
      ? t('后台运行中')
      : phase === 'stalled'
        ? t('运行中 · 久无输出')
        : phase === 'queued'
          ? t('后台排队中')
          : phase === 'done'
            ? t('后台已完成')
            : job.exitCode != null
              ? t('异常退出 · 退出码 {code}', { code: job.exitCode })
              : job.status === 'lost'
                ? t('超时未回报')
                : t('异常退出')
  const Icon =
    phase === 'running'
      ? Terminal
      : phase === 'stalled'
        ? AlertTriangle
        : phase === 'failed'
          ? XCircle
          : phase === 'done'
            ? CheckCircle2
            : Clock3

  const dur =
    job.status === 'running'
      ? fmtDurationShort(now - (job.startedAt || now))
      : fmtDurationShort((job.endedAt || now) - (job.startedAt || now))
  const hbAge = job.heartbeatAt ? fmtAgeShort(job.heartbeatAt, now) : ''
  const outAge = job.lastOutputAt ? fmtAgeShort(job.lastOutputAt, now) : ''
  const lines = (job.tailOutput || '').split('\n').map((s) => s.trimEnd()).filter(Boolean)
  const preview = lastOutputLine(job.tailOutput)
  const isUnbound = !job.taskId && !job.swarmTask

  return (
    <div className={cn('space-y-2 rounded-control border px-3 py-2.5 text-[12px] leading-5', tone)} aria-label={t('关联后台作业实况')}>
      <div className="flex flex-wrap items-center gap-2">
        <span className={cn('inline-flex shrink-0 items-center gap-1 rounded-sm px-1.5 py-0.5 text-[12px] font-medium leading-4', badgeTone)}>
          <Icon className="size-3 shrink-0" />
          {label}
        </span>
        <span className="min-w-0 font-semibold text-foreground [overflow-wrap:anywhere]">{job.label}</span>
        <span className="rounded-sm border border-border bg-card px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground tabular-nums">
          {job.id}
        </span>
      </div>

      <div className="flex flex-wrap gap-x-3 gap-y-1 text-[12px] text-body tabular-nums">
        <span>{job.status === 'running' ? t('已运行 {dur}', { dur }) : t('总耗时 {dur}', { dur })}</span>
        {job.startedAt > 0 && <span>{t('启动 {time}', { time: fmtDateTime(job.startedAt) })}</span>}
        {job.queued && job.waitNote && <span>{t('等待：{why}', { why: job.waitNote })}</span>}
        {job.status === 'running' && hbAge && <span>{t('存活心跳 {age}前', { age: hbAge })}</span>}
        {job.status === 'running' && !job.queued && (
          <span>{outAge ? t('最新输出 {age}前', { age: outAge }) : t('尚未收到输出心跳')}</span>
        )}
        {job.status !== 'running' && !!job.endedAt && <span>{t('结束于 {time}', { time: fmtDateTime(job.endedAt) })}</span>}
      </div>

      {phase === 'stalled' && (
        <p className="text-[12px] font-medium text-warning">
          {t('超过 30 分钟未产生新日志，进程可能卡在 I/O 或进入慢算阶段。')}
        </p>
      )}

      {preview && (
        <div className="overflow-x-auto rounded-sm border border-border bg-card px-2.5 py-1.5 font-mono text-[12px] leading-4 text-foreground whitespace-pre">
          {preview}
        </div>
      )}

      {lines.length > 1 && (
        <details className="pt-0.5">
          <summary className="cursor-pointer list-none text-[12px] font-medium text-brand hover:underline [&::-webkit-details-marker]:hidden">
            {tp('展开最近输出（{n} 行）', lines.length)}
          </summary>
          <pre className="mt-1.5 max-h-56 overflow-auto rounded-sm border border-border bg-card p-2.5 font-mono text-[12px] leading-5 text-foreground whitespace-pre">
            {lines.join('\n')}
          </pre>
        </details>
      )}

      {isUnbound && (
        <p className="text-[11px] text-muted-foreground">
          {t('按本群负责人唯一在办任务自动匹配展示（升级 Listener 后新作业会显式上报绑定与 60s 心跳）。')}
        </p>
      )}
    </div>
  )
}

export function LiveExecutionStrip({
  exec,
  person,
  now = Date.now(),
}: {
  exec: MatchedExecution
  person?: string
  now?: number
}) {
  const running = exec.jobs.filter((j) => j.status === 'running')
  const ended = running.length ? [] : exec.jobs.slice(0, 1)
  const shown = [...running, ...ended].slice(0, 2)
  if (!exec.liveTurn && shown.length === 0) return null

  return (
    <div className="space-y-2">
      {exec.liveTurn && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-control border border-brand/25 bg-brand-light px-3 py-2 text-[12px] leading-5">
          <span className="inline-flex items-center gap-1.5 font-medium text-brand">
            <Activity className="size-3.5 shrink-0" />
            {person ? t('{name} 正在执行', { name: person }) : t('Agent 正在执行')}
          </span>
          <span className="text-muted-foreground tabular-nums">
            {t('已用 {dur}', { dur: fmtDurationShort(now - (exec.liveTurn.startedAt || now)) })}
          </span>
          {exec.liveTurn.activity && (
            <span className="min-w-0 font-mono text-[12px] text-foreground [overflow-wrap:anywhere]">
              {exec.liveTurn.activity}
            </span>
          )}
        </div>
      )}
      {shown.map((job) => (
        <JobCard key={job.id} job={job} now={now} />
      ))}
    </div>
  )
}
