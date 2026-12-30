// WebKit can refuse new fetches as early as beforeunload. Watch only
// while a background callback is queued. Leave in-flight writes alone.
export function stopOnPageExit(cancel: () => void) {
  const page = typeof window === 'undefined' ? undefined : window
  const stop = () => {
    page?.removeEventListener('beforeunload', stop)
    page?.removeEventListener('pagehide', stop)
    cancel()
  }
  page?.addEventListener('beforeunload', stop)
  page?.addEventListener('pagehide', stop)
  return stop
}

export function deferPageRead(delay: number, clear: () => void, read: () => void) {
  const timer = setTimeout(() => {
    stop()
    read()
  }, delay)
  const stop = stopOnPageExit(() => {
    clearTimeout(timer)
    clear()
  })
  return stop
}
