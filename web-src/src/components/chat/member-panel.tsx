import { useState } from 'react'
import { MessageCircle } from 'lucide-react'
import { SidePanel } from '@/components/pichat/side-panel'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import { navigate } from '@/lib/router'
import { fail } from '@/lib/store'
import type { Group, Member } from '@/lib/types'
import { locale, t } from '@/lib/t'
import { MemberLine } from './composer'

const ORDER = { owner: 0, admin: 1, member: 2 } as const

function sortMembers(list: Member[]) {
  return [...list].sort(
    (a, b) =>
      ORDER[a.role] - ORDER[b.role] ||
      (a.kind === b.kind ? 0 : a.kind === 'human' ? -1 : 1) ||
      Number(!!b.online) - Number(!!a.online) ||
      (a.nick || '').localeCompare(b.nick || '', locale()),
  )
}

export function MemberList({ info, meId, workingIds, onDone }: { info: Group; meId: string; workingIds: Set<string>; onDone?: () => void }) {
  const [busy, setBusy] = useState('')
  const startDm = async (pid: string) => {
    setBusy(pid)
    try {
      const { group } = await api<{ group: Group }>('POST', '/chats', { with: pid })
      onDone?.()
      navigate(`#/g/${group.id}`)
    } catch (e) {
      fail(e)
    } finally {
      setBusy('')
    }
  }
  const humans = sortMembers(info.members.filter((m) => m.kind === 'human'))
  const agents = sortMembers(info.members.filter((m) => m.kind === 'agent'))
  const section = (title: string, list: Member[]) =>
    list.length > 0 && (
      <div className="flex flex-col gap-0.5">
        <div className="px-2 pt-2 pb-1 text-[12px] font-medium text-muted-foreground">
          {title} <span className="tabular-nums">{list.length}</span>
        </div>
        {list.map((m) => (
          <div key={m.id} className="group/row flex min-h-12 items-center gap-2.5 rounded-control px-2 py-1.5 hover:bg-accent">
            <MemberLine m={m} working={workingIds.has(m.id)} stacked profile />
            {m.id !== meId && info.kind !== 'dm' && (
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={t('和 {name} 私聊', { name: m.nick })}
                title={t('私聊')}
                disabled={busy === m.id}
                onClick={() => startDm(m.id)}
                className="shrink-0 text-muted-foreground opacity-0 group-hover/row:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100"
              >
                <MessageCircle />
              </Button>
            )}
          </div>
        ))}
      </div>
    )
  return (
    <div className="flex flex-col gap-2 p-2">
      {section(t('成员'), humans)}
      {section('Agent', agents)}
    </div>
  )
}

/** Desktop: a side column that slides open inside the chat pane. Mobile: a sheet. */
export function MemberPanel({
  info,
  meId,
  workingIds,
  open,
  onOpenChange,
  wide,
}: {
  info: Group
  meId: string
  workingIds: Set<string>
  open: boolean
  onOpenChange: (open: boolean) => void
  wide: boolean
}) {
  return (
    <SidePanel
      panelKey="members"
      ariaLabel={t('群成员')}
      title={
        <>
          {t('群成员')} <span className="font-normal text-muted-foreground tabular-nums">· {info.members.length}</span>
        </>
      }
      description={t('群里的成员和 agent')}
      open={open}
      onOpenChange={onOpenChange}
      wide={wide}
      width={280}
      sheetClassName="w-[86vw] max-w-sm gap-0 bg-card p-0"
    >
      <div className="min-h-0 flex-1 overflow-y-auto">
        <MemberList info={info} meId={meId} workingIds={workingIds} onDone={wide ? undefined : () => onOpenChange(false)} />
      </div>
    </SidePanel>
  )
}
