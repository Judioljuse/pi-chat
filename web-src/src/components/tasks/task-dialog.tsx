import { lazy, Suspense, useEffect, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Checkbox } from '@/components/ui/checkbox'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Textarea } from '@/components/ui/textarea'
import { memberName } from '@/components/chat/util'
import { createTask, fail, loadTasks, updateTask } from '@/lib/store'
import {
  canEditDependencies,
  dependencyChoice,
  dependencyEditValue,
  dependencyOptions,
  MAX_TASK_DEPENDENCIES,
  NOTE_MAX,
  RISK_LABEL,
  sortTasks,
  STATUS_LABEL,
  TASK_STATUSES,
  taskDependsOnValue,
  TITLE_MAX,
  type DependencyChoice,
  type Task,
  type TaskStatus,
} from '@/lib/tasks'
import type { Member } from '@/lib/types'
import { t } from '@/lib/t'

/** What the dialog edits: a new task (optionally prefilled from a message) or an existing one. */
export type TaskDraft = { mode: 'new'; gid: string; title?: string; sourceSeq?: number | null } | { mode: 'edit'; task: Task; block?:boolean }

const NONE = '__none'
const ProjectFiles = lazy(() => import('./project-files').then(m => ({ default: m.ProjectFiles })))

export function TaskDialog({
  draft,
  onClose,
  members,
  tasks,
  meId,
}: {
  draft: TaskDraft | null
  onClose: () => void
  /** Members of the task's group; undefined while unknown (the assignee select then only offers the current value). */
  members?: Member[]
  /** Tasks of the group, used to pick prerequisite task ids for a new task. */
  tasks?: Task[]
  meId: string
}) {
  const [title, setTitle] = useState('')
  const [note, setNote] = useState('')
  const [assignee, setAssignee] = useState(NONE)
  const [blockedBy,setBlockedBy]=useState('')
  const [recurrence, setRecurrence] = useState('')
  const [status, setStatus] = useState<TaskStatus>('todo')
  const [busy, setBusy] = useState(false)
  const [goal, setGoal] = useState('')
  const [risk, setRisk] = useState<Task['risk']>('')
  const [filesFor, setFilesFor] = useState('')
  const [delivery, setDelivery] = useState('')
  const [chooseReview, setReview] = useState(false)
  const [reviewer, setReviewer] = useState('')
  const [lead, setLead] = useState('')
  const mustReview = risk === 'high' && !!(lead || goal.trim() || delivery)
  const review = mustReview || chooseReview
  const [reason, setReason] = useState('')
  const [depChoice, setDepChoice] = useState<DependencyChoice | null>(null)
  const [dependsOn, setDependsOn] = useState<string[]>([])
  const [editOptions, setEditOptions] = useState<Task[] | null>(null)
  const editingDeps = editOptions !== null
  const task = draft?.mode === 'edit' ? draft.task : undefined

  useEffect(() => {
    if (!draft) return
    setFilesFor('')
    setEditOptions(null)
    setDepChoice(null)
    setDependsOn([])
    setGoal(task?.goal ?? '')
    setRisk(task?.risk ?? '')
    setDelivery(task?.deliverySeq ? String(task.deliverySeq) : '')
    setReview(!!task?.independentReview)
    setReviewer(task?.reviewerId ?? '')
    setLead(task?.leadId ?? '')
    setReason('')
    if (draft.mode === 'new') {
      setTitle(draft.title ?? '')
      setNote('')
      setAssignee(meId || NONE)
      setBlockedBy('')
      setRecurrence('')
      setStatus('todo')
    } else {
      const t = draft.task
      setTitle(t.title)
      setNote(t.note)
      setAssignee(t.assignee?.id ?? NONE)
      setBlockedBy(t.status==='blocked'?t.blockedBy || '':'')
      setRecurrence(t.recurrence ?? '')
      setStatus(draft.block?'blocked':t.status)
    }
    setBusy(false)
  }, [draft, meId, task])

  const options = (members ?? []).map((m) => ({ id: m.id, name: memberName(m) + (m.id === meId ? t('（我）') : ''), kind: m.kind }))
  const current = draft?.mode === 'edit' ? draft.task.assignee : null
  if (current && !options.some((o) => o.id === current.id)) options.push({ id: current.id, name: current.name, kind: current.kind ?? 'human' })
  options.sort((a, b) => (a.id === meId ? -1 : b.id === meId ? 1 : a.kind === b.kind ? 0 : a.kind === 'human' ? -1 : 1))

  const clean = title.replace(/\s+/g, ' ').trim()
  const dirty = task && (clean !== task.title || goal.trim() !== (task.goal ?? '') || risk !== task.risk ||
    note.trim() !== task.note.trim() || status !== task.status || (status==='blocked' && blockedBy.trim()!==(task.blockedBy||'')) || (assignee === NONE ? null : assignee) !== (task.assignee?.id ?? null) ||
    (Number(delivery) || 0) !== (task.deliverySeq || 0) || review !== !!task.independentReview ||
    (review ? reviewer : '') !== (task.reviewerId || '') || lead !== (task.leadId || '') || recurrence.trim() !== (task.recurrence ?? ''))
  // Compare the draft, not the enforced review policy: older cards may predate that policy.
  const otherEdits = task && (title !== task.title || goal !== (task.goal ?? '') || risk !== task.risk ||
    note !== task.note || status !== task.status || assignee !== (task.assignee?.id ?? NONE) ||
    delivery !== (task.deliverySeq ? String(task.deliverySeq) : '') || chooseReview !== !!task.independentReview ||
    reviewer !== (task.reviewerId ?? '') || lead !== (task.leadId ?? '') || recurrence !== (task.recurrence ?? '') || !!reason.trim())
  const depOptions = editOptions ?? (draft?.mode === 'new' ? sortTasks(dependencyOptions(tasks, draft.gid)) : [])
  const depValue = task && editingDeps ? dependencyEditValue(task, depChoice, dependsOn, depOptions)
    : draft?.mode === 'new' ? taskDependsOnValue(depChoice, dependsOn, depOptions) : []
  const openDependencies = async () => {
    if (!task || busy || otherEdits) return
    setBusy(true)
    try {
      // The board can omit completed or filtered tasks. Reload all statuses and reject incomplete inputs.
      const all = await loadTasks(task.groupId)
      const current = all.find(o => o.id === task.id)
      const inputs = dependencyOptions(all, task.groupId, task.id)
      if (current?.scopeVersion !== task.scopeVersion || task.dependsOn?.some(id => !inputs.some(o => o.id === id))) {
        throw new Error(t('任务已更新或前置不完整，请刷新后重新核对。'))
      }
      setDependsOn(task.dependsOn ?? [])
      setDepChoice(dependencyChoice(task.dependsOn))
      setEditOptions(sortTasks(inputs))
    } catch (err) { fail(err) } finally { setBusy(false) }
  }
  const depsReady = depValue !== null
  const toggleDep = (id: string, on: boolean) => {
    setDepChoice('selected')
    setDependsOn((prev) => (on ? (prev.includes(id) ? prev : [...prev, id]) : prev.filter((x) => x !== id)))
  }
  const separateAction = async (patch: Parameters<typeof updateTask>[1]) => {
    if (!task || busy) return
    setBusy(true)
    try { await updateTask(task, patch); onClose() } catch (e) { fail(e); setBusy(false) }
  }
  const approvedLead = (members || []).filter((m) => m.kind === 'agent' && m.ownerId === meId)
  const leadOptions = approvedLead.map((m) => ({ id: m.id, name: memberName(m) }))
  if (task?.leadId && !leadOptions.some((m) => m.id === task.leadId)) leadOptions.push({ id: task.leadId, name: options.find((m) => m.id === task.leadId)?.name || task.leadId })
  const personSelect = (label: string, value: string, set: (v: string) => void, opts: {id: string; name: string}[]) => (
    <div className="grid min-w-0 gap-1.5">
      <Label className="text-[13px]">{label}</Label>
      <Select value={value || NONE} onValueChange={(id) => set(id === NONE ? '' : id)}>
        <SelectTrigger className="w-full" aria-label={label}><SelectValue /></SelectTrigger>
        <SelectContent position="popper">
          <SelectItem value={NONE}>{t('不指定')}</SelectItem>
          {opts.map((o) => <SelectItem key={o.id} value={o.id}>{o.name}</SelectItem>)}
        </SelectContent>
      </Select>
    </div>
  )
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!draft || busy || depValue === null) return
    if (editingDeps) return separateAction({ dependsOn: depValue })
    if (!clean) return
    setBusy(true)
    const assigneeId = assignee === NONE ? null : assignee
    try {
      if (draft.mode === 'new') {
        await createTask(draft.gid, {
          title: clean,
          goal: goal.trim(), risk, independentReview: review, reviewerId: review ? reviewer : '', leadId: lead,
          note: note.trim() || undefined,
          assigneeId: assigneeId ?? undefined,
          status,
          blockedBy:status==='blocked'?blockedBy.trim():undefined,
          recurrence: recurrence.trim() || undefined,
          sourceSeq: draft.sourceSeq || undefined,
          dependsOn: depValue,
        })
      } else {
        const t = draft.task
        const patch: Parameters<typeof updateTask>[1] = {}
        if (goal.trim() !== (t.goal ?? '')) patch.goal = goal.trim()
        if (risk !== t.risk) patch.risk = risk
        if (delivery && Number(delivery) !== t.deliverySeq) patch.deliverySeq = Number(delivery)
        if (review !== !!t.independentReview) patch.independentReview = review
        if ((review ? reviewer : '') !== (t.reviewerId || '')) patch.reviewerId = review ? reviewer : ''
        if (lead !== (t.leadId || '')) patch.leadId = lead
        if (clean !== t.title) patch.title = clean
        if (note.trim() !== t.note.trim()) patch.note = note.trim()
        if (assigneeId !== (t.assignee?.id ?? null)) patch.assigneeId = assigneeId
        if (status !== t.status) patch.status = status
        if (recurrence.trim() !== (t.recurrence ?? '')) patch.recurrence = recurrence.trim()
        if(status==='blocked' && blockedBy.trim()!==(t.status==='blocked'?t.blockedBy || '':''))patch.blockedBy=blockedBy.trim()
        if (Object.keys(patch).length) await updateTask(t, patch)
      }
      onClose()
    } catch (err) {
      fail(err)
      setBusy(false)
    }
  }

  const sourceSeq = draft?.mode === 'new' ? draft.sourceSeq : draft?.task.sourceSeq
  return (
    <Dialog open={!!draft} onOpenChange={(o) => !o && !busy && onClose()}>
      <DialogContent className="gap-0 p-0 sm:max-w-md">
        <form onSubmit={submit} className="flex max-h-[90dvh] flex-col">
          <DialogHeader className="gap-1 px-5 pt-5">
            <DialogTitle className="font-serif text-[20px] font-normal text-foreground">{editingDeps ? t('编辑前置任务') : draft?.mode === 'edit' ? t('编辑任务') : t('新建任务')}</DialogTitle>
            <DialogDescription className="text-[13px]">
              {sourceSeq ? t('来自消息 #{seq}。', { seq: sourceSeq }) : ''}
              {editingDeps ? task?.title : task && !__PICHAT_DEMO__ ? t('编辑任务不会发消息，发送文件会分享给全群。') : t('任务只在任务面板里显示，不会发到群聊。')}
            </DialogDescription>
          </DialogHeader>
          <div inert={busy} className="flex min-h-0 flex-col gap-3 overflow-y-auto px-5 py-4">
            {!editingDeps && <>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="task-title" className="text-[13px] font-medium text-body">
                  {t('标题')}
                </Label>
                <Input id="task-title" autoFocus value={title} maxLength={TITLE_MAX} onChange={(e) => setTitle(e.target.value)} placeholder={t('要做什么')} />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="task-goal" className="text-[13px]">{t('业务目标')}</Label>
                <Input id="task-goal" value={goal} maxLength={300} onChange={(e) => setGoal(e.target.value)} placeholder={t('要得到什么结果，怎样才算通过')} />
              </div>
              <div className="grid gap-1.5">
                <Label htmlFor="task-recurrence" className="text-[13px]">
                  {t('周期规则')}<span className="ml-1 font-normal text-muted-foreground">{t('（可选）')}</span>
                </Label>
                <Input id="task-recurrence" value={recurrence} maxLength={40} onChange={(e) => setRecurrence(e.target.value)} placeholder={t('例如 daily 09:30 / weekdays 09:00 / every 6h / manual')} />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div className="flex min-w-0 flex-col gap-1.5">
                  <Label className="text-[13px] font-medium text-body">{t('负责人')}</Label>
                  <Select value={assignee} onValueChange={setAssignee}>
                    <SelectTrigger className="w-full bg-background" aria-label={t('负责人')}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent position="popper">
                      {options.map((o) => (
                        <SelectItem key={o.id} value={o.id}>
                          {o.name}
                        </SelectItem>
                      ))}
                      <SelectItem value={NONE}>{t('不指派')}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex min-w-0 flex-col gap-1.5">
                  <Label className="text-[13px] font-medium text-body">{t('状态')}</Label>
                  <Select value={status} onValueChange={(v) => setStatus(v as TaskStatus)}>
                    <SelectTrigger className="w-full bg-background" aria-label={t('状态')}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent position="popper">
                      {TASK_STATUSES.filter((s) => s !== 'done' || !review || task?.status === 'done').map((s) => (
                        <SelectItem key={s} value={s}>
                          {t(STATUS_LABEL[s])}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
              {status==='blocked' && <div className="grid gap-1.5">
                <Label htmlFor="task-reason">{t('受阻原因')}</Label>
                <Input id="task-reason" required={task?.status!=='blocked'} maxLength={200} value={blockedBy} onChange={e=>setBlockedBy(e.target.value)} placeholder={t('缺什么，谁能补上？例如，等财务补发十二月账单。')}/>
              </div>}
            </>}
            {(draft?.mode === 'new' || editingDeps) && (
              <div className="grid gap-1.5">
                <Label className="text-[13px] font-medium text-body">
                  {t('前置任务')}<span className="ml-1 font-normal text-muted-foreground">{t('（必选）')}</span>
                </Label>
                <p className="text-[11.5px] text-muted-foreground">{t('最多 32 个前置任务（审核/返工自动合并的上游也计入）')}</p>
                <RadioGroup value={depChoice ?? ''} onValueChange={(v) => {
                  const choice = v as DependencyChoice
                  setDepChoice(choice)
                  if (choice === 'none') setDependsOn([])
                }} className="gap-1.5">
                  <label className="flex cursor-pointer items-center gap-2 text-[13px]">
                    <RadioGroupItem value="none" id="task-dep-none" />
                    <span>{t('无前置')}</span>
                    <span className="text-[11.5px] text-muted-foreground">{t('明确没有前置任务')}</span>
                  </label>
                  <label className="flex cursor-pointer items-start gap-2 text-[13px]">
                    <RadioGroupItem value="selected" id="task-dep-selected" className="mt-0.5" />
                    <span className="min-w-0">
                      <span className="block">{t('选择同群前置任务')}</span>
                      <span className="block text-[11.5px] text-muted-foreground">{t('可多选，只列出本群已有任务')}</span>
                    </span>
                  </label>
                </RadioGroup>
                {depChoice === 'selected' && (
                  <div className="flex max-h-44 flex-col gap-px overflow-y-auto rounded-control border border-border p-1">
                    {depOptions.length ? depOptions.map((o) => {
                      const checked = dependsOn.includes(o.id)
                      return (
                        <label key={o.id} className="flex cursor-pointer items-center gap-2 rounded-chip px-2 py-1.5 hover:bg-accent">
                          <Checkbox
                            checked={checked}
                            disabled={!checked && dependsOn.length >= MAX_TASK_DEPENDENCIES}
                            onCheckedChange={(v) => toggleDep(o.id, v === true)}
                          />
                          <span className="min-w-0 flex-1 text-[12.5px] break-words text-foreground">{o.title}{editingDeps && <span className="block text-xs text-muted-foreground">{o.id}</span>}</span>
                          <span className="shrink-0 text-[11.5px] text-muted-foreground">{t(STATUS_LABEL[o.status])}</span>
                        </label>
                      )
                    }) : <p className="px-2 py-2 text-xs text-muted-foreground">{t('这个群还没有可选的前置任务')}</p>}
                  </div>
                )}
                {!depsReady && (!editingDeps || !depChoice || (depChoice === 'selected' && !dependsOn.length)) && <p className="text-[11.5px] text-muted-foreground">{t('请先选择：无前置，或至少一个同群前置任务')}</p>}
              </div>
            )}
            {task && !editingDeps && canEditDependencies(task) && <div className="grid gap-1.5">
              <Button type="button" variant="outline" disabled={busy || otherEdits} onClick={openDependencies}>
                {t('编辑前置任务')}
              </Button>
              <p className="text-xs text-muted-foreground">{otherEdits ? t('前置任务需单独编辑，请先保存或撤销其他改动。')
                : task.dependsOn === undefined ? t('尚未声明前置任务') : task.dependsOn.length ? t('已选 {n} 个前置任务', { n: task.dependsOn.length }) : t('明确没有前置任务')}</p>
            </div>}
            {!editingDeps && <>
              {task && !__PICHAT_DEMO__ && <details key={task.id} className="rounded-control border p-3"
                onToggle={e => { if (e.currentTarget.open) setFilesFor(task.id) }}>
                <summary className="cursor-pointer text-[13px] font-medium">{t('任务文件与回执')}</summary>
                <div className="mt-3">
                  {filesFor === task.id && <Suspense fallback={t('加载中')}>
                    <ProjectFiles task={task} onEvidence={task.freezeReason || task.status === 'done' ? undefined : n => setDelivery(String(n))} />
                  </Suspense>}
                </div>
              </details>}
              <details open={!!(task?.independentReview || delivery || task?.freezeReason || task?.leadId)} className="rounded-control border p-3">
                <summary className="cursor-pointer text-[13px] font-medium">{t('交付、审核与冻结')}</summary>
                <div className="mt-3 grid gap-3">
                  <div className="grid grid-cols-2 gap-3">
                    <div className="grid min-w-0 gap-1.5">
                      <Label className="text-[13px]">{t('风险等级')}</Label>
                      <Select value={risk || NONE} onValueChange={(v) => setRisk(v === NONE ? '' : v as Task['risk'])}>
                        <SelectTrigger className="w-full" aria-label={t('风险等级')}><SelectValue /></SelectTrigger>
                        <SelectContent position="popper">
                          <SelectItem value={NONE}>{t('不指定')}</SelectItem>
                          {(['low', 'medium', 'high'] as const).map((v) => <SelectItem key={v} value={v}>{t(RISK_LABEL[v])}</SelectItem>)}
                        </SelectContent>
                      </Select>
                    </div>
                    {personSelect(t('授权负责人'), lead, setLead, leadOptions)}
                  </div>
                  {task && <div className="grid gap-1.5">
                    <Label htmlFor="delivery" className="text-[13px]">{t('本群交付消息编号')}</Label>
                    <Input id="delivery" type="number" inputMode="numeric" min={1} step={1} required={!!task.deliverySeq} value={delivery} onChange={(e) => setDelivery(e.target.value)} />
                    {task.deliveredName && <span className="text-xs text-muted-foreground">{t('交付人 {name}', { name: task.deliveredName })}</span>}
                  </div>}
                  <label className="flex items-center gap-2 text-[13px]">
                    <Switch checked={review} disabled={mustReview || !!(task?.deliverySeq && task.independentReview)}
                      onCheckedChange={(v) => { setReview(v); if (v && status === 'done') setStatus('doing') }} />
                    {t('要求交付人以外的成员审核')}
                  </label>
                  {review && personSelect(t('独立审核人'), reviewer, setReviewer, options.filter((o) => o.id !== task?.deliveredBy))}
                  {task && <>
                    {!!task.deliverySeq && task.independentReview && task.status !== 'done' && task.deliveredBy !== meId &&
                      (!task.reviewerId || task.reviewerId === meId) && !task.freezeReason &&
                      <Button type="button" size="sm" variant="outline" disabled={busy || dirty} onClick={() => separateAction({ review: 'pass' })}>
                        {t('已核对交付 #{n}，审核通过', { n: task.deliverySeq })}
                      </Button>}
                    <div className="flex flex-wrap items-center gap-2 border-t pt-3">
                      {task.freezeReason ? <>
                        <p className="w-full text-[13px] break-words text-destructive">{t('已冻结 · {reason}', { reason: task.freezeReason })}</p>
                        <Button type="button" size="sm" disabled={busy || dirty} onClick={() => separateAction({ freezeReason: '' })}>{t('核对后解除冻结')}</Button>
                      </> : <>
                        <Input value={reason} maxLength={300} className="min-w-32 flex-1" onChange={(e) => setReason(e.target.value)} placeholder={t('冻结原因')} aria-label={t('冻结原因')} />
                        <Button type="button" size="sm" variant="outline" disabled={!reason.trim() || busy || dirty} onClick={() => separateAction({ freezeReason: reason.trim() })}>{t('冻结任务')}</Button>
                      </>}
                    </div>
                    <p className="text-xs text-muted-foreground">{dirty ? t('请先保存改动，再单独验收或更改冻结状态。') : t('范围版本 {n}。更换交付或调整冻结状态后需要重新审批。', { n: task.scopeVersion || 1 })}</p>
                  </>}
                </div>
              </details>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="task-note" className="text-[13px] font-medium text-body">
                  {t('备注')}<span className="ml-1 font-normal text-muted-foreground">{t('（可选）')}</span>
                </Label>
                <Textarea
                  id="task-note"
                  rows={4}
                  value={note}
                  maxLength={NOTE_MAX}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder={t('进展、卡在哪里、相关链接')}
                  className="max-h-60 min-h-0"
                />
              </div>
            </>}
          </div>
          <DialogFooter className="mx-0 mb-0 border-t border-border px-5 py-3">
            <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>
              {t('取消')}
            </Button>
            <Button type="submit" disabled={(!editingDeps && (!clean || (status==='blocked' && task?.status!=='blocked' && !blockedBy.trim()))) || busy || !depsReady}>
              {draft?.mode === 'edit' ? t('保存') : t('创建')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
