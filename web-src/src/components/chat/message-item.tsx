import { MessageProgress } from '@/components/tasks/message-progress'
import type { WorkGoal } from '@/lib/work-goals'
import { DecisionCard } from './decision-card'
import { reportEvidence } from '@/lib/report-evidence'
import { lazy, memo, Suspense, useEffect, useState, type ReactNode } from 'react'
import { useReducedMotion } from 'motion/react'
import { AlertCircle, Check, Copy, CornerUpLeft, CheckCheck, Ellipsis, FileText, Forward, ListPlus, MessageSquareX, RotateCcw, Shapes, Trash2 } from 'lucide-react'
import {
  Message,
  MessageAvatar,
  MessageContent,
  MessageFooter,
  MessageHeader,
} from '@/components/agents/message'
import { StaticMessageBubble } from '@/components/agents/message-bubble'
import { AgentTag, PrincipalAvatar } from '@/components/pichat/avatar'
import { ProfileTrigger, type ProfileSeed } from '@/components/pichat/profile-card'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { fileUrl } from '@/lib/api'
import { EASE_OUT } from '@/lib/ease'
import { copy, fmtSize, fmtTime } from '@/lib/format'
import { MarkdownText, type MentionTarget, type SeqRefOptions } from '@/lib/markdown'
import type { FileRef, Member, Message as Msg, Via } from '@/lib/types'
import { cn } from '@/lib/utils'
import { t, tp } from '@/lib/t'
import { INLINE_IMG, INLINE_VIDEO, isLongText, RECALL_MS, snippet, type Pending } from './util'
import { canPreview, FilePreview } from './file-preview'
import { ImageViewer } from './image-viewer'
import { ForwardCard } from './forward-card'
import { Rating } from './rating'
import { VISUAL_REQUEST, visualAttachment, visualParts } from '@/lib/visuals'

const Visual = lazy(() => import('./visual/visual'))

export interface MessageItemProps {
  work?: WorkGoal[]
  m: Msg
  grouped: boolean
  meId: string
  members: Member[]
  mentions: MentionTarget[]
  quoted?: Msg | null
  animate: boolean
  pending?: Pending
  /** Last message of a run from one author: carries the read receipt. */
  lastInRun?: boolean
  /** The newest message of the chat: a long one starts unfolded (v0.8.9). */
  newest?: boolean
  /** Clickable "#12" references in the text. */
  seqRefs?: SeqRefOptions
  /** Touch devices: the "⋯" button opens the action sheet (a long press stays native text selection). */
  onActions?: (m: Msg, canRecall: boolean) => void
  onReply: (m: Msg, draft?: string) => boolean
  /** 转为任务 (desktop hover row). */
  onToTask?: (m: Msg) => void
  /** v1.5.0: start selecting messages to forward, with this one selected. */
  onForward?: (m: Msg) => void
  /** v1.5.0: select mode: the row toggles its selection instead of showing actions. */
  selecting?: boolean
  selected?: boolean
  onSelect?: (m: Msg) => void
  onJump: (seq: number) => void
  onRecall: (m: Msg) => void
  onRetry: (opKey: string) => void
  onDiscard: (opKey: string) => void
}

const ENTER = {
  initial: { opacity: 0, y: 8, filter: 'blur(1px)' },
  animate: { opacity: 1, y: 0, filter: 'blur(0px)' },
  transition: { duration: 0.3, ease: EASE_OUT },
}

export function useRecallable(m: Msg, mine: boolean) {
  const left = RECALL_MS - (Date.now() - m.createdAt)
  const can = mine && m.seq > 0 && !m.recalled && left > 0
  const [, tick] = useState(0)
  useEffect(() => {
    if (!can) return
    const t = setTimeout(() => tick((n) => n + 1), left + 50)
    return () => clearTimeout(t)
  }, [can, left])
  return can
}

function Action({ label, onClick, children, danger }: { label: string; onClick: () => void; children: ReactNode; danger?: boolean }) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      title={label}
      onClick={onClick}
      className={cn('text-muted-foreground hover:bg-accent', danger && 'hover:bg-destructive/10 hover:text-destructive')}
    >
      {children}
    </Button>
  )
}

/** A non-image attachment: text-like ones open in an in-page preview (v0.9.7), the rest download. */
function FileChip({ f }: { f: FileRef }) {
  const [open, setOpen] = useState(false)
  const preview = canPreview(f)
  const inner = (
    <>
      <span className="grid size-8 shrink-0 place-items-center rounded-control bg-tag text-brand">
        <FileText className="size-4" />
      </span>
      <span className="min-w-0 text-left">
        <span className="block truncate text-[13px] font-medium text-foreground">{f.name}</span>
        <span className="block text-[11.5px] text-muted-foreground">
          {fmtSize(f.size)}
          {preview ? ` · ${t('点击查看')}` : ''}
        </span>
      </span>
    </>
  )
  const cls = 'flex max-w-full items-center gap-2 rounded-card border border-border bg-card px-3 py-2 transition-colors hover:bg-accent'
  if (!preview)
    return (
      <a href={fileUrl(f.id)} download={f.name} className={cls}>
        {inner}
      </a>
    )
  return (
    <>
      <button type="button" onClick={() => setOpen(true)} className={cls} aria-label={t('查看 {name}', { name: f.name })}>
        {inner}
      </button>
      <FilePreview f={f} open={open} onOpenChange={setOpen} />
    </>
  )
}

function Files({ files, align }: { files: FileRef[]; align: 'start' | 'end' }) {
  const [shown, setShown] = useState<number | null>(null)
  const images = files.filter((f) => INLINE_IMG.test(f.mime))
  const videos = files.filter((f) => INLINE_VIDEO.test(f.mime))
  const others = files.filter((f) => !INLINE_IMG.test(f.mime) && !INLINE_VIDEO.test(f.mime))
  return (
    <div className={cn('flex max-w-full flex-col gap-1.5', align === 'end' ? 'items-end' : 'items-start')}>
      {images.length > 0 && (
        <div className={cn('flex flex-wrap gap-1.5', align === 'end' && 'justify-end')}>
          {images.map((f, i) => (
            <button key={f.id} type="button" onClick={() => setShown(i)} aria-label={t('查看 {name}', { name: f.name })} className="block max-w-[min(100%,320px)] cursor-zoom-in overflow-hidden rounded-card shadow-hairline">
              <img src={fileUrl(f.id)} alt={f.name} loading="lazy" className="block max-h-60 max-w-full object-cover" />
            </button>
          ))}
          <ImageViewer images={images.map((f) => ({ src: fileUrl(f.id), name: f.name }))} index={shown} onIndexChange={setShown} onClose={() => setShown(null)} />
        </div>
      )}
      {videos.map((f) => (
        <video
          key={f.id}
          src={fileUrl(f.id)}
          controls
          preload="metadata"
          playsInline
          aria-label={f.name}
          className="max-h-80 w-full max-w-[min(100%,480px)] rounded-card bg-black shadow-hairline"
        />
      ))}
      {others.map((f) => (
        <FileChip key={f.id} f={f} />
      ))}
    </div>
  )
}

function Quote({ seq, quoted, onJump, fill }: { seq: number; quoted?: Msg | null; onJump: (seq: number) => void; fill: boolean }) {
  return (
    <button
      type="button"
      onClick={() => onJump(seq)}
      className={cn(
        'relative flex min-w-0 items-center gap-1.5 rounded-control bg-accent/70 py-1 pr-2 pl-3 text-left text-[12px] text-muted-foreground transition-colors hover:bg-accent',
        'before:absolute before:inset-y-1.5 before:left-1 before:w-0.5 before:rounded-full before:bg-brand/45',
        // Humans: as wide as the bubble below (the grid column), never wider. Agents: up to 80% of the column.
        fill ? 'w-0 min-w-full' : 'w-fit max-w-[80%]',
      )}
    >
      <span className="shrink-0 font-medium text-body">{quoted?.author?.name ?? `#${seq}`}</span>
      <span className="min-w-0 truncate">{quoted ? snippet(quoted) : '…'}</span>
    </button>
  )
}

/** "后台会话 1a2b3c4d · project · host" under an agent message, plus a warning when it isn't the agent's main session. */
function Provenance({ via, mainSession }: { via: Via; mainSession?: string | null }) {
  const sid = via.session || ''
  const short = sid.slice(0, 8)
  const host = via.host || ''
  const parts =
    via.kind === 'run'
      ? [short ? t('后台会话 {id}', { id: short }) : t('后台会话'), via.tier, host]
      : sid
        ? [t('终端会话 {id}', { id: short }), host]
        : [t('外部调用'), host]
  const label = parts.filter(Boolean).join(' · ')
  const offMain = !!sid && !!mainSession && sid !== mainSession
  const body = (
    <span className="inline-flex min-w-0 items-center gap-1.5 text-[11.5px] text-muted-foreground">
      <span className="min-w-0 truncate font-mono tabular-nums">{label}</span>
      {offMain && (
        <Tooltip>
          <TooltipTrigger asChild>
            <span className="shrink-0 rounded-chip bg-mention-me-light px-1 font-sans text-[10.5px] leading-4 font-medium text-warning">{t('非主会话')}</span>
          </TooltipTrigger>
          <TooltipContent side="bottom" className="max-w-72">
            {t('这条消息不是由该 agent 的主会话发出的（主会话 {id}）', { id: mainSession.slice(0, 8) })}
          </TooltipContent>
        </Tooltip>
      )}
    </span>
  )
  if (!sid) return body
  return (
    <button
      type="button"
      title={t('会话 {id}（点击复制）', { id: sid })}
      onClick={() => copy(sid, t('已复制会话 ID'))}
      className="-mx-1 flex max-w-full min-w-0 rounded-chip px-1 text-left transition-colors hover:bg-accent"
    >
      {body}
    </button>
  )
}

type Receipt = { count: number; names: string }

function Readers({ readers, className }: { readers: Receipt; className?: string }) {
  if (!readers.count) return null
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span className={cn('inline-flex cursor-default items-center gap-0.5 text-[11px] text-muted-foreground', className)}>
          <CheckCheck className="size-3" />
          {tp('{n} 人已读', readers.count)}
        </span>
      </TooltipTrigger>
      <TooltipContent side="bottom" className="max-w-64">
        {t('已读：{names}', { names: readers.names })}
      </TooltipContent>
    </Tooltip>
  )
}

// v0.8.2: long messages (more than 15 lines or about 900 characters) start folded to a few lines.
const isLong = isLongText

function Collapsible({ long, dark, defaultOpen, children }: { long: boolean; dark?: boolean; defaultOpen?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(!!defaultOpen)
  if (!long) return <>{children}</>
  return (
    <div className="relative">
      <div className={cn(!open && 'max-h-[13.5em] overflow-hidden')}>{children}</div>
      {!open && (
        <div
          aria-hidden="true"
          className={cn('pointer-events-none absolute inset-x-0 bottom-6 h-10 bg-gradient-to-t', dark ? 'from-primary' : 'from-background')}
        />
      )}
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        className={cn('mt-1 text-[12.5px] font-medium hover:underline', dark ? 'text-primary-foreground/80' : 'text-brand')}
      >
        {open ? t('收起这条') : t('展开全文')}
      </button>
    </div>
  )
}

// A read event replaces the whole members array. Only pass the data visible in this
// row to the expensive bubble so unrelated receipts don't rerender the conversation.
export const MessageItem = memo(function MessageItem({ members, lastInRun, ...props }: MessageItemProps) {
  const { m, meId } = props
  const author = members.find((x) => x.id === m.author?.id)
  const readers =
    lastInRun && m.seq > 0
      ? members.filter((x) => x.id !== m.author?.id && x.id !== meId && x.lastReadSeq >= m.seq).map((x) => x.nick || x.displayName)
      : []
  const canAnswer = !!m.decision && (m.decision.askTo.id === meId || ['owner', 'admin'].includes(members.find((x) => x.id === meId)?.role ?? ''))
  return (
    <MessageRow
      {...props}
      platform={author?.platform}
      ownerName={author?.ownerName}
      mainSession={author?.mainSession}
      canAnswer={canAnswer}
      readerCount={readers.length}
      readerNames={readers.join(t('、'))}
    />
  )
})

type RowProps = Omit<MessageItemProps, 'members' | 'lastInRun'> & Pick<Member, 'platform' | 'ownerName' | 'mainSession'> & {
  canAnswer: boolean
  readerCount: number
  readerNames: string
}

const MessageRow = memo(function MessageRow({
  m,
  grouped,
  meId,
  work,
  platform,
  ownerName,
  mainSession,
  canAnswer,
  readerCount,
  readerNames,
  mentions,
  quoted,
  animate,
  pending,
  newest,
  seqRefs,
  onActions,
  onReply,
  onToTask,
  onForward,
  selecting,
  selected,
  onSelect,
  onJump,
  onRecall,
  onRetry,
  onDiscard,
}: RowProps) {
  const a = m.author
  const mine = a?.id === meId
  const isAgent = a?.kind === 'agent'
  const canRecall = useRecallable(m, mine)
  const reduce = useReducedMotion()
  // Decided once: a confirmed optimistic row keeps its key, and dropping the props mid-animation freezes it.
  const [entering] = useState(animate)
  const motionProps = entering && !reduce ? ENTER : {}

  if (m.recalled) {
    return (
      <div data-seq={m.seq} className="py-1 text-center text-[12px] text-muted-foreground">
        {mine ? t('你撤回了一条消息') : t('{name}撤回了一条消息', { name: a?.name || t('有人') })}
      </div>
    )
  }

  const readers = { count: readerCount, names: readerNames }
  const seed: ProfileSeed | null = a
    ? { id: a.id, kind: a.kind, name: a.name, platform: a.platform ?? platform, ownerName: a.ownerName || ownerName }
    : null
  const avatar = a ? (
    <ProfileTrigger seed={seed!} className="rounded-[9px]">
      <PrincipalAvatar id={a.id} name={a.name} kind={a.kind} platform={a.platform ?? platform} size="md" />
    </ProfileTrigger>
  ) : null
  const authorName = (fallback: string) =>
    seed ? (
      <ProfileTrigger seed={seed} className="text-[13px] font-medium text-foreground hover:underline">
        {a?.name || fallback}
      </ProfileTrigger>
    ) : (
      <span className="text-[13px] font-medium text-foreground">{fallback}</span>
    )

  // Desktop hover row. Touch devices use the "⋯" button and the bottom sheet instead and never show it.
  const actions = !pending && !selecting && (
    <span
      className={cn(
        'flex items-center gap-1 transition-opacity duration-150 pointer-coarse:hidden',
        'opacity-0 group-hover/message:opacity-100 group-focus-within/message:opacity-100',
        !isAgent && 'absolute bottom-0',
        !isAgent && (mine ? 'right-full mr-1' : 'left-full ml-1'),
      )}
    >
      {m.text && (
        <Action label={t('复制')} onClick={() => copy(m.text)}>
          <Copy />
        </Action>
      )}
      <Action label={t('回复')} onClick={() => onReply(m)}>
        <CornerUpLeft />
      </Action>
      {onToTask && m.seq > 0 && (
        <Action label={t('转为任务')} onClick={() => onToTask(m)}>
          <ListPlus />
        </Action>
      )}
      {onForward && m.seq > 0 && (
        <Action label={t('转发')} onClick={() => onForward(m)}>
          <Forward />
        </Action>
      )}
      {canRecall && (
        <Action label={t('撤回（2 分钟内）')} danger onClick={() => onRecall(m)}>
          <MessageSquareX />
        </Action>
      )}
    </span>
  )

  // Touch only: opens the action sheet. A long press on the text is left to native selection.
  const more =
    !pending && !selecting && onActions ? (
      <button
        type="button"
        aria-label={t('消息操作')}
        onClick={() => onActions(m, canRecall)}
        className={cn(
          'hidden size-7 shrink-0 place-items-center rounded-full text-muted-foreground/70 active:bg-accent active:text-foreground pointer-coarse:grid [&_svg]:size-4',
          !isAgent && 'absolute bottom-0',
          !isAgent && (mine ? 'right-full mr-0.5' : 'left-full ml-0.5'),
        )}
      >
        <Ellipsis />
      </button>
    ) : null

  const parts = visualParts(m)
  const report = isAgent && !m.decision && !parts && !selecting ? reportEvidence(m.text) : null
  const wantsVisual = a?.kind === 'human' && (m.text === VISUAL_REQUEST || m.text.startsWith(VISUAL_REQUEST + ' '))
  const text = parts ? (
    <div className="w-full min-w-0 text-foreground">
      {parts.map((part, index) => typeof part === 'string' ? (
        <MarkdownText key={index} text={part} mentions={mentions} seqRefs={seqRefs} className="msg-text text-[14px]" />
      ) : (
        <Suspense key={part.marker} fallback={<div className="min-h-44">{part.marker}</div>}>
          <Visual message={m} visual={part} meId={meId} selecting={selecting} onReply={onReply} />
        </Suspense>
      ))}
    </div>
  ) : report ? (
    <div className="min-w-0">
      <MarkdownText text={report.summary} mentions={mentions} seqRefs={seqRefs} className="msg-text text-[14px]" />
      <details className="mt-2 border-t border-border pt-1">
        <summary className="cursor-pointer py-1 text-[13px] font-medium text-muted-foreground hover:text-foreground">{report.title}</summary>
        <MarkdownText text={report.evidence} mentions={mentions} seqRefs={seqRefs} className="msg-text text-[13px]" />
      </details>
    </div>
  ) : m.text ? (
    <Collapsible long={isLong(m.text)} dark={mine} defaultOpen={!!newest}>
      {wantsVisual && <span className="mb-1 flex w-fit items-center gap-1 rounded-full bg-current/10 px-2 py-0.5 text-xs"><Shapes className="size-3.5" />Visualize</span>}
      <MarkdownText
        text={wantsVisual ? m.text.slice(VISUAL_REQUEST.length).trimStart() : m.text}
        mentions={mentions}
        seqRefs={seqRefs}
        className={cn('msg-text text-[14px]', mine && 'md-on-dark')}
      />
    </Collapsible>
  ) : null
  const quote = m.replyTo ? <Quote seq={m.replyTo} quoted={quoted} onJump={onJump} fill={!isAgent} /> : null
  const attachments = parts ? m.files?.filter(f => !parts.some(p => typeof p !== 'string' && p.file &&
    visualAttachment(m.files, p.file) === f)) : m.files
  const files = attachments?.length ? <Files files={attachments} align={mine ? 'end' : 'start'} /> : null
  const card = m.meta?.type === 'forward' ? <ForwardCard gid={m.groupId} seq={m.seq} from={m.meta.fromGroupName || ''} items={m.meta.items || []} /> : null
  // The server's message repeats the question and all options. Keep its
  // references and formatting accessible in the pending card's disclosure.
  const inCard = !!m.decision && !parts && !selecting

  return (
    <Message
      from={mine ? 'user' : 'assistant'}
      data-seq={m.seq > 0 ? m.seq : undefined}
      aria-label={`${a?.name ?? ''} ${fmtTime(m.createdAt)}`}
      {...motionProps}
      className={cn(
        'relative',
        grouped ? 'mt-1' : 'mt-4',
        pending?.status === 'sending' && 'opacity-60',
        selecting && 'cursor-pointer rounded-card pl-8',
        selected && 'bg-brand-light/60',
      )}
      onClick={selecting && onSelect ? () => onSelect(m) : undefined}
    >
      {selecting && (
        <span
          role="checkbox"
          aria-checked={!!selected}
          aria-label={t('选择这条消息')}
          className={cn(
            'absolute top-1/2 left-1 grid size-5 -translate-y-1/2 place-items-center rounded-full border',
            selected ? 'border-brand bg-brand text-primary-foreground' : 'border-border bg-card',
          )}
        >
          {selected && <Check className="size-3" />}
        </span>
      )}
      {grouped ? (
        <span
          aria-hidden="true"
          className="w-8 shrink-0 pt-1 text-center text-[10.5px] text-muted-foreground tabular-nums opacity-0 transition-opacity group-hover/message:opacity-100"
        >
          {fmtTime(m.createdAt)}
        </span>
      ) : (
        <MessageAvatar className="mt-0.5 size-8 overflow-visible rounded-none bg-transparent">{avatar}</MessageAvatar>
      )}
      <MessageContent className="gap-1">
        {!grouped && (
          <MessageHeader className="gap-1.5 text-[12px]">
            {mine ? (
              <>
                <span className="text-muted-foreground tabular-nums">{fmtTime(m.createdAt)}</span>
                {authorName(t('我'))}
              </>
            ) : (
              <>
                {authorName('?')}
                {isAgent && <AgentTag />}
                {isAgent && (a?.ownerName || ownerName) && (
                  <span className="text-muted-foreground">{t('owner：{name}', { name: a?.ownerName || ownerName || '' })}</span>
                )}
                <span className="text-muted-foreground tabular-nums">{fmtTime(m.createdAt)}</span>
              </>
            )}
          </MessageHeader>
        )}
        {isAgent ? (
          <div className="flex w-full min-w-0 flex-col items-start gap-1">
            {m.via && !grouped && <Provenance via={m.via} mainSession={mainSession} />}
            {quote}
            {parts ? text : !inCard && text && (
              <StaticMessageBubble variant="ghost" className="max-w-full text-foreground">{text}</StaticMessageBubble>
            )}
            {files}
            {card}
            {m.decision && <DecisionCard d={m.decision} canAnswer={canAnswer && !selecting} original={inCard ? text : undefined} />}
            {!pending && !selecting && !parts && !m.decision && (report || isLong(m.text)) && (
              <button type="button" className="py-1 text-[12.5px] font-medium text-brand hover:underline"
                title={t('生成一条追问草稿，由你确认发送')}
                onClick={() => onReply(m, t('请用三句白话说明结果、对我的影响、还需要我做什么。保留关键数字、风险和没确认的事。只解释，请勿执行。'))}>
                {t('请简明解释')}
              </button>
            )}
            {!pending && text && <Rating m={m} />}
            {(actions || more || readers.count > 0) && (
              <div className="-mt-0.5 -mb-3 -ml-1.5 flex h-7 items-center gap-2 pointer-coarse:my-0">
                {readers.count > 0 && <Readers readers={readers} className="pl-1.5" />}
                {actions}
                {more}
              </div>
            )}
          </div>
        ) : (
          <div className={cn('relative grid max-w-[82%] min-w-0 gap-1', mine ? 'justify-items-end' : 'justify-items-start', quote && 'min-w-48')}>
            {quote}
            {text && (
              <StaticMessageBubble variant={mine ? 'solid' : 'outline'} className="max-w-full rounded-[12px] px-3.5 py-2 leading-normal">
                {text}
              </StaticMessageBubble>
            )}
            {files}
            {card}
            {actions}
            {more}
          </div>
        )}
        {!!work?.length && !selecting && <MessageProgress goals={work}/>}
        {mine && !pending && !!m.requests?.length && (
          <div className="flex max-w-full flex-wrap justify-end gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
            {m.requests.map((r) => {
              const target = r.answerSeq ?? r.firstSeq
              const label = r.answerSeq ? t('已答复') : r.updateAt ? t('有进展，待答复')
                : r.firstKind === 'brief' ? t('已快报，待答复') : r.firstKind === 'ack' ? t('已确认，待答复')
                : r.startedAt ? t('处理中，待答复') : r.readAt ? t('已读，待答复') : t('待答复')
              const seconds = (at: number) => Math.max(0, Math.round((at - r.createdAt) / 1000))
              const title = [
                r.readAt && t('读取用时 {n} 秒', { n: seconds(r.readAt) }),
                r.startedAt && t('开始处理用时 {n} 秒', { n: seconds(r.startedAt) }),
                r.firstAt && ['ack', 'brief'].includes(r.firstKind || '') && t('确认或快报用时 {n} 秒', { n: seconds(r.firstAt) }),
                r.updateAt && r.updateAt !== r.answerAt && t('首次进展用时 {n} 秒', { n: seconds(r.updateAt) }),
                r.answerAt && t('正式答复用时 {n} 秒', { n: seconds(r.answerAt) }),
              ].filter(Boolean).join(' · ')
              return target ? (
                <button type="button" key={r.agentId} title={title} className="break-all hover:text-brand hover:underline" onClick={() => onJump(target)}>
                  {r.nick} · {label} #{target}
                </button>
              ) : <span className="break-all" title={title} key={r.agentId}>{r.nick} · {label}</span>
            })}
          </div>
        )}
        {(!isAgent || pending) && <Footer pending={pending} readers={readers} onRetry={onRetry} onDiscard={onDiscard} />}
      </MessageContent>
    </Message>
  )
})

function Footer({
  pending,
  readers,
  onRetry,
  onDiscard,
}: {
  pending?: Pending
  readers: Receipt
  onRetry: (opKey: string) => void
  onDiscard: (opKey: string) => void
}) {
  if (!pending && !readers.count) return null
  return (
    <MessageFooter className="min-h-0 gap-1.5 px-0">
      {pending?.status === 'error' ? (
        <span className="flex items-center gap-1 text-destructive">
          <AlertCircle className="size-3.5" />
          <span className="text-[12px]">{pending.error || t('发送失败')}</span>
          <Action label={t('重试')} onClick={() => onRetry(pending.opKey)}>
            <RotateCcw />
          </Action>
          <Action label={t('删除')} danger onClick={() => onDiscard(pending.opKey)}>
            <Trash2 />
          </Action>
        </span>
      ) : pending ? (
        <span className="text-[11px] text-muted-foreground">{t('发送中…')}</span>
      ) : (
        <Readers readers={readers} />
      )}
    </MessageFooter>
  )
}
