//go:build e2e

package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zeebo/bencode"
)

const pieceSize = 16 << 10

type fixtureFile struct {
	name string
	size int
}

type fixture struct {
	name, key, path, magnet string
	files                   []fixtureFile
	info, data              []byte
}

func makeFixture(t *testing.T, dir, filename, name, tracker string, files ...fixtureFile) fixture {
	t.Helper()
	f := fixture{name: name, path: filepath.Join(dir, filename), files: files}
	fileInfo := make([]map[string]any, 0, len(files))
	for _, file := range files {
		from := len(f.data)
		f.data = append(f.data, make([]byte, file.size)...)
		for i := range f.data[from:] {
			index := from + i
			f.data[index] = byte((index*29+(index/pieceSize)*11)%251 + 1)
		}
		fileInfo = append(fileInfo, map[string]any{"length": file.size, "path": strings.Split(file.name, "/")})
	}

	var pieces []byte
	for from := 0; from < len(f.data); from += pieceSize {
		hash := sha1.Sum(f.data[from:min(from+pieceSize, len(f.data))])
		pieces = append(pieces, hash[:]...)
	}
	info := map[string]any{"name": name, "piece length": pieceSize, "pieces": pieces}
	if len(files) == 1 && files[0].name == name {
		info["length"] = len(f.data)
	} else {
		info["files"] = fileInfo
	}
	f.info = encode(info)
	hash := sha1.Sum(f.info)
	f.key = hex.EncodeToString(hash[:])
	f.magnet = "magnet:?" + url.Values{
		"xt": {"urn:btih:" + f.key}, "dn": {name}, "tr": {tracker},
	}.Encode()
	doc := encode(map[string]any{"announce": tracker, "info": bencode.RawMessage(f.info)})
	if err := os.WriteFile(f.path, doc, 0600); err != nil {
		t.Fatal(err)
	}
	return f
}

func encode(value any) []byte {
	result, err := bencode.EncodeBytes(value)
	if err != nil {
		panic(err)
	}
	return result
}

type trackerFixture struct {
	url       string
	peers     sync.Map
	stopDelay atomic.Int64
	seeds     atomic.Int64
	leeches   atomic.Int64
}

func tracker(t *testing.T) *trackerFixture {
	tr := &trackerFixture{}
	tr.seeds.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if delay := time.Duration(tr.stopDelay.Load()); delay > 0 && req.URL.Query().Get("event") == "stopped" {
			select {
			case <-time.After(delay):
			case <-req.Context().Done():
				return
			}
		}
		var peers []byte
		if value, ok := tr.peers.Load(hex.EncodeToString([]byte(req.URL.Query().Get("info_hash")))); ok {
			port := value.(*peerFixture).listener.Addr().(*net.TCPAddr).Port
			peers = binary.BigEndian.AppendUint16([]byte{127, 0, 0, 1}, uint16(port))
		}
		_, _ = w.Write(encode(map[string]any{
			"interval": 1, "complete": tr.seeds.Load(), "incomplete": tr.leeches.Load(), "peers": string(peers),
		}))
	}))
	t.Cleanup(server.Close)
	tr.url = server.URL
	return tr
}

type peerFixture struct {
	listener  net.Listener
	f         fixture
	available atomic.Int32
	askedMeta atomic.Bool
	metadata  chan struct{}
	closed    chan struct{}
	mu        sync.Mutex
	requests  []uint32
}

func (tr *trackerFixture) peer(t *testing.T, f fixture, available int, holdMetadata bool) *peerFixture {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peerFixture{listener: listener, f: f, metadata: make(chan struct{}), closed: make(chan struct{})}
	p.available.Store(int32(available))
	if !holdMetadata {
		close(p.metadata)
	}
	tr.peers.Store(f.key, p)
	t.Cleanup(func() {
		close(p.closed)
		listener.Close()
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
				_ = p.serve(conn)
			}()
		}
	}()
	return p
}

func (p *peerFixture) serve(conn net.Conn) error {
	handshake := make([]byte, 68)
	if _, err := io.ReadFull(conn, handshake); err != nil {
		return err
	}
	hash := sha1.Sum(p.f.info)
	if handshake[0] != 19 || !bytes.Equal(handshake[28:48], hash[:]) {
		return fmt.Errorf("unexpected handshake")
	}
	handshake[25] = 0x10
	for _, i := range []int{20, 21, 22, 23, 24, 26, 27} {
		handshake[i] = 0
	}
	copy(handshake[48:], "-TRR001-123456789012")
	if _, err := conn.Write(handshake); err != nil {
		return err
	}
	bitfield := make([]byte, (len(p.f.data)+8*pieceSize-1)/(8*pieceSize))
	available := int(p.available.Load())
	for i := range available {
		bitfield[i/8] |= 0x80 >> (i % 8)
	}
	if err := sendPeerFrame(conn, 5, bitfield); err != nil {
		return err
	}
	if err := sendPeerFrame(conn, 1, nil); err != nil {
		return err
	}
	extension := append([]byte{0}, encode(map[string]any{
		"m": map[string]int{"ut_metadata": 1}, "metadata_size": len(p.f.info),
	})...)
	if err := sendPeerFrame(conn, 20, extension); err != nil {
		return err
	}

	var metadataID byte
	for {
		frame, err := readPeerFrame(conn)
		if err != nil {
			return err
		}
		switch {
		case len(frame) == 13 && frame[0] == 6:
			index := binary.BigEndian.Uint32(frame[1:5])
			start := binary.BigEndian.Uint32(frame[5:9])
			length := binary.BigEndian.Uint32(frame[9:13])
			offset := uint64(index)*pieceSize + uint64(start)
			end := offset + uint64(length)
			if index >= uint32(available) || end > uint64(len(p.f.data)) {
				return fmt.Errorf("unexpected piece request")
			}
			p.mu.Lock()
			p.requests = append(p.requests, index)
			p.mu.Unlock()
			response := append(append([]byte(nil), frame[1:9]...), p.f.data[offset:end]...)
			if err := sendPeerFrame(conn, 7, response); err != nil {
				return err
			}
		case len(frame) > 2 && frame[0] == 20 && frame[1] == 0:
			var supported struct {
				M map[string]int `bencode:"m"`
			}
			if err := bencode.DecodeBytes(frame[2:], &supported); err == nil {
				metadataID = byte(supported.M["ut_metadata"])
			}
		case len(frame) > 2 && frame[0] == 20 && frame[1] == 1 && metadataID != 0:
			p.askedMeta.Store(true)
			select {
			case <-p.closed:
				return nil
			case <-p.metadata:
			}
			var request struct {
				Piece int `bencode:"piece"`
			}
			if err := bencode.DecodeBytes(frame[2:], &request); err != nil {
				return err
			}
			offset := request.Piece * pieceSize
			if offset < 0 || offset >= len(p.f.info) {
				return fmt.Errorf("unexpected metadata request")
			}
			response := append([]byte{metadataID}, encode(map[string]int{
				"msg_type": 1, "piece": request.Piece, "total_size": len(p.f.info),
			})...)
			response = append(response, p.f.info[offset:min(offset+pieceSize, len(p.f.info))]...)
			if err := sendPeerFrame(conn, 20, response); err != nil {
				return err
			}
		}
	}
}

func sendPeerFrame(conn net.Conn, id byte, payload []byte) error {
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+1))
	_, err := conn.Write(append(append(frame, id), payload...))
	return err
}

func readPeerFrame(conn net.Conn) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length > 1<<20 {
		return nil, fmt.Errorf("oversized frame")
	}
	frame := make([]byte, length)
	_, err := io.ReadFull(conn, frame)
	return frame, err
}

func (p *peerFixture) resetRequests() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = nil
}

func (p *peerFixture) requested() []uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]uint32(nil), p.requests...)
}
