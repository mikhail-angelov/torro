# Torro

Torro is a local BitTorrent client for macOS and Linux. It runs in your terminal, accepts magnet links and `.torrent` files, and resumes downloads when you reopen it. On macOS, you can also open `.torrent` files from Finder.

![Torro's startup screen with the alice.txt test torrent](assets/torro.png)

## Install

### Homebrew on macOS

These commands install Torro on Apple Silicon and Intel Macs after the first release is published to the shared tap.

```sh
brew install --cask mikhail-angelov/tap/torro
open -a Torro
```

Homebrew installs `Torro.app` and makes the `torro` command available. The app opens Torro in Terminal. The build is ad hoc signed, so macOS may ask you to confirm the first launch.

To open `.torrent` files by double-clicking, select one in Finder, press `⌘I`, choose Torro under **Open with**, then click **Change All…**.

### Release downloads

Download `torro-linux-amd64.tar.gz` or `torro-linux-arm64.tar.gz` from [Releases](https://github.com/mikhail-angelov/torro/releases) on Linux. Extract the archive and place the included `torro` executable on your `PATH`.

Releases also include macOS app and CLI archives. Use `SHA256SUMS` to verify downloads.

## Get started

Run `torro` and press `a`. Paste a magnet link or enter a path to a `.torrent` file, then press `Enter`. Downloads go to `~/Downloads/torro` by default. You can choose a folder for each torrent in the add form or change the default with `s`.

You can also pass a source from the shell. When Torro is already running, the command adds it to the current session.

```sh
torro './torrent with spaces.torrent'
torro 'magnet:?xt=urn:btih:…'
```

| Key | Action |
|---|---|
| `↑` / `↓` | Select a torrent |
| `a` | Add a torrent |
| `Enter` | View the data path and connection details |
| `Space` | Pause or resume |
| `d` | Remove a torrent from the list and keep its files |
| `s` | Change the default download folder |
| `?` | Show information about Torro |
| `q` / `Ctrl+C` | Quit and save the session |

Torro supports BitTorrent v1. Settings and session data are stored in `~/.torro/`. The torrent engine writes its log to `~/.torro/rain.log`.

## Build from source

You need Go 1.26.

```sh
go build -o torro ./cmd/torro
./torro
```

On macOS, install the Xcode Command Line Tools and run `make mac-app` to build `Torro.app`.

`go test ./...` runs the unit and integration tests. `go test -tags=e2e ./...` also runs end-to-end scenarios with a local tracker and peer.


## License

Torro's source code is available under the [MIT License](LICENSE).
