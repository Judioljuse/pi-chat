// v1.4.0 interface language. Text is written in Chinese in the code and wrapped in t(): the
// Chinese string is the key, and the English versions live in src/locales/en/*.ts. The app
// remounts when the language changes (see main.tsx), so plain t() calls in render stay current.
import { localStore } from './storage.ts'

export type Lang = 'zh' | 'en'

const STORE_KEY = 'pichat:lang'

let current: Lang = initialLang()
const subs = new Set<() => void>()
let enDict: Record<string, string> = {}
let enReady = false
let enLoading: Promise<void> | undefined

function loadEn() {
  if (enLoading) return enLoading
  enLoading = import('../locales/en/index.ts')
    .then((m) => {
      enDict = m.en
      enReady = true
      subs.forEach((f) => f())
    })
    .catch(() => {
      enLoading = undefined
    })
  return enLoading
}

export const langKey = () => (current === 'en' && !enReady ? 'en:loading' : current)

export function ensureLang(l: Lang): Promise<void> {
  return l === 'en' ? loadEn() : Promise.resolve()
}

if (current === 'en') void loadEn()

function initialLang(): Lang {
  const v = localStore.getItem(STORE_KEY)
  if (v === 'zh' || v === 'en') return v
  return 'zh'
}

export const normLang = (v: unknown): Lang | '' => {
  const s = String(v ?? '').toLowerCase()
  return s === 'zh' || s.startsWith('zh-') ? 'zh' : s === 'en' || s.startsWith('en-') ? 'en' : ''
}

export const getLang = () => current

/** Whether this device has a remembered language (set on the login page or by a past session). */
export function langPicked() {
  return !!localStore.getItem(STORE_KEY)
}

/** Switches the interface language; remembered on this device for the next page load. */
export function setLang(l: Lang) {
  localStore.setItem(STORE_KEY, l)
  if (l === 'en') void loadEn()
  if (l === current) return
  current = l
  document.documentElement.lang = l === 'en' ? 'en' : 'zh-CN'
  subs.forEach((f) => f())
}

export const subscribeLang = (f: () => void) => {
  subs.add(f)
  return () => {
    subs.delete(f)
  }
}

/**
 * The text in the current language. `{name}` placeholders take `values`. Without an English
 * version the Chinese text is shown (the coverage test lists missing ones).
 */
export function t(zh: string, values?: Record<string, string | number>): string {
  return format(current === 'en' ? (enDict[zh] ?? bare(zh)) : bare(zh), values)
}

/**
 * A key may end in '#context' when the same Chinese needs different English
 * ('管理#agent' → 'Manage', while '管理' is 'Admin'); the context is not shown in Chinese.
 */
const bare = (zh: string) => {
  const i = zh.indexOf('#')
  return i > 0 && /^#[a-z-]+$/.test(zh.slice(i)) ? zh.slice(0, i) : zh
}

function format(s: string, values?: Record<string, string | number>) {
  if (!values) return s
  return s.replace(/\{(\w+)\}/g, (m, k: string) => (values[k] === undefined ? m : String(values[k])))
}

/** BCP 47 locale for Intl and localeCompare. */
export const locale = () => (current === 'en' ? 'en-US' : 'zh-CN')

/**
 * Marks a Chinese text as a translation key without translating it yet, for tables built at
 * module level (which run before the language is known): store tk('…') there and show it with
 * t(value) at render time.
 */
export const tk = (zh: string) => zh

/**
 * t() for a count: the English version may hold "singular|plural" (e.g. '{n} message|{n} messages');
 * the singular is used when n is 1. `n` is passed to the text as {n}.
 */
export function tp(zh: string, n: number, values?: Record<string, string | number>): string {
  const s = current === 'en' ? (enDict[zh] ?? bare(zh)) : bare(zh)
  const forms = s.split('|')
  return format(forms.length === 2 ? forms[n === 1 ? 0 : 1] : s, { n, ...values })
}
