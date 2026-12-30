import { useEffect, useRef, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { CopyField } from '@/components/pichat/copy-field'
import { Section } from '@/components/pichat/page'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { fail, notify, useStore } from '@/lib/store'
import { t, tp } from '@/lib/t'
import type { Group } from '@/lib/types'

interface Hook {
  id: string
  name: string
  url: string
  wakeAgent: { id: string; name: string } | null
  commander: boolean
  count: number
  lastAt: number | null
}

const NONE = '__none'

/**
 * v0.8.0 incoming connectors: GitHub, CI, alerting or any system POSTs to the hook URL and the event
 * shows up in the group, optionally waking one agent (and, if its owner allows, as a command).
 */
export function GroupHooks({ info }: { info: Group }) {
  const meId = useStore((s) => s.me?.id)
  const myAgents = new Set((useStore((s) => s.agents) ?? []).map((a) => a.id))
  const agents = info.members.filter((m) => m.kind === 'agent')
  const [hooks, setHooks] = useState<Hook[] | null>(null)
  const [name, setName] = useState('')
  const [wake, setWake] = useState(NONE)
  const [cmd, setCmd] = useState(false)
  const [fresh, setFresh] = useState<{ id: string; url: string } | null>(null)
  const loadSeq = useRef(0)
  const load = () => {
    const seq = ++loadSeq.current
    return api<{ hooks: Hook[] }>('GET', `/groups/${info.id}/hooks`).then(
      (r) => { if (seq === loadSeq.current) setHooks(r.hooks ?? []) },
      (e) => { if (seq === loadSeq.current) fail(e) },
    )
  }
  useEffect(() => {
    load()
    return () => { loadSeq.current++ }
  }, [info.id])
  const canCommand = wake !== NONE && myAgents.has(wake)

  const add = async () => {
    try {
      const r = await api<{ hook: Hook }>('POST', `/groups/${info.id}/hooks`, { name: name.trim(), wakeAgent: wake === NONE ? '' : wake, commander: canCommand && cmd })
      setFresh({ id: r.hook.id, url: r.hook.url })
      setName('')
      setWake(NONE)
      setCmd(false)
      notify(t('已添加接入'))
      load()
    } catch (e) {
      fail(e)
    }
  }
  const remove = async (h: Hook) => {
    try {
      await api('DELETE', `/hooks/${h.id}`)
      if (fresh?.id === h.id) setFresh(null)
      load()
    } catch (e) {
      fail(e)
    }
  }

  return (
    <Section
      title={t('外部接入')}
      description={t('GitHub、CI、告警或任何能发 HTTP 请求的系统，往接入地址 POST 一条消息（JSON 的 text 字段，或纯文本；GitHub webhook 和 Alertmanager 的格式会自动整理），就会出现在群里，并可以叫醒一个 agent 去处理。')}
    >
      <div className="flex flex-col gap-3">
        {hooks && hooks.length > 0 && (
          <ul className="flex flex-col gap-1.5">
            {hooks.map((h) => (
              <li key={h.id} className="flex flex-wrap items-center gap-2 rounded-control border border-border bg-background px-2.5 py-1.5 text-[13px]">
                <span className="font-medium text-foreground">{h.name}</span>
                <span className="text-muted-foreground">
                  {h.wakeAgent ? (h.commander ? t('叫醒 {name}（当作指令）', { name: h.wakeAgent.name }) : t('叫醒 {name}（只读）', { name: h.wakeAgent.name })) : t('只发到群里')}
                </span>
                <span className="text-[12px] text-muted-foreground">
                  · {h.lastAt ? tp('收到 {n} 条，最近 {time}', h.count, { time: fmtTime(h.lastAt) }) : tp('收到 {n} 条', h.count)}
                </span>
                <Button size="icon-sm" variant="ghost" className="ml-auto" aria-label={t('删除接入 {name}', { name: h.name })} onClick={() => remove(h)}>
                  <Trash2 />
                </Button>
                {fresh?.id === h.id && (
                  <div className="flex w-full flex-col gap-1">
                    <p className="text-[12px] text-warning">{t('接入地址里带着密钥，只显示这一次，请现在复制。地址泄露了就删掉重建。')}</p>
                    <CopyField value={fresh.url} />
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (name.trim()) add()
          }}
        >
          <div className="flex flex-wrap items-center gap-2">
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={32} placeholder={t('名字，例如 GitHub、告警')} aria-label={t('接入名字')} className="h-8 w-48 bg-background" />
            <Select value={wake} onValueChange={(v) => setWake(v)}>
              <SelectTrigger className="h-8 w-48" aria-label={t('叫醒哪个 agent')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NONE}>{t('不叫醒 agent')}</SelectItem>
                {agents.map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {t('叫醒 {name}', { name: a.nick })}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button type="submit" size="sm" variant="outline" className="h-8" disabled={!name.trim()}>
              <Plus />
              {t('添加接入')}
            </Button>
          </div>
          {wake !== NONE && (
            <label className="flex items-center gap-2 text-[12.5px] text-body">
              <Switch checked={canCommand && cmd} disabled={!canCommand} onCheckedChange={setCmd} aria-label={t('当作指令')} />
              {t('当作指令：agent 可以按事件动手（改代码、重跑任务）。关掉时它只能用文字回复。')}
              {!canCommand && meId && <span className="text-muted-foreground">{t('只有 agent 的 owner 能打开')}</span>}
            </label>
          )}
        </form>
      </div>
    </Section>
  )
}
