# Torro

Torro is a desktop BitTorrent client for macOS and Linux. It downloads and seeds BitTorrent v1 torrents from `.torrent` files and magnet links. The window shows transfer speeds, progress, peer counts, tracker statistics and estimated time remaining.

![Torro on macOS showing one completed transfer, alice.txt, paused at 100%](docs/screenshot.png)

## Install

### macOS

```sh
brew install --cask mikhail-angelov/tap/torro
open -a Torro
```

The desktop release will replace the terminal release in the same cask. You can also download the ZIP for your Mac from [GitHub Releases](https://github.com/mikhail-angelov/torro/releases) and move Torro to Applications. To set it as the handler for torrent files, select a `.torrent` in Finder, press **⌘I**, choose **Torro** under **Open with**, then click **Change All…**.

### Linux

Extract the archive for your architecture from [GitHub Releases](https://github.com/mikhail-angelov/torro/releases) and run `./torro` from the extracted directory. Keep the files in that directory together. The app requires WebKitGTK 4.1 and GTK 3.

## Use Torro

1. Select **Add torrent**, choose a `.torrent` file or paste a BitTorrent v1 magnet link.
2. Confirm the download folder. Set the default in **Settings**.
3. Use the actions in a transfer row to see its data path and tracker statistics, pause or resume it, or remove it from the list. Removing a transfer keeps the files on disk.

Click a row or use ↑ and ↓ to select it. Hold Shift to select a range, or hold Command on macOS and Ctrl on Linux to toggle individual rows. Space pauses the selection or resumes it when everything is paused. Delete opens one confirmation for the selected transfers.

From a shell, `torro "./example.torrent"` opens or reuses the desktop window and exits after receiving the add result. The macOS cask installs that command. In an extracted Linux package, use `./executables/torro-engine "./example.torrent"` for the same behavior. Torro asks before adding magnet links opened by another app. Trackers and peers must use public network addresses. Closing Torro stops transfers. The app verifies the existing files and resumes active transfers on the next launch. A paused transfer stays paused.

The default download folder is `~/Downloads/torro`. Files and torrent folders keep their original names directly inside the selected download folder. On startup, Torro moves existing downloads out of their hash directories when the destination is free. The desktop session and diagnostic log are stored in `~/.torro/desktop-session.json` and `~/.torro/desktop.log`.

## Build

Install [Bun](https://bun.com/) 1.4.5 and [Tiny.js](https://tinyjs.app/) 0.67.0. On macOS, Tiny.js requires macOS 15 or later. On Linux, install GTK 3 and WebKitGTK 4.1.

```sh
bun install --frozen-lockfile --ignore-scripts
bun run lint
bun run check
bun run test
bun run build
```

Open `dist/Torro.app` on macOS or run `dist/torro` on Linux. `bun run dev` runs the window from the checkout. Users of the packaged app do not need Bun or Tiny.js installed.

Torro uses Tiny.js and Preact for the window. The TypeScript engine runs in a separate bundled Bun process with WebTorrent. It handles multiple TCP peers concurrently and supports HTTP(S)/UDP trackers and DHT.

## Releases

Run `bun run package` after building to create and check the archive for your platform in `release/`. CI runs the linter, type checker, tests, build and packaging on macOS for Apple Silicon and Intel, and on Linux for ARM64 and x86-64. A release tag matches the versions in `package.json` and `tinyjs.json`. GitHub publishes the archives and their SHA256 checksums after all builds pass, then updates the external Homebrew tap using `HOMEBREW_TAP_TOKEN`. Pre-releases are available on GitHub Releases. The cask tracks stable releases.

The macOS archives are ad hoc signed. GitHub distributes a ZIP for each supported architecture.

## License

Torro is maintained by Mikhail Angelov and distributed under the [MIT License](LICENSE).
