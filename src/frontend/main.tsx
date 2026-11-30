import { render } from 'preact'
import { useEffect, useRef, useState } from 'preact/hooks'
import { message, type Command, type Commands, type Snapshot, type TorrentRow } from '../shared/types'
import './style.css'

type Dialog = { kind: 'add' | 'settings' | 'about' } | { kind: 'recover' | 'details' | 'remove'; row: TorrentRow }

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

function App() {
  const [snapshot, setSnapshot] = useState<Snapshot>()
  const [dialog, setDialog] = useState<Dialog>()
  const [source, setSource] = useState('')
  const [folder, setFolder] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [dialogError, setDialogError] = useState('')
  const [dismissed, setDismissed] = useState('')
  const dialogElement = useRef<HTMLDialogElement>(null)

  const torrents = snapshot?.torrents ?? []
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
    setDialog(undefined)
  }

  async function apply(action: () => Promise<unknown>, fromDialog = false) {
    if (busy) return
    setBusy(true)
    setDialogError('')
    setError('')
    setDismissed('')
    try {
      await action()
      setSnapshot(await call('snapshot', null))
      if (fromDialog) setDialog(undefined)
    } catch (error) {
      if (fromDialog) setDialogError(message(error))
      else setError(message(error))
    } finally {
      setBusy(false)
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
      case 'remove': return apply(() => call('remove', { id: dialog.row.id }), true)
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
    : dialog?.kind === 'remove' ? 'Remove torrent?'
    : 'About Torro'

  return <main>
    <header class="topbar">
      <div class="brand"><img class="brand-icon" src="./icon.png" alt="" width="36" height="36" /><h1>Torro</h1></div>
      <div class="actions">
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

    <section class="transfer-list" aria-labelledby="transfer-title">
      <div class="section-heading">
        <h2 id="transfer-title">Transfers <span>{torrents.length}</span></h2>
        <div class="rates" aria-label="Total transfer speeds">
          <span>↓ {speed(downloads)}</span><span>↑ {speed(uploads)}</span>
        </div>
      </div>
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
        <tbody>{torrents.map(row => {
          const pauseLabel = row.paused ? 'Resume' : 'Pause'
          return <tr key={row.id}>
            <td><span class="torrent-name" onDblClick={() => openDialog({ kind: 'details', row })} title={row.name}>{row.name}</span></td>
            <td title={row.error ?? row.status}><span class={'state ' + statusClass(row)}>{row.status}</span></td>
            <td><div class="progress"><progress max="1" value={row.progress ?? 0} aria-label={row.name + ' progress'} /><span>{percentage(row.progress)}</span></div></td>
            <td>{speed(row.down)}</td><td>{speed(row.up)}</td><td>{row.peers}</td><td>{eta(row.eta)}</td>
            <td><div class="row-actions">
              <button type="button" class="row-action details-action" aria-label={'Details for ' + row.name} title="Details"
                onClick={() => openDialog({ kind: 'details', row })}><span aria-hidden="true">ⓘ</span></button>
              {(!row.error || !row.paused) && <button type="button" class="row-action pause-action" disabled={busy}
                aria-label={pauseLabel + ' ' + row.name} title={pauseLabel}
                onClick={() => void apply(() => call('pause', { id: row.id, paused: !row.paused }))}>
                <span aria-hidden="true">{row.paused ? '▶︎' : '⏸︎'}</span>
              </button>}
              {row.error && <button type="button" class="row-action recover-action" disabled={busy}
                aria-label={'Choose download folder for ' + row.name} title="Choose download folder"
                onClick={() => openDialog({ kind: 'recover', row })}><span class="folder-icon" aria-hidden="true" /></button>}
              <button type="button" class="row-action remove-action remove" aria-label={'Remove ' + row.name} title="Remove"
                onClick={() => openDialog({ kind: 'remove', row })}><span class="trash-icon" aria-hidden="true" /></button>
            </div></td>
          </tr>
        })}</tbody>
      </table></div> : <div class="empty">
        <span class="empty-icon" aria-hidden="true">↓</span>
        <h2>{snapshot ? 'No transfers' : notice ? 'Torro could not start' : 'Starting Torro…'}</h2>
        {snapshot && <p>Open a .torrent file or paste a magnet link to get started.</p>}
      </div>}
    </section>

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
        {dialog.kind === 'remove' && <p>Remove <strong>{dialog.row.name}</strong> from the list? Downloaded files will stay on disk.</p>}
        {dialog.kind === 'about' && <div class="about">
          <p>Torro is a local BitTorrent client for macOS and Linux.</p>
          <p>By Mikhail Angelov · MIT License</p>
          <button type="button" onClick={() => void openRepository()}>View on GitHub</button>
        </div>}
        {dialogError && <p class="error" role="alert">{dialogError}</p>}
        <div class="actions dialog-actions">
          <button type="button" disabled={busy} onClick={closeDialog}>{dialog.kind === 'about' || dialog.kind === 'details' ? 'Close' : 'Cancel'}</button>
          {!['about', 'details'].includes(dialog.kind) && <button type="submit" disabled={busy} class={dialog.kind === 'remove' ? 'remove' : 'primary'}>
            {dialog.kind === 'add' ? 'Add torrent' : dialog.kind === 'remove' ? 'Remove' : dialog.kind === 'recover' ? 'Check folder' : 'Save'}
          </button>}
        </div>
      </form>
    </dialog>}
  </main>
}

render(<App />, document.getElementById('app')!)
