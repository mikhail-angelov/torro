import { constants, accessSync, appendFileSync, lstatSync, mkdirSync, readFileSync, realpathSync, renameSync, statSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { basename, isAbsolute, join, sep } from 'node:path'
import WebTorrent, { type Torrent, type TorrentOptions } from 'webtorrent'
import { message, type Snapshot, type TorrentRow } from '../shared/types'
import { readMetadata, readSource, validateInfo, type Source } from './source'
import { torrentNetwork } from './network'
import { moveDownload, pathInfo, pathsOverlap, removeEmptyFolder } from './storage'

interface SavedTorrent {
  id: string
  name: string
  folder: string
  dataPath: string
  paused: boolean
  progress: number | null
  metadata?: string
  magnet?: string
}

interface TrackerReport {
  announce: string
  complete?: number
  incomplete?: number
}

type RunningTorrent = Torrent & {
  destroyed: boolean
  _update(): void

  info: Record<string, unknown>
  discovery?: { tracker?: { on(event: 'update', callback: (report: TrackerReport) => void): void } }
  bitfield?: { get(piece: number): boolean }
  pieces: unknown[]
  lastPieceLength: number
  torrentFile?: Uint8Array
}

interface Entry {
  saved: SavedTorrent
  torrent?: RunningTorrent
  error?: string
  tracker?: TrackerReport
}

interface SessionState {
  folder: string
  torrents: SavedTorrent[]
}

function folderPath(path: string, create = false) {
  if (!isAbsolute(path)) throw new Error('Choose an absolute download folder.')
  if (create) mkdirSync(path, { recursive: true })
  if (!statSync(path).isDirectory()) throw new Error('The download path must be a folder.')
  accessSync(path, constants.R_OK | constants.W_OK | constants.X_OK)
  return realpathSync(path)
}

function checkedPath(root: string, file: string) {
  const parts = file.split(sep)
  if (isAbsolute(file) || parts.some(part => !part || part === '..' || part === '.')) {
    throw new Error('The torrent contains an unsafe file path.')
  }
  let current = root
  for (const [index, part] of parts.entries()) {
    current = join(current, part)
    try {
      const stat = lstatSync(current)
      if (stat.isSymbolicLink() || (index < parts.length - 1 ? !stat.isDirectory() : !stat.isFile())) {
        throw new Error('The torrent path is occupied by a link or a different file type.')
      }
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error
    }
  }
}

function verifiedProgress(torrent: RunningTorrent) {
  if (!torrent.ready || !torrent.bitfield || !torrent.length) return null
  let bytes = 0
  for (let piece = 0; piece < torrent.pieces.length; piece++) {
    if (torrent.bitfield.get(piece)) {
      bytes += piece === torrent.pieces.length - 1 ? torrent.lastPieceLength : torrent.pieceLength
    }
  }
  return bytes / torrent.length
}

export class Session {
  readonly client: WebTorrent
  readonly #entries = new Map<string, Entry>()
  readonly #notices: string[] = []
  readonly #statePath: string
  readonly #logPath: string
  readonly #initialFolder = join(homedir(), 'Downloads', 'torro')
  #folder = this.#initialFolder
  #closing = false

  constructor(directory: string, localTestNetwork = false) {
    mkdirSync(directory, { recursive: true, mode: 0o700 })
    this.#statePath = join(directory, 'desktop-session.json')
    this.#logPath = join(directory, 'desktop.log')
    try {
      const state = JSON.parse(readFileSync(this.#statePath, 'utf8')) as SessionState
      this.#folder = state.folder
      for (const saved of state.torrents) this.#entries.set(saved.id, { saved })
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT') {
        throw new Error('Could not read the desktop session: ' + message(error))
      }
    }
    const network = torrentNetwork(localTestNetwork)
    const options = {
      natUpnp: false, natPmp: false, lsd: false, webSeeds: false,
      allowPeerAddress: network.allowAddress,
      tracker: { fetchTracker: network.fetchTracker, resolveTrackerHost: network.resolveTrackerHost },
      dht: localTestNetwork ? false : { allowAddress: network.allowAddress },
    }
    this.client = new WebTorrent(options)
    this.client.on('error', error => this.notice(message(error)))
    this.log('Session started')
  }

  async restore() {
    for (const entry of this.#entries.values()) {
      try {
        await this.#start(entry)
      } catch (error) {
        this.#failed(entry, error)
      }
    }
  }

  async add(source: string, folder?: string) {
    const parsed = await readSource(source)
    if (this.#entries.has(parsed.id)) return { id: parsed.id, duplicate: true }
    const root = folderPath(folder ?? this.#folder, folder === undefined && this.#folder === this.#initialFolder)
    const saved: SavedTorrent = {
      id: parsed.id, name: parsed.name, folder: root, dataPath: root, paused: false,
      progress: null, magnet: parsed.magnet, metadata: parsed.metadata,
    }
    const entry = { saved }
    this.#entries.set(parsed.id, entry)
    try {
      await this.#start(entry, parsed, true)
      this.#save()
    } catch (error) {
      this.#entries.delete(parsed.id)
      await this.#stop(entry)
      throw error
    }
    this.log('Added ' + parsed.id)
    return { id: parsed.id, duplicate: false }
  }

  settings(folder: string) {
    const previous = this.#folder
    this.#folder = folderPath(folder)
    try {
      this.#save()
    } catch (error) {
      this.#folder = previous
      throw error
    }
  }

  async pause(id: string, paused: boolean) {
    const entry = this.#get(id)
    if (entry.saved.paused === paused) return
    this.#rememberProgress(entry)
    entry.saved.paused = paused
    try {
      this.#save()
    } catch (error) {
      entry.saved.paused = !paused
      throw error
    }
    if (paused) {
      await this.#stop(entry)
    } else {
      await this.#restart(entry)
    }
  }

  async remove(id: string) {
    const entry = this.#get(id)
    this.#entries.delete(id)
    try {
      this.#save()
    } catch (error) {
      this.#entries.set(id, entry)
      throw error
    }
    await this.#stop(entry)
    this.log('Removed ' + id)
  }

  async recover(id: string, folder: string) {
    const entry = this.#get(id)
    const root = folderPath(folder)
    const source = await this.#source(entry)
    const dataPath = this.#prepareData(entry, source, root, true)
    await this.#stop(entry)
    const previous = entry.saved
    entry.saved = { ...previous, folder: root, dataPath, progress: null }
    try {
      this.#save()
    } catch (error) {
      entry.saved = previous
      await this.#restart(entry)
      throw error
    }
    await this.#restart(entry)
  }

  snapshot(): Snapshot {
    return {
      folder: this.#folder,
      notices: this.#notices.slice(),
      torrents: [...this.#entries.values()].map(entry => this.#row(entry)),
    }
  }

  notice(text: string) {
    this.#notices.push(text)
    if (this.#notices.length > 8) this.#notices.shift()
    this.log(text)
  }

  log(text: string) {
    try {
      appendFileSync(this.#logPath, new Date().toISOString() + ' ' + text.replace(/[\r\n]+/g, ' ') + '\n', { mode: 0o600 })
    } catch (error) {
      console.error('Torro log:', message(error))
    }
  }

  async shutdown() {
    if (this.#closing) return
    this.#closing = true
    try {
      for (const entry of this.#entries.values()) this.#rememberProgress(entry)
      this.#save()
    } finally {
      await new Promise<void>(resolve => this.client.destroy(() => resolve()))
      this.log('Session stopped')
    }
  }

  #get(id: string) {
    const entry = this.#entries.get(id)
    if (!entry) throw new Error('This torrent is no longer in the list.')
    return entry
  }

  #save() {
    const state: SessionState = { folder: this.#folder, torrents: [...this.#entries.values()].map(entry => entry.saved) }
    const tmp = this.#statePath + '.tmp'
    writeFileSync(tmp, JSON.stringify(state), { mode: 0o600, flush: true })
    renameSync(tmp, this.#statePath)
  }

  async #source({ saved }: Entry) {
    const source = saved.metadata ? await readMetadata(Buffer.from(saved.metadata, 'base64')) : await readSource(saved.magnet ?? '')
    if (source.id !== saved.id) throw new Error('Stored metadata does not match the torrent ID.')
    return source
  }

  #prepareData(entry: Entry, source: Source, root: string, reuse = false) {
    const files = source.input.files
    if (!files?.length) return root

    for (const file of files) checkedPath(root, file.path)
    const directory = Boolean(source.input.info?.files)
    const target = join(root, directory ? source.name : files[0].path)
    for (const other of this.#entries.values()) {
      const { dataPath, folder } = other.saved
      if (other !== entry && dataPath !== folder && pathsOverlap(target, dataPath)) {
        throw new Error('Another torrent already uses this path. Choose a different download folder.')
      }
    }

    const saved = entry.saved.dataPath
    const legacyFolder = join(root, entry.saved.id)
    const legacyPath = join(legacyFolder, basename(target))
    const migrating = !reuse && saved === legacyPath
    if (migrating) {
      const previousFolder = pathInfo(legacyFolder)
      if (previousFolder && !previousFolder.isDirectory()) throw new Error('The previous download folder is unsafe.')
      for (const file of files) checkedPath(legacyFolder, file.path)
      if (moveDownload(legacyPath, target)) {
        removeEmptyFolder(legacyFolder)
        this.log('Moved download out of its hash directory: ' + entry.saved.id)
        return target
      }
    }

    const existing = pathInfo(target)
    if (existing && saved !== target && !reuse) {
      throw new Error('The destination already exists. Choose a different download folder.')
    }
    if (!existing && !reuse && ((directory && saved === target) ||
        ((saved === target || migrating) && (entry.saved.progress ?? 0) > 0))) {
      throw new Error('The saved torrent data is missing. Choose a download folder.')
    }
    if (directory && !existing) mkdirSync(target)
    return target
  }

  async #start(entry: Entry, provided?: Source, adding = false) {
    const source = provided ?? await this.#source(entry)
    const root = folderPath(entry.saved.folder)
    const dataPath = this.#prepareData(entry, source, root)
    if (entry.saved.dataPath !== dataPath) {
      entry.saved.dataPath = dataPath
      if (!adding) this.#save()
    }
    if (entry.saved.paused && !source.metadata) return
    const input = entry.saved.paused
      ? { ...source.input, announce: [], private: true, urlList: [] }
      : source.input
    let torrent: RunningTorrent
    let listeningForTracker = false
    const options: TorrentOptions & { validateMetadata: typeof validateInfo } = {
      validateMetadata: validateInfo,
      path: root,
      paused: entry.saved.paused,
      deselect: entry.saved.paused,
      destroyStoreOnDestroy: false,
      getAnnounceOpts: () => {
        queueMicrotask(() => {
          const tracker = torrent?.discovery?.tracker
          if (!tracker || listeningForTracker) return
          listeningForTracker = true
          tracker.on('update', report => {
            if (entry.torrent !== torrent) return
            if (!entry.tracker || entry.tracker.announce === report.announce) entry.tracker = report
          })
        })
        return {}
      },
    }
    torrent = this.client.add(input, options) as RunningTorrent
    entry.torrent = torrent
    torrent.on('error', error => this.#failed(entry, error))
    torrent.on('wire', () => {
      // A peer can send bitfield and unchoke before WebTorrent's deferred wire handlers run.
      setTimeout(() => {
        if (!torrent.destroyed && torrent.ready && !torrent.paused) torrent._update()
      }, 0)
    })
    torrent.on('warning', error => {
      this.log(entry.saved.id + ' ' + message(error))
      if ((error as NodeJS.ErrnoException).code?.match(/^(EACCES|EPERM|ENOSPC|EROFS|EIO|ENOTDIR)$/)) {
        this.#failed(entry, error)
        void this.#stop(entry).catch(stopError => this.notice(message(stopError)))
      }
    })
    torrent.on('metadata', () => {
      try {
        // WebTorrent emits metadata before verifying or writing any pieces.
        const parsed = { ...source, name: torrent.name, input: { ...source.input, info: torrent.info, files: torrent.files.map(({ name, path, length, offset }) => ({ name, path, length, offset })) } }
        entry.saved.dataPath = this.#prepareData(entry, parsed, root)
        entry.saved.name = torrent.name
        if (!entry.saved.metadata && torrent.torrentFile) {
          entry.saved.metadata = Buffer.from(torrent.torrentFile).toString('base64')
        }
        this.#save()
      } catch (error) {
        this.#failed(entry, error)
        void this.#stop(entry).catch(stopError => this.notice(message(stopError)))
      }
    })
    torrent.once('ready', () => {
      if (entry.torrent !== torrent || this.#closing) return
      this.#rememberProgress(entry)
      if (entry.saved.paused) {
        try {
          this.#save()
        } catch (error) {
          this.notice(message(error))
        }
        void this.#stop(entry).catch(error => this.notice(message(error)))
      }
    })
  }

  async #restart(entry: Entry) {
    entry.error = undefined
    try {
      await this.#start(entry)
    } catch (error) {
      this.#failed(entry, error)
      throw error
    }
  }

  async #stop(entry: Entry) {
    const torrent = entry.torrent
    entry.torrent = undefined
    entry.tracker = undefined
    if (!torrent || torrent.destroyed) return
    await new Promise<void>((resolve, reject) => {
      this.client.remove(torrent, { destroyStore: false }, error => error ? reject(error) : resolve())
    })
  }

  #failed(entry: Entry, error: unknown) {
    entry.error = message(error)
    this.log(entry.saved.id + ' ' + entry.error)
  }

  #rememberProgress(entry: Entry) {
    if (entry.torrent) entry.saved.progress = verifiedProgress(entry.torrent) ?? entry.saved.progress
  }

  #row(entry: Entry): TorrentRow {
    const { saved, torrent, tracker, error } = entry
    const live = !error && !saved.paused && torrent && !torrent.destroyed ? torrent : undefined
    const down = live?.downloadSpeed ?? 0
    return {
      id: saved.id, name: saved.name, folder: saved.folder, dataPath: saved.dataPath, paused: saved.paused,
      status: error ? 'Error' : saved.paused && !torrent ? 'Paused' : !torrent ? 'Starting'
        : !torrent.metadata ? 'Finding metadata' : !torrent.ready ? 'Checking files'
        : saved.paused ? 'Paused' : torrent.done ? 'Seeding' : 'Downloading',
      progress: torrent?.ready && !error ? torrent.progress : saved.progress,
      down, up: live?.uploadSpeed ?? 0, peers: live?.numPeers ?? 0,
      seeds: tracker ? tracker.complete ?? 0 : null, leeches: tracker ? tracker.incomplete ?? 0 : null,
      eta: live?.ready && !live.done && down > 0 ? Math.ceil(Math.max(0, live.length - live.downloaded) / down) : null,
      error: error ?? null,
    }
  }
}
