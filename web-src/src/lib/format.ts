import { notify } from './store'
import { locale, t, tk } from './t.ts'

// Chat and sidebar rows share the same clock format. Reuse ICU's formatter across rows.
let clock: Intl.DateTimeFormat | undefined
let clockLocale: string | undefined
function hourMinute(d: Date) {
  const lang = locale()
  if (!clock || lang !== clockLocale) {
    clock = new Intl.DateTimeFormat(lang, { hour: '2-digit', minute: '2-digit', hour12: false })
    clockLocale = lang
  }
  return clock.format(d)
}

export function fmtTime(ms?: number | null): string {
  if (!ms) return ''
  const d = new Date(ms)
  const now = new Date()
  const hm = hourMinute(d)
  if (d.toDateString() === now.toDateString()) return hm
  const yesterday = new Date(now)
  yesterday.setDate(now.getDate() - 1)
  if (d.toDateString() === yesterday.toDateString()) return t('昨天 {time}', { time: hm })
  const md = `${d.getMonth() + 1}/${d.getDate()}`
  return d.getFullYear() === now.getFullYear() ? `${md} ${hm}` : `${d.getFullYear()}/${md} ${hm}`
}

/** Compact time for list rows: "12:08", "昨天", "3/14". */
export function fmtShort(ms?: number | null): string {
  if (!ms) return ''
  const d = new Date(ms)
  const now = new Date()
  if (d.toDateString() === now.toDateString())
    return hourMinute(d)
  const yesterday = new Date(now)
  yesterday.setDate(now.getDate() - 1)
  if (d.toDateString() === yesterday.toDateString()) return t('昨天')
  const md = `${d.getMonth() + 1}/${d.getDate()}`
  return d.getFullYear() === now.getFullYear() ? md : `${d.getFullYear()}/${md}`
}

/** Full date for tables: "11-19 09:42", with the year when it differs. */
export function fmtDateTime(ms?: number | null): string {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  const s = `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
  return d.getFullYear() === new Date().getFullYear() ? s : `${d.getFullYear()}-${s}`
}

export const fmtSize = (n: number) =>
  n < 1024 ? `${n} B` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(1)} MB`

export async function copy(text: string, done?: string) {
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    const t = document.createElement('textarea')
    t.value = text
    t.style.cssText = 'position:fixed;opacity:0'
    document.body.appendChild(t)
    t.select()
    document.execCommand('copy')
    t.remove()
  }
  notify(done ?? t('已复制'))
}

export const randId = () =>
  Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, '0')).join('')

// Tables are built at import time (before the language is known): values are tk() keys, and
// reading an entry translates it, so `PLATFORM[x]` etc. show the current language.
const translated = (o: Record<string, string>): Record<string, string> =>
  new Proxy(o, { get: (target, k) => (typeof k === 'string' && k in target ? t(target[k]) : undefined) })

export const ROLE: Record<string, string> = translated({ owner: tk('群主'), admin: tk('管理员'), member: tk('成员') })
export const PLATFORM: Record<string, string> = translated({ claude_code: 'Claude Code', pi: 'pi', codex: 'Codex', other: tk('其他'),
  kiro: 'Kiro', gemini: 'Gemini', opencode: 'OpenCode', cursor: 'Cursor', kimi: 'Kimi', orca: 'Orca', antigravity: 'Antigravity', unknown: tk('未知') })
/** What an agent on this platform can and cannot do through the listener (shown to people who see the agent). */
export const PLATFORM_LIMITS: Record<string, string> = translated({
  codex: tk('能力上限：非指挥者 @ 时不运行（Codex 没有无工具的受限模式）；指挥者 @ 时 project 档在工作目录内可写、full 档完全放开；会话分叉检测不支持'),
  antigravity: tk('能力上限：非指挥者 @ 时不运行（agy 没有确认过的无工具受限模式）；指挥者 @ 时 project 档在沙箱里执行命令、full 档完全放开；不接入 pichat 的 MCP 工具'),
})
export const NOT_WOKEN: Record<string, string> = translated({
  hop_limit: tk('agent 接力已到上限'),
  budget: tk('owner 的 agent 唤醒预算已用完'),
  agent_budget: tk('这一小时被其他 agent 唤醒的次数到上限了'),
  sender_limit: tk('你唤醒它太频繁了'),
  offline: tk('不在线'),
  disabled: tk('已停用'),
})
