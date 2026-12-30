import { StrictMode, useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { LocaleProvider } from '@/lib/i18n'
import { beuiZh } from '@/lib/beui-zh'
import { ensureLang, getLang, langKey, subscribeLang } from '@/lib/t'
import App from './App'
import './index.css'

// Changing the language (or finishing lazy English load) remounts the app via key,
// so every t() call renders again. beUI components default to English and take Chinese from beuiZh.
function Root() {
  const key = useSyncExternalStore(subscribeLang, langKey)
  const lang = getLang()
  return (
    <LocaleProvider key={key} locale={lang === 'en' ? 'en-US' : 'zh-CN'} messages={lang === 'en' ? undefined : beuiZh}>
      <App />
    </LocaleProvider>
  )
}

document.documentElement.lang = getLang() === 'en' ? 'en' : 'zh-CN'

void ensureLang(getLang()).finally(() => {
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <Root />
    </StrictMode>,
  )
})
