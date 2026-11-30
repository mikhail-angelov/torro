# Torro MVP tasks

Sources are [spec.md](spec.md) and [library-research.md](library-research.md).

## 1. Project setup
- Pin Go 1.26, Rain v2.5.2, Bubble Tea v2.2.0, and Bubbles v2.2.2 in `go.mod`.
- Use `cmd/torro`, `internal/{id,store,ipc,engine,tui,app}`, `mac`, and `Makefile`.
- **Acceptance** — `go build ./...` passes.

## 2. Torrent identifier
- Normalize the BitTorrent v1 info hash. Calculate it from the raw `info` bytes in a `.torrent` file or read it from a magnet link's `btih` field. Hex and Base32 forms produce the same ID.
- Show clear errors for invalid sources and v2-only torrents using `btmh` or `b4a`.
- **Acceptance** — tests cover matching hex and Base32 identifiers, v2-only torrents, and malformed inputs.

## 3. Settings and locks in `~/.torro/`
- Store `session.db`, `settings.json`, the socket, and the two `flock` files for launch and session ownership.
- Default the download folder to `~/Downloads/torro`.
- **Acceptance** — tests create and read settings and check locking in a temporary home directory.

## 4. Unix socket and single-instance startup
- Use a Unix socket with mode `0600`. The add request can succeed, return a duplicate result, or return an error.
- Acquire the launch lock, recheck the socket and session owner, and use a timeout while waiting for readiness.
- Remove a stale socket while holding the session lock.
- **Acceptance** — tests cover concurrent adds from two processes, stale socket cleanup, and timeouts.

## 5. Rain engine integration
- Set `ResumeOnStartup: false` and `RPCEnabled: false`, and use `~/.torro/session.db`.
- Resolve the source ID and check for a duplicate before saving the download path or starting Rain. Add the source with `AddTorrent` or `AddURI`.
- Resolve storage through `storage.Provider` using the saved folder and `DataDirIncludesTorrentID`.
- Pause with `Torrent.Stop()`, resume with `Start()`, and remove with `RemoveTorrent(id, keepData=true)`.
- Verify data after a folder change with `Verify` and persist a flag indicating that verification is needed.
- Include the name, status, progress, speeds, and seed and leecher counts from the last successful tracker response. Display `—` for ETA if the torrent is paused, complete, waiting for metadata, in an error state, or has zero download speed.
- **Acceptance** — integration tests use a temporary session to check paths by ID, recovery from a missing folder, duplicate addition, pausing, and removal that keeps files.

## 6. TUI
- Show the name, status, progress, download and upload speeds, seeds, leechers, and a duration such as `12 min` or `1 h 20 min` for ETA.
- Use `a` to add a magnet link or file with a default folder, `Esc` to cancel, `Enter` to view the data path, `Space` to pause or resume, `d` to confirm removal, and `q` or `Ctrl+C` to quit.
- Refresh the snapshot about once a second. Sort by time added and ID, and track selection by ID.
- Let users change the default folder and choose another folder when a torrent's folder is inaccessible. Canceling preserves the previous path.
- Preserve the current selection and torrent settings when a user adds a duplicate.
- **Acceptance** — model tests cover state changes, rendering, ETA and placeholders, and the TUI runs manually.

## 7. CLI
- `torro` opens the TUI. If Torro is already running, print a message and exit.
- `torro <file.torrent>` forwards the request to a running instance and waits for its reply, or opens the TUI if Torro is closed. Resolve relative paths from the caller's working directory.
- The internal mode used by `.command` acquires the session lock directly.
- **Acceptance** — CLI tests cover an existing instance, adding a torrent, relative paths, and invalid sources.

## 8. Torro.app for macOS
- The Swift/AppKit wrapper handles launches with and without files, queues `openFiles` events off the main thread, and acknowledges them when Torro replies.
- Describe the `.torrent` extension in `UTImportedTypeDeclarations` and `CFBundleDocumentTypes` in `Info.plist`.
- The `.command` script locates the Go binary inside the bundle without relying on `PATH`. The wrapper sends file names as socket data.
- `make mac-app` uses the Xcode Command Line Tools to build the binary, wrapper, plist, and launcher.
- **Acceptance** — `make mac-app` builds a valid bundle, and `plutil` and `codesign --verify` pass locally.

## 9. Tests and acceptance
- Run `go build ./...` and `go test ./...` on macOS and Linux.
- Run E2E tests with `go test -tags=e2e`, using temporary home directories, a local tracker, a controlled peer, and a pseudoterminal.
  - Download single-file and multifile torrents through a `.torrent` file and a magnet link. Check nested paths and SHA-256 hashes.
  - Resume downloads after restart, including pause and resume, without requesting pieces that were already verified.
  - Recover from a missing folder and test folder selection, verification, and cancellation.
  - Add duplicates through the CLI and TUI and verify that state is preserved.
  - Verify single-instance startup from two processes, including a relative path with special characters and a stale socket.
- **Acceptance** — all scenarios pass without public torrent network access.
