package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cenkalti/rain/v2/torrent"

	"torro/internal/engine"
	"torro/internal/id"
	"torro/internal/ipc"
	"torro/internal/store"
	"torro/internal/tui"
)

const launchTimeout = 20 * time.Second

// ErrFinderAdd means the open TUI has already displayed the source error.
var ErrFinderAdd = errors.New("could not add torrent to the running Torro instance")

func Run(ctx context.Context, args []string, out io.Writer, config torrent.Config) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, "Torro — a local BitTorrent client\nUsage: torro [file.torrent | magnet-link]")
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	paths, err := store.Open(home)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		switch args[0] {
		case "--session":
			if len(args) != 1 {
				return errors.New("invalid session arguments")
			}
			owner, err := ipc.TryLock(paths.SessionLock)
			if err != nil {
				return err
			}
			if owner == nil {
				return errors.New("Torro is already running")
			}
			return runSession(ctx, paths, owner, nil, "", config)
		case "--finder":
			if len(args) < 2 {
				return errors.New("missing path to Torro.command")
			}
			return finder(ctx, paths, args[1], args[2:])
		}
	}
	if len(args) > 1 {
		return errors.New("usage: torro [file.torrent | magnet-link]")
	}
	var source string
	if len(args) == 1 {
		source, err = resolveSource(args[0], paths.Home)
		if err != nil {
			return err
		}
	}
	wait, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	launch, owner, err := prepareLaunch(wait, paths)
	if err != nil {
		return err
	}
	if owner != nil {
		cancel()
		return runSession(ctx, paths, owner, launch.Close, source, config)
	}
	_ = launch.Close()
	if source == "" {
		fmt.Fprintln(out, "Torro is already running.")
		return nil
	}
	_, err = forward(ctx, paths, ipc.Request{Source: source})
	return err
}

func resolveSource(value, home string) (string, error) {
	if id.IsMagnet(value) {
		return value, nil
	}
	return id.Absolute(value, home)
}

// The launch lock serializes the decision to start a UI. The session lock
// protects Rain and allows the Terminal child to start while Finder waits.
func prepareLaunch(ctx context.Context, paths store.Paths) (*ipc.Lock, *ipc.Lock, error) {
	launch, err := ipc.WaitLock(ctx, paths.LaunchLock)
	if err != nil {
		return nil, nil, fmt.Errorf("waiting for Torro to start: %w", err)
	}
	retry := time.NewTicker(50 * time.Millisecond)
	defer retry.Stop()
	for {
		if ipc.Ready(ctx, paths.Socket) {
			return launch, nil, nil
		}
		if err := ctx.Err(); err != nil {
			_ = launch.Close()
			return nil, nil, fmt.Errorf("waiting for the Torro session: %w", err)
		}
		// The socket is also absent during shutdown, when the session
		// lock will become available without another socket appearing.
		owner, err := ipc.TryLock(paths.SessionLock)
		if err != nil {
			_ = launch.Close()
			return nil, nil, err
		}
		if owner != nil {
			return launch, owner, nil
		}
		select {
		case <-retry.C:
		case <-ctx.Done():
		}
	}
}

func finder(ctx context.Context, paths store.Paths, command string, files []string) error {
	for _, file := range files {
		if !filepath.IsAbs(file) {
			return errors.New("Finder must provide an absolute path")
		}
	}
	wait, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	launch, owner, err := prepareLaunch(wait, paths)
	if err != nil {
		return err
	}
	defer launch.Close()
	if owner != nil {
		// The .command child acquires the session lock itself.
		_ = owner.Close()
		output, err := exec.CommandContext(wait, "/usr/bin/open", "-a", "Terminal", command).CombinedOutput()
		if err != nil {
			return fmt.Errorf("could not open Terminal: %w %s", err, output)
		}
		if err := ipc.WaitReady(wait, paths.Socket); err != nil {
			return err
		}
	}
	addFailed := false
	for _, file := range files {
		reply, err := forward(ctx, paths, ipc.Request{Source: file, Finder: true})
		if reply.Error != "" {
			addFailed = true
			continue
		}
		if err != nil {
			return err
		}
	}
	if addFailed {
		return ErrFinderAdd
	}
	return nil
}

func forward(ctx context.Context, paths store.Paths, req ipc.Request) (ipc.Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	reply, err := ipc.Call(ctx, paths.Socket, req)
	if err != nil {
		return reply, fmt.Errorf("no response from Torro: %w", err)
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

func runSession(ctx context.Context, paths store.Paths, owner *ipc.Lock, ready func() error, initial string, config torrent.Config) (err error) {
	defer owner.Close()
	if ready != nil {
		defer func() {
			if ready != nil {
				_ = ready()
			}
		}()
	}
	client, err := engine.Open(paths, config)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	program := tea.NewProgram(tui.New(client, initial), tea.WithContext(ctx))
	server, err := ipc.Listen(paths.Socket, func(req ipc.Request) ipc.Reply {
		if req.Source == "" {
			return ipc.Reply{}
		}
		duplicate, err := client.Add(req.Source, "")
		if err != nil {
			if req.Finder {
				go program.Send(tui.Notice("Finder error: " + err.Error()))
			}
			return ipc.Reply{Error: err.Error()}
		}
		return ipc.Reply{Duplicate: duplicate}
	})
	if err != nil {
		return fmt.Errorf("Torro socket: %w", err)
	}
	defer server.Close()
	if ready != nil {
		_ = ready()
		ready = nil
	}
	_, err = program.Run()
	if ctx.Err() != nil && errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}
