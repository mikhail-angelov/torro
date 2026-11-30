package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cenkalti/rain/v2/torrent"

	"torro/internal/engine"
)

func TestSelectionAndForms(t *testing.T) {
	m := New(nil, "").(*model)
	m.Update(snapshotMsg{DefaultDir: "/downloads", Rows: []engine.Row{{ID: "first"}, {ID: "second"}}})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(snapshotMsg{Rows: []engine.Row{{ID: "second"}, {ID: "first"}}})
	if m.selected != "second" {
		t.Fatalf("selection: %s", m.selected)
	}
	m.Update(tea.KeyPressMsg{Code: 'a'})
	if m.screen != add {
		t.Fatal("add form did not open")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != list || m.selected != "second" {
		t.Fatal("cancel changed the screen or selection")
	}
}

func TestRow(t *testing.T) {
	row := engine.Row{Metadata: true, Total: 12, Completed: 3, TrackerAnnounce: time.Now(),
		Download: 100, ETA: 12 * time.Second, Status: torrent.Downloading, Active: true}
	text := strings.Join(rowLines(row, true, 80), "\n")
	for _, value := range []string{"Downloading", "25.0%", "Seeds 0", "Leechers 0", "Peers 0", "12 s"} {
		if !strings.Contains(text, value) {
			t.Errorf("row %q is missing %q", text, value)
		}
	}
	text = strings.Join(rowLines(engine.Row{Status: torrent.DownloadingMetadata, Active: true}, false, 80), "\n")
	if !strings.Contains(text, "Getting metadata") || strings.Count(text, "—") != 4 {
		t.Fatalf("waiting for metadata: %q", text)
	}
	if duration(80*time.Minute) != "1 h 20 min" {
		t.Fatal("ETA format for hours")
	}
}
