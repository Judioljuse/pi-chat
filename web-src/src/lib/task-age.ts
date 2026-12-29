import { t, tp } from './t.ts'

/** Time spent in this episode only. Last activity is not a start time. */
export function blockAge(since?: number, now = Date.now()): string {
  if (!since || since <= 0 || since > now) return t('受阻起始时间未知')
  const minutes = Math.floor((now - since) / 60000)
  if (minutes < 1) return t('受阻不足 1 分钟')
  if (minutes < 60) return tp('已受阻 {n} 分钟', minutes)
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return tp('已受阻 {n} 小时', hours)
  return tp('已受阻 {n} 天', Math.floor(hours / 24))
}
