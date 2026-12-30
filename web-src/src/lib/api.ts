import { getLang, t } from './t.ts'
import { advanceSession, checkSession, onUnauthorized, sessionGeneration } from './session-state.ts'
export { setUnauthorizedHandler } from './session-state.ts'

export class ApiError extends Error {
  status: number
  code: string
  data: Record<string, unknown>

  constructor(status: number, err?: { code?: string; message?: string; [k: string]: unknown }) {
    super(err?.message || t('请求失败 ({status})', { status }))
    this.status = status
    this.code = err?.code || ''
    this.data = err || {}
  }
}

type Method = 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'

/** Messages for error responses without a JSON body (proxies, gateways). */
function nonJsonError(status: number): string | undefined {
  if (status === 413) return t('文件太大（如果前面有 nginx，默认只允许 1 MB：调大 client_max_body_size）')
  if (status === 502 || status === 503 || status === 504) return t('服务器暂时不可用，稍后重试')
  return undefined
}

export const jsonHeaders = () => ({ Accept: 'application/json', 'X-Pichat-Lang': getLang() })

export async function api<T = Record<string, unknown>>(
  method: Method,
  path: string,
  body?: unknown,
  opts?: { signal?: AbortSignal },
): Promise<T> {
  const generation = sessionGeneration
  const headers: Record<string, string> = jsonHeaders()
  const init: RequestInit = { method, credentials: 'same-origin', headers, signal: opts?.signal }
  if (body instanceof FormData) init.body = body
  else if (method !== 'GET') {
    headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(body ?? {})
  }
  let r: Response
  try {
    if (__PICHAT_DEMO__) {
      // v1.5.0 static demo: no server, answers come from the recorded made-up data.
      const lang = getLang()
      const [{ demoApi }, recording] = await Promise.all([
        import('./demo.ts'),
        lang === 'en' ? import('../demo/en.json') : import('../demo/zh.json'),
      ])
      const d = demoApi(method, path, body, lang, recording.default)
      r = new Response(JSON.stringify(d.body), { status: d.status, headers: { 'Content-Type': 'application/json' } })
    } else r = await fetch('/api/v1' + path, init)
  } catch (e) {
    if (opts?.signal?.aborted) throw e
    const message = body instanceof FormData ? t('网络错误，上传没有完成') : t('网络连接失败')
    throw new ApiError(0, { code: 'network', message })
  }
  let text: string
  try {
    text = await r.text()
  } catch (e) {
    if (opts?.signal?.aborted) throw e
    text = ''
  }
  // A previous account's response must not update the store or handle a stale 401.
  checkSession(generation)
  return parseBody<T>(r, path, text)
}

export function parseBody<T>(r: Response, path: string, text: string): T {
  let data: { error?: { code?: string; message?: string } } & Record<string, unknown> = {}
  let json = false
  try {
    data = text ? JSON.parse(text) : {}
    json = !!text
  } catch {
    /* non-JSON body */
  }
  if (!r.ok) {
    if (r.status === 401 && !path.startsWith('/auth/')) onUnauthorized()
    const err = data?.error ?? (!json ? { code: 'http', message: nonJsonError(r.status) } : undefined)
    throw new ApiError(r.status, err)
  }
  if (r.status !== 204 && r.status !== 205 && (!json || !data || typeof data !== 'object')) {
    throw new ApiError(r.status, { code: 'invalid_response', message: t('服务器返回的数据不完整或格式不正确') })
  }
  return data as T
}

export const fileUrl = (id: string) => `/api/v1/files/${encodeURIComponent(id)}`

export function errorText(e: unknown): string {
  if (e instanceof Error) return e.message
  return String(e)
}

// Last answer to each page GET, so a page opened again shows it at once and refreshes in the
// background (over a slow link every wait is a full round trip). Cleared on logout.
const lastGets = new Map<string, unknown>()
const pendingGets = new Map<string, symbol>()

/** The last answer kept by getAndKeep for this path, if any. */
export function lastGet<T>(path: string): T | undefined {
  return lastGets.get(path) as T | undefined
}

/** GET path and keep the answer for lastGet. */
export async function getAndKeep<T = Record<string, unknown>>(path: string, opts?: { signal?: AbortSignal }): Promise<T> {
  // An older prefetch may resolve after a refresh. Return its result to its
  // caller, but never overwrite the newer entry or repopulate a cleared cache.
  const ticket = Symbol()
  pendingGets.set(path, ticket)
  try {
    const r = await api<T>('GET', path, undefined, opts)
    if (pendingGets.get(path) === ticket && !opts?.signal?.aborted) lastGets.set(path, r)
    return r
  } finally {
    if (pendingGets.get(path) === ticket) pendingGets.delete(path)
  }
}

export function forgetGets() {
  pendingGets.clear()
  lastGets.clear()
}

export function resetApiSession() {
  advanceSession()
  forgetGets()
}
