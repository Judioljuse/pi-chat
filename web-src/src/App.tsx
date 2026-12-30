import { localStore } from '@/lib/storage'
import { lazy, Suspense, useEffect, useState, type ComponentType } from 'react'
import { Bot, MessageCirclePlus, MessagesSquare, Plus } from 'lucide-react'
import { Sidebar } from '@/components/pichat/sidebar'
import { RestartBanner } from '@/components/pichat/restart-banner'
import { Empty } from '@/components/pichat/page'
import { Button } from '@/components/ui/button'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { api, setUnauthorizedHandler } from '@/lib/api'
import { probeSession, SESSION_HINT } from '@/lib/session'
import { setFaviconBadge } from '@/lib/desktop-notify'
import { closeEvents, connectEvents, eventsAlive } from '@/lib/events'
import { parseRoute, syncRoute, takeAfterLogin } from '@/lib/router'
import { resyncPush } from '@/lib/push'
import { applyLang, fail, getState, loadDecisions, loadGroups, loadServerVersion, loadUpdateFlag, notify, prefetchChat, resetState, setState, softSync, useStore } from '@/lib/store'
import { prefetchAfterLogin, resetPrefetch } from '@/lib/prefetch'
import type { Me } from '@/lib/types'
import { cn } from '@/lib/utils'
import { t } from '@/lib/t'
import { Login, Redeem } from '@/pages/Auth'
import { Chat } from '@/pages/Chat'

// Pages other than chat are split out. A lazy page suspends on its first render, and React holds a
// Suspense reveal back for about 300 ms; over a slow link the chunk download comes on top. So after
// login the chunks are fetched in the background, and a page whose module is already here renders
// directly instead of through lazy().
function page<P extends object>(load: () => Promise<ComponentType<P>>) {
  let loaded: ComponentType<P> | undefined
  const fetch = () => load().then((c) => (loaded = c))
  const Lazy = lazy(() => fetch().then((c) => ({ default: c })))
  const Page = (props: P) => {
    // Stick to one element type for this mount. Replacing Lazy with the resolved component
    // on an unread-count update would remount the page and discard open dialogs and drafts.
    const [C] = useState<ComponentType<P> | undefined>(() => loaded)
    return C ? <C {...props} /> : <Lazy {...props} />
  }
  Page.preload = () => (loaded ? Promise.resolve(loaded) : fetch())
  return Page
}

const Account = page(() => import('@/pages/Account').then((m) => m.Account))
const Admin = page(() => import('@/pages/Admin').then((m) => m.Admin))
const Agents = page(() => import('@/pages/Agents').then((m) => m.Agents))
const Tasks = page(() => import('@/pages/Tasks').then((m) => m.Tasks))
const Usage = page(() => import('@/pages/Usage').then((m) => m.Usage))
const Org = page(() => import('@/pages/Org').then((m) => m.Org))
const Decisions = page(() => import('@/pages/Decisions').then((m) => m.Decisions))
const GroupSettings = page(() => import('@/pages/GroupSettings').then((m) => m.GroupSettings))

function preloadPages() {
  const all: { preload: () => Promise<unknown> }[] = [Agents, Tasks, Decisions, GroupSettings, Org, Usage, Account, Admin]
  const go = async () => {
    for (const c of all) await c.preload().catch(() => {})
  }
  if ('requestIdleCallback' in window) requestIdleCallback(() => void go(), { timeout: 3000 })
  else setTimeout(() => void go(), 1500)
}

function Main() {
  const route = useStore((s) => s.route)
  switch (route.name) {
    case 'chat':
      return <Chat key={route.gid} gid={route.gid} />
    case 'settings':
      return <GroupSettings key={route.gid} gid={route.gid} />
    case 'agents':
      return <Agents />
    case 'admin':
      return <Admin />
    case 'me':
      return <Account />
    case 'tasks':
      return <Tasks />
    case 'decisions':
      return <Decisions />
    case 'usage':
      return <Usage />
    case 'org':
      return <Org />
    default:
      return (
        <Empty
          icon={<MessagesSquare />}
          title={t('欢迎回来')}
          actions={
            <>
              <Button onClick={() => setState((s) => ({ newGroupTick: s.newGroupTick + 1 }))}>
                <Plus />
                {t('新建群')}
              </Button>
              <Button variant="outline" onClick={() => setState((s) => ({ newDmTick: s.newDmTick + 1 }))}>
                <MessageCirclePlus />
                {t('发起私聊')}
              </Button>
              <Button variant="outline" asChild>
                <a href="#/agents">
                  <Bot />
                  {t('添加 agent')}
                </a>
              </Button>
            </>
          }
        >
          {t('从左侧选一个会话继续聊，')}<wbr />{t('或者建个新群，把你的 agent 拉进来。')}
        </Empty>
      )
  }
}

/** The static demo includes simulations and a historical release snapshot. */
function DemoBanner() {
  return (
    <div className="flex shrink-0 flex-wrap items-center justify-center gap-x-2 gap-y-0.5 bg-brand px-3 py-1.5 text-center text-[12.5px] text-white">
      <span>{t('Pi-Chat 演示版使用示例数据和预设回复，刷新后恢复原样。')}</span>
      <a className="font-medium underline" href="#/g/g_visualizeexample">{t('体验交互视图')}</a>
      <a className="font-medium underline" href="https://github.com/Judioljuse/pi-chat" target="_blank" rel="noreferrer">
        {t('部署你自己的 Pi-Chat')}
      </a>
    </div>
  )
}

function Shell() {
  const atHome = useStore((s) => s.route.name === 'home')
  return (
    <div className="flex h-dvh min-h-0 flex-col bg-background">
      {__PICHAT_DEMO__ && <DemoBanner />}
      <div className="flex min-h-0 flex-1">
      {/* Below 900px the sidebar is the home screen and every other route is full screen. */}
      <div
        className={cn(
          'min-h-0 w-full min-[900px]:flex min-[900px]:w-[280px] min-[900px]:shrink-0 min-[900px]:border-r min-[900px]:border-sidebar-border',
          atHome ? 'flex' : 'hidden',
        )}
      >
        <Sidebar />
      </div>
      <main
        className={cn(
          'min-h-0 min-w-0 flex-1 flex-col bg-card min-[900px]:my-2 min-[900px]:mr-2 min-[900px]:rounded-card min-[900px]:shadow-card',
          atHome ? 'hidden min-[900px]:flex' : 'flex',
        )}
      >
        <Suspense fallback={null}>
          <Main />
        </Suspense>
      </main>
      </div>
    </div>
  )
}

function login(me: Me) {
  if (getState().me && getState().me?.id !== me.id) {
    resetState()
    resetPrefetch()
  }
  setState({ me })
  applyLang()
  connectEvents()
  // Start the current conversation before noncritical requests take the connection
  // slots. openChat joins the same in-flight load when Chat mounts.
  const route = parseRoute()
  if (route.name === 'chat' && /^g_[\w-]+$/.test(route.gid)) prefetchChat(route.gid).catch(() => {})
  loadGroups().then(prefetchAfterLogin, fail)
  loadDecisions()
  resyncPush()
  loadServerVersion().catch(() => {})
  loadUpdateFlag()
  preloadPages()
}

export default function App() {
  const [boot, setBoot] = useState(true)
  const route = useStore((s) => s.route)
  const me = useStore((s) => s.me)
  const unread = useStore((s) => s.groups.reduce((n, g) => n + (g.unread || 0), 0))
  // mentionsMe includes @me, replies to me and DMs (server counts reasons mention/dm/reply).
  const hot = useStore((s) => s.groups.some((g) => g.mentionsMe > 0 || (g.kind === 'dm' && g.unread > 0)))

  useEffect(() => {
    const onLogin = async (e: Event) => {
      let user = (e as CustomEvent<Me>).detail
      // Joining a group while signed in also emits this event. Only a login needs a new marker.
      if (getState().me?.id !== user.id || !localStore.getItem(SESSION_HINT)) {
        localStore.setItem(SESSION_HINT, `${Date.now()}-${Math.random()}`)
      }
      const marker = localStore.getItem(SESSION_HINT)
      try {
        user = await api<Me>('GET', '/me')
      } catch {
        /* use login payload */
      }
      if (!active || !marker || marker !== localStore.getItem(SESSION_HINT)) return
      login(user)
      if (parseRoute().name === 'login') location.hash = takeAfterLogin()
      else syncRoute()
    }
    const clearAccount = () => {
      closeEvents()
      resetState()
      resetPrefetch()
    }
    const onLogout = () => {
      localStore.removeItem(SESSION_HINT)
      clearAccount()
      location.hash = '#/login'
    }
    const onStorage = (e: StorageEvent) => {
      if (__PICHAT_DEMO__ || !getState().me || (e.key !== SESSION_HINT && e.key !== null)) return
      // The cookie is shared. Drop the old account's stream and component state
      // before making requests under another tab's credentials.
      clearAccount()
      location.reload()
    }
    setUnauthorizedHandler(() => {
      localStore.removeItem(SESSION_HINT)
      if (getState().me) {
        notify(t('登录已过期，请重新登录'))
        onLogout()
      }
    })
    const onVisible = async () => {
      const id = getState().me?.id
      if (document.visibilityState !== 'visible' || !id) return
      // Without storage events another tab may have switched the shared cookie.
      if (!__PICHAT_DEMO__ && (localStore.blocked || !localStore.getItem(SESSION_HINT))) {
        const current = await api<Me>('GET', '/me').catch(() => null)
        if (!active || !current || getState().me?.id !== id) return
        if (current.id !== id) {
          clearAccount()
          location.reload()
          return
        }
      }
      if (!eventsAlive()) connectEvents()
      softSync()
    }

    window.addEventListener('hashchange', syncRoute)
    window.addEventListener('pichat:login', onLogin)
    window.addEventListener('pichat:logout', onLogout)
    window.addEventListener('storage', onStorage)
    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('online', onVisible)

    // The static demo is always "logged in" as its made-up user.
    if (__PICHAT_DEMO__) localStore.setItem(SESSION_HINT, '1')
    let active = true
    const probe = probeSession().then((m) => {
      if (active && m?.kind === 'human') login(m)
    })
    // Before login: the instance default language, unless this device already picked one.
    if (!localStore.getItem(SESSION_HINT)) loadServerVersion().catch(() => {})
    probe
      .catch(() => {})
      .finally(() => {
        if (!active) return
        setBoot(false)
        syncRoute()
      })

    return () => {
      active = false
      window.removeEventListener('hashchange', syncRoute)
      window.removeEventListener('pichat:login', onLogin)
      window.removeEventListener('pichat:logout', onLogout)
      window.removeEventListener('storage', onStorage)
      document.removeEventListener('visibilitychange', onVisible)
      window.removeEventListener('online', onVisible)
    }
  }, [])

  useEffect(() => {
    document.title = unread ? `(${unread > 99 ? '99+' : unread}) pichat` : 'pichat'
  }, [unread])

  useEffect(() => setFaviconBadge(!!me && hot), [me, hot])

  let body
  if (boot) body = <Empty className="h-dvh">{t('加载中…')}</Empty>
  else if (route.name === 'login') body = <Login />
  else if (route.name === 'redeem') body = <Redeem code={route.code} />
  else if (!me) body = <Empty className="h-dvh">{t('加载中…')}</Empty>
  else body = <Shell />

  return (
    <TooltipProvider delayDuration={300}>
      {body}
      <RestartBanner />
      <Toaster position="top-center" />
    </TooltipProvider>
  )
}
