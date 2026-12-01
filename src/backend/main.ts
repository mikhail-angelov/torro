import { message, type Command, type Commands } from '../shared/types'

interface Process {
  stdin: WritableStream<Uint8Array>
  stdout: ReadableStream<Uint8Array>
  kill(signal: string): void
  wait(): Promise<unknown>
}

declare const tjs: {
  spawn(argv: string[], options: { stdin: 'pipe'; stdout: 'pipe'; stderr: 'inherit' }): Process
  homeDir: string
}

declare class PipeSocket {
  constructor(path: string)
  opened: Promise<{ readable: ReadableStream<Uint8Array>; writable: WritableStream<Uint8Array> }>
  close(): void
}

interface App {
  paths(): Promise<{ executables: string | null }>
  dialog: { confirm(message: string, options: { detail: string; ok: string; cancel: string }): Promise<boolean> }
}

let engine: Promise<Engine> | undefined
const initialSources: string[] = []
const openErrors: string[] = []
let confirmingMagnet = false

async function reply<T>(stream: ReadableStream<Uint8Array>): Promise<{ error?: string; result: T }> {
  const reader = stream.getReader()
  const decoder = new TextDecoder()
  let text = ''
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) throw new Error('The torrent engine stopped. See ~/.torro/desktop.log for details.')
      text += decoder.decode(value, { stream: true })
      const end = text.indexOf('\n')
      if (end !== -1) return JSON.parse(text.slice(0, end))
    }
  } finally {
    reader.releaseLock()
  }
}

class Engine {
  readonly #child: Process
  readonly #socket: string
  readonly ready: Promise<void>

  constructor(executable: string) {
    const directory = tjs.homeDir + '/.torro'
    this.#socket = directory + '/desktop.sock'
    this.#child = tjs.spawn([executable, '--engine', directory], {
      stdin: 'pipe', stdout: 'pipe', stderr: 'inherit',
    })
    this.ready = reply(this.#child.stdout).then(response => {
      if (response.error) throw new Error(response.error)
    })
  }

  async call<K extends Command>(command: K, input: Commands[K]['input']): Promise<Commands[K]['result']> {
    const socket = new PipeSocket(this.#socket)
    try {
      const { readable, writable } = await socket.opened
      const writer = writable.getWriter()
      try {
        await writer.write(new TextEncoder().encode(JSON.stringify({ command, input }) + '\n'))
        const response = await reply<Commands[K]['result']>(readable)
        if (response.error) throw new Error(response.error)
        return response.result
      } finally {
        writer.releaseLock()
      }
    } finally {
      socket.close()
    }
  }

  async close() {
    let timeout: ReturnType<typeof setTimeout> | undefined
    try {
      await Promise.race([
        this.call('shutdown', null).then(() => this.#child.wait()),
        new Promise((_, reject) => { timeout = setTimeout(() => reject(new Error('The torrent engine did not stop.')), 2400) }),
      ])
    } catch (error) {
      console.error(message(error))
      try { this.#child.kill('SIGTERM') } catch { /* the process can already have exited */ }
    } finally {
      clearTimeout(timeout)
      await this.#child.stdin.close().catch(() => {})
    }
  }
}

export function init(app: App) {
  engine = app.paths().then(async ({ executables }) => {
    if (!executables) throw new Error('The torrent engine is missing from the app bundle.')
    const process = new Engine(executables + '/torro-engine')
    await process.ready
    return process
  })
  void engine.catch(error => console.error(message(error)))
  void openSources(initialSources.splice(0))
}

async function call<K extends Command>(command: K, input: Commands[K]['input']) {
  if (!engine) throw new Error('The torrent engine is starting.')
  return (await engine).call(command, input)
}

async function openSources(sources: string[]) {
  if (!engine) {
    initialSources.push(...sources)
    return
  }
  for (const source of sources) {
    try {
      await call('add', { source })
    } catch (error) {
      if (openErrors.length === 8) openErrors.shift()
      openErrors.push(message(error))
    }
  }
}

export function onOpenFiles(paths: string[]) {
  return openSources(paths.filter(path => path.toLowerCase().endsWith('.torrent')))
}

export async function onOpenUrl(url: string, app: App) {
  if (!/^magnet:/i.test(url) || url.length > 16384 || confirmingMagnet) return
  confirmingMagnet = true
  try {
    const confirmed = await app.dialog.confirm('Add this magnet link to Torro?', {
      detail: 'Torro will connect to the BitTorrent network to download and share this torrent.',
      ok: 'Add torrent', cancel: 'Cancel',
    })
    if (confirmed) await openSources([url])
  } finally {
    confirmingMagnet = false
  }
}

export async function onQuit() {
  try {
    await (await engine)?.close()
  } catch (error) {
    console.error(message(error))
  }
}

export const api = {
  async snapshot() {
    const snapshot = await call('snapshot', null)
    return { ...snapshot, notices: [...snapshot.notices, ...openErrors] }
  },
  add: (input: Commands['add']['input']) => call('add', input),
  settings: (input: Commands['settings']['input']) => call('settings', input),
  pause: (input: Commands['pause']['input']) => call('pause', input),
  remove: (input: Commands['remove']['input']) => call('remove', input),
  recover: (input: Commands['recover']['input']) => call('recover', input),
}
