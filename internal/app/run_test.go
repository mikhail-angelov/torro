package app

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"torro/internal/ipc"
	"torro/internal/store"
)

func TestPrepareLaunchTakesOverClosingSession(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "torro-launch-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	paths, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := ipc.TryLock(paths.SessionLock)
	if err != nil || previous == nil {
		t.Fatalf("closing session: %v", err)
	}
	defer previous.Close()

	// Wait for the contender to make a second probe, so it has already
	// found the session lock busy. The closing process never sends a reply.
	socket, err := net.ListenUnix("unix", &net.UnixAddr{Name: paths.Socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	go func() {
		for range 2 {
			conn, err := socket.AcceptUnix()
			if err != nil {
				return
			}
			conn.Close()
		}
		socket.Close()
		previous.Close()
	}()

	wait, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	launch, session, err := prepareLaunch(wait, paths)
	if err != nil {
		t.Fatal(err)
	}
	defer launch.Close()
	if session == nil {
		t.Fatal("new process did not acquire the session lock")
	}
	defer session.Close()
}
