//go:build e2e

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"torro/internal/ipc"
	"torro/internal/store"
)

func TestE2E(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "torro")
	cmd := exec.Command("go", "build", "-tags=e2e", "-o", binary, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	for _, tc := range []struct {
		name string
		test func(*testing.T, workspace)
	}{
		{"download", testDownload},
		{"resume_and_duplicates", testResume},
		{"folder_recovery", testFolder},
		{"single_instance_and_errors", testInstances},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := os.MkdirTemp("", "torro-e2e-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(home) })
			tc.test(t, workspace{binary, home})
		})
	}
}

type workspace struct{ binary, home string }

func (w workspace) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, w.binary, args...)
	cmd.Dir = w.home
	cmd.Env = append(os.Environ(), "HOME="+w.home, "TERM=xterm-256color")
	return cmd
}

func (w workspace) cli(t *testing.T, wantError bool, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	output, err := w.command(ctx, args...).CombinedOutput()
	if (err != nil) != wantError {
		t.Fatalf("CLI %q: %v\n%s", args, err, output)
	}
	return string(output)
}

func (w workspace) paths(t *testing.T) store.Paths {
	t.Helper()
	p, err := store.Open(w.home)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (w workspace) item(t *testing.T, f fixture) store.Torrent {
	t.Helper()
	s, err := w.paths(t).Load()
	if err != nil {
		t.Fatal(err)
	}
	return s.Torrents[f.key]
}

func (w workspace) dataPath(f fixture, folder, file string) string {
	if len(f.files) > 1 || f.files[0].name != f.name {
		return filepath.Join(folder, f.key, f.name, file)
	}
	return filepath.Join(folder, f.key, file)
}

func (w workspace) checkData(t *testing.T, f fixture, folder string) {
	t.Helper()
	offset := 0
	for _, file := range f.files {
		want := sha256.Sum256(f.data[offset : offset+file.size])
		path := w.dataPath(f, folder, file.name)
		waitFor(t, "SHA-256 "+path, func() bool {
			got, err := os.ReadFile(path)
			return err == nil && sha256.Sum256(got) == want
		})
		offset += file.size
	}
}

type terminal struct {
	cmd     *exec.Cmd
	file    *os.File
	exited  chan struct{}
	readEnd chan struct{}
	err     error
	mu      sync.Mutex
	output  bytes.Buffer
}

func (w workspace) start(t *testing.T, args ...string) *terminal {
	t.Helper()
	cmd := w.command(context.Background(), args...)
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 110})
	if err != nil {
		t.Fatal(err)
	}
	term := &terminal{cmd: cmd, file: file, exited: make(chan struct{}), readEnd: make(chan struct{})}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-term.exited
		_ = file.Close()
	})
	go func() {
		defer close(term.readEnd)
		var buf [4096]byte
		for {
			n, err := file.Read(buf[:])
			term.mu.Lock()
			_, _ = term.output.Write(buf[:n])
			term.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		term.err = cmd.Wait()
		close(term.exited)
	}()
	return term
}

func (p *terminal) text() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.output.String()
}

func (p *terminal) see(t *testing.T, needle string, from int) {
	t.Helper()
	deadline := time.Now().Add(9 * time.Second)
	for {
		text := p.text()
		if strings.Contains(ansi.Strip(text[min(from, len(text)):]), needle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q missing from the TUI\n%s", needle, ansi.Strip(text[max(0, len(text)-4500):]))
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func (p *terminal) send(t *testing.T, keys string) {
	t.Helper()
	if _, err := io.WriteString(p.file, keys); err != nil {
		t.Fatal(err)
	}
}

func paste(s string) string { return "\x1b[200~" + s + "\x1b[201~" }

func (p *terminal) add(t *testing.T, source string) {
	t.Helper()
	from := len(p.text())
	p.send(t, "a")
	p.see(t, "Magnet link", from)
	p.send(t, paste(source)+"\r")
}

func (p *terminal) quit(t *testing.T, key string) {
	t.Helper()
	p.send(t, key)
	select {
	case <-p.exited:
		if p.err != nil {
			t.Fatalf("exit: %v\n%s", p.err, ansi.Strip(p.text()))
		}
	case <-time.After(8 * time.Second):
		t.Fatal("Torro did not exit")
	}
	waitFor(t, "terminal restored", func() bool { return strings.Contains(p.text(), "\x1b[?1049l") })
}

func waitFor(t *testing.T, detail string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", detail)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func testDownload(t *testing.T, w workspace) {
	tr := tracker(t)
	single := makeFixture(t, w.home, "sample.torrent", "single.txt", tr.url, fixtureFile{"single.txt", 2 * pieceSize})
	multi := makeFixture(t, w.home, "bundle.torrent", "bundle", tr.url,
		fixtureFile{"nested/first.txt", pieceSize - 32}, fixtureFile{"nested/deeper/second.txt", pieceSize + 32})
	tr.peer(t, single, 2, false)
	peer := tr.peer(t, multi, 2, true)
	ui := w.start(t)
	ui.see(t, "No torrents yet", 0)
	ui.add(t, single.path)
	ui.see(t, single.name, 0)
	folder := filepath.Join(w.home, "Downloads", "torro")
	w.checkData(t, single, folder)
	ui.add(t, multi.magnet)
	ui.see(t, "Getting metadata", 0)
	waitFor(t, "peer received the metadata request", peer.askedMeta.Load)
	from := len(ui.text())
	if err := pty.Setsize(ui.file, &pty.Winsize{Rows: 20, Cols: 75}); err != nil {
		t.Fatal(err)
	}
	ui.see(t, "Seeds 1", from)
	ui.see(t, "Peers 1", from)
	from = len(ui.text())
	tr.seeds.Store(37)
	tr.leeches.Store(42)
	ui.see(t, "37", from)
	ui.see(t, "42", from)
	tr.stopDelay.Store(int64(750 * time.Millisecond))
	ui.send(t, "\x1b[B ")
	waitFor(t, "magnet paused", func() bool { return !w.item(t, multi).Active })
	ui.send(t, " ")
	waitFor(t, "magnet resumed", func() bool { return w.item(t, multi).Active })
	close(peer.metadata)
	tr.stopDelay.Store(0)
	w.checkData(t, multi, folder)
	ui.see(t, multi.name, 0)
	ui.quit(t, "\x03")
	reopened := w.start(t)
	reopened.see(t, single.name, 0)
	reopened.see(t, multi.name, 0)
	reopened.see(t, "Seeding", 0)
	reopened.quit(t, "q")
}

func testResume(t *testing.T, w workspace) {
	tr := tracker(t)
	a := makeFixture(t, w.home, "active.torrent", "active.txt", tr.url, fixtureFile{"active.txt", 2 * pieceSize})
	b := makeFixture(t, w.home, "paused.torrent", "paused.txt", tr.url, fixtureFile{"paused.txt", 2 * pieceSize})
	peerA, peerB := tr.peer(t, a, 1, false), tr.peer(t, b, 1, false)
	ui := w.start(t, a.path)
	ui.see(t, a.name, 0)
	w.cli(t, false, b.path)
	ui.see(t, b.name, 0)
	folder := filepath.Join(w.home, "Downloads", "torro")
	for _, f := range []fixture{a, b} {
		waitFor(t, "first piece of "+f.name, func() bool {
			data, err := os.ReadFile(w.dataPath(f, folder, f.name))
			return err == nil && len(data) == pieceSize && bytes.Equal(data, f.data[:pieceSize])
		})
	}
	ui.see(t, "50.0%", 0)
	ui.send(t, "\x1b[B ")
	waitFor(t, "pause saved in settings", func() bool { return !w.item(t, b).Active })
	ui.see(t, "Paused", 0)
	ui.quit(t, "q")
	for _, p := range []*peerFixture{peerA, peerB} {
		p.available.Store(2)
		p.resetRequests()
	}
	ui = w.start(t)
	dataPath := w.dataPath(b, folder, "")
	cols := max(110, ansi.StringWidth(dataPath)+1)
	if err := pty.Setsize(ui.file, &pty.Winsize{Rows: 24, Cols: uint16(cols)}); err != nil {
		t.Fatal(err)
	}
	ui.see(t, "Paused", 0)
	w.checkData(t, a, folder)
	if requests := peerB.requested(); len(requests) != 0 {
		t.Fatalf("paused torrent requested pieces: %v", requests)
	}
	w.cli(t, false, b.path)
	ui.add(t, b.magnet)
	ui.send(t, "\x1b[B")
	from := len(ui.text())
	ui.send(t, "\r")
	ui.see(t, "Data path", from)
	ui.see(t, dataPath, from)
	if item := w.item(t, b); item.Active || item.Dir != filepath.Join(folder, b.key) {
		t.Fatalf("duplicate changed torrent state: %+v", item)
	}
	from = len(ui.text())
	ui.send(t, "\x1b")
	ui.see(t, "Navigate", from)
	ui.send(t, " ")
	w.checkData(t, b, folder)
	for _, p := range []*peerFixture{peerA, peerB} {
		requests := p.requested()
		if len(requests) == 0 {
			t.Fatal("no requests for missing pieces")
		}
		for _, n := range requests {
			if n != 1 {
				t.Fatalf("re-requested a verified piece: %v", requests)
			}
		}
	}
	from = len(ui.text())
	ui.send(t, "d")
	ui.see(t, "Remove torrent", from)
	ui.send(t, "\r")
	waitFor(t, "torrent removed from the list", func() bool { return w.item(t, b).Dir == "" })
	w.checkData(t, b, folder)
	ui.quit(t, "q")
	ui = w.start(t)
	ui.see(t, a.name, 0)
	if strings.Contains(ansi.Strip(ui.text()), b.name) {
		t.Fatal("removed torrent reappeared")
	}
	ui.quit(t, "q")
}

func testFolder(t *testing.T, w workspace) {
	tr := tracker(t)
	f := makeFixture(t, w.home, "folder.torrent", "folder.txt", tr.url, fixtureFile{"folder.txt", 2 * pieceSize})
	peer := tr.peer(t, f, 1, false)
	ui := w.start(t, f.path)
	ui.see(t, "50.0%", 0)
	old := w.item(t, f).Dir
	ui.quit(t, "q")
	backup := old + "-away"
	if err := os.Rename(old, backup); err != nil {
		t.Fatal(err)
	}

	ui = w.start(t)
	ui.see(t, "f Choose another folder", 0)
	from := len(ui.text())
	ui.send(t, "f")
	ui.see(t, "Current path", from)
	from = len(ui.text())
	ui.send(t, "\x1b")
	ui.see(t, "f Choose another folder", from)
	if got := w.item(t, f).Dir; got != old {
		t.Fatalf("Esc changed the path: %s", got)
	}
	if err := os.Rename(backup, old); err != nil {
		t.Fatal(err)
	}
	from = len(ui.text())
	ui.send(t, "r")
	ui.see(t, "50.0%", from)
	ui.quit(t, "q")
	if err := os.Rename(old, backup); err != nil {
		t.Fatal(err)
	}

	ui = w.start(t)
	ui.see(t, "f Choose another folder", 0)
	newFolder := filepath.Join(w.home, "new data")
	newRoot := filepath.Join(newFolder, f.key)
	if err := os.MkdirAll(newRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newRoot, f.name), f.data[:pieceSize], 0600); err != nil {
		t.Fatal(err)
	}
	peer.available.Store(2)
	peer.resetRequests()
	changeFolderUI(t, ui, newFolder)
	w.checkData(t, f, newFolder)
	for _, n := range peer.requested() {
		if n != 1 {
			t.Fatalf("requested a reused piece: %v", peer.requested())
		}
	}
	ui.send(t, " ")
	waitFor(t, "pause before changing folders", func() bool { return !w.item(t, f).Active })
	ui.quit(t, "q")
	if err := os.Rename(newRoot, newRoot+"-away"); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(w.home, "empty")
	ui = w.start(t)
	ui.see(t, "f Choose another folder", 0)
	peer.resetRequests()
	from = len(ui.text())
	changeFolderUI(t, ui, empty)
	waitFor(t, "verification of the empty folder", func() bool {
		item := w.item(t, f)
		return !item.Verify && !item.Active && item.Dir == filepath.Join(empty, f.key)
	})
	ui.see(t, "0.0%", from)
	if requests := peer.requested(); len(requests) != 0 {
		t.Fatalf("paused torrent requested pieces: %v", requests)
	}
	ui.quit(t, "q")
}

func changeFolderUI(t *testing.T, ui *terminal, folder string) {
	t.Helper()
	from := len(ui.text())
	ui.send(t, "f")
	ui.see(t, "Current path", from)
	ui.send(t, "\x01\x0b"+paste(folder)+"\r")
}

func testInstances(t *testing.T, w workspace) {
	tr := tracker(t)
	a := makeFixture(t, w.home, "Тест [один].torrent", "one.txt", tr.url, fixtureFile{"one.txt", pieceSize})
	b := makeFixture(t, w.home, "second file.torrent", "two.txt", tr.url, fixtureFile{"two.txt", pieceSize})
	c := makeFixture(t, w.home, "terminal.torrent", "three.txt", tr.url, fixtureFile{"three.txt", pieceSize})
	d := makeFixture(t, w.home, "finder.torrent", "four.txt", tr.url, fixtureFile{"four.txt", pieceSize})
	first := w.start(t, filepath.Base(a.path))
	second := w.start(t, filepath.Base(b.path))
	var ui, caller *terminal
	select {
	case <-first.exited:
		ui, caller = second, first
	case <-second.exited:
		ui, caller = first, second
	case <-time.After(10 * time.Second):
		t.Fatal("both processes are still running")
	}
	if caller.err != nil {
		t.Fatalf("second CLI process: %v\n%s", caller.err, caller.text())
	}
	ui.see(t, a.name, 0)
	ui.see(t, b.name, 0)
	if got := w.cli(t, false); !strings.Contains(got, "already running") {
		t.Fatalf("second process response: %s", got)
	}

	folder := filepath.Join(w.home, "saved downloads")
	ui.send(t, "s")
	ui.see(t, "Default download folder", 0)
	ui.send(t, "\x01\x0b"+paste(folder)+"\r")
	waitFor(t, "settings saved", func() bool {
		settings, err := w.paths(t).Load()
		return err == nil && settings.DefaultDir == folder
	})
	w.cli(t, false, c.path)
	w.cli(t, false, "--finder", "/unused/Torro.command", d.path)
	if item := w.item(t, a); filepath.Dir(item.Dir) == folder {
		t.Fatalf("existing path changed: %+v", item)
	}
	for _, f := range []fixture{c, d} {
		if item := w.item(t, f); filepath.Dir(item.Dir) != folder {
			t.Fatalf("new path was not applied: %+v", item)
		}
	}
	bad := filepath.Join(w.home, "invalid.torrent")
	if err := os.WriteFile(bad, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := w.cli(t, true, bad); !strings.Contains(got, "invalid .torrent") {
		t.Fatalf("CLI error: %s", got)
	}
	w.cli(t, true, "--finder", "/unused/Torro.command", bad)
	ui.see(t, "Finder error", 0)
	if err := ui.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-ui.exited
	paths := w.paths(t)
	if _, err := os.Stat(paths.Socket); err != nil {
		t.Fatalf("socket after forced exit: %v", err)
	}
	if ipc.Ready(context.Background(), paths.Socket) {
		t.Fatal("stale socket responded")
	}
	ui = w.start(t, bad)
	ui.see(t, "invalid .torrent", 0)
	ui.see(t, a.name, 0)
	ui.see(t, b.name, 0)
	ui.quit(t, "q")
}
