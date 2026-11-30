import { spawn } from 'node:child_process'
import { realpathSync } from 'node:fs'

import { createConnection, type Socket } from 'node:net'
import { homedir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import type { Command, Commands } from '../shared/types'

export const sessionDirectory = () => join(homedir(), '.torro')
export const socketPath = (directory: string) => join(directory, 'desktop.sock')

export function connect(path: string) {
  return new Promise<Socket | null>((resolve, reject) => {
    const socket = createConnection(path)
    function failed(error: NodeJS.ErrnoException) {
      socket.destroy()
      if (error.code === 'ENOENT' || error.code === 'ECONNREFUSED') resolve(null)
      else reject(error)
    }
    socket.once('error', failed)
    socket.once('connect', () => {
      socket.off('error', failed)
      resolve(socket)
    })
  })
}

async function launch() {
  const helperDir = dirname(realpathSync(process.execPath))
  if (process.platform === 'darwin') {
    const bundle = resolve(helperDir, '../..')
    const child = Bun.spawn(['/usr/bin/open', bundle], { stdout: 'ignore', stderr: 'inherit' })
    if (await child.exited !== 0) throw new Error('Could not open Torro.app.')
  } else {
    await new Promise<void>((resolveLaunch, reject) => {
      const child = spawn(resolve(helperDir, '../torro'), [], { detached: true, stdio: 'ignore' })
      child.once('error', reject)
      child.once('spawn', () => {
        child.unref()
        resolveLaunch()
      })
    })
  }
}

export function request<K extends Command>(socket: Socket, command: K, input: Commands[K]['input']) {
  return new Promise<Commands[K]['result']>((resolve, reject) => {
    let line = ''
    socket.setEncoding('utf8')
    socket.setTimeout(15000, () => socket.destroy(new Error('Torro did not answer in time.')))
    socket.on('error', reject)
    socket.on('end', () => reject(new Error('Torro closed the connection.')))
    socket.on('data', chunk => {
      line += chunk
      const end = line.indexOf('\n')
      if (end === -1) return
      socket.destroy()
      try {
        const reply = JSON.parse(line.slice(0, end))
        if (reply.error) reject(new Error(reply.error))
        else resolve(reply.result)
      } catch {
        reject(new Error('Torro sent an invalid response.'))
      }
    })
    socket.end(JSON.stringify({ command, input }) + '\n')
  })
}

export async function cli(args: string[]) {
  if (args.length === 1 && ['--help', '-h'].includes(args[0])) {
    console.log('Torro — desktop BitTorrent client\nUsage: torro [file.torrent | magnet-link]')
    return
  }
  if (args.length > 1 || args[0]?.startsWith('-')) throw new Error('Usage: torro [file.torrent | magnet-link]')
  const path = socketPath(sessionDirectory())
  let socket = await connect(path)
  if (socket && !args.length) {
    socket.destroy()
    console.log('Torro is already running.')
    return
  }
  if (!socket) {
    await launch()
    const deadline = Date.now() + 15000
    while (!socket && Date.now() < deadline) {
      await Bun.sleep(100)
      socket = await connect(path)
    }
  }
  if (!socket) throw new Error('Torro did not start in time. See ~/.torro/desktop.log.')
  if (!args.length) {
    socket.destroy()
    return
  }
  await request(socket, 'add', { source: /^magnet:/i.test(args[0]) ? args[0] : resolve(args[0]) })
}
