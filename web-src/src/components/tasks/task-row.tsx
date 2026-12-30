import { useState, type ReactNode } from 'react'
import { ChevronDown, ChevronRight, Ellipsis, Pencil, Trash2, UserRound } from 'lucide-react'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/motion/dropdown-menu'
import { PrincipalAvatar } from '@/components/pichat/avatar'
import { memberName } from '@/components/chat/util'
import { taskBlocker } from '@/lib/workstream'
import { BlockTime } from './block-time'
import { ReadingDetails } from './task-reading'
import { fmtShort, fmtDateTime, fmtTime } from '@/lib/format'
import { fail, updateTask } from '@/lib/store'
import { RISK_LABEL, STATUS_LABEL, TASK_STATUSES, type Task, type TaskStatus } from '@/lib/tasks'
import type { Member } from '@/lib/types'
import { cn } from '@/lib/utils'
import { t } from '@/lib/t'
import { goalPath, planPath, phaseLabels, quiet, readableProgress, type Phase } from '@/lib/work-goals'

const CHIP: Record<TaskStatus, string> = {
  doing: 'bg-brand-light text-brand',
  blocked: 'bg-mention-me-light text-warning',
  todo: 'bg-accent text-body',
  done: 'bg-accent text-muted-foreground',
  cancelled: 'bg-muted text-muted-foreground',
}

const DOT: Record<TaskStatus, string> = {
  doing: 'bg-brand',
  blocked: 'bg-warning',
  todo: 'bg-muted-foreground/50',
  done: 'bg-success',
  cancelled: 'bg-muted-foreground/40',
}

/** Status chip that opens a status menu. */
function StatusMenu({ task, disabled, phase, onBlock }: { task: Task; disabled?: boolean; phase?: Phase; onBlock: () => void }) {
  const set = (v: string) => {
    const status = TASK_STATUSES.find(s => s === v)
    if (!status || status === task.status) return
    if (status === 'blocked') return onBlock()
    updateTask(task, { status }).catch(fail)
  }
  const display = (disabled && phase) || task.historyHint || task.reading?.category
  const label = display ? t(phaseLabels[display]) : t(STATUS_LABEL[task.status])
  const quietCard = !!display && quiet(display)
  const chip = (
    <button
      type="button"
      disabled={disabled}
      aria-label={disabled ? label : t('状态：{status}，点击修改', { status: t(STATUS_LABEL[task.status]) })}
      className={cn(
        'inline-flex h-5 shrink-0 items-center gap-1 rounded-chip px-1.5 text-[11.5px] leading-none font-medium whitespace-nowrap transition-opacity hover:opacity-80 disabled:cursor-default disabled:hover:opacity-100',
        quietCard ? CHIP.todo : CHIP[task.status],
      )}
    >
      <span className={cn('size-1.5 rounded-full', quietCard ? DOT.todo : DOT[task.status])} />
      {label}
    </button>
  )
  if (disabled) return chip
  return (
    <DropdownMenu>
      <DropdownMenuTrigger>{chip}</DropdownMenuTrigger>
      <DropdownMenuContent className="min-w-36">
        <DropdownMenuRadioGroup value={task.status} onValueChange={set}>
          {TASK_STATUSES.filter((s) => s !== 'cancelled' && (s !== 'done' || !task.independentReview || task.status === 'done')).map((s) => (
            <DropdownMenuRadioItem key={s} value={s} closeOnSelect>
              <span className={cn('size-1.5 rounded-full', DOT[s])} />
              {t(STATUS_LABEL[s])}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** Information already visible above an expanded task. Lists have no header. */
interface TaskHeader {
  text: string
  personId?: string
  goal?: string
}
export type TaskRenderer = (task: Task, header?: TaskHeader) => ReactNode

export interface TaskRowProps {
  task: Task
  meId: string
  /** Members of the task's group, for 重新指派; undefined while not loaded. */
  members?: Member[]
  /** Owner/admin of the group, or the task's creator. */
  canDelete: boolean
  /** Show the group name (global board). */
  showGroup?: boolean
  header?: TaskHeader
  phase?: Phase
  onJump: (task: Task) => void
  onEdit: (task: Task, block?: boolean) => void
  onDelete: (task: Task) => void
  onGroup?: (task: Task) => void
  /** Called when the actions menu opens (the board loads the group's members then). */
  onMenu?: (task: Task) => void
}

export function TaskRow({
  task,
  meId,
  members,
  canDelete,
  showGroup,
  phase,
  header,
  onJump,
  onEdit,
  onDelete,
  onGroup,
  onMenu,
}: TaskRowProps) {
  const [open, setOpen] = useState(false)
  const a = task.assignee
  const member = a ? members?.find((m) => m.id === a.id) : undefined
  const assigneeName = member ? memberName(member) : a?.name
  const reassign = (id: string) => {
    const next = id === '' ? null : id
    if (next === (a?.id ?? null)) return
    updateTask(task, { assigneeId: next }).catch(fail)
  }
  const who = task.updatedBy?.name
  const reading = task.reading
  const quietCard = task.historyHint && quiet(task.historyHint)
  const blocker = task.status === 'blocked' && !quietCard ? taskBlocker(task) || t('未记录受阻原因') : ''
  const progress = reading?.progress || task.summary || readableProgress(task.progress || '')
  const brief =
    !open &&
    !header &&
    !blocker &&
    (reading
      ? reading.delivery ||
        reading.progress ||
        (task.status === 'done'
          ? task.deliverySeq
            ? t('已完成，可查看交付原文')
            : t('已标记完成，缺少可核实的结果。')
          : reading.next || reading.description)
      : task.summary)
  const readOnlyStatus = !!task.freezeReason || !!task.swarmId
  const shown = (text: string) => !!text && (header?.text === text || header?.text.endsWith(text))
  const extraProgress = task.progress !== progress || (!shown(progress) && (progress.length > 48 || task.status === 'done'))
  const hasDetails = !!(reading || task.summary || task.historyHint || task.note || (task.progress && extraProgress))
  const visibleProgress = reading || brief ? '' : open && !task.summary && extraProgress ? task.progress : shown(progress) || quietCard ? '' : progress
  const hasOriginal = reading || (task.summary && (task.note || (task.progress && task.progress !== task.summary)))
  return (
    <li className="group/task rounded-control px-2 py-1.5 hover:bg-accent/60">
      <div className="flex min-w-0 items-start gap-2">
        {(!header || !readOnlyStatus) && (
          <span className="pt-px">
            <StatusMenu task={task} phase={phase} disabled={readOnlyStatus} onBlock={() => onEdit(task, true)} />
          </span>
        )}
        <div className="min-w-0 flex-1">
          {(!header || hasDetails || task.risk || task.reviewRounds > 0) && (
            <button
              type="button"
              disabled={!hasDetails}
              onClick={() => setOpen((o) => !o)}
              aria-expanded={hasDetails ? open : undefined}
              className={cn(
                'flex w-full min-w-0 items-start gap-1 text-left text-[13.5px] leading-5 break-words text-foreground',
                !header && task.status === 'done' && 'text-muted-foreground line-through decoration-muted-foreground/50',
                !hasDetails && 'cursor-default disabled:opacity-100',
              )}
            >
              {header ? (
                hasDetails && <span className="text-xs text-brand">{t('原始说明')}</span>
              ) : (
                <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{reading?.title || task.title}</span>
              )}
              {task.risk && (
                <span
                  className={cn(
                    'mt-0.5 shrink-0 rounded-chip px-1 text-[11px] leading-4 no-underline',
                    task.risk === 'high'
                      ? 'bg-destructive/10 text-destructive'
                      : task.risk === 'medium'
                        ? 'bg-warning/15 text-warning'
                        : 'bg-accent text-muted-foreground',
                  )}
                >
                  {t(RISK_LABEL[task.risk])}
                </span>
              )}
              {task.reviewRounds > 0 && (
                <span
                  className="mt-0.5 shrink-0 text-[11px] leading-4 text-muted-foreground"
                  title={t('审核没通过的次数，第 3 次会自动停下')}
                >
                  {t('打回 {n}', { n: task.reviewRounds })}
                </span>
              )}
              {hasDetails &&
                (open ? (
                  <ChevronDown className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                ) : (
                  <ChevronRight className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                ))}
            </button>
          )}
          {brief && <p className="mt-1 line-clamp-2 text-[12.5px] leading-5 text-body [overflow-wrap:anywhere]">{brief}</p>}
          {reading && (header || open) && (
            <ReadingDetails
              reading={reading}
              submitted={task.status !== 'done'}
              omit={[
                ...(!header ? [blocker] : []),
                ...[reading.progress, reading.description, reading.delivery, reading.blocker, reading.next].filter(
                  (x): x is string => !!x && !!shown(x),
                ),
              ]}
            />
          )}
          {!reading && task.goal && task.goal !== header?.goal && (
            <p className="mt-1 text-[12.5px] break-words text-body">{t('目标 · {goal}', { goal: task.goal })}</p>
          )}
          {task.freezeReason && !shown(task.freezeReason) && (
            <p className="mt-1 text-xs break-words text-destructive">{t('已冻结 · {reason}', { reason: task.freezeReason })}</p>
          )}
          {task.independentReview &&
            !!(task.reviewedBy || task.deliverySeq || (!quietCard && task.status !== 'done' && task.status !== 'blocked')) && (
              <p className="mt-1 text-xs text-muted-foreground">
                {task.reviewedBy ? t('已独立审核') : task.deliverySeq ? t('待独立审核') : t('待关联交付')}
              </p>
            )}
          {blocker && !header && (
            <div className="mt-1 space-y-0.5 text-[12.5px] leading-5 [overflow-wrap:anywhere]">
              <BlockTime since={task.blockedAt} exact />
              <p className="text-body">{blocker}</p>
            </div>
          )}
          {!quietCard && (task.blockCount || 0) > 1 && task.status === 'blocked' && (
            <p className="text-xs text-mention-me">{t('同一原因已反馈 {n} 次', { n: task.blockCount || 0 })}</p>
          )}
          {!!task.nextCheckAt && task.nextCheckAt > Date.now() && task.status !== 'done' && (
            <p className="mt-0.5 text-[12px] text-muted-foreground tabular-nums">
              {t('下次检查 {time}', { time: fmtTime(task.nextCheckAt) })}
            </p>
          )}
          {visibleProgress && (open || task.status !== 'done') && (
            <p
              className={cn('mt-0.5 text-[12.5px] leading-5 break-words text-body', !open && 'line-clamp-2')}
              title={t('进度，更新于 {time}', { time: fmtTime(task.progressAt) })}
            >
              <span className="text-muted-foreground">{t('进度：')}</span>
              {visibleProgress}
              <span className="ml-1.5 text-[11.5px] text-muted-foreground tabular-nums">{fmtShort(task.progressAt)}</span>
            </p>
          )}
          <div className="mt-0.5 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] text-muted-foreground">
            {showGroup && task.groupName && (
              <button
                type="button"
                onClick={() => onGroup?.(task)}
                className="max-w-40 truncate font-medium text-body hover:underline"
                title={t('打开这个群的任务')}
              >
                {task.groupName}
              </button>
            )}
            {a && a.id !== header?.personId && (
              <span className="inline-flex min-w-0 items-center gap-1">
                <PrincipalAvatar
                  id={a.id}
                  name={assigneeName || a.name}
                  kind={a.kind ?? member?.kind ?? 'human'}
                  platform={member?.platform}
                  size="xs"
                />
                <span className="max-w-28 truncate">{assigneeName}</span>
              </span>
            )}
            <span
              className="tabular-nums"
              title={
                who
                  ? t('{who} 更新于 {time}', { who, time: fmtTime(task.updatedAt) })
                  : t('更新于 {time}', { time: fmtTime(task.updatedAt) })
              }
            >
              {t('{time} 更新', { time: fmtDateTime(task.updatedAt) })}
            </span>
            {!header && (
              <a className="font-medium text-brand hover:underline" href={goalPath(task.id)}>
                {t('查看进度')}
              </a>
            )}
            {header && task.swarmId && (
              <a className="font-medium text-brand hover:underline" href={planPath(task.swarmId)}>
                {t('协作详情')}
              </a>
            )}
            {!!task.deliverySeq && (
              <button
                type="button"
                onClick={() => onJump({ ...task, sourceSeq: task.deliverySeq! })}
                className="text-brand tabular-nums hover:underline"
              >
                {t('交付 #{n} · {name}', { n: task.deliverySeq, name: task.deliveredName || task.deliveredBy || '' })}
              </button>
            )}
            {task.origin && (
              <button
                type="button"
                className="text-brand hover:underline"
                onClick={() => onJump({ ...task, groupId: task.origin!.groupId, sourceSeq: task.origin!.seq })}
              >
                {t('原始指令 #{seq}', { seq: task.origin.seq })}
              </button>
            )}
            {task.sourceSeq && (
              <button
                type="button"
                onClick={() => onJump(task)}
                className="font-mono tabular-nums hover:text-brand hover:underline"
                title={t('跳到来源消息')}
              >
                #{task.sourceSeq}
              </button>
            )}
          </div>
          {open && task.historyHint && (
            <p className="text-xs text-muted-foreground">{t('原始状态为{status}', { status: t(STATUS_LABEL[task.status]) })}</p>
          )}
          {open && quietCard && task.status === 'blocked' && <BlockTime since={task.blockedAt} exact />}
          {open && !reading && !!task.blockedBy && task.blockedBy !== blocker && task.status === 'blocked' && (
            <p className="text-xs text-muted-foreground [overflow-wrap:anywhere]">{task.blockedBy}</p>
          )}
          {open && hasOriginal && (
            <details
              open={header ? true : undefined}
              className="mt-1.5 space-y-1 rounded-control bg-accent/70 px-2.5 py-2 text-[12.5px] leading-relaxed text-body [overflow-wrap:anywhere]"
            >
              <summary className={cn('cursor-pointer text-xs text-muted-foreground', header && 'hidden')}>
                {t('原始说明')}
              </summary>
              {reading && <p className="font-medium">{task.title}</p>}
              {reading && task.goal && <p>{task.goal}</p>}
              {task.note && <p className="whitespace-pre-wrap">{task.note}</p>}
              {reading && task.summary && <p>{task.summary}</p>}
              {task.progress && task.progress !== task.summary && <p>{task.progress}</p>}
              {task.status === 'blocked' && task.blockedBy && <p>{task.blockedBy}</p>}
            </details>
          )}
          {open && !hasOriginal && task.note && (
            <p className="mt-1.5 rounded-control bg-accent/70 px-2.5 py-2 text-[12.5px] leading-relaxed break-words whitespace-pre-wrap text-body">
              {task.note}
            </p>
          )}
        </div>
        {(!task.swarmId || (!__PICHAT_DEMO__ && (canDelete || onMenu))) && (
          <DropdownMenu onOpenChange={(o) => o && onMenu?.(task)}>
            <DropdownMenuTrigger>
              <button
                type="button"
                aria-label={t('任务操作')}
                className="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground opacity-0 transition-opacity group-hover/task:opacity-100 hover:bg-accent hover:text-foreground focus-visible:opacity-100 aria-expanded:opacity-100 pointer-coarse:opacity-100"
              >
                <Ellipsis className="size-4" />
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-44">
              {!task.swarmId && (
                <>
                  <DropdownMenuItem onSelect={() => onEdit(task)}>
                    <Pencil />
                    {t('编辑')}
                  </DropdownMenuItem>
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <UserRound />
                      {t('重新指派')}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="max-h-72 min-w-44 overflow-y-auto">
                      {members ? (
                        <DropdownMenuRadioGroup value={a?.id ?? ''} onValueChange={reassign}>
                          {members.map((m) => (
                            <DropdownMenuRadioItem key={m.id} value={m.id} closeOnSelect textValue={memberName(m)}>
                              <PrincipalAvatar id={m.id} name={memberName(m)} kind={m.kind} platform={m.platform} size="xs" />
                              <span className="min-w-0 truncate">
                                {memberName(m)}
                                {m.id === meId ? t('（我）') : ''}
                              </span>
                            </DropdownMenuRadioItem>
                          ))}
                          <DropdownMenuRadioItem value="" closeOnSelect>
                            {t('不指派')}
                          </DropdownMenuRadioItem>
                        </DropdownMenuRadioGroup>
                      ) : (
                        <DropdownMenuLabel>{t('加载成员中…')}</DropdownMenuLabel>
                      )}
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                </>
              )}
              {task.swarmId && !canDelete && (
                <DropdownMenuLabel>{members ? t('仅管理员或创建者可清除') : t('加载成员中…')}</DropdownMenuLabel>
              )}
              {canDelete && !__PICHAT_DEMO__ && (
                <>
                  {!task.swarmId && <DropdownMenuSeparator />}
                  <DropdownMenuItem tone="destructive" onSelect={() => onDelete(task)}>
                    <Trash2 />
                    {t('清除任务')}
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    </li>
  )
}
