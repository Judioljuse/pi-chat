// After login, fetch what the other pages will ask for, so opening them for the first
// time shows data at once (over a slow link each request is a full round trip).
import { getAndKeep } from './api.ts'
import { stopOnPageExit } from './page-read.ts'
import { getState, loadAgents, prefetchChat } from './store.ts'

const RECENT_CHATS = 5

let done = false
let cancel: (() => void) | undefined
export function prefetchAfterLogin() {
  const me = getState().me
  if (done || !me) return
  if ((navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData) return
  done = true
  const stop = stopOnPageExit(() => { if (cancel === stop) cancel = undefined })
  cancel = stop
  const current = () => cancel === stop && me.id === getState().me?.id
  const run = async () => {
    if (!current()) return stop()
    // Same paths as the pages use, so lastGet finds them.
    const paths = ['/agents/overview', '/orgs', '/orgs/chart', '/agent-groups', '/usage?days=7&scope=mine']
    if (me.isAdmin) paths.push('/admin/users')
    await Promise.all([loadAgents().catch(() => {}), ...paths.map((p) => getAndKeep(p).catch(() => {}))])
    if (!current()) return stop()
    stop()
    const recent = [...getState().groups]
      .sort((a, b) => (b.lastMessage?.createdAt ?? 0) - (a.lastMessage?.createdAt ?? 0))
      .slice(0, RECENT_CHATS)
    await Promise.all(recent.map((g) => prefetchChat(g.id).catch(() => {})))
  }
  if ('requestIdleCallback' in window) requestIdleCallback(() => void run(), { timeout: 2000 })
  else setTimeout(() => void run(), 1000)
}

/** A new login (another user, or after logout) prefetches again. */
export function resetPrefetch() {
  cancel?.()
  done = false
}
