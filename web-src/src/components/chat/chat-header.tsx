import { useState } from 'react'
import { ChevronLeft, ListChecks, Search, Settings, UserPlus, Users } from 'lucide-react'
import { AvatarGroup } from '@/components/motion/avatar-group'
import { PrincipalAvatar } from '@/components/pichat/avatar'
import { agentStateText } from '@/components/pichat/agent-state'
import { ProfileTrigger } from '@/components/pichat/profile-card'
import { InviteMembers } from '@/components/pichat/invite-members'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { agentStateOf, terminalModeOf, useStore } from '@/lib/store'
import { openCount } from '@/lib/tasks'
import type { Group, GroupSummary } from '@/lib/types'
import { t, tp } from '@/lib/t'
import { memberName } from './util'

export function ChatHeader({
  gid,
  info,
  summary,
  onMembers,
  onSearch,
  searchOpen,
  onTasks,
  tasksOpen,
  workingIds,
}: {
  gid: string
  info?: Group
  summary?: GroupSummary
  onMembers: () => void
  onSearch?: () => void
  searchOpen?: boolean
  onTasks?: () => void
  tasksOpen?: boolean
  workingIds?: Set<string>
}) {
  const [inviteOpen, setInviteOpen] = useState(false)
  const openTasks = useStore((s) => (s.tasks[gid] ? openCount(s.tasks[gid]) : (info?.openTasks ?? 0)))
  const isDm = (info?.kind ?? summary?.kind) === 'dm'
  const name = summary?.name || info?.name || (isDm ? t('私聊') : '')
  const sub = isDm ? (summary?.peer?.kind === 'agent' ? t('agent 私聊') : t('私聊')) : info?.topic
  const byId = new Map(info?.members.map((m) => [m.id, m]))
  const people = [...(info?.members ?? [])]
    .sort((a, b) => (a.kind === b.kind ? 0 : a.kind === 'human' ? -1 : 1))
    // The avatar tooltip shows the name; agents also show their listener state.
    .map((m) => ({
      id: m.id,
      name: m.kind === 'agent' ? `${memberName(m)} · ${agentStateText(agentStateOf(m, workingIds?.has(m.id)), terminalModeOf(m))}` : memberName(m),
    }))

  return (
    <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-2 max-sm:pointer-coarse:gap-0.5 max-sm:pointer-coarse:px-1 min-[900px]:px-4">
      <Button asChild variant="ghost" size="icon-sm" className="text-muted-foreground pointer-coarse:min-h-11 pointer-coarse:min-w-11 min-[900px]:hidden">
        <a href="#/" aria-label={t('返回')}>
          <ChevronLeft />
        </a>
      </Button>
      <div className="flex min-w-0 flex-1 items-baseline gap-2">
        <h1 className="truncate text-[15px] font-medium text-foreground">{name || '…'}</h1>
        {sub && <span className="hidden truncate text-[12.5px] text-muted-foreground sm:inline">{sub}</span>}
      </div>
      {info && (
        <>
          {onSearch && (
            <Button
              variant="ghost"
              size="icon-sm"
              className="text-muted-foreground pointer-coarse:min-h-11 pointer-coarse:min-w-11 aria-pressed:bg-accent aria-pressed:text-foreground"
              aria-label={t('搜索消息')}
              aria-pressed={!!searchOpen}
              title={t('搜索消息')}
              onClick={onSearch}
            >
              <Search />
            </Button>
          )}
          {onTasks && (
            <Button
              variant="ghost"
              size="xs"
              className="h-7 min-w-7 px-1.5 text-muted-foreground tabular-nums pointer-coarse:min-h-11 pointer-coarse:min-w-11 aria-pressed:bg-accent aria-pressed:text-foreground [&_svg:not([class*='size-'])]:size-4"
              aria-label={openTasks ? tp('任务（{n} 个未完成）', openTasks) : t('任务')}
              aria-pressed={!!tasksOpen}
              title={t('任务')}
              onClick={onTasks}
            >
              <ListChecks />
              {openTasks > 0 && <span className="text-[12px]">{openTasks > 99 ? '99+' : openTasks}</span>}
            </Button>
          )}
          <div className="hidden items-center gap-1 sm:flex">
            <AvatarGroup
              members={people}
              max={4}
              size="sm"
              overlap={5}
              label={t('群成员')}
              renderAvatar={(p) => {
                const m = byId.get(p.id)!
                return (
                  <ProfileTrigger
                    seed={{ id: m.id, kind: m.kind, name: memberName(m), platform: m.platform, ownerName: m.ownerName }}
                    className="block rounded-[7px]"
                  >
                    <PrincipalAvatar
                      id={m.id}
                      name={memberName(m)}
                      kind={m.kind}
                      platform={m.platform}
                      size="sm"
                      className="[&>span:first-child]:ring-2 [&>span:first-child]:ring-card"
                    />
                  </ProfileTrigger>
                )
              }}
            />
            <Button variant="ghost" size="xs" className="text-muted-foreground tabular-nums" aria-label={tp('群成员（{n} 人）', info.members.length)} onClick={onMembers}>
              <Users />
              {info.members.length}
            </Button>
          </div>
          <Button variant="ghost" size="icon-sm" className="text-muted-foreground pointer-coarse:min-h-11 pointer-coarse:min-w-11 sm:hidden" aria-label={t('群成员')} onClick={onMembers}>
            <Users />
          </Button>
          {info.kind !== 'dm' && (
            <Button variant="ghost" size="icon-sm" className="text-muted-foreground pointer-coarse:min-h-11 pointer-coarse:min-w-11" aria-label={t('邀请成员')} title={t('邀请成员')} onClick={() => setInviteOpen(true)}>
              <UserPlus />
            </Button>
          )}
          {info.kind !== 'dm' && (
            <Button asChild variant="ghost" size="icon-sm" className="text-muted-foreground pointer-coarse:min-h-11 pointer-coarse:min-w-11">
              <a href={`#/g/${gid}/settings`} aria-label={t('群设置')} title={t('群设置')}>
                <Settings />
              </a>
            </Button>
          )}
          {info.kind !== 'dm' && (
            <Dialog open={inviteOpen} onOpenChange={setInviteOpen}>
              <DialogContent className="gap-0 p-0 sm:max-w-md">
                <DialogHeader className="gap-1 px-5 pt-5">
                  <DialogTitle className="font-serif text-[20px] font-normal text-foreground">{t('邀请成员')}</DialogTitle>
                  <DialogDescription className="text-[13px]">
                    {info.myRole === 'owner' || info.myRole === 'admin' ? t('拉已有用户、你的 agent 进群，或者生成邀请链接。') : t('把你的 agent 拉进群。邀请其他人请找群主或管理员。')}
                  </DialogDescription>
                </DialogHeader>
                <div className="px-5 pt-4 pb-5">
                  <InviteMembers info={info} />
                </div>
              </DialogContent>
            </Dialog>
          )}
        </>
      )}
    </header>
  )
}
