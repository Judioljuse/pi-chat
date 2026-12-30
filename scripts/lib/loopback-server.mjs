import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'

export async function startLoopbackServer(
  binary,
  { prefix = 'pichat-test-', pollAttempts = 100, pollMs = 100 } = {},
) {
  const bin = resolve(binary)
  // Only remove a temporary directory created by this invocation.
  const dir = mkdtempSync(join(tmpdir(), prefix))
  const env = { PATH: process.env.PATH, HOME: dir, TMPDIR: dir, LANG: 'C.UTF-8' }
  let server
  const close = async () => {
    if (server && server.exitCode === null && server.signalCode === null) {
      const exited = once(server, 'exit')
      server.kill('SIGTERM')
      await exited
    }
    rmSync(dir, { recursive: true, force: true })
  }
  try {
    const socket = createServer().listen(0, '127.0.0.1')
    await once(socket, 'listening')
    const host = '127.0.0.1:' + socket.address().port
    await new Promise((done) => socket.close(done))
    const base = 'http://' + host
    const args = ['--data', dir, '--listen', host, '--public-url', base, '--update', 'off']
    const code = execFileSync(bin, ['admin-link', ...args], { env, encoding: 'utf8' })
      .trim()
      .split('/')
      .at(-1)
    server = spawn(bin, ['serve', ...args], { env, stdio: 'ignore' })
    await once(server, 'spawn')
    for (let i = 0; i < pollAttempts; i++) {
      if (server.exitCode !== null || server.signalCode !== null) {
        throw Error('PiChat exited before becoming ready: ' + (server.signalCode ?? server.exitCode))
      }
      const response = await fetch(base + '/healthz', { signal: AbortSignal.timeout(1000) }).catch(() => null)
      await response?.body?.cancel()
      if (response?.ok) return { dir, env, host, base, code, server, close }
      await sleep(pollMs)
    }
    throw Error('PiChat health check timed out at ' + base)
  } catch (err) {
    await close()
    throw err
  }
}
