import path from 'node:path'
import { readFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import { build as bundle } from 'rolldown'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const backend = 'http://127.0.0.1:18090'

// v1.5.0: VITE_DEMO=1 builds the static GitHub Pages demo (no server; see src/lib/demo.ts). The flag is a
// literal at build time, so a normal build drops the demo code and its data entirely.
const demo = process.env.VITE_DEMO === '1'

export default defineConfig({
  base: demo ? './' : '/static/',
  define: { __PICHAT_DEMO__: JSON.stringify(demo) },
  plugins: [
    react(),
    tailwindcss(),
    {
      // The chat application imports *text*. Only the inner opaque frame
      // parses the agent's JSX, owns the component library and runs the code.
      name: 'visual-ui-sandbox',
      resolveId(id) {
        if (id === 'virtual:pichat-ui') return '\0pichat-ui'
      },
      async load(id) {
        if (id !== '\0pichat-ui') return
        const { output } = await bundle({
          input: path.resolve(import.meta.dirname, 'src/components/chat/visual/ui/index.js'),
          write: false, platform: 'browser',
          transform: { jsx: { runtime: 'automatic', importSource: 'preact' } },
          output: { format: 'iife', minify: true },
        })
        const [entry] = output
        if (output.length !== 1 || entry.type !== 'chunk' || entry.imports.length) this.error('Expected a self-contained UI sandbox')
        for (const file of entry.moduleIds) this.addWatchFile(file)
        return 'export default ' + JSON.stringify(entry.code)
      },
    },
    {
      name: 'visualization-licenses',
      // The sandbox loads pinned UMD files as plain text. Include their
      // notices in the embedded app and in the static demo, even offline.
      generateBundle() {
        const read = (pkg: string, file: string) =>
          readFileSync(path.join(import.meta.dirname, 'node_modules', pkg, file), 'utf8').trim()
        const modules = Object.keys(JSON.parse(read('d3', 'package.json')).dependencies)
        const notices = new Map<string, string[]>()
        for (const pkg of ['@observablehq/plot', 'd3', ...modules.sort(), 'internmap', 'delaunator',
          'robust-predicates', 'interval-tree-1d', 'binary-search-bounds', 'isoformat', 'lucide',
          'preact', 'sucrase', 'ts-interface-checker', 'lines-and-columns', '@jridgewell/gen-mapping',
          '@jridgewell/sourcemap-codec', '@jridgewell/trace-mapping', '@jridgewell/resolve-uri']) {
          const license = read(pkg, 'LICENSE')
          notices.set(license, [...(notices.get(license) ?? []), pkg])
        }
        const source = [...notices].map(([license, packages]) => packages.join(', ') + '\n\n' + license + '\n').join('\n---\n\n')
        this.emitFile({ type: 'asset', fileName: 'visualize-licenses.txt', source })
      },
    },
    !demo && {
      name: 'early-session',
      apply: 'build',
      // Execute the same module App imports, not a second copy of its state.
      // Drop Vite's duplicate modulepreload for the async session entry.
      transformIndexHtml(html, { bundle }) {
        for (const chunk of Object.values(bundle ?? {})) {
          if (chunk.type === 'chunk' && chunk.isEntry && chunk.name === 'session') {
            const href = `/static/${chunk.fileName}`
            const cleaned = html.replace(new RegExp(`\\s*<link rel="modulepreload"[^>]*href="${href.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}"[^>]*>`, 'g'), '')
            return {
              html: cleaned,
              tags: [{ tag: 'script', attrs: { type: 'module', async: true, src: href }, injectTo: 'head' }],
            }
          }
        }
      },
    },
  ],
  resolve: {
    alias: { '@': path.resolve(import.meta.dirname, './src') },
  },
  build: {
    outDir: demo ? '../dist-demo' : '../web/dist',
    // Keep the stable React runtime cacheable when chat or a Swarm view changes.
    rolldownOptions: {
      input: demo ? undefined : { index: 'index.html', session: 'src/lib/session.ts' },
      output: { codeSplitting: { groups: [
        { name: 'react-runtime', test: /[\\/]node_modules[\\/](react|react-dom|scheduler)[\\/]/ },
        { name: 'motion-runtime', test: /[\\/]node_modules[\\/](motion|framer-motion|motion-dom|motion-utils)[\\/]/ },
      ] } },
    },
    emptyOutDir: true,
    chunkSizeWarningLimit: 800,
  },
  server: {
    proxy: {
      '/api': { target: backend, changeOrigin: false },
      '/skill.md': backend,
      '/pichat-listen.mjs': backend,
    },
  },
})
