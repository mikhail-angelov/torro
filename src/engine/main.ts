import { Database } from 'bun:sqlite'
import { chmodSync, mkdirSync, rmSync } from 'node:fs'
import { createServer, type Socket } from 'node:net'
import { join } from 'node:path'
import { message, type Command, type Commands } from '../shared/types'
import { cli, socketPath } from './cli'
import { Session } from './session'

declare const TORRO_LOCAL_TEST_NETWORK: boolean

type Request = { [K in Command]: { command: K; input: Commands[K]['input'] } }[Command]

function ownSession(directory: string) {
  mkdirSync(directory, { recursive: true, mode: 0o700 })
  const file = join(directory, 'desktop-lock.sqlite')
  const lock = new Database(file)
  try {
    lock.exec('BEGIN EXCLUSIVE')
    chmodSync(file, 0o600)
    return lock
  } catch (error) {
    lock.close()
    if ((error as NodeJS.ErrnoException).code === 'SQLITE_BUSY') {
      throw new Error('Torro is already running.')
    }
    throw error
  }
}

async function engine(directory: string) {
  const lock = ownSession(directory)
  const path = socketPath(directory)
  const sockets = new Set<Socket>()
  let session: Session | undefined
  let closing = false
  let finish!: () => void
  const stop = new Promise<void>(resolve => { finish = resolve })
  let queue: Promise<unknown> = Promise.resolve()

  async function dispatch({ command, input }: Request) {
    if (!session || closing) throw new Error('Torro is closing.')
    switch (command) {
      case 'snapshot': return session.snapshot()
      case 'add': return session.add(input.source, input.folder)
      case 'settings': session.settings(input.folder); return null
      case 'pause': await session.pause(input.id, input.paused); return null
      case 'remove': await session.remove(input.id); return null
      case 'recover': await session.recover(input.id, input.folder); return null
      case 'shutdown': closing = true; await session.shutdown(); return null
      default: throw new Error('Unknown engine command.')
    }
  }

  const server = createServer({ allowHalfOpen: true }, socket => {
    sockets.add(socket)
    socket.on('close', () => sockets.delete(socket))
    socket.on('error', () => socket.destroy())
    socket.setTimeout(15000, () => socket.destroy())
    socket.setEncoding('utf8')
    let input = ''
    socket.on('data', (text: string) => {
      input += text
      const end = input.indexOf('\n')
      if (end === -1 && input.length <= 65536) return
      socket.pause()
      queue = queue.then(async () => {
        let request: Request | undefined
        try {
          if (end === -1 || end > 65536) throw new Error('The torrent request is too long.')
          request = JSON.parse(input.slice(0, end)) as Request
          const result = await dispatch(request)
          socket.end(JSON.stringify({ result }) + '\n', request.command === 'shutdown' ? finish : undefined)
        } catch (error) {
          if (request?.command === 'add') session?.notice(message(error))
          else session?.log(message(error))
          socket.end(JSON.stringify({ error: message(error) }) + '\n', request?.command === 'shutdown' ? finish : undefined)
        }
      })
    })
    socket.on('end', () => { if (!input) socket.end() })
  })
  process.stdin.resume()
  process.stdin.once('end', finish)
  process.once('SIGTERM', finish)
  try {
    rmSync(path, { force: true })
    session = new Session(directory, TORRO_LOCAL_TEST_NETWORK)
    await session.restore()
    await new Promise<void>((resolve, reject) => {
      server.once('error', reject)
      server.listen(path, () => {
        server.off('error', reject)
        server.on('error', error => session?.notice(message(error)))
        resolve()
      })
    })
    chmodSync(path, 0o600)
    process.stdout.write('{"ready":true}\n')
    await stop
  } finally {
    closing = true
    process.stdin.destroy()
    server.close()
    for (const socket of sockets) socket.destroy()
    try {
      await queue
      await session?.shutdown()
    } finally {
      rmSync(path, { force: true })
      lock.close()
    }
  }
}

const args = process.argv.slice(2)
const runningEngine = args[0] === '--engine' && args.length === 2
const task = runningEngine ? engine(args[1]) : cli(args)
task.catch(error => {
  const text = message(error)
  if (runningEngine) process.stdout.write(JSON.stringify({ error: text }) + '\n')
  console.error(text)
  process.exitCode = 1
})
