import { createHash } from 'node:crypto'
import { mkdtemp, mkdir, readFile, realpath, rename, rm, writeFile } from 'node:fs/promises'
import { createServer, type AddressInfo, type Socket } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { test, expect } from 'bun:test'
import bencode from 'bencode'
import Wire from 'bittorrent-protocol'
import utMetadata from 'ut_metadata'
import type { Command, Commands, TorrentRow } from '../src/shared/types'
import { connect, request, socketPath } from '../src/engine/cli'
import { readMetadata, readSource } from '../src/engine/source'

const pieceLength = 16384
const hash = (data: Uint8Array) => createHash('sha1').update(data).digest()

function makeTorrent(data: Buffer, tracker: string) {
  const info = bencode.encode({
    name: 'alice',
    files: [
      { length: pieceLength + 7, path: ['part-one.txt'] },
      { length: data.length - pieceLength - 7, path: ['nested', 'part-two.txt'] },
    ],
    'piece length': pieceLength,
    pieces: Buffer.concat(Array.from({ length: Math.ceil(data.length / pieceLength) }, (_, i) =>
      hash(data.subarray(i * pieceLength, (i + 1) * pieceLength)))),
    private: 1,
  })
  const announce = Buffer.from(tracker)
  const bytes = Buffer.concat([Buffer.from('d8:announce' + announce.length + ':'), announce, Buffer.from('4:info'), info, Buffer.from('e')])
  return { info, bytes, id: hash(info).toString('hex') }
}

async function until<T>(check: () => Promise<T | undefined>, description: string) {
  const deadline = Date.now() + 8000
  while (Date.now() < deadline) {
    const result = await check()
    if (result !== undefined) return result
    await Bun.sleep(50)
  }
  throw new Error('Timed out waiting for ' + description)
}

function startEngine(directory: string) {
  const child = Bun.spawn([resolve('executables/torro-engine'), '--engine', directory], {
    stdin: 'pipe', stdout: 'pipe', stderr: 'inherit',
    env: { ...process.env, TORRO_DISABLE_DHT: '1' },
  })
  const ready = (async () => {
    const reader = child.stdout.pipeThrough(new TextDecoderStream()).getReader()
    let text = ''
    try {
      while (!text.includes('\n')) {
        const part = await reader.read()
        if (part.done) throw new Error('Engine exited with code ' + await child.exited)
        text += part.value
      }
      const reply = JSON.parse(text.split('\n')[0])
      if (reply.error) throw new Error(reply.error)
      if (!reply.ready) throw new Error('Engine is not ready.')
    } finally {
      reader.releaseLock()
    }
  })()
  return {
    async call<K extends Command>(command: K, input: Commands[K]['input']): Promise<Commands[K]['result']> {
      await ready
      const socket = await connect(socketPath(directory))
      if (!socket) throw new Error('The engine socket is unavailable.')
      return request(socket, command, input)
    },
    async kill() {
      child.stdin.end()
      child.kill()
      await child.exited
    },
    exited: child.exited,
  }
}

test('metadata uses raw info bytes and rejects v2-only and unsafe paths', async () => {
  // Intentionally place length before name but private before pieces.
  const info = Buffer.concat([Buffer.from('d6:lengthi1e4:name1:a12:piece lengthi1e7:privatei1e6:pieces20:'), hash(Buffer.from('a')), Buffer.from('e')])
  const source = await readMetadata(Buffer.concat([Buffer.from('d4:info'), info, Buffer.from('e')]))
  expect(source.id).toBe(hash(info).toString('hex'))
  expect((await readSource('magnet:?xt=urn:btih:' + source.id.toUpperCase())).id).toBe(source.id)
  await expect(readSource('magnet:?xt=urn:btmh:1220abcd')).rejects.toThrow('BitTorrent v1')
  const unsafe = bencode.encode({ info: { name: '..', length: 1, 'piece length': 1, pieces: hash(Buffer.from('a')) } })
  await expect(readMetadata(unsafe)).rejects.toThrow('Unsafe path')
})

test('two TCP peers, tracker statistics, restart, folder recovery and pause', async () => {
  const dir = await realpath(await mkdtemp(join(tmpdir(), 'torro-desktop-')))
  const data = Buffer.concat([Buffer.alloc(pieceLength, 65), Buffer.alloc(pieceLength, 66), Buffer.alloc(pieceLength, 67)])
  const sockets = new Set<Socket>()
  const requests = [new Set<number>(), new Set<number>()]
  let project: ReturnType<typeof makeTorrent>
  let allPieces = false
  const peers = [0, 1].map(index => createServer(socket => {
    sockets.add(socket)
    socket.on('error', () => {})
    socket.on('close', () => sockets.delete(socket))
    const wire = new Wire('tcpIncoming', 1)
    wire.on('crypto-infohash', () => wire.setInfoHash(project.id))

    wire.on('error', () => socket.destroy())
    wire.use(utMetadata(project.bytes))
    socket.pipe(wire).pipe(socket)
    wire.on('handshake', () => {
      wire.handshake(project.id, Buffer.alloc(20, index + 5), { fast: false })
      wire.bitfield(Buffer.from([index === 0 ? 128 : allPieces ? 96 : 0]))
      wire.unchoke()
    })
    wire.on('request', (piece: number, offset: number, length: number, callback: (error: Error | null, data?: Buffer) => void) => {
      requests[index].add(piece)
      const start = piece * pieceLength + offset
      callback(null, data.subarray(start, start + length))
    })
  }))
  const tracker = Bun.serve({ hostname: '127.0.0.1', port: 0, fetch() {
    const compact = Buffer.alloc(12)
    for (const [i, peer] of peers.entries()) {
      compact.set([127, 0, 0, 1], i * 6)
      compact.writeUInt16BE((peer.address() as AddressInfo).port, i * 6 + 4)
    }
    return new Response(bencode.encode({ complete: 2, incomplete: 0, interval: 60, peers: compact }))
  } })
  let engine: ReturnType<typeof startEngine> | undefined
  try {
    await Promise.all(peers.map(peer => new Promise<void>(resolve => peer.listen(0, '127.0.0.1', resolve))))
    const announce = 'http://127.0.0.1:' + tracker.port + '/announce'
    project = makeTorrent(data, announce)
    const origin = join(dir, 'data')
    const state = join(dir, '.torro')
    const duplicateFolder = join(dir, 'duplicate')
    const recovered = join(dir, 'recovered')
    await Promise.all([mkdir(origin), mkdir(duplicateFolder), mkdir(recovered)])
    const file = join(dir, 'Алиса [fixture].torrent')
    await writeFile(file, project.bytes)
    const magnet = 'magnet:?xt=urn:btih:' + project.id + '&tr=' + encodeURIComponent(announce)
    engine = startEngine(state)
    const current = async (matches: (row: TorrentRow) => boolean, description: string) =>
      until(async () => (await engine!.call('snapshot', null)).torrents.find(matches), description)

    await engine.call('settings', { folder: origin })
    expect(await engine.call('add', { source: magnet })).toEqual({ id: project.id, duplicate: false })
    const partial = await current(row => row.progress === 1 / 3 && row.seeds === 2 && row.peers === 2, 'magnet metadata, one piece and tracker data')
    expect(partial.leeches).toBe(0)
    expect(partial.peers).toBeGreaterThanOrEqual(1)
    expect(await engine.call('add', { source: file, folder: duplicateFolder })).toEqual({ id: project.id, duplicate: true })
    const command = Bun.spawn([resolve('executables/torro-engine'), 'Алиса [fixture].torrent'], {
      cwd: dir, env: { ...process.env, HOME: dir }, stdout: 'pipe', stderr: 'pipe',
    })
    expect(await command.exited).toBe(0)
    const invalid = Bun.spawn([resolve('executables/torro-engine'), 'invalid.torrent'], {
      cwd: dir, env: { ...process.env, HOME: dir }, stdout: 'pipe', stderr: 'pipe',
    })
    expect(await invalid.exited).toBe(1)
    expect(await new Response(invalid.stderr).text()).toContain('invalid.torrent')
    const competing = startEngine(state)
    await expect(competing.call('snapshot', null)).rejects.toThrow('already running')
    expect(await competing.exited).toBe(1)
    await engine.call('pause', { id: project.id, paused: true })
    await engine.call('shutdown', null)
    expect(await engine.exited).toBe(0)

    await rename(origin, join(dir, 'unavailable'))
    engine = startEngine(state)
    const failed = await current(row => row.status === 'Error', 'missing folder')
    expect(failed.paused).toBe(true)
    await mkdir(join(recovered, project.id, 'alice'), { recursive: true })
    await writeFile(join(recovered, project.id, 'alice', 'part-one.txt'), data.subarray(0, pieceLength))
    await engine.call('recover', { id: project.id, folder: recovered })
    const paused = await current(row => row.status === 'Paused' && row.progress === 1 / 3, 'local verification while paused')
    expect(paused.folder).toBe(recovered)
    expect(paused.eta).toBeNull()

    allPieces = true
    requests[0].clear()
    await engine.call('pause', { id: project.id, paused: false })
    const done = await current(row => row.status === 'Seeding', 'remaining pieces and seeding')
    expect(done.progress).toBe(1)
    expect(done.dataPath).toBe(join(recovered, project.id, 'alice'))
    expect(requests[0].size).toBe(0)
    expect(requests[1]).toEqual(new Set([1, 2]))
    const first = join(done.dataPath, 'part-one.txt')
    const second = join(done.dataPath, 'nested', 'part-two.txt')
    expect(Buffer.concat([await readFile(first), await readFile(second)]).equals(data)).toBe(true)
    await engine.call('remove', { id: project.id })
    expect((await engine.call('snapshot', null)).torrents).toHaveLength(0)
    expect((await readFile(first)).length).toBe(pieceLength + 7)
    await engine.call('shutdown', null)
    expect(await engine.exited).toBe(0)
  } catch (error) {
    console.error(await engine?.call('snapshot', null))
    console.error(await readFile(join(dir, '.torro', 'desktop.log'), 'utf8').catch(() => 'No desktop log'))
    throw error
  } finally {
    await engine?.kill()
    for (const socket of sockets) socket.destroy()
    for (const peer of peers) peer.close()
    await tracker.stop(true)
    await rm(dir, { recursive: true, force: true })
  }
}, 20000)
