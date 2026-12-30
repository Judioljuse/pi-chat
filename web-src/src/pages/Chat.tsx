import { RecallImpact, useRecallWork } from '@/components/tasks/message-progress'
import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type DragEvent } from 'react'
import { ImageUp } from 'lucide-react'
import { ChatHeader } from '@/components/chat/chat-header'
import { Composer, type ComposerHandle } from '@/components/chat/composer'
import { MemberPanel } from '@/components/chat/member-panel'
import { MessageList } from '@/components/chat/message-list'
import { ForwardDialog } from '@/components/chat/forward-dialog'
import { SearchPanel, SEARCH_PANEL_PX } from '@/components/chat/search-panel'
import { TaskDialog, type TaskDraft } from '@/components/tasks/task-dialog'
import { TaskPanel, TASK_PANEL_PX } from '@/components/tasks/task-panel'
import { mentionTargets, memberName } from '@/components/chat/util'
import { Empty } from '@/components/pichat/page'
import type { WorkingAgent } from '@/components/pichat/working-indicator'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { api, ApiError, errorText } from '@/lib/api'
import { useOutbox } from '@/components/chat/use-outbox'
import { draftKey, readDraft, writeDraft } from '@/lib/storage'
import { agentStateOf, fail, loadQuote, loadTasks, openChat, receiveRecall, setState, useStore } from '@/lib/store'
import { taskTitleFrom } from '@/lib/tasks'
import { t, tp } from '@/lib/t'
import type { Message } from '@/lib/types'

const EMPTY_WORKING: Record<string, number> = {}

function useWide() {
  const q = '(min-width: 1180px)'
  const [wide, setWide] = useState(() => matchMedia(q).matches)
  useEffect(() => {
    const mq = matchMedia(q)
    const f = () => setWide(mq.matches)
    mq.addEventListener('change', f)
    return () => mq.removeEventListener('change', f)
  }, [])
  return wide
}

export function Chat({ gid }: { gid: string }) {
  const me = useStore((s) => s.me)
  const info = useStore((s) => s.info[gid])
  const groupTasks = useStore((s) => s.tasks[gid])
  const chat = useStore((s) => s.chats[gid])
  const summary = useStore((s) => s.groups.find((g) => g.id === gid))
  const working = useStore((s) => s.working[gid]) ?? EMPTY_WORKING
  const workingInfo = useStore((s) => s.workingInfo[gid])
  const meId = me?.id ?? ''

  const [err, setErr] = useState('')
  const replyKey = draftKey(meId, gid) + ':reply'
  const [replySeq, setReplySeq] = useState(() => readDraft<number | null>(replyKey, null))
  const reply = replySeq ? (chat?.msgs.find(m => m.seq === replySeq) ?? chat?.quotes[replySeq] ?? null) : null
  const setReply = useCallback(
    (m: Message | null) => {
      const seq = m?.seq ?? null
      setReplySeq(seq)
      writeDraft(replyKey, seq)
    },
    [replyKey],
  )
  useEffect(() => {
    if (chat?.loaded && replySeq && !reply) loadQuote(gid, replySeq)
  }, [chat?.loaded, gid, replySeq, reply])
  const { pending, keys, sentTick, onSend, onRetry, onDiscard } = useOutbox(gid, meId)
  const [recalling, setRecalling] = useState<Message | null>(null)
  const impact = useRecallWork(gid, recalling?.seq)
  const checking = !!recalling && !__PICHAT_DEMO__ && !impact.error && !impact.snapshot
  const wide = useWide()
  // Desktop has one side slot: only one panel can be open at a time.
  const [panel, setPanel] = useState<'members' | 'search' | 'tasks' | null>(null)
  const [taskDraft, setTaskDraft] = useState<TaskDraft | null>(null)
  const togglePanel = (target: 'members' | 'search' | 'tasks') => setPanel((p) => (p === target ? null : target))
  const panelChange = (target: 'members' | 'search' | 'tasks') => (o: boolean) => setPanel((p) => (o ? target : p === target ? null : p))
  // "#/g/<id>?tasks" (from the #/tasks board) opens the task panel.
  const taskPanel = useStore((s) => s.taskPanel)
  useEffect(() => {
    if (taskPanel !== gid) return
    setState({ taskPanel: null })
    setPanel('tasks')
  }, [taskPanel, gid])
  const [dragging, setDragging] = useState(false)
  const dragDepth = useRef(0)
  const composer = useRef<ComposerHandle>(null)

  useEffect(() => {
    setErr('')
    setPanel((p) => (p === 'search' ? null : p))
    openChat(gid).catch((e) => setErr(errorText(e)))
  }, [gid])

  const workingIds = useMemo(() => new Set(Object.keys(working)), [working])
  const lastSeq = chat?.msgs.at(-1)?.seq ?? info?.lastSeq ?? 0
  const workingAgents = useMemo<WorkingAgent[]>(() => {
    const rows: WorkingAgent[] = Object.entries(working)
      .sort((a, b) => a[1] - b[1])
      .map(([id, startedAt]) => {
        const m = info?.members.find((x) => x.id === id)
        const w = workingInfo?.[id]
        return { id, name: m ? memberName(m) : w?.name || 'agent', platform: m?.platform, startedAt, activity: w?.activity, activityAt: w?.activityAt, viaBot: w?.viaBot }
      })
    // Attached agents with an unread message aimed at them here (@, @all, reply to them, DM):
    // the listener queues that wake until the terminal session ends.
    const msgs = chat?.msgs ?? []
    const bySeq = new Map(msgs.map((x) => [x.seq, x]))
    const aimedAt = (id: string, after: number) =>
      msgs.some(
        (x) =>
          x.seq > after &&
          x.kind === 'text' &&
          !x.recalled &&
          x.author &&
          x.author.id !== id &&
          (info?.kind === 'dm' || x.mentionAll || x.mentions?.includes(id) || (x.replyTo != null && bySeq.get(x.replyTo)?.author?.id === id)),
      )
    for (const m of info?.members ?? [])
      if (m.kind === 'agent' && !working[m.id] && agentStateOf(m) === 'attached' && (m.lastReadSeq || 0) < lastSeq && aimedAt(m.id, m.lastReadSeq || 0))
        rows.push({ id: m.id, name: memberName(m), platform: m.platform, startedAt: 0, attached: true, terminalOffline: !!m.terminalOffline })
    return rows
  }, [working, workingInfo, info?.members, info?.kind, lastSeq, chat?.msgs])
  // Read receipts and agent heartbeats replace the member list, but don't change how
  // mentions render. Keep the Markdown props stable until a nick or its kind changes.
  const targets = useMemo(() => JSON.stringify(mentionTargets(info?.members ?? [], meId)), [info?.members, meId])
  const mentions = useMemo(() => JSON.parse(targets) as ReturnType<typeof mentionTargets>, [targets])

  // Creating a task from a message also needs the dependency choices.
  useEffect(() => {
    if (taskDraft?.mode === 'new' && taskDraft.gid === gid && !groupTasks) loadTasks(gid).catch(fail)
  }, [taskDraft, gid, groupTasks])

  const onToTask = useCallback(
    (m: Message) => setTaskDraft({ mode: 'new', gid, title: taskTitleFrom(m.text || ''), sourceSeq: m.seq > 0 ? m.seq : null }),
    [gid],
  )

  // v1.5.0: select messages to forward.
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(() => new Set())
  const [forwardOpen, setForwardOpen] = useState(false)
  const onForward = useCallback((m: Message) => {
    setSelecting(true)
    setSelected(new Set(m.seq > 0 ? [m.seq] : []))
  }, [])
  const onSelect = useCallback((m: Message) => {
    if (m.seq <= 0 || m.recalled) return
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(m.seq)) next.delete(m.seq)
      else if (next.size < 50) next.add(m.seq)
      return next
    })
  }, [])
  const endSelect = useCallback(() => {
    setSelecting(false)
    setSelected(new Set())
    setForwardOpen(false)
  }, [])
  useEffect(endSelect, [gid, endSelect])

  const onReply = useCallback((m: Message, draft?: string) => {
    if (draft !== undefined && !composer.current?.offerDraft(draft)) return false
    setReply(m)
    composer.current?.focus()
    return true
  }, [setReply])

  const recall = async () => {
    const m = recalling
    setRecalling(null)
    if (!m) return
    try {
      await api('DELETE', `/groups/${gid}/messages/${m.seq}`)
      receiveRecall(gid, m.seq)
      if (reply?.seq === m.seq) setReply(null)
    } catch (e) {
      fail(e instanceof ApiError && e.code === 'recall_expired' ? new Error(t('超过 2 分钟，不能撤回了')) : e)
    }
  }

  // ---- drag & drop ----

  const hasFiles = (e: DragEvent) => [...e.dataTransfer.types].includes('Files')
  const dnd = {
    onDragEnter: (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      dragDepth.current++
      setDragging(true)
    },
    onDragOver: (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      e.dataTransfer.dropEffect = 'copy'
    },
    onDragLeave: (e: DragEvent) => {
      if (!hasFiles(e)) return
      dragDepth.current = Math.max(0, dragDepth.current - 1)
      if (!dragDepth.current) setDragging(false)
    },
    onDrop: (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      dragDepth.current = 0
      setDragging(false)
      composer.current?.addFiles([...e.dataTransfer.files])
    },
  }

  const ready = info && chat?.loaded
  return (
    <div className="flex h-full min-h-0 flex-col" style={{ '--panel': !wide || !info ? '0px' : panel === 'members' ? '280px' : panel === 'search' ? `${SEARCH_PANEL_PX}px` : panel === 'tasks' ? `${TASK_PANEL_PX}px` : '0px' } as CSSProperties}>
      <ChatHeader
        gid={gid}
        info={info}
        summary={summary}
        onMembers={() => togglePanel('members')}
        onSearch={() => togglePanel('search')}
        searchOpen={panel === 'search'}
        onTasks={() => togglePanel('tasks')}
        tasksOpen={panel === 'tasks'}
        workingIds={workingIds}
      />
      <div className="flex min-h-0 flex-1">
        <div className="relative flex min-h-0 min-w-0 flex-1 flex-col" {...(ready ? dnd : {})}>
          {!ready ? (
            err ? (
              <Empty>{err}</Empty>
            ) : (
              <ChatSkeleton />
            )
          ) : (
            <>
              <MessageList
                gid={gid}
                info={info}
                chat={chat}
                meId={meId}
                mentions={mentions}
                pending={pending}
                keys={keys}
                workingAgents={workingAgents}
                onReply={onReply}
                onToTask={onToTask}
                onForward={onForward}
                selecting={selecting}
                selected={selected}
                onSelect={onSelect}
                onRecall={setRecalling}
                onRetry={onRetry}
                onDiscard={onDiscard}
                sentTick={sentTick}
                onSearch={() => setPanel('search')}
                obscured={!!recalling || !!taskDraft || forwardOpen || (!wide && panel !== null)}
              />
              {selecting ? (
                <div className="chat-column flex items-center justify-between gap-3 border-t border-border px-4 py-3">
                  <span className="text-[13px] text-muted-foreground">{tp('已选 {n} 条（最多 50 条）', selected.size)}</span>
                  <span className="flex gap-2">
                    <Button variant="ghost" onClick={endSelect}>
                      {t('取消')}
                    </Button>
                    <Button onClick={() => setForwardOpen(true)} disabled={!selected.size}>
                      {t('转发')}
                    </Button>
                  </span>
                </div>
              ) : (
              <Composer
                ref={composer}
                gid={gid}
                info={info}
                meId={meId}
                reply={reply}
                missingReply={!!replySeq && (!reply || reply.recalled)}
                onClearReply={() => setReply(null)}
                onSend={onSend}
                onShowMembers={() => setPanel('members')}
                workingIds={workingIds}
              />
              )}
              <ForwardDialog gid={gid} seqs={[...selected].sort((a, b) => a - b)} open={forwardOpen} onOpenChange={setForwardOpen} onDone={endSelect} />
              {dragging && (
                <div className="pointer-events-none absolute inset-2 z-20 grid place-items-center rounded-card border-2 border-dashed border-brand/50 bg-brand-light/80 animate-fade-in">
                  <div className="flex flex-col items-center gap-2 text-brand">
                    <ImageUp className="size-6" />
                    <span className="text-[13px] font-medium">{t('松开即可添加附件')}</span>
                  </div>
                </div>
              )}
            </>
          )}
        </div>
        {info && (
          <TaskPanel
            info={info}
            meId={meId}
            open={panel === 'tasks'}
            onOpenChange={panelChange('tasks')}
            wide={wide}
            onNew={() => setTaskDraft({ mode: 'new', gid })}
          />
        )}
        {info && <SearchPanel gid={gid} open={panel === 'search'} onOpenChange={panelChange('search')} wide={wide} />}
        {info && (
          <MemberPanel info={info} meId={meId} workingIds={workingIds} open={panel === 'members'} onOpenChange={panelChange('members')} wide={wide} />
        )}
      </div>

      <TaskDialog draft={taskDraft} onClose={() => setTaskDraft(null)} members={info?.members} tasks={groupTasks} meId={meId} />

      <AlertDialog open={!!recalling} onOpenChange={(o) => !o && setRecalling(null)}>
        <AlertDialogContent size="sm">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('撤回这条消息？')}</AlertDialogTitle>
            <AlertDialogDescription> {t('群里所有人都会看到"你撤回了一条消息"。')}
              <RecallImpact goals={impact.goals} error={impact.error} loading={checking}/>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('取消')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={checking} onClick={recall}>
              {impact.goals.length || impact.error?t('仅撤回消息'):t('撤回')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function ChatSkeleton() {
  return (
    <div className="mx-auto flex w-full max-w-[760px] flex-1 flex-col justify-end gap-5 px-4 pb-6" aria-label={t('加载中')}>
      {[0.6, 0.4, 0.75].map((w, i) => (
        <div key={i} className={i === 1 ? 'flex justify-end' : 'flex gap-2'}>
          {i !== 1 && <Skeleton className="size-8 rounded-full" />}
          <div className="flex flex-col gap-1.5" style={{ width: `${w * 100}%` }}>
            <Skeleton className="h-3 w-24" />
            <Skeleton className="h-10 w-full rounded-[12px]" />
          </div>
        </div>
      ))}
    </div>
  )
}
