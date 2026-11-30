package engine

import (
	"errors"
	"testing"
	"time"

	"github.com/cenkalti/rain/v2/torrent"
)

func TestETA(t *testing.T) {
	var stats torrent.Stats
	stats.Pieces.Total = 1
	stats.Status = torrent.Downloading
	stats.Bytes.Total = 1600
	stats.Bytes.Completed = 400
	stats.Bytes.Incomplete = 1200
	stats.Speed.Download = 100

	row := makeRow(stats, "", true, false, fault{}, trackerCounts{})
	if row.ETA != 12*time.Second {
		t.Fatalf("ETA = %v", row.ETA)
	}
	other := stats
	other.Speed.Download = 40
	if got := makeRow(other, "", true, false, fault{}, trackerCounts{}).ETA; got != 30*time.Second {
		t.Fatalf("ETA for the second torrent = %v", got)
	}
	for _, status := range []torrent.Status{torrent.Stopped, torrent.DownloadingMetadata, torrent.Seeding} {
		other := stats
		other.Status = status
		if got := makeRow(other, "", true, false, fault{}, trackerCounts{}).ETA; got != 0 {
			t.Errorf("%v ETA = %v", status, got)
		}
	}
	if got := makeRow(stats, "", false, false, fault{}, trackerCounts{}).ETA; got != 0 {
		t.Errorf("paused ETA = %v", got)
	}
	if got := makeRow(stats, "", true, false, fault{err: errors.New("blocked")}, trackerCounts{}).ETA; got != 0 {
		t.Errorf("error ETA = %v", got)
	}
	stats.Speed.Download = 0
	if got := makeRow(stats, "", true, false, fault{}, trackerCounts{}).ETA; got != 0 {
		t.Errorf("zero-speed ETA = %v", got)
	}
}

func TestTrackerCounts(t *testing.T) {
	first := time.Now()
	second := first.Add(time.Minute)
	trackers := []torrent.Tracker{
		{URL: "one", Status: torrent.Working, LastAnnounce: first, Seeders: 2, Leechers: 3},
		{URL: "two", Status: torrent.NotWorking, LastAnnounce: second, Seeders: 10, Leechers: 10},
	}
	var stats torrent.Stats
	unknown := latestCounts(trackerCounts{}, trackers[1:])
	if row := makeRow(stats, "", true, false, fault{}, unknown); !row.TrackerAnnounce.IsZero() {
		t.Fatalf("tracker without a response: %+v", row)
	}
	counts := latestCounts(trackerCounts{}, trackers)
	if counts.seeds != 2 || counts.leeches != 3 {
		t.Fatalf("counts: %+v", counts)
	}
	trackers[1] = torrent.Tracker{URL: "two", Status: torrent.Working, LastAnnounce: second}
	counts = latestCounts(counts, trackers)
	row := makeRow(stats, "", true, false, fault{}, latestCounts(counts, nil))
	if !row.TrackerAnnounce.Equal(second) || row.Seeds != 0 || row.Leeches != 0 {
		t.Fatalf("last successful response: %+v", row)
	}
}
