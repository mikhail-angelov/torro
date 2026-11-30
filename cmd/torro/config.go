//go:build !e2e

package main

import "github.com/cenkalti/rain/v2/torrent"

func config(cfg torrent.Config) torrent.Config { return cfg }
