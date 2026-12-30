// Shared by the early cookie probe and the API client. Keep this module
// independent of translations so probing can start before the UI downloads.
export let sessionGeneration = 0
export let onUnauthorized = () => {}

export function setUnauthorizedHandler(handler: () => void) {
  onUnauthorized = handler
}

export function advanceSession() {
  sessionGeneration++
}

export function checkSession(generation: number) {
  if (generation !== sessionGeneration) throw new DOMException('Session changed', 'AbortError')
}
