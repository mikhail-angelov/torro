package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

const maxMessage = 1 << 20

type Request struct {
	Source string `json:"source,omitempty"`
	Finder bool   `json:"finder,omitempty"`
}

type Reply struct {
	Duplicate bool   `json:"duplicate,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Listen may only be called by the owner of the session lock.
func Listen(path string, handle func(Request) Reply) (*Server, error) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		return nil, err
	}
	server := &Server{listener: listener}
	server.work.Add(1)
	go func() {
		defer server.work.Done()
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			server.work.Add(1)
			go func() {
				defer server.work.Done()
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
				var request Request
				err := json.NewDecoder(io.LimitReader(conn, maxMessage)).Decode(&request)
				if err != nil {
					return
				}
				reply := handle(request)
				_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				_ = json.NewEncoder(conn).Encode(reply)
			}()
		}
	}()
	return server, nil
}

type Server struct {
	listener *net.UnixListener
	work     sync.WaitGroup
}

func (s *Server) Close() {
	_ = s.listener.Close()
	s.work.Wait()
}

func Call(ctx context.Context, path string, req Request) (Reply, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return Reply{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Reply{}, err
	}
	var reply Reply
	err = json.NewDecoder(io.LimitReader(conn, maxMessage)).Decode(&reply)
	return reply, err
}

func Ready(ctx context.Context, path string) bool {
	probe, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	_, err := Call(probe, path, Request{})
	return err == nil
}

func WaitReady(ctx context.Context, path string) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if Ready(ctx, path) {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("Torro did not open its socket in time")
		case <-ticker.C:
		}
	}
}
