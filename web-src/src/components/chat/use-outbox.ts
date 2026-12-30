import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError, errorText } from '@/lib/api'
import { randId } from '@/lib/format'
import { draftKey, readDraft, writeDraft } from '@/lib/storage'
import { catchUp, getState, receiveMessage, loadInfo } from '@/lib/store'
import { t } from '@/lib/t'
import type { SendResult } from '@/lib/types'
import type { Outgoing } from './composer'
import { reportWake, type Pending } from './util'

const unknown = () => t('送达情况待核实')
const maxAge = 24 * 3600_000

// The sender may leave the group while the POST is in flight. On remount,
// reconcile by operation key, never by text or timestamps. Only an explicit
// retry may send an unconfirmed command again.
export function useOutbox(gid: string, uid: string) {
  const key = draftKey(uid, gid) + ':outbox'
  const [pending, setPending] = useState<Pending[]>(() =>
    readDraft<Pending[]>(key, []).map((p) =>
      p.status === 'sending' ? { ...p, status: 'error', uncertain: true, error: unknown() } : p,
    ),
  )
  const [keys, setKeys] = useState(() => new Map<number, string>())
  const [sentTick, setSentTick] = useState(0)
  const rows = useRef(pending)
  const update = useCallback(
    (change: (old: Pending[]) => Pending[]) => {
      const next = change(rows.current)
      rows.current = next
      if (getState().me?.id === uid && getState().info[gid]) writeDraft(key, next.length ? next : null)
      setPending(next)
    },
    [key, gid, uid],
  )
  const live = useRef(false)
  useEffect(() => {
    live.current = true
    return () => {
      live.current = false
    }
  }, [])
  const discard = useCallback((op: string) => update((ps) => ps.filter((p) => p.opKey !== op)), [update])

  const reconcile = useCallback(
    async (batch: Pending[]) => {
      if (!batch.length) return
      const receipts: Record<string, number> = Object.create(null)
      for (let i = 0; i < batch.length && live.current; i += 100) {
        const result = await api<{ receipts: Record<string, number> }>(
          'POST',
          '/groups/' + gid + '/message-receipts',
          { keys: batch.slice(i, i + 100).map((p) => p.opKey) },
          { signal: AbortSignal.timeout(12000) },
        )
        Object.assign(receipts, result.receipts)
      }
      if (!live.current || !getState().info[gid] || getState().me?.id !== uid) return
      const confirmed = Object.keys(receipts)
      if (confirmed.length) {
        setKeys((old) => new Map([...old, ...confirmed.map((op) => [receipts[op], 'p:' + op] as const)]))
        await catchUp(gid)
        if (!live.current || !getState().info[gid] || getState().me?.id !== uid) return
        const present = new Set((getState().chats[gid]?.msgs ?? []).map((m) => m.seq))
        update((ps) => ps.filter((p) => !receipts[p.opKey] || !present.has(receipts[p.opKey])))
      }
    },
    [gid, uid, update],
  )

  const uncertain = pending
    .filter((p) => p.uncertain)
    .map((p) => p.opKey)
    .join(',')
  useEffect(() => {
    if (!uncertain) return
    let checks = 0,
      running = false
    const check = () => {
      if (!navigator.onLine || document.hidden || running) return
      running = true
      reconcile(rows.current.filter((p) => p.uncertain))
        .catch(() => {})
        .finally(() => {
          running = false
        })
    }
    check()
    const timer = setInterval(() => {
      if (++checks >= 2) clearInterval(timer)
      check()
    }, 20000)
    window.addEventListener('online', check)
    document.addEventListener('visibilitychange', check)
    return () => {
      clearInterval(timer)
      window.removeEventListener('online', check)
      document.removeEventListener('visibilitychange', check)
    }
  }, [uncertain, reconcile])

  const deliver = useCallback(
    async (p: Pending) => {
      try {
        const r = await api<SendResult>(
          'POST',
          '/groups/' + gid + '/messages',
          {
            text: p.text,
            mentions: p.mentions,
            replyTo: p.replyTo || undefined,
            files: p.files.map((f) => f.id),
            opKey: p.opKey,
            ignoreNew: true,
            visualTarget: p.visualTarget,
            expectedAgents: p.expectedAgents,
          },
          { signal: AbortSignal.timeout(30000) },
        )
        if (!live.current || getState().me?.id !== uid || !getState().info[gid]) return
        setKeys((k) => new Map(k).set(r.message.seq, 'p:' + p.opKey))
        discard(p.opKey)
        receiveMessage(r.message)
        reportWake(r, getState().info[gid])
      } catch (e) {
        if (!live.current || getState().me?.id !== uid || !getState().info[gid]) return
        const uncertain = !(e instanceof ApiError) || !e.status || e.status >= 500
        const error = uncertain ? unknown() : e.code === 'reply_not_found' ? t('被回复的消息不存在或已撤回') : errorText(e)
        if (e instanceof ApiError && e.code === 'target_changed') loadInfo(gid).catch(() => {})
        update((ps) => ps.map((x) => (x.opKey === p.opKey ? { ...x, status: 'error', uncertain, error } : x)))
      }
    },
    [gid, uid, discard, update],
  )

  const send = useCallback(
    (o: Outgoing) => {
      const p: Pending = { ...o, opKey: randId(), createdAt: Date.now(), status: 'sending' }
      update((ps) => [...ps, p])
      setSentTick((v) => v + 1)
      void deliver(p)
    },
    [deliver, update],
  )
  const retry = useCallback(
    (op: string) => {
      const p = rows.current.find((x) => x.opKey === op)
      if (!p || p.status !== 'error') return
      if (Date.now() - p.createdAt > maxAge) {
        update((ps) => ps.map((x) => (x === p ? { ...x, error: t('这条消息已超过一天，请重新确认内容后发送') } : x)))
        return
      }
      update((ps) => ps.map((x) => (x === p ? { ...x, status: 'sending', uncertain: false, error: undefined } : x)))
      void deliver(p)
    },
    [deliver, update],
  )
  return { pending, keys, sentTick, onSend: send, onRetry: retry, onDiscard: discard }
}
