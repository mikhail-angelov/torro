package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type Paths struct {
	Home, Dir, Database, Settings, Socket, LaunchLock, SessionLock string
}

func Open(home string) (Paths, error) {
	home, err := filepath.Abs(home)
	if err != nil {
		return Paths{}, err
	}
	dir := filepath.Join(home, ".torro")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Paths{}, err
	}
	return Paths{
		Home: home, Dir: dir,
		Database:    filepath.Join(dir, "session.db"),
		Settings:    filepath.Join(dir, "settings.json"),
		Socket:      filepath.Join(dir, "sock"),
		LaunchLock:  filepath.Join(dir, "launch.lock"),
		SessionLock: filepath.Join(dir, "session.lock"),
	}, nil
}

type Torrent struct {
	Dir      string `json:"dir"`
	Active   bool   `json:"active"`
	Verify   bool   `json:"verify,omitempty"`
	Removing bool   `json:"removing,omitempty"`
}

type Settings struct {
	DefaultDir string             `json:"default_dir"`
	Torrents   map[string]Torrent `json:"torrents"`
}

func (p Paths) Load() (Settings, error) {
	s := Settings{DefaultDir: filepath.Join(p.Home, "Downloads", "torro")}
	data, err := os.ReadFile(p.Settings)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return Settings{}, err
	default:
		if err := json.Unmarshal(data, &s); err != nil {
			return Settings{}, fmt.Errorf("Torro settings: %w", err)
		}
	}
	if !filepath.IsAbs(s.DefaultDir) {
		return Settings{}, fmt.Errorf("Torro settings: invalid default folder")
	}
	if s.Torrents == nil {
		s.Torrents = make(map[string]Torrent)
	}
	for key, item := range s.Torrents {
		if !filepath.IsAbs(item.Dir) {
			return Settings{}, fmt.Errorf("Torro settings: invalid folder for torrent %s", key)
		}
	}
	return s, nil
}

func (p Paths) Save(s Settings) error {
	f, err := os.CreateTemp(p.Dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), p.Settings)
}
