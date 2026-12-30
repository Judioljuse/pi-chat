import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'

export function createLoopbackEnv(prefix) {
  const dir = mkdtempSync(join(tmpdir(), prefix))
  const env = { PATH: process.env.PATH, HOME: dir, TMPDIR: dir, LANG: 'C.UTF-8' }
  return { dir, env }
}

export async function startLoopbackServer(
  binary,
  { prefix = 'pichat-test-', dir, env, pollAttempts = 100, pollMs = 100 } = {},
) {
  const baseEnv = !dir || !env ? createLoopbackEnv(prefix) : { dir, env }
  const dataDir = dir || baseEnv.dir
  const procEnv = env || baseEnv.env
  const bin = resolve(binary)
  let server
  const close = async () => {
    if (server && server.exitCode === null && server.signalCode === null) {
      const exited = once(server, 'exit')
      server.kill('SIGTERM')
      await exited
    }
    rmSync(dataDir, { recursive: true, force: true })
  }
  try {
    const socket = createServer().listen(0, '127.0.0.1')
    await once(socket, 'listening')
    const host = '127.0.0.1:' + socket.address().port
    await new Promise((done) => socket.close(done))
    const base = 'http://' + host
    const args = ['--data', dataDir, '--listen', host, '--public-url', base, '--update', 'off']
    const code = execFileSync(bin, ['admin-link', ...args], { env: procEnv, encoding: 'utf8' })
      .trim()
      .split('/')
      .at(-1)
    server = spawn(bin, ['serve', ...args], { env: procEnv, stdio: 'ignore' })
    for (let i = 0; i < pollAttempts; i++) {
      if (await fetch(base + '/healthz').then((r) => r.ok, () => false)) break
      await sleep(pollMs)
    }
    return { dir: dataDir, env: procEnv, host, base, code, server, close }
  } catch (err) {
    await close()
    throw err
  }
}
