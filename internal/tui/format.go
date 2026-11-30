package tui

import (
	"fmt"
	"time"

	"github.com/cenkalti/rain/v2/torrent"

	"torro/internal/engine"
)

func status(row engine.Row) string {
	switch {
	case row.Error != "":
		return "Error"
	case row.Checking:
		return "Verifying"
	case row.Status == torrent.Stopping:
		return "Stopping"
	case !row.Active:
		return "Paused"
	}
	switch row.Status {
	case torrent.DownloadingMetadata:
		return "Getting metadata"
	case torrent.Allocating:
		return "Preparing"
	case torrent.Verifying:
		return "Verifying"
	case torrent.Downloading:
		return "Downloading"
	case torrent.Seeding:
		return "Seeding"
	default:
		return "Stopped"
	}
}

func duration(d time.Duration) string {
	switch {
	case d <= 0:
		return "—"
	case d < time.Minute:
		return fmt.Sprintf("%d s", d/time.Second)
	case d < time.Hour:
		return fmt.Sprintf("%d min", d/time.Minute)
	case d%time.Hour < time.Minute:
		return fmt.Sprintf("%d h", d/time.Hour)
	default:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	}
}
