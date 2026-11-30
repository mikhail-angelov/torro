package engine

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/cenkalti/rain/v2/torrent"
)

type Snapshot struct {
	DefaultDir string
	Rows       []Row
}

type Row struct {
	ID, Name, Dir   string
	AddedAt         time.Time
	Status          torrent.Status
	Active          bool
	Checking        bool
	FolderError     bool
	Error           string
	Completed       int64
	Total           int64
	Metadata        bool
	Download        int
	Upload          int
	Peers           int
	TrackerAnnounce time.Time
	Seeds           int
	Leeches         int
	ETA             time.Duration
}

type trackerCounts struct {
	when           time.Time
	url            string
	seeds, leeches int
}

func latestCounts(current trackerCounts, trackers []torrent.Tracker) trackerCounts {
	for _, tracker := range trackers {
		if tracker.Status != torrent.Working || tracker.LastAnnounce.IsZero() {
			continue
		}
		if tracker.LastAnnounce.After(current.when) ||
			(tracker.LastAnnounce.Equal(current.when) && tracker.URL < current.url) {
			current = trackerCounts{tracker.LastAnnounce, tracker.URL, tracker.Seeders, tracker.Leechers}
		}
	}
	return current
}

func (e *Engine) Snapshot() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := Snapshot{DefaultDir: e.settings.DefaultDir}
	if e.closed {
		return result
	}
	for _, t := range e.session.ListTorrents() {
		key := t.ID()
		stats := t.Stats()
		counts := latestCounts(e.trackers[key], t.Trackers())
		e.trackers[key] = counts
		item := e.settings.Torrents[key]
		_, checking := e.checks[key]
		failure := e.faults[key]
		if failure.err == nil && !checking && stats.Error != nil {
			failure.err = stats.Error
			failure.folder = errors.Is(stats.Error, errDataPath) || checkDir(item.Dir, true) != nil
		}
		row := makeRow(stats, item.Dir, item.Active, checking, failure, counts)
		// Suppress stale progress as soon as a new directory is staged.
		if item.Verify {
			row.Completed = 0
		}
		row.ID, row.AddedAt = key, t.AddedAt()
		if row.Name == "" {
			row.Name = key
		}
		result.Rows = append(result.Rows, row)
	}
	slices.SortFunc(result.Rows, func(a, b Row) int {
		if order := a.AddedAt.Compare(b.AddedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return result
}

func makeRow(stats torrent.Stats, dir string, active, checking bool, failure fault, counts trackerCounts) Row {
	row := Row{
		Name: stats.Name, Dir: dir, Status: stats.Status, Active: active, Checking: checking,
		FolderError: failure.folder, Metadata: stats.Pieces.Total != 0,
		Completed: stats.Bytes.Completed, Total: stats.Bytes.Total,
		Download: stats.Speed.Download, Upload: stats.Speed.Upload, Peers: stats.Peers.Total,
		TrackerAnnounce: counts.when, Seeds: counts.seeds, Leeches: counts.leeches,
	}
	if failure.err != nil {
		row.Error = failure.err.Error()
	}
	if active && !checking && row.Error == "" && row.Metadata && stats.Status == torrent.Downloading &&
		stats.Bytes.Incomplete > 0 && stats.Speed.Download > 0 {
		speed := int64(stats.Speed.Download)
		seconds := (stats.Bytes.Incomplete-1)/speed + 1
		row.ETA = time.Duration(min(seconds, int64(math.MaxInt64)/int64(time.Second))) * time.Second
	}
	return row
}
