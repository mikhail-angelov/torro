package id

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInfoHash(t *testing.T) {
	raw := "d6:pieces20:abcdefghijklmnopqrst4:name1:x6:lengthi8e12:piece lengthi16384ee"
	want := sha1.Sum([]byte(raw))
	dir := t.TempDir()
	file := filepath.Join(dir, "тест [1].torrent")
	if err := os.WriteFile(file, []byte("d4:info"+raw+"e"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		file,
		"magnet:?xt=urn:btih:" + strings.ToUpper(hex.EncodeToString(want[:])),
		"magnet:?xt=urn:btmh:1220aa&xt=urn:btih:" + strings.ToLower(base32.StdEncoding.EncodeToString(want[:])),
	} {
		source, err := Read(value, dir)
		if err != nil || source.ID != hex.EncodeToString(want[:]) {
			t.Fatalf("Read(%q) = %q, %v", value, source.ID, err)
		}
	}
}

func TestUnsupportedSources(t *testing.T) {
	for _, value := range []string{"d4:infod12:meta versioni2eee", "invalid"} {
		_, err := fromTorrent([]byte(value))
		if err == nil || (strings.Contains(value, "meta version") && !strings.Contains(err.Error(), "BitTorrent v2")) {
			t.Fatalf("fromTorrent(%q) = %v", value, err)
		}
	}
	for _, tc := range []struct{ source, message string }{
		{"magnet:?xt=urn:btmh:1220aa", "BitTorrent v2"},
		{"magnet:?xt=urn:btih:nope", "btih hash"},
		{"https://example.invalid/file", ".torrent"},
	} {
		_, err := Read(tc.source, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("Read(%q) = %v", tc.source, err)
		}
	}
}
