import { useEffect, useState } from 'react'
import { Download, LoaderCircle } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { fileUrl } from '@/lib/api'
import { fmtSize } from '@/lib/format'
import { MarkdownText } from '@/lib/markdown'
import type { FileRef } from '@/lib/types'
import { t, tp } from '@/lib/t'

/** Extensions shown as text even when the server stored a generic type (v0.9.7). */
const TEXT_EXT = /\.(md|markdown|txt|log|json|jsonl|csv|tsv|ya?ml|toml|ini|cfg|conf|py|js|mjs|ts|tsx|go|rs|java|sql|sh|patch|diff|html?|css|xml)$/i
const IMG_EXT = /\.(png|jpe?g|webp|gif|svg)$/i
const HTML_EXT = /\.html?$/i
const MAX_BYTES = 2 << 20
const MAX_SHOW = 400_000
const MAX_ROWS = 500

const isImage = (f: FileRef) => /^image\//.test(f.mime) || IMG_EXT.test(f.name)
const isHtml = (f: FileRef) => HTML_EXT.test(f.name) || /text\/html/.test(f.mime)

/** Whether the page can show this attachment itself instead of downloading it. */
export function canPreview(f: FileRef) {
  if (isImage(f)) return f.size <= 20 << 20
  return f.size <= MAX_BYTES && (/^text\//.test(f.mime) || /json|xml|yaml|csv/.test(f.mime) || TEXT_EXT.test(f.name))
}

const ext = (name: string) => name.toLowerCase().match(/\.([a-z0-9]+)$/)?.[1] ?? ''

// RFC 4180-ish: quoted fields with "" escapes, commas or tabs.
function parseTable(text: string, sep: string): string[][] {
  const rows: string[][] = []
  let row: string[] = [], cell = '', q = false
  for (let i = 0; i < text.length && rows.length < MAX_ROWS; i++) {
    const c = text[i]
    if (q) {
      if (c === '"' && text[i + 1] === '"') (cell += '"'), i++
      else if (c === '"') q = false
      else cell += c
    } else if (c === '"' && cell === '') q = true
    else if (c === sep) row.push(cell), (cell = '')
    else if (c === '\n') row.push(cell.replace(/\r$/, '')), rows.push(row), (row = []), (cell = '')
    else cell += c
  }
  if (cell || row.length) row.push(cell), rows.push(row)
  return rows
}

function Body({ f, text }: { f: FileRef; text: string }) {
  const e = ext(f.name)
  if (e === 'md' || e === 'markdown') return <MarkdownText text={text} className="md-file text-[14px]" />
  if (e === 'json') {
    try {
      text = JSON.stringify(JSON.parse(text), null, 2)
    } catch {}
  }
  if (e === 'csv' || e === 'tsv') {
    const rows = parseTable(text, e === 'tsv' ? '\t' : ',')
    return (
      <div className="overflow-auto">
        <table className="border-collapse text-[12.5px] tabular-nums">
          <tbody>
            {rows.map((r, i) => (
              <tr key={i} className={i === 0 ? 'bg-accent font-medium' : 'odd:bg-accent/30'}>
                {r.map((c, j) => (
                  <td key={j} className="border border-border px-2 py-1 whitespace-nowrap">
                    {c}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
        {rows.length >= MAX_ROWS && <p className="mt-2 text-[12px] text-muted-foreground">{tp('只显示了前 {n} 行，完整内容请下载。', MAX_ROWS)}</p>}
      </div>
    )
  }
  return <pre className="overflow-auto font-mono text-[12.5px] leading-5 whitespace-pre-wrap break-words text-body">{text}</pre>
}

/** v0.9.7 / v1.23.0: read text, CSV, Markdown, interactive HTML (sandboxed), or images in the page. */
export function FilePreview({ f, open, onOpenChange }: { f: FileRef; open: boolean; onOpenChange: (v: boolean) => void }) {
  const [text, setText] = useState<string | null>(null)
  const [err, setErr] = useState('')
  const [raw, setRaw] = useState(false)
  const img = isImage(f)
  const html = isHtml(f)
  useEffect(() => {
    setText(null)
    setErr('')
    setRaw(false)
  }, [f.id])
  useEffect(() => {
    if (!open || img || text !== null) return
    const ac = new AbortController()
    fetch(fileUrl(f.id), { credentials: 'same-origin', signal: ac.signal })
      .then((r) => (r.ok ? r.text() : Promise.reject(new Error(`HTTP ${r.status}`))))
      .then((s) => setText(s.length > MAX_SHOW ? s.slice(0, MAX_SHOW) + '\n\n…' + t('（文件太长，只显示了前面一部分，完整内容请下载）') : s))
      .catch((e) => {
        if (!ac.signal.aborted) setErr(t('读取失败：{error}', { error: e.message }))
      })
    return () => ac.abort()
  }, [open, f.id, img, text])
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90dvh] w-[calc(100vw-1.5rem)] flex-col gap-3 sm:max-w-4xl">
        <DialogHeader className="pr-8">
          <DialogTitle className="truncate text-[15px]">{f.name}</DialogTitle>
          <DialogDescription className="flex flex-wrap items-center gap-2 text-[12px]">
            <span className="tabular-nums">{fmtSize(f.size)}</span>
            {html && (
              <Button type="button" size="xs" variant="outline" onClick={() => setRaw((v) => !v)}>
                {raw ? t('渲染预览') : t('查看源码')}
              </Button>
            )}
            <Button asChild size="xs" variant="outline">
              <a href={fileUrl(f.id)} download={f.name}>
                <Download />
                {t('下载')}
              </a>
            </Button>
          </DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-auto rounded-control border border-border bg-background p-3">
          {img ? (
            <div className="flex items-center justify-center">
              <img src={fileUrl(f.id)} alt={f.name} className="max-h-[68dvh] max-w-full rounded-control object-contain" />
            </div>
          ) : err ? (
            <p className="text-[13px] text-destructive">{err}</p>
          ) : text === null ? (
            <LoaderCircle className="size-4 animate-spin text-muted-foreground" />
          ) : html && !raw ? (
            <iframe
              sandbox="allow-scripts"
              srcDoc={text}
              title={f.name}
              className="h-[64dvh] w-full rounded-control border border-border bg-white"
            />
          ) : (
            <Body f={f} text={text} />
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}

