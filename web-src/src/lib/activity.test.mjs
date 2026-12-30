// Run: node --test src/lib/activity.test.mjs
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { activityText } from './activity.ts'
import { ensureLang, langKey, setLang } from './t.ts'

test('langKey transitions from en:loading to en once the lazy dict finishes', async () => {
  globalThis.document ??= { documentElement: {} }
  setLang('en')
  assert.equal(langKey(), 'en:loading')
  await ensureLang('en')
  assert.equal(langKey(), 'en')
  setLang('zh')
  assert.equal(langKey(), 'zh')
})

test('activity line follows the interface language', async () => {
  globalThis.document ??= { documentElement: {} }
  setLang('en')
  await ensureLang('en')
  assert.equal(activityText("运行：ps -eo pid,etime,rss,cmd --sort=-rss | grep -E 'lightgbm|lgb"), "Running: ps -eo pid,etime,rss,cmd --sort=-rss | grep -E 'lightgbm|lgb")
  assert.equal(activityText('改 main.go'), 'Editing main.go')
  assert.equal(activityText('改 文件'), 'Editing a file')
  assert.equal(activityText('搜索网页 pichat'), 'Searching the web: pichat')
  assert.equal(activityText('搜索 TODO'), 'Searching: TODO')
  assert.equal(activityText('在终端里处理'), 'Working in the terminal')
  assert.equal(activityText('something new'), 'something new')
  assert.equal(activityText(null), '')
  setLang('zh')
  assert.equal(activityText('运行：make build'), '运行：make build')
  assert.equal(activityText('改 文件'), '改文件')
})

test('a context-suffixed key keeps its Chinese text', async () => {
  setLang('zh')
  assert.equal(activityText('请人决定'), '请人决定')
  setLang('en')
  await ensureLang('en')
  assert.equal(activityText('请人决定'), 'Asking for a decision')
  setLang('zh')
})
