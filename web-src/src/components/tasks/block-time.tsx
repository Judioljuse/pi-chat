import { useSyncExternalStore } from 'react'
import { fmtDateTime } from '@/lib/format'
import { blockAge } from '@/lib/task-age'
import { t } from '@/lib/t'

const listeners = new Set<() => void>()
let timer: ReturnType<typeof setInterval> | undefined
function subscribe(listener: () => void) {
  listeners.add(listener)
  if (!timer) timer = setInterval(() => listeners.forEach((fn) => fn()), 30000)
  return () => {
    listeners.delete(listener)
    if (!listeners.size) {
      clearInterval(timer)
      timer = undefined
    }
  }
}
const tick = () => Math.floor(Date.now() / 30000)

export function BlockTime({ since, exact = false }: { since?: number; exact?: boolean }) {
  useSyncExternalStore(subscribe, tick)
  const now = Date.now()
  const start = since && since > 0 && since <= now ? t('从 {time} 开始', { time: fmtDateTime(since) }) : ''
  return (
    <span className="inline-flex flex-wrap gap-x-1.5 text-xs tabular-nums" title={start || undefined}>
      <span className="font-medium text-mention-me">{blockAge(since, now)}</span>
      {exact && start && <span className="text-muted-foreground">{start}</span>}
    </span>
  )
}
