package ipc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocksAndSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "torro-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	lock, err := TryLock(filepath.Join(dir, "session"))
	if lock == nil || err != nil {
		t.Fatalf("owner = %v, %v", lock, err)
	}
	defer lock.Close()
	path := filepath.Join(dir, "sock")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := WaitReady(ctx, path); err == nil {
		t.Fatal("socket without an owner should not be ready")
	}
	if other, err := TryLock(filepath.Join(dir, "session")); other != nil || err != nil {
		t.Fatalf("other = %v, %v", other, err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	server, err := Listen(path, func(request Request) Reply { return Reply{Error: request.Source} })
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("socket: %v, %v", info, err)
	}
	ctx, cancelReply := context.WithTimeout(context.Background(), time.Second)
	defer cancelReply()
	req := Request{Source: "/папка с пробелами/[1].torrent"}
	if reply, err := Call(ctx, path, req); err != nil || reply.Error != req.Source {
		t.Fatalf("response: %+v, %v", reply, err)
	}
	server.Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("socket after close: %v", err)
	}
}
