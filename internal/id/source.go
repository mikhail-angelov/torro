package id

import (
	"bytes"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zeebo/bencode"
)

const MaxTorrentSize = 10 << 20

type Source struct {
	ID      string
	Magnet  string
	Torrent []byte
}

func IsMagnet(value string) bool {
	scheme, _, ok := strings.Cut(value, ":")
	return ok && strings.EqualFold(scheme, "magnet")
}

// Absolute resolves paths using the caller's working directory and home.
func Absolute(value, home string) (string, error) {
	if value == "" {
		return "", errors.New("enter a path")
	}
	if value == "~" {
		return home, nil
	}
	if rest, ok := strings.CutPrefix(value, "~/"); ok {
		return filepath.Join(home, rest), nil
	}
	return filepath.Abs(value)
}

func Read(value, home string) (Source, error) {
	if IsMagnet(value) {
		return fromMagnet(value)
	}
	path, err := Absolute(value, home)
	if err != nil {
		return Source{}, err
	}
	if !strings.EqualFold(filepath.Ext(path), ".torrent") {
		return Source{}, errors.New("enter a magnet link or a path to a .torrent file")
	}
	info, err := os.Stat(path)
	if err != nil {
		return Source{}, fmt.Errorf(".torrent file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return Source{}, errors.New(".torrent source must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return Source{}, fmt.Errorf(".torrent file: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxTorrentSize+1))
	if err != nil {
		return Source{}, fmt.Errorf("could not read .torrent file: %w", err)
	}
	if len(data) > MaxTorrentSize {
		return Source{}, errors.New(".torrent file is larger than 10 MiB")
	}
	return fromTorrent(data)
}

func fromTorrent(data []byte) (Source, error) {
	if !wellFramed(data) {
		return Source{}, errors.New("invalid .torrent file: malformed metadata")
	}
	var document struct {
		Info bencode.RawMessage `bencode:"info"`
	}
	decoder := bencode.NewDecoder(bytes.NewReader(data))
	err := decoder.Decode(&document)
	if err != nil || decoder.BytesParsed() != len(data) || len(document.Info) == 0 || document.Info[0] != 'd' {
		return Source{}, errors.New("invalid .torrent file: missing info dictionary")
	}
	var info struct {
		MetaVersion int    `bencode:"meta version"`
		Pieces      []byte `bencode:"pieces"`
	}
	if err := bencode.DecodeBytes(document.Info, &info); err != nil {
		return Source{}, fmt.Errorf("invalid .torrent file: %w", err)
	}
	if len(info.Pieces) == 0 && info.MetaVersion == 2 {
		return Source{}, errors.New("BitTorrent v2-only torrents are unsupported")
	}
	if len(info.Pieces) == 0 || len(info.Pieces)%sha1.Size != 0 {
		return Source{}, errors.New("invalid .torrent file: malformed BitTorrent v1 piece hashes")
	}
	hash := sha1.Sum(document.Info)
	return Source{ID: hex.EncodeToString(hash[:]), Torrent: data}, nil
}

// Bound string lengths and nesting before the bencode decoder allocates
// strings based on the lengths in the file.
func wellFramed(data []byte) bool {
	depth := 0
	for len(data) > 0 {
		switch token := data[0]; token {
		case 'd', 'l':
			depth++
			data = data[1:]
			if depth > 128 {
				return false
			}
		case 'e':
			depth--
			data = data[1:]
			if depth < 0 {
				return false
			}
		case 'i':
			end := bytes.IndexByte(data, 'e')
			if end < 0 {
				return false
			}
			data = data[end+1:]
		default:
			colon := bytes.IndexByte(data, ':')
			if token < '0' || token > '9' || colon < 1 || colon > 9 {
				return false
			}
			length, err := strconv.Atoi(string(data[:colon]))
			if err != nil || length > len(data)-colon-1 {
				return false
			}
			data = data[colon+1+length:]
		}
	}
	return depth == 0
}

func fromMagnet(value string) (Source, error) {
	u, err := url.Parse(value)
	if err != nil || u.Host != "" || u.Path != "" || u.Opaque != "" {
		return Source{}, errors.New("invalid magnet link")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return Source{}, errors.New("invalid magnet link parameters")
	}
	var v2 bool
	for _, topic := range query["xt"] {
		lower := strings.ToLower(topic)
		v2 = v2 || strings.HasPrefix(lower, "urn:btmh:")
		if !strings.HasPrefix(lower, "urn:btih:") {
			continue
		}
		hash, err := decodeHash(topic[len("urn:btih:"):])
		if err != nil {
			return Source{}, err
		}
		query.Set("xt", "urn:btih:"+hash)
		return Source{ID: hash, Magnet: "magnet:?" + query.Encode()}, nil
	}
	if v2 {
		return Source{}, errors.New("BitTorrent v2-only torrents are unsupported")
	}
	return Source{}, errors.New("magnet link is missing a BitTorrent v1 info hash (btih)")
}

func decodeHash(value string) (string, error) {
	var hash []byte
	var err error
	switch len(value) {
	case 40:
		hash, err = hex.DecodeString(value)
	case 32:
		hash, err = base32.StdEncoding.DecodeString(strings.ToUpper(value))
	default:
		return "", errors.New("btih hash must have 40 hex or 32 base32 characters")
	}
	if err != nil {
		return "", errors.New("invalid btih hash")
	}
	return hex.EncodeToString(hash), nil
}
