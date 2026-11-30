//go:build e2e

package main

import (
	"time"

	"github.com/cenkalti/rain/v2/torrent"
)

func config(cfg torrent.Config) torrent.Config {
	cfg.DHTEnabled = false
	cfg.BlocklistURL = ""
	cfg.Host = "127.0.0.1"
	cfg.DisableOutgoingEncryption = true
	cfg.TrackerMinAnnounceInterval = time.Second
	cfg.TrackerStopTimeout = time.Second
	return cfg
}
