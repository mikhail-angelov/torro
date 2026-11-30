export type TorrentStatus = 'Starting' | 'Finding metadata' | 'Checking files' | 'Downloading' | 'Seeding' | 'Paused' | 'Error'

export interface TorrentRow {
  id: string
  name: string
  folder: string
  dataPath: string
  status: TorrentStatus
  paused: boolean
  progress: number | null
  down: number
  up: number
  peers: number
  seeds: number | null
  leeches: number | null
  eta: number | null
  error: string | null
}

export interface Snapshot {
  folder: string
  torrents: TorrentRow[]
  notices: string[]
}

export interface Commands {
  snapshot: { input: null; result: Snapshot }
  add: { input: { source: string; folder?: string }; result: { id: string; duplicate: boolean } }
  settings: { input: { folder: string }; result: null }
  pause: { input: { id: string; paused: boolean }; result: null }
  remove: { input: { id: string }; result: null }
  recover: { input: { id: string; folder: string }; result: null }
  shutdown: { input: null; result: null }
}

export type Command = keyof Commands

export const message = (error: unknown): string => error instanceof Error ? error.message : String(error)
