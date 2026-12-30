import { checkSession, onUnauthorized, sessionGeneration } from './session-state.ts'
import { localStore } from './storage.ts'
import type { Me } from './types'

// The cookie is HttpOnly. A hint lets us start early, but missing storage
// cannot tell us whether a cookie is still valid.
export const SESSION_HINT = 'pichat:session'
const LANG_KEY = 'pichat:lang'

function sessionHeaders(): Record<string, string> {
  const lang = localStore.getItem(LANG_KEY) === 'en' ? 'en' : 'zh'
  return { Accept: 'application/json', 'X-Pichat-Lang': lang }
}

class SessionError extends Error {
  status: number
  code: string
  data: Record<string, unknown>
  constructor(status: number, err?: { code?: string; message?: string; [k: string]: unknown }) {
    super(err?.message || `HTTP ${status}`)
    this.status = status
    this.code = err?.code || ''
    this.data = err || {}
  }
}

function parseSession(r: Response, text: string, notify401: boolean): Me {
  let data: { error?: { code?: string; message?: string } } & Record<string, unknown> = {}
  let json = false
  try {
    data = text ? JSON.parse(text) : {}
    json = !!text
  } catch {
    /* non-JSON body */
  }
  if (!r.ok) {
    if (r.status === 401 && notify401) onUnauthorized()
    throw new SessionError(r.status, data?.error ?? (!json ? { code: 'http' } : undefined))
  }
  if (r.status !== 204 && r.status !== 205 && (!json || !data || typeof data !== 'object')) {
    throw new SessionError(r.status, { code: 'invalid_response' })
  }
  return data as unknown as Me
}

async function fetchMe(): Promise<Me> {
  const generation = sessionGeneration
  const marker = localStore.getItem(SESSION_HINT)
  const r = await fetch('/api/v1/me', { method: 'GET', credentials: 'same-origin', headers: sessionHeaders() })
  const text = await r.text()
  checkSession(generation)
  if (localStore.getItem(SESSION_HINT) !== marker) throw new DOMException('Session changed', 'AbortError')
  return parseSession(r, text, true)
}

// This module also runs as an independent entry while the UI downloads. Don't
// consume a response after a suspended navigation or a login change in another tab.
const isDemo = typeof __PICHAT_DEMO__ !== 'undefined' && __PICHAT_DEMO__
const hasDemoFlag = typeof __PICHAT_DEMO__ !== 'undefined'
const started = Date.now()
let initial: Promise<{ response: Response; text: string } | null> | undefined
const hint = localStore.getItem(SESSION_HINT)
if (hasDemoFlag && !isDemo && hint) {
  initial = fetch('/api/v1/me', { method: 'GET', credentials: 'same-origin', headers: sessionHeaders() })
    // Wait for the body too. A stale 401 must not log out a newer session.
    .then(async response => ({ response, text: await response.text() }))
    .catch(() => null)
  window.addEventListener('storage', invalidate)
}

function invalidate(event: StorageEvent) {
  if (event.key === SESSION_HINT || event.key === null) initial = undefined
}

// App installs the 401 handler before consuming the response. Concurrent mounts
// share this work, but a later remount always checks the session again.
async function consume(): Promise<Me | null> {
  const generation = sessionGeneration
  const early = await initial
  checkSession(generation)
  const current = localStore.getItem(SESSION_HINT)
  const valid = initial && current === hint && Date.now() - started < 5000
  initial = undefined
  window.removeEventListener('storage', invalidate)
  if (isDemo) {
    const { api } = await import('./api.ts')
    return api<Me>('GET', '/me')
  }
  if (!current) {
    // A valid cookie can outlive local storage. Ignore a guest's 401 and
    // a delayed response if a different tab has since logged in.
    const response = await fetch('/api/v1/me', { credentials: 'same-origin', headers: sessionHeaders() })
    const text = await response.text()
    checkSession(generation)
    if (localStore.getItem(SESSION_HINT) !== current) return fetchMe()
    if (response.status === 401) return null
    return parseSession(response, text, false)
  }
  return valid && early ? parseSession(early.response, early.text, true) : fetchMe()
}

let pending: Promise<Me | null> | undefined
export function probeSession() {
  return pending ??= consume().finally(() => { pending = undefined })
}
