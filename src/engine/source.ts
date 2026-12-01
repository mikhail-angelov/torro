import { createHash } from 'node:crypto'
import { readFile, stat } from 'node:fs/promises'
import { isAbsolute } from 'node:path'
import bencode from 'bencode'
import parseTorrent from 'parse-torrent'

const maxMetadata = 16 * 1024 * 1024
const maxPieceBytes = 32 * 1024 * 1024
const maxPieces = 200000
const maxFiles = 20000
const maxTrackers = 32
type Metadata = Awaited<ReturnType<typeof parseTorrent>>

export interface Source {
  id: string
  name: string
  input: Metadata
  magnet?: string
  metadata?: string
}

export async function readSource(value: string): Promise<Source> {
  const source = value.trim()
  if (/^magnet:/i.test(source)) {
    const magnet = 'magnet:' + source.slice(7)
    const hasV1 = new URL(magnet).searchParams.getAll('xt').some(xt => /^urn:btih:(?:[a-f0-9]{40}|[a-z2-7]{32})$/i.test(xt))
    if (!hasV1) throw new Error('A BitTorrent v1 magnet link with a valid btih is required.')
    const input = await parseTorrent(magnet)
    // Metadata must arrive through the peer wire so file paths can be checked.
    delete input.xs
    delete input.urlList
    input.announce = input.announce.slice(0, maxTrackers)
    return { id: input.infoHash, name: input.name || input.infoHash, input, magnet }
  }
  if (!isAbsolute(source) || !source.toLowerCase().endsWith('.torrent')) {
    throw new Error('Choose a .torrent file or enter a BitTorrent v1 magnet link.')
  }
  const file = await stat(source)
  if (!file.isFile()) throw new Error('Choose a regular .torrent file.')
  if (file.size > maxMetadata) throw new Error('The torrent metadata exceeds 16 MiB.')
  const bytes = await readFile(source)
  return readMetadata(bytes)
}

export async function readMetadata(bytes: Uint8Array): Promise<Source> {
  if (bytes.length > maxMetadata) throw new Error('The torrent metadata exceeds 16 MiB.')
  const { info, start, end } = rawInfo(bytes)
  validateInfo(info)
  const input = await parseTorrent(bytes)
  input.announce = input.announce.slice(0, maxTrackers)
  const infoBuffer = bytes.subarray(start, end)
  const infoHashBuffer = createHash('sha1').update(infoBuffer).digest()
  const infoHash = infoHashBuffer.toString('hex')
  Object.assign(input, { infoHash, infoHashBuffer, infoBuffer })
  return { id: infoHash, name: input.name || infoHash, input, metadata: Buffer.from(bytes).toString('base64') }
}

/** bencode exposes how many bytes it consumed, letting us preserve the original info encoding. */
function rawInfo(bytes: Uint8Array) {
  if (bytes[0] !== 100) throw new Error('Invalid .torrent file.')
  let result: { info: Record<string, unknown>; start: number; end: number } | undefined
  let position = 1
  const decode = bencode.decode as typeof bencode.decode & { position: number }

  for (let keys = 0; position < bytes.length && bytes[position] !== 101; keys++) {
    if (keys === 64) throw new Error('The torrent has too many metadata fields.')
    const key = decode(bytes, position, bytes.length)
    position += decode.position
    const start = position
    const value = decode(bytes, position, bytes.length)
    position += decode.position
    if (!(key instanceof Uint8Array)) throw new Error('Invalid .torrent dictionary key.')
    if (Buffer.from(key).toString() !== 'info') continue
    if (result) throw new Error('The .torrent file has multiple info dictionaries.')
    result = { info: value, start, end: position }
  }
  if (position !== bytes.length - 1 || bytes[position] !== 101) throw new Error('Invalid .torrent file.')
  if (!result?.info || typeof result.info !== 'object') throw new Error('The .torrent file has no info dictionary.')
  return result
}

export function validateInfo(info: Record<string, unknown>) {
  if (!info || !(info.pieces instanceof Uint8Array) || !info.pieces.length || info.pieces.length % 20 !== 0) {
    throw new Error('Valid BitTorrent v1 piece hashes are required.')
  }
  if (info.pieces.length / 20 > maxPieces) throw new Error('The torrent has too many pieces.')
  const decoder = new TextDecoder('utf-8', { fatal: true })
  const pathPart = (value: unknown) => {
    if (!(value instanceof Uint8Array)) throw new Error('Invalid path in torrent metadata.')
    const part = decoder.decode(value)
    // oxlint-disable-next-line no-control-regex -- Torrent paths must reject C0 control characters.
    if (!part || value.length > 255 || part === '.' || part === '..' || /[\\/:*?"<>|\x00-\x1f]/.test(part)) {
      throw new Error('Unsafe path in torrent metadata.')
    }
    return part
  }
  pathPart(info['name.utf-8'] ?? info.name)
  const files = info.files ?? [{ length: info.length }]
  if (!Array.isArray(files) || !files.length || files.length > maxFiles) throw new Error('Invalid torrent file list or too many files.')
  let total = 0
  const paths = new Set<string>()
  for (const file of files) {
    if (!file || !Number.isSafeInteger(file.length) || file.length < 0) throw new Error('Invalid torrent file size.')
    total += file.length
    if (info.files) {
      const parts = file['path.utf-8'] ?? file.path
      if (!Array.isArray(parts) || !parts.length || parts.length > 40) throw new Error('Invalid path in torrent metadata.')
      const path = parts.map(pathPart).join('/').normalize('NFC').toLowerCase()
      if (paths.has(path)) throw new Error('Conflicting paths in torrent metadata.')
      paths.add(path)
    }
  }
  for (const path of paths) {
    let parent = path
    while (parent.includes('/')) {
      parent = parent.slice(0, parent.lastIndexOf('/'))
      if (paths.has(parent)) throw new Error('Conflicting paths in torrent metadata.')
    }
  }
  const pieceSize = info['piece length']
  if (typeof pieceSize !== 'number' || !Number.isSafeInteger(pieceSize) || pieceSize < 1 || pieceSize > maxPieceBytes ||
      !Number.isSafeInteger(total) || Math.ceil(total / pieceSize) !== info.pieces.length / 20) {
    throw new Error('Invalid torrent size or piece count.')
  }
}
