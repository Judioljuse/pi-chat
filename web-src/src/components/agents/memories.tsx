import { useCallback, useEffect, useRef, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import { fmtDateTime } from '@/lib/format'
import { fail, notify } from '@/lib/store'
import { t, tp } from '@/lib/t'

type Category = 'preference' | 'rule' | 'lesson' | 'legacy' | 'handoff'
type Status = 'active' | 'candidate' | 'expired' | 'superseded' | 'revoked'
type Group = { id: string; name: string; kind: string }
type Policy = { read: boolean; extract: boolean; brief: boolean; revision: number }
type Memory = {
  id: string; content: string; source: 'owner' | 'agent'; updatedAt: number
  category: Category; groupId: string; groupName: string; state: Status; topic: string
  sourceSeq: number; taskId: string; expiresAt: number; revision: number
  shared: boolean; confirmed: boolean; selections: number; derived: boolean
  verifiedTasks: number; taskTitle: string
}
type Data = { groups: Group[]; policy: Policy; memories: Memory[] }
type Edit = { content: string; groupId: string; category: Category; shared: boolean; topic: string; expiresAt: number }

const globalScope = 'global'
const field = 'block min-w-0 w-full max-w-full h-9 rounded-control border border-input bg-background px-2 text-[13px] text-foreground'
const categoryName = (c: Category) => ({
  preference: t('个人偏好'), rule: t('项目约定'), lesson: t('检查提醒'), legacy: t('旧记录'), handoff: t('临时交接'),
})[c]
const stateName = (s: Status) => ({
  active: t('可引用'), candidate: t('待确认'), expired: t('已过期'), superseded: t('已替换'), revoked: t('来源失效'),
})[s]
const scopeName = (g: Group) => g.kind === 'dm' ? t('和 owner 的私聊') : g.name
function dateInput(ms: number) {
  if (!ms) return ''
  const d = new Date(ms)
  return new Date(ms - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10)
}

function MemoryForm({ current, groups, busy, close, save }: {
  current?: Memory; groups: Group[]; busy: boolean; close: () => void; save: (payload: Edit) => void
}) {
  // The user must explicitly choose a scope for imported and new records.
  const [v, set] = useState<Edit>(() => ({
    content: current?.content ?? '', topic: current?.topic ?? '', shared: current?.shared ?? false,
    expiresAt: current?.expiresAt ?? 0,
    groupId: !current || current.category === 'legacy' ? '' : current.groupId || globalScope,
    category: current && current.category !== 'legacy' ? current.category : 'preference',
  }))
  const group = groups.find(g => g.id === v.groupId)
  const pinned = !!(current?.taskId || current?.sourceSeq || current?.derived)
  const canShare = group && group.kind !== 'dm' && v.category !== 'preference'
  const valid = v.content.trim() && (group || v.groupId === globalScope) && (!v.expiresAt || v.expiresAt > Date.now())
  return <form className="flex min-w-0 flex-col gap-2 rounded-control border border-border bg-card p-3 text-[12px]" onSubmit={e => {
    e.preventDefault()
    if (valid && !busy) save({ ...v, content: v.content.trim(), groupId: group?.id ?? '', shared: !!canShare && v.shared })
  }}>
    <Textarea value={v.content} rows={3} maxLength={1000} aria-label={t('记忆内容')}
      placeholder={t('替它记一条，例如：owner 喜欢先看结论再看细节')}
      onChange={e => set({ ...v, content: e.target.value })} className="bg-background text-[13px]" />
    {Array.from(v.content).length > 600 && <p className="text-muted-foreground">{t('超过 600 字的内容仅供查询，不会自动引用。')}</p>}
    <label>{t('适用范围')}
      <select className={field} value={v.groupId} required disabled={pinned} onChange={e => {
        const groupId = e.target.value
        set({ ...v, groupId, shared: false, category: groupId === globalScope ? 'preference' : v.category })
      }}>
        <option value="" disabled>{t('选择一个群或私聊')}</option>
        {groups.map(g => <option key={g.id} value={g.id}>{scopeName(g)}</option>)}
        <option value={globalScope}>{t('此 Agent 的所有获准会话')}</option>
      </select>
    </label>
    {group && <label>{t('记忆类型')}
      <select className={field} value={v.category} onChange={e => set({ ...v, category:e.target.value as Category, shared:false })}>
        {(['preference', 'rule', 'lesson'] as const).map(c => <option key={c} value={c}>{categoryName(c)}</option>)}
      </select>
    </label>}
    <label>{t('相关主题（可选）')}
      <input className={field} type="text" placeholder={t('例如报价，只在相关任务中引用')} maxLength={80}
        value={v.topic} onChange={e => set({ ...v, topic: e.target.value })} />
    </label>
    <label className="min-w-0">{t('有效至（可选）')}
      <input className={field} type="date" min={dateInput(Date.now())} value={dateInput(v.expiresAt)}
        onChange={e => set({ ...v, expiresAt: e.target.value ? new Date(e.target.value + 'T23:59:59.999').getTime() : 0 })} />
    </label>
    {canShare && <label className="flex items-center gap-2 py-1">
      <input type="checkbox" checked={v.shared} onChange={e => set({ ...v, shared: e.target.checked })} />
      {t('也给我在这个群里的其他 Agent 使用')}
    </label>}
    <div className="flex flex-wrap gap-2">
      <Button type="submit" size="sm" disabled={busy || !valid}>{current?.state === 'candidate' ? t('确认并启用') : t('保存')}</Button>
      <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={close}>{t('取消')}</Button>
    </div>
  </form>
}

export function Memories({ agentId }: { agentId: string }) {
  const [data, set] = useState<Data>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(false)
  const [editing, edit] = useState<Memory | 'new'>()
  const [deleting, remove] = useState<string>()
  const seq = useRef(0)
  const base = '/agents/' + agentId
  const load = useCallback(async () => {
    const n = ++seq.current
    try {
      const response = await api<Data>('GET', base + '/memories')
      if (n === seq.current) {
        setError(!response.policy)
        if (response.policy) set(response)
      }
    } catch {
      if (n === seq.current) setError(true)
    }
  }, [base])
  useEffect(() => {
    void load()
    return () => { seq.current++ }
  }, [load])
  const run = async (f: () => Promise<unknown>, success: string) => {
    setBusy(true)
    try {
      await f()
      edit(undefined)
      remove(undefined)
      notify(success)
    } catch (err) {
      fail(err)
    } finally {
      await load()
      setBusy(false)
    }
  }

  if (error) return <Button variant="outline" size="sm" disabled={busy} onClick={load}>{t('记忆读取失败，点击重试')}</Button>
  if (!data) return <div className="text-[13px]">{t('长期记忆')}</div>
  const { groups, memories, policy } = data
  const current = editing === 'new' ? undefined : editing
  const toggles = [
    ['read', t('按需读取记忆'), t('每次最多选 3 条，合计不超过 600 字。关闭后保留记录。')],
    ['extract', t('自动提炼经验'), t('从开启后的直接要求和独审退回中提炼。两项不同任务改正并通过独审后，才自动引用同类提醒。')],
    ['brief', t('派工与交接提示'), t('根据请求选择分工，给接手人附上任务要求和当前交付。')],
  ] as const
  return <section className="flex min-w-0 flex-col gap-3 text-[13px] leading-relaxed" data-agent-memories>
    <div className="flex flex-wrap items-center justify-between gap-1">
      <h4 className="font-medium">{t('长期记忆（{n}）', { n: memories.length })}</h4>
      <Button type="button" size="sm" variant="ghost" disabled={busy || !!editing} onClick={() => { remove(undefined); edit('new') }}>
        <Plus />{t('新记忆')}
      </Button>
    </div>
    <div className="flex flex-col gap-2.5 pr-3">
      {toggles.map(([key, title, description]) =>
        <div key={key} className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <div>{title}</div>
            <p className="mt-0.5 text-[12px] text-muted-foreground">{description}</p>
          </div>
          <Switch aria-label={title} checked={policy[key]} className="mt-0.5"
            disabled={busy || !!editing} onCheckedChange={value => run(() =>
              api('PATCH', base + '/memory-policy', { revision:policy.revision, [key]:value }), t('已保存'))} />
        </div>
      )}
    </div>
    {editing ? <MemoryForm key={current?.id ?? 'new'} current={current} groups={groups} busy={busy} close={() => edit(undefined)}
      save={payload => run(() => current
        ? api('PATCH', '/memories/' + current.id, { ...payload, revision:current.revision })
        : api('POST', base + '/memories', payload), t('已保存'))} />
      : !memories.length ? <p className="text-[12px] text-muted-foreground">{t('还没有记忆。')}</p> :
      <ul className="max-h-80 min-w-0 divide-y divide-border overflow-y-auto rounded-control border border-border bg-background">
        {memories.map(m => {
          const group = groups.find(g => g.id === m.groupId)
          const scope = m.category === 'legacy' ? t('确认适用范围后才能引用') : group ? scopeName(group) : m.groupId ? m.groupName : t('通用偏好')
          const editable = !['revoked','superseded'].includes(m.state) && m.category !== 'handoff' && (!m.groupId || !!group)
          return <li key={m.id} className="min-w-0 p-2.5 [overflow-wrap:anywhere]">
            <div className="mb-1 flex flex-wrap items-center gap-x-2 text-[11.5px] text-muted-foreground">
              <span className={m.state === 'candidate' ? 'font-medium text-brand' : ''}>{m.state === 'active' && !policy.read ? t('已暂停读取') : stateName(m.state)}</span>
              <span>{categoryName(m.category)}</span><span>{scope}</span>
              {m.shared && <span>{t('已共享')}</span>}
            </div>
            <p className="whitespace-pre-wrap text-body">{m.content}</p>
            {m.taskTitle && <p className="mt-1 text-[12px] text-muted-foreground">{t('来自任务「{name}」', { name:m.taskTitle })}</p>}
            <div className="mt-1 flex flex-wrap gap-x-2 text-[11.5px] text-muted-foreground">
              {m.sourceSeq > 0 && group && m.state !== 'revoked' &&
                <a className="text-brand" href={'#/g/' + encodeURIComponent(group.id) + '?seq=' + m.sourceSeq}>{t('查看原话')} #{m.sourceSeq}</a>}
              {m.derived && <span>{tp('已独审通过 {n} 项', m.verifiedTasks)}</span>}
              {m.topic && !m.derived && <span>{m.topic}</span>}
              {m.expiresAt > 0 && <span>{t('{time} 到期', { time:fmtDateTime(m.expiresAt) })}</span>}
              {m.state === 'active' && m.category !== 'handoff' && <span>{tp('近 30 天选中 {n} 次', m.selections)}</span>}
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-1 text-[11.5px] text-muted-foreground">
              <span className="mr-auto">{m.category === 'legacy' && m.source === 'owner' ? t('你写的') : m.source === 'owner' ? t('你已确认') : m.confirmed ? t('你的原话') : t('agent 记的')} · {fmtDateTime(m.updatedAt)}</span>
              {deleting === m.id ? <>
                <Button size="sm" variant="ghost" disabled={busy} onClick={() => remove(undefined)}>{t('取消')}</Button>
                <Button size="sm" variant="destructive" disabled={busy} onClick={() => run(() => api('DELETE','/memories/'+m.id),t('已删除'))}>{t('确认删除')}</Button>
              </> : <>
                {editable && <Button size="sm" variant="ghost" disabled={busy} onClick={() => { remove(undefined); edit(m) }}>
                  {m.state === 'candidate' ? t('查看并确认') : t('编辑')}
                </Button>}
                <Button aria-label={t('删除这条记忆')} size="icon-sm" variant="ghost" disabled={busy} onClick={() => remove(m.id)}><Trash2 /></Button>
              </>}
            </div>
          </li>
        })}
      </ul>}
  </section>
}
