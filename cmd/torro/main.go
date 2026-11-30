package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/cenkalti/rain/v2/torrent"
	"torro/internal/app"
)

func main() { os.Exit(run()) }

func run() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err := app.Run(ctx, os.Args[1:], os.Stdout, config(torrent.DefaultConfig))
	if errors.Is(err, app.ErrFinderAdd) {
		return 3
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Torro:", err)
		return 1
	}
	return 0
}
