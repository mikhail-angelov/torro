import { linkSync, lstatSync, mkdirSync, renameSync, rmdirSync, unlinkSync } from 'node:fs'
import { sep } from 'node:path'

export function pathInfo(path: string) {
  try {
    return lstatSync(path)
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error
  }
}

export function pathsOverlap(first: string, second: string) {
  // The same names can refer to the same files on a case-insensitive macOS volume.
  const a = first.normalize('NFC').toLowerCase()
  const b = second.normalize('NFC').toLowerCase()
  return a === b || a.startsWith(b + sep) || b.startsWith(a + sep)
}

export function removeEmptyFolder(path: string) {
  try { rmdirSync(path) } catch { /* Leave existing contents and directories in use alone. */ }
}

export function moveDownload(source: string, target: string) {
  const info = pathInfo(source)
  if (!info) return false
  const existing = pathInfo(target)
  if (info.isFile()) {
    if (!existing) linkSync(source, target)
    else if (!existing.isFile() || existing.dev !== info.dev || existing.ino !== info.ino) {
      throw new Error('The destination already exists. Choose a different download folder.')
    }
    unlinkSync(source)
  } else if (info.isDirectory()) {
    if (existing) throw new Error('The destination already exists. Choose a different download folder.')
    // Reserve an empty destination exclusively. A directory rename cannot replace a non-empty directory.
    mkdirSync(target)
    try {
      renameSync(source, target)
    } catch (error) {
      removeEmptyFolder(target)
      throw error
    }
  } else {
    throw new Error('The torrent data is a link or an unsupported file type.')
  }
  return true
}
