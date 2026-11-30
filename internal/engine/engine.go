package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cenkalti/log"
	"github.com/cenkalti/rain/v2/torrent"

	"torro/internal/id"
	"torro/internal/store"
)

type Engine struct {
	mu       sync.Mutex
	paths    store.Paths
	settings store.Settings
	session  *torrent.Session
	log      *log.WriterHandler
	folders  folders
	faults   map[string]fault
	trackers map[string]trackerCounts
	checks   map[string]struct{}
	restarts map[string]struct{}
	done     chan struct{}
	exit     chan struct{}
	closed   bool
}

type fault struct {
	err    error
	folder bool
}

var errClosed = errors.New("Torro is shutting down")

func Open(paths store.Paths, config torrent.Config) (*Engine, error) {
	settings, err := paths.Load()
	if err != nil {
		return nil, err
	}
	e := &Engine{
		paths: paths, settings: settings, folders: make(folders),
		faults: make(map[string]fault), trackers: make(map[string]trackerCounts),
		checks: make(map[string]struct{}), restarts: make(map[string]struct{}), done: make(chan struct{}), exit: make(chan struct{}),
	}
	for key, item := range settings.Torrents {
		e.folders[key] = &torrentStorage{dir: item.Dir}
	}

	config.Database = paths.Database
	config.DataDir = paths.Dir
	config.DataDirIncludesTorrentID = true
	config.FilePermissions = 0700
	config.MaxOpenFiles = 0
	config.ResumeOnStartup = false
	config.RPCEnabled = false
	config.MaxTorrentSize = id.MaxTorrentSize
	config.CustomStorage = e.folders
	var logOutput io.Writer = io.Discard
	if file, err := os.OpenFile(filepath.Join(paths.Dir, "rain.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
		logOutput = file
	}
	e.log = log.NewWriterHandler(logOutput)
	config.CustomLogHandler = e.log
	e.session, err = torrent.NewSession(config)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("Rain session: %w", err), e.log.Close())
	}
	if err := e.restore(); err != nil {
		return nil, errors.Join(err, e.session.Close(), e.log.Close())
	}
	go e.advance()
	return e, nil
}

func (e *Engine) restore() error {
	changed := false
	for key, item := range e.settings.Torrents {
		t := e.session.GetTorrent(key)
		if item.Removing && t != nil {
			if err := e.session.RemoveTorrent(key, true); err != nil {
				return err
			}
			t = nil
		}
		if t == nil {
			delete(e.settings.Torrents, key)
			delete(e.folders, key)
			changed = true
		}
	}
	if changed {
		if err := e.paths.Save(e.settings); err != nil {
			return err
		}
	}
	for _, t := range e.session.ListTorrents() {
		_ = e.ready(t)
	}
	return nil
}

func (e *Engine) Close() error {
	e.mu.Lock()
	e.closed = true
	close(e.done)
	e.mu.Unlock()
	<-e.exit
	return errors.Join(e.session.Close(), e.log.Close())
}

func (e *Engine) SetDefault(path string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errClosed
	}
	dir, err := id.Absolute(path, e.paths.Home)
	if err != nil {
		return err
	}
	if err := makeDir(dir, false); err != nil {
		return err
	}
	settings := e.settings
	settings.DefaultDir = dir
	if err := e.paths.Save(settings); err != nil {
		return err
	}
	e.settings = settings
	return nil
}

// Add returns whether the source was already in the session.
func (e *Engine) Add(value, folder string) (bool, error) {
	source, err := id.Read(value, e.paths.Home)
	if err != nil {
		return false, err
	}
	t, err := e.add(source, folder)
	if err != nil {
		return false, err
	}
	if t == nil {
		return true, nil
	}
	return false, e.waitForAllocation(t)
}

func (e *Engine) add(source id.Source, folder string) (*torrent.Torrent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, errClosed
	}
	if e.session.GetTorrent(source.ID) != nil {
		return nil, nil
	}
	if folder == "" {
		folder = e.settings.DefaultDir
	}
	dir, err := e.makeTorrentDir(folder, source.ID)
	if err != nil {
		return nil, err
	}
	if err := e.saveTorrent(source.ID, store.Torrent{Dir: dir, Active: true}); err != nil {
		return nil, err
	}
	e.folders[source.ID] = &torrentStorage{dir: dir}

	options := &torrent.AddTorrentOptions{ID: source.ID, Stopped: true}
	var t *torrent.Torrent
	if source.Magnet != "" {
		t, err = e.session.AddURI(source.Magnet, options)
	} else {
		t, err = e.session.AddTorrent(bytes.NewReader(source.Torrent), options)
	}
	if err != nil {
		delete(e.folders, source.ID)
		return nil, errors.Join(fmt.Errorf("could not add torrent: %w", err), e.forget(source.ID))
	}
	return t, e.ready(t)
}

// A file add can fail after Start while Rain opens its data files. A
// successful magnet add only starts the asynchronous metadata lookup.
func (e *Engine) waitForAllocation(t *torrent.Torrent) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		stats := t.Stats()
		if stats.Status != torrent.Allocating {
			return stats.Error
		}
		select {
		case <-e.done:
			return errClosed
		case <-t.NotifyClose():
			return errors.New("torrent was removed")
		case <-timer.C:
			return errors.New("Rain did not finish preparing the files in time")
		case <-ticker.C:
		}
	}
}

func (e *Engine) makeTorrentDir(folder, key string) (string, error) {
	dir, err := id.Absolute(folder, e.paths.Home)
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, key)
	return dir, makeDir(dir, true)
}

func (e *Engine) saveTorrent(key string, item store.Torrent) error {
	before, exists := e.settings.Torrents[key]
	e.settings.Torrents[key] = item
	if err := e.paths.Save(e.settings); err != nil {
		if exists {
			e.settings.Torrents[key] = before
		} else {
			delete(e.settings.Torrents, key)
		}
		return err
	}
	return nil
}

func (e *Engine) forget(key string) error {
	item, exists := e.settings.Torrents[key]
	delete(e.settings.Torrents, key)
	if err := e.paths.Save(e.settings); err != nil {
		if exists {
			e.settings.Torrents[key] = item
		}
		return err
	}
	return nil
}

func (e *Engine) torrent(key string) (*torrent.Torrent, error) {
	if e.closed {
		return nil, errClosed
	}
	if t := e.session.GetTorrent(key); t != nil {
		return t, nil
	}
	return nil, errors.New("torrent has already been removed")
}

func (e *Engine) Toggle(key string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.torrent(key)
	if err != nil {
		return err
	}
	item := e.settings.Torrents[key]
	item.Active = !item.Active
	if err := e.saveTorrent(key, item); err != nil {
		return err
	}
	if _, verifying := e.checks[key]; verifying {
		return nil
	}
	if item.Active {
		return e.ready(t)
	}
	delete(e.restarts, key)
	e.trackers[key] = latestCounts(e.trackers[key], t.Trackers())
	return t.Stop()
}

func (e *Engine) Remove(key string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := e.torrent(key); err != nil {
		return err
	}
	item := e.settings.Torrents[key]
	item.Removing = true
	if err := e.saveTorrent(key, item); err != nil {
		return err
	}
	if err := e.session.RemoveTorrent(key, true); err != nil {
		return err
	}
	delete(e.folders, key)
	delete(e.faults, key)
	delete(e.checks, key)
	delete(e.restarts, key)
	delete(e.trackers, key)
	return e.forget(key)
}

func (e *Engine) Retry(key string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.torrent(key)
	if err != nil {
		return err
	}
	return e.ready(t)
}

func (e *Engine) ChangeFolder(key, folder string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.torrent(key)
	if err != nil {
		return err
	}
	if t.Stats().Status != torrent.Stopped {
		return errors.New("wait for the torrent to stop")
	}
	dir, err := e.makeTorrentDir(folder, key)
	if err != nil {
		return err
	}
	item := e.settings.Torrents[key]
	if item.Dir != dir {
		item.Dir, item.Verify = dir, true
		if err := e.saveTorrent(key, item); err != nil {
			return err
		}
		e.folders[key].setCheck(dir, false)
	}
	return e.ready(t)
}

func (e *Engine) ready(t *torrent.Torrent) error {
	key := t.ID()
	if _, running := e.checks[key]; running {
		return nil
	}
	item := e.settings.Torrents[key]
	if err := checkDir(item.Dir, true); err != nil {
		e.faults[key] = fault{err, true}
		return err
	}
	delete(e.faults, key)
	if item.Verify && t.Stats().Pieces.Total > 0 {
		e.folders[key].setCheck(item.Dir, true)
		if err := t.Verify(); err != nil {
			e.folders[key].setCheck(item.Dir, false)
			e.faults[key] = fault{err, false}
			return err
		}
		e.checks[key] = struct{}{}
		return nil
	}
	// Without metadata Rain has no old piece map to invalidate.
	if item.Verify {
		item.Verify = false
		if err := e.saveTorrent(key, item); err != nil {
			e.faults[key] = fault{err, false}
			return err
		}
	}
	return e.start(t, item)
}

func (e *Engine) start(t *torrent.Torrent, item store.Torrent) error {
	if !item.Active {
		return nil
	}
	key := t.ID()
	if t.Stats().Status == torrent.Stopping {
		// Rain ignores Start until the current stop announcement is finished.
		e.restarts[key] = struct{}{}
		return nil
	}
	if err := t.Start(); err != nil {
		e.faults[key] = fault{err, false}
		return err
	}
	return nil
}

func (e *Engine) advance() {
	defer close(e.exit)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-e.done:
			return
		case <-ticker.C:
			e.mu.Lock()
			if !e.closed {
				for key := range e.checks {
					e.finishCheck(key)
				}
				for key := range e.restarts {
					t := e.session.GetTorrent(key)
					if t.Stats().Status == torrent.Stopped {
						delete(e.restarts, key)
						_ = e.ready(t)
					}
				}
			}
			e.mu.Unlock()
		}
	}
}

func (e *Engine) finishCheck(key string) {
	t := e.session.GetTorrent(key)
	stats := t.Stats()
	if stats.Status != torrent.Stopped {
		return
	}
	folderErr := e.folders[key].failedCheck()
	item := e.settings.Torrents[key]
	e.folders[key].setCheck(item.Dir, false)
	delete(e.checks, key)
	if err := errors.Join(stats.Error, folderErr); err != nil {
		e.faults[key] = fault{err, folderErr != nil}
		return
	}
	item.Verify = false
	if err := e.saveTorrent(key, item); err != nil {
		e.faults[key] = fault{err, false}
		return
	}
	_ = e.start(t, item)
}
