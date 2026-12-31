import { lazy, Suspense, useEffect, useMemo, useState } from 'react'
import { ChevronLeft, Ellipsis, LoaderCircle } from 'lucide-react'
import { TaskTidy } from '@/components/tasks/task-tidy'
import { TaskTrash, useClearTask } from '@/components/tasks/task-clear'
import { Empty, Page } from '@/components/pichat/page'
import { canDeleteTask } from '@/components/tasks/task-panel'
import { TaskDialog, type TaskDraft } from '@/components/tasks/task-dialog'
import { TaskRow, type TaskRenderer } from '@/components/tasks/task-row'
import { TimelineView } from '@/components/timeline/timeline-view'
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } from '@/components/motion/dropdown-menu'
import { GoalBrowser, initialFilters } from '@/components/tasks/goal-browser'
import { useWork } from '@/components/tasks/use-work'
import { goalPath } from '@/lib/work-goals'
import { navigate } from '@/lib/router'
import { loadInfo, setState, useStore } from '@/lib/store'
import type { Task } from '@/lib/tasks'
import { t } from '@/lib/t'

const ProjectFiles = lazy(() => import('@/components/tasks/project-files').then((m) => ({ default: m.ProjectFiles })))
const SwarmView = lazy(() => import('@/components/swarm/swarm-view').then((m) => ({ default: m.SwarmView })))
const LinesView = lazy(() => import('@/components/workstream/lines-view').then((m) => ({ default: m.LinesView })))

export function Tasks() {
  const meId = useStore((s) => s.me?.id ?? '')
  const info = useStore((s) => s.info)
  const membership = useStore((s) =>
    s.groupsLoaded
      ? s.groups
          .map((g) => g.id)
          .sort()
          .join(',')
      : null,
  )
  const route = useStore((s) => s.route)
  const { goal, swarm, tool } = route.name === 'tasks' ? route : {}
  const advanced = !__PICHAT_DEMO__ && swarm !== undefined ? 'swarm' : tool
  const [trash, setTrash] = useState(false)
  const [list, setList] = useState(false)
  const [filters, setFilters] = useState(initialFilters)
  const { snapshot, goals, error, reload } = useWork(advanced ? '' : '/work-overview')
  const tasks = snapshot?.tasks
  const phases = useMemo(() => new Map(goals.flatMap((g) => g.parts.map((p) => [p.key, p.phase] as const))), [goals])
  const [draft, setDraft] = useState<TaskDraft | null>(null)
  const { remove, dialog } = useClearTask()
  const ensureInfo = (t: Task) => {
    if (!info[t.groupId]) loadInfo(t.groupId).catch(() => {})
  }
  const toGroup = (t: Task) => navigate(`#/g/${encodeURIComponent(t.groupId)}?tasks`)
  const jumpTo = (gid: string, seq: number) => {
    setState({ focus: { gid, seq } })
    navigate(`#/g/${encodeURIComponent(gid)}`)
  }
  const jump = (t: Task) => {
    if (t.sourceSeq) jumpTo(t.groupId, t.sourceSeq)
  }
  const edit = (t: Task, block?: boolean) => {
    ensureInfo(t)
    setDraft({ mode: 'edit', task: t, block })
  }
  const draftGid = draft?.mode === 'edit' ? draft.task.groupId : draft?.gid
  useEffect(() => {
    if (draftGid && membership !== null && !membership.split(',').includes(draftGid)) setDraft(null)
  }, [draftGid, membership])
  const row: TaskRenderer = (t, header) => {
    const g = info[t.groupId]
    return (
      <TaskRow
        key={t.id}
        task={t}
        meId={meId}
        members={g?.members}
        canDelete={canDeleteTask(t, meId, g?.myRole)}
        showGroup
        phase={phases.get(t.id)}
        header={header}
        onJump={jump}
        onEdit={edit}
        onDelete={remove}
        onGroup={toGroup}
        onMenu={ensureInfo}
      />
    )
  }

  const tools = { timeline: t('时间线'), lines: t('主线分析'), files: t('项目文件'), swarm: t('协作管理') }
  const actions = (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger>
          <button
            type="button"
            className="grid size-9 place-items-center rounded-control hover:bg-accent"
            aria-label={t('更多任务视图')}
          >
            <Ellipsis className="size-5" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {Object.entries(tools)
            .filter(([key]) => !__PICHAT_DEMO__ || key === 'timeline' || key === 'lines')
            .map(([key, label]) => (
              <DropdownMenuItem key={key} onSelect={() => navigate('#/tasks/' + key)}>
                {label}
              </DropdownMenuItem>
            ))}
          {!__PICHAT_DEMO__ && <DropdownMenuItem onSelect={() => setTrash(true)}>{t('任务回收站')}</DropdownMenuItem>}
        </DropdownMenuContent>
      </DropdownMenu>
      {trash && <TaskTrash key={meId + membership} close={() => setTrash(false)} />}
    </>
  )
  const spinner = (
    <LoaderCircle className="mx-auto my-8 size-5 animate-spin self-center text-muted-foreground" aria-label={t('加载中')} />
  )
  if (advanced) {
    const back = swarm ? goalPath(swarm) : '#/tasks'
    return (
      <Page
        title={tools[advanced]}
        back={back}
        actions={actions}
        className={advanced === 'swarm' ? 'max-w-[1080px] gap-3 py-3' : 'gap-3'}
      >
        <a
          className="hidden w-fit items-center gap-1 text-[13px] font-medium text-brand hover:underline min-[900px]:inline-flex"
          href={back}
        >
          <ChevronLeft className="size-4" />
          {t('返回任务')}
        </a>
        <Suspense fallback={spinner}>
          {membership === null ? (
            spinner
          ) : advanced === 'swarm' ? (
            <SwarmView key={meId + membership} runId={swarm || ''} onJump={jumpTo} />
          ) : advanced === 'files' ? (
            <ProjectFiles key={meId + membership} jump={jumpTo} />
          ) : advanced === 'timeline' ? (
            <TimelineView key={meId + membership} />
          ) : (
            <LinesView key={meId + membership} onJump={jumpTo} />
          )}
        </Suspense>
      </Page>
    )
  }
  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-4">
        <a
          href={goal ? '#/tasks' : '#/'}
          aria-label={t('返回')}
          className="-ml-1.5 grid size-7 place-items-center rounded-md text-muted-foreground hover:bg-accent min-[900px]:hidden"
        >
          <ChevronLeft className="size-4" />
        </a>
        <h1 className="min-w-0 flex-1 truncate text-[15px] font-medium">{t('任务')}</h1>
        {!__PICHAT_DEMO__ && membership !== null && <TaskTidy key={meId + membership} openTrash={() => setTrash(true)} />}
        {actions}
      </header>
      {error && (
        <div role="status" className="px-4 py-2 text-[13px] text-muted-foreground">
          {snapshot ? t('暂时无法核对，显示上次的任务记录。') : error}{' '}
          <button className="text-brand" onClick={reload}>
            {t('重试')}
          </button>
        </div>
      )}
      {snapshot?.clipped && (
        <p className="px-4 py-2 text-xs text-muted-foreground">{t('记录较多，部分较早的任务或协作未列出。')}</p>
      )}
      {snapshot ? (
        <GoalBrowser
          goals={goals}
          workstreams={snapshot?.workstreams ?? []}
          jobs={snapshot?.jobs ?? []}
          working={snapshot?.working ?? []}
          allTasks={tasks ?? []}
          onReload={reload}
          onJump={jumpTo}
          selected={goal}
          list={list}
          onList={setList}
          render={row}
          filters={filters}
          setFilters={setFilters}
        />
      ) : error ? (
        <Empty>{t('无法载入任务')}</Empty>
      ) : (
        spinner
      )}
      <TaskDialog
        draft={draft}
        onClose={() => setDraft(null)}
        members={draftGid ? info[draftGid]?.members : undefined}
        tasks={draftGid ? tasks?.filter((x) => x.groupId === draftGid) : undefined}
        meId={meId}
      />
      {dialog}
    </div>
  )
}
