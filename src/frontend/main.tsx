import { render } from 'preact'
import { useEffect, useRef, useState } from 'preact/hooks'
import { message, type Command, type Commands, type Snapshot, type TorrentRow } from '../shared/types'
import './style.css'

type Dialog = { kind: 'add' | 'settings' | 'about' }
  | { kind: 'recover' | 'details'; row: TorrentRow }
  | { kind: 'remove'; rows: TorrentRow[] }

interface Selection {
  ids: Set<string>
  anchorId: string
  focusId: string
}

declare const tiny: {
  api: { call<T>(name: string, input: unknown): Promise<T> }
  dialog: {
    openFile(options: { types: string[] }): Promise<string | null>
    pickFolder(): Promise<string | null>
  }
  app: { shell: { open(url: string): Promise<unknown> } }
  win: { onDrop(handler: (paths: string[]) => void): () => void }
}

const call = <K extends Command>(command: K, input: Commands[K]['input']) =>
  tiny.api.call<Commands[K]['result']>(command, input)

function speed(value: number) {
  if (value < 1024) return Math.round(value) + ' B/s'
  if (value < 1024 ** 2) return (value / 1024).toFixed(1) + ' KiB/s'
  return (value / 1024 ** 2).toFixed(1) + ' MiB/s'
}

function eta(value: number | null) {
  if (value === null) return '—'
  if (value < 60) return value + 's'
  if (value < 3600) return Math.ceil(value / 60) + 'm'
  return Math.floor(value / 3600) + 'h ' + Math.floor(value % 3600 / 60) + 'm'
}

function percentage(progress: number | null) {
  return progress === null ? '—' : (progress * 100).toFixed(progress === 1 ? 0 : 1) + '%'
}

async function applyToRows(rows: TorrentRow[], action: (row: TorrentRow) => Promise<unknown>) {
  const failures: { row: TorrentRow; reason: string }[] = []
  for (const row of rows) {
    try { await action(row) } catch (error) { failures.push({ row, reason: message(error) }) }
  }
  return failures
}

function reportFailures(failures: Awaited<ReturnType<typeof applyToRows>>) {
  const first = failures[0]
  if (!first) return
  const detail = first.row.name + ': ' + first.reason
  throw new Error(failures.length === 1 ? detail : failures.length + ' transfers could not be updated. ' + detail)
}

function App() {
  const [snapshot, setSnapshot] = useState<Snapshot>()
  const [selection, setSelection] = useState<Selection>()
  const [dialog, setDialog] = useState<Dialog>()
  const [source, setSource] = useState('')
  const [folder, setFolder] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [dialogError, setDialogError] = useState('')
  const [dismissed, setDismissed] = useState('')
  const dialogElement = useRef<HTMLDialogElement>(null)
  const tableBody = useRef<HTMLTableSectionElement>(null)

  const torrents = snapshot?.torrents ?? []
  const selected = selection ? torrents.filter(row => selection.ids.has(row.id)) : torrents.slice(0, 1)
  const selectedIds = new Set(selected.map(row => row.id))
  const focusIndex = torrents.findIndex(row => row.id === selection?.focusId)
  const activeIndex = focusIndex >= 0 ? focusIndex : Math.max(0, torrents.indexOf(selected[0]))
  const canPause = selected.some(row => !row.paused)
  const canResume = selected.some(row => row.paused && !row.error)
  const details = dialog?.kind === 'details'
    ? torrents.find(row => row.id === dialog.row.id) ?? dialog.row
    : undefined
  const downloads = torrents.reduce((sum, row) => sum + row.down, 0)
  const uploads = torrents.reduce((sum, row) => sum + row.up, 0)
  const notice = error || snapshot?.notices.at(-1) || ''

  useEffect(() => {
    let stopped = false
    let timer: ReturnType<typeof setTimeout>
    async function update() {
      try {
        const data = await call('snapshot', null)
        if (!stopped) setSnapshot(data)
      } catch (error) {
        if (!stopped) setError(message(error))
      } finally {
        if (!stopped) timer = setTimeout(update, 800)
      }
    }
    void update()
    return () => {
      stopped = true
      clearTimeout(timer)
    }
  }, [])

  useEffect(() => {
    if (!snapshot?.folder) return
    return tiny.win.onDrop(paths => {
      if (paths[0]) openDialog({ kind: 'add' }, paths[0])
    })
  }, [snapshot?.folder])

  useEffect(() => {
    const element = dialogElement.current
    if (dialog && !element?.open) element?.showModal()
  }, [dialog])

  function openDialog(next: Dialog, initial = '') {
    setSource(initial)
    setFolder(next.kind === 'recover' ? next.row.folder : snapshot?.folder ?? '')
    setDialogError('')
    setDialog(next)
  }

  function closeDialog() {
    if (busy) return
    dialogElement.current?.close()
    setDialog(undefined)
  }

  async function apply(action: () => Promise<unknown>, fromDialog = false) {
    if (busy) return false
    setBusy(true)
    setDialogError('')
    setError('')
    setDismissed('')
    try {
      await action()
      setSnapshot(await call('snapshot', null))
      if (fromDialog) {
        dialogElement.current?.close()
        setDialog(undefined)
      }
      return true
    } catch (error) {
      if (fromDialog) setDialogError(message(error))
      else setError(message(error))
      return false
    } finally {
      setBusy(false)
    }
  }

  function selectRow(index: number, extend: boolean, toggle = false) {
    const row = torrents[index]
    if (!row) return
    let anchorId = row.id
    let ids = new Set([row.id])
    if (extend) {
      const savedAnchor = torrents.findIndex(torrent => torrent.id === selection?.anchorId)
      const anchor = savedAnchor >= 0 ? savedAnchor : activeIndex
      anchorId = torrents[anchor].id
      ids = new Set(torrents.slice(Math.min(anchor, index), Math.max(anchor, index) + 1).map(torrent => torrent.id))
    } else if (toggle) {
      ids = new Set(selectedIds)
      if (!ids.delete(row.id)) ids.add(row.id)
    }
    setSelection({ ids, anchorId, focusId: row.id })
    tableBody.current?.rows[index]?.focus()
  }

  function changePause(rows: TorrentRow[], paused: boolean) {
    const targets = rows.filter(row => row.paused !== paused && (paused || !row.error))
    if (targets.length) void apply(async () => {
      reportFailures(await applyToRows(targets, row => call('pause', { id: row.id, paused })))
    })
  }

  function handleKeyDown(event: KeyboardEvent) {
    if (!torrents.length || dialog || event.defaultPrevented || event.isComposing ||
        event.altKey || event.ctrlKey || event.metaKey) return
    if (event.target instanceof Element && event.target.closest('button, input, select, textarea, [contenteditable]')) return

    switch (event.key) {
      case 'ArrowUp':
      case 'ArrowDown': {
        event.preventDefault()
        const index = activeIndex + (event.key === 'ArrowUp' ? -1 : 1)
        selectRow(index, event.shiftKey)
        break
      }
      case ' ':
        event.preventDefault()
        if (!event.repeat && !busy && selected.length) changePause(selected, canPause)
        break
      case 'Backspace':
      case 'Delete':
        event.preventDefault()
        if (!event.repeat && !busy && selected.length) openDialog({ kind: 'remove', rows: selected })
        break
    }
  }

  async function pickSource() {
    try {
      const path = await tiny.dialog.openFile({ types: ['torrent'] })
      if (path) setSource(path)
    } catch (error) {
      setDialogError(message(error))
    }
  }

  async function pickFolder() {
    try {
      const path = await tiny.dialog.pickFolder()
      if (path) setFolder(path)
    } catch (error) {
      setDialogError(message(error))
    }
  }

  function confirm() {
    switch (dialog?.kind) {
      case 'add': return apply(() => call('add', {
        source, folder: folder === snapshot?.folder ? undefined : folder,
      }), true)
      case 'settings': return apply(() => call('settings', { folder }), true)
      case 'recover': return apply(() => call('recover', { id: dialog.row.id, folder }), true)
      case 'remove': {
        const rows = dialog.rows
        const idsToRemove = new Set(rows.map(row => row.id))
        return apply(async () => {
          const currentRows = new Set(torrents.map(row => row.id))
          const failures = await applyToRows(rows.filter(row => currentRows.has(row.id)), row => call('remove', { id: row.id }))
          if (failures.length) {
            setDialog({ kind: 'remove', rows: failures.map(failure => failure.row) })
            reportFailures(failures)
          }
        }, true).then(removed => {
          if (!removed) return
          const remains = (row: TorrentRow) => !idsToRemove.has(row.id)
          const remainingSelection = selected.filter(remains)
          const active = torrents[activeIndex]
          const next = active && remains(active) && selectedIds.has(active.id) ? active
            : remainingSelection[0] ?? torrents.slice(activeIndex).find(remains) ?? torrents.slice(0, activeIndex).findLast(remains)
          setSelection(next ? {
            ids: new Set(remainingSelection.length ? remainingSelection.map(row => row.id) : [next.id]),
            anchorId: next.id, focusId: next.id,
          } : undefined)
          requestAnimationFrame(() =>
            tableBody.current?.querySelector<HTMLTableRowElement>('tr[tabindex="0"]')?.focus())
        })
      }
    }
  }

  async function openRepository() {
    try {
      await tiny.app.shell.open('https://github.com/mikhail-angelov/torro')
    } catch (error) {
      setDialogError(message(error))
    }
  }

  const statusClass = (row: TorrentRow) => row.status.toLowerCase().replaceAll(' ', '-')
  const title = dialog?.kind === 'add' ? 'Add torrent'
    : dialog?.kind === 'settings' ? 'Settings'
    : dialog?.kind === 'recover' ? 'Choose download folder'
    : dialog?.kind === 'details' ? 'Torrent details'
    : dialog?.kind === 'remove' ? (dialog.rows.length === 1 ? 'Remove torrent?' : 'Remove ' + dialog.rows.length + ' torrents?')
    : 'About Torro'

  return <main onKeyDown={handleKeyDown}>
    <header class="topbar">
      <div class="brand">
        <img class="brand-icon" src="./icon.png" alt="" width="36" height="36" />
        <h1>Torro</h1>
        <span class="transfer-count">{torrents.length} {torrents.length === 1 ? 'transfer' : 'transfers'}</span>
      </div>
      {selected.length > 1 && <div role="group" class="actions selection-actions" aria-label="Actions for selected torrents">
        <span>{selected.length} selected</span>
        <button type="button" disabled={busy || !canPause} onClick={() => changePause(selected, true)}>Pause</button>
        <button type="button" disabled={busy || !canResume} onClick={() => changePause(selected, false)}>Resume</button>
        <button type="button" class="remove" disabled={busy}
          onClick={() => openDialog({ kind: 'remove', rows: selected })}>Remove</button>
      </div>}
      <div class="actions app-actions">
        <button type="button" class="primary" onClick={() => openDialog({ kind: 'add' })} disabled={!snapshot}>+ Add torrent</button>
        <button type="button" class="icon" aria-label="Settings" title="Settings"
          onClick={() => openDialog({ kind: 'settings' })} disabled={!snapshot}>⚙︎</button>
        <button type="button" class="icon" aria-label="About Torro" title="About Torro"
          onClick={() => openDialog({ kind: 'about' })}>?</button>
      </div>
    </header>

    {notice && notice !== dismissed && <div class="notice" role="status">
      <span>{notice}</span><button type="button" class="icon" aria-label="Dismiss message" onClick={() => setDismissed(notice)}>×</button>
    </div>}

    <section class="transfer-list" aria-label="Transfers">
      {torrents.length ? <div class="table-wrap"><table>
        <colgroup>
          <col /><col class="status-column" /><col class="progress-column" />
          <col class="rate-column" span={2} /><col class="peers-column" />
          <col class="eta-column" /><col class="actions-column" />
        </colgroup>
        <thead><tr>
          <th scope="col">Name</th><th scope="col">Status</th><th scope="col">Progress</th>
          <th scope="col">Down</th><th scope="col">Up</th><th scope="col">Peers</th><th scope="col">ETA</th>
          <th scope="col"><span class="visually-hidden">Actions</span></th>
        </tr></thead>
        <tbody ref={tableBody}>{torrents.map((row, index) => {
          const pauseLabel = row.paused ? 'Resume' : 'Pause'
          return <tr key={row.id} aria-selected={selectedIds.has(row.id)} tabIndex={index === activeIndex ? 0 : -1}
            onClick={event => {
              if (event.target instanceof Element && !event.target.closest('button')) {
                selectRow(index, event.shiftKey, event.metaKey || event.ctrlKey)
              }
            }}>
            <td><span class="torrent-name" onDblClick={() => openDialog({ kind: 'details', row })} title={row.name}>{row.name}</span></td>
            <td title={row.error ?? row.status}><span class={'state ' + statusClass(row)}>{row.status}</span></td>
            <td><div class="progress"><progress max="1" value={row.progress ?? 0} aria-label={row.name + ' progress'} /><span>{percentage(row.progress)}</span></div></td>
            <td>{speed(row.down)}</td><td>{speed(row.up)}</td><td>{row.peers}</td><td>{eta(row.eta)}</td>
            <td><div class="row-actions">
              <button type="button" class="row-action details-action" aria-label={'Details for ' + row.name} title="Details"
                onClick={() => openDialog({ kind: 'details', row })}><span aria-hidden="true">ⓘ</span></button>
              {(!row.error || !row.paused) && <button type="button" class="row-action pause-action" disabled={busy}
                aria-label={pauseLabel + ' ' + row.name} title={pauseLabel}
                onClick={() => changePause([row], !row.paused)}>
                <span aria-hidden="true">{row.paused ? '▶︎' : '⏸︎'}</span>
              </button>}
              {row.error && <button type="button" class="row-action recover-action" disabled={busy}
                aria-label={'Choose download folder for ' + row.name} title="Choose download folder"
                onClick={() => openDialog({ kind: 'recover', row })}><span class="folder-icon" aria-hidden="true" /></button>}
              <button type="button" class="row-action remove-action remove" aria-label={'Remove ' + row.name} title="Remove"
                onClick={() => openDialog({ kind: 'remove', rows: [row] })}><span class="trash-icon" aria-hidden="true" /></button>
            </div></td>
          </tr>
        })}</tbody>
      </table></div> : <div class="empty">
        <span class="empty-icon" aria-hidden="true">↓</span>
        <h2>{snapshot ? 'No transfers' : notice ? 'Torro could not start' : 'Starting Torro…'}</h2>
        {snapshot && <p>Open a .torrent file or paste a magnet link to get started.</p>}
      </div>}
    </section>

    <footer class="statusbar">
      <div class="rates" role="group" aria-label="Total transfer speeds">
        <span title="Total download speed">↓ {speed(downloads)}</span>
        <span title="Total upload speed">↑ {speed(uploads)}</span>
      </div>
      <span>© 2026 Mikhail Angelov</span>
    </footer>

    {dialog && <dialog ref={dialogElement} aria-labelledby="dialog-title" onCancel={event => { event.preventDefault(); closeDialog() }}>
      <form onSubmit={event => { event.preventDefault(); void confirm() }}>
        <h2 id="dialog-title">{title}</h2>
        {dialog.kind === 'add' && <label>
          Torrent file or magnet link
          <div class="field"><input required value={source} placeholder="magnet:?xt=urn:btih:…" onInput={event => setSource(event.currentTarget.value)} /><button type="button" onClick={() => void pickSource()}>Browse…</button></div>
        </label>}
        {['add', 'settings', 'recover'].includes(dialog.kind) && <label>
          {dialog.kind === 'settings' ? 'Default download folder' : 'Download folder'}
          <div class="field"><input required value={folder} onInput={event => setFolder(event.currentTarget.value)} /><button type="button" onClick={() => void pickFolder()}>Choose…</button></div>
        </label>}
        {details && <dl>
          <dt>Name</dt><dd>{details.name}</dd><dt>Data path</dt><dd>{details.dataPath}</dd>
          <dt>Info hash</dt><dd class="mono">{details.id}</dd>
          <dt>Connected peers</dt><dd>{details.peers}</dd>
          <dt>Tracker statistics</dt><dd>{details.seeds === null && details.leeches === null
            ? 'Waiting for tracker statistics'
            : `${details.seeds ?? '—'} seeds · ${details.leeches ?? '—'} leeches`}</dd>
          {details.error && <><dt>Error</dt><dd class="error">{details.error}</dd></>}
        </dl>}
        {dialog.kind === 'remove' && (dialog.rows.length === 1
          ? <p>Remove <strong>{dialog.rows[0].name}</strong> from the list? Downloaded files will stay on disk.</p>
          : <div>
            <p>Downloaded files will stay on disk.</p>
            <ul class="remove-list">{dialog.rows.map(row => <li key={row.id}>{row.name}</li>)}</ul>
          </div>)}
        {dialog.kind === 'about' && <div class="about">
          <p>Torro is a local BitTorrent client for macOS and Linux.</p>
          <p>By Mikhail Angelov · MIT License</p>
          <button type="button" onClick={() => void openRepository()}>View on GitHub</button>
        </div>}
        {dialogError && <p class="error" role="alert">{dialogError}</p>}
        <div class="actions dialog-actions">
          <button type="button" disabled={busy} onClick={closeDialog}>{dialog.kind === 'about' || dialog.kind === 'details' ? 'Close' : 'Cancel'}</button>
          {!['about', 'details'].includes(dialog.kind) && <button type="submit" disabled={busy}
            autoFocus={dialog.kind === 'remove'} class={dialog.kind === 'remove' ? 'remove' : 'primary'}>
            {dialog.kind === 'add' ? 'Add torrent' : dialog.kind === 'remove' ? 'Remove' : dialog.kind === 'recover' ? 'Check folder' : 'Save'}
          </button>}
        </div>
      </form>
    </dialog>}
  </main>
}

render(<App />, document.getElementById('app')!)
