package engine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/cenkalti/rain/v2/storage"
	"golang.org/x/sys/unix"
)

type folders map[string]*torrentStorage

func (p folders) GetStorage(key string) (storage.Storage, error) {
	if dir := p[key]; dir != nil {
		return dir, nil
	}
	return nil, fmt.Errorf("no saved folder for %s", key)
}

var errDataPath = errors.New("torrent files are inaccessible")

type torrentStorage struct {
	mu       sync.Mutex
	dir      string
	checking bool
	checkErr error
}

func (s *torrentStorage) RootDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dir
}

func (s *torrentStorage) setCheck(dir string, checking bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dir, s.checking, s.checkErr = dir, checking, nil
}

func (s *torrentStorage) failedCheck() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkErr
}

func (s *torrentStorage) recordCheckError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.checkErr == nil {
		s.checkErr = err
	}
}

func (s *torrentStorage) Open(name string, size int64) (storage.File, bool, error) {
	s.mu.Lock()
	dir, checking := s.dir, s.checking
	s.mu.Unlock()
	f, exists, err := openFile(dir, name, size, checking)
	if !checking {
		if err != nil {
			return nil, false, fmt.Errorf("%w: %w", errDataPath, err)
		}
		return dataFile{f}, exists, nil
	}
	// Force Rain's manual verifier even if every file in the new folder
	// is absent. It reads missing ranges as incomplete and stops after
	// persisting the resulting bitfield. Verification never creates data.
	if err != nil {
		s.recordCheckError(err)
	}
	return &checkFile{file: f, recordError: s.recordCheckError}, true, nil
}

func openFile(dir, name string, size int64, checking bool) (*os.File, bool, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return nil, false, fmt.Errorf("path is outside the torrent folder: %q", name)
	}
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return nil, false, err
	}
	defer parent.Close()
	root, err := parent.OpenRoot(filepath.Base(dir))
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	info, err := root.Stat(name)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return nil, false, err
	}
	if exists && !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("data path must refer to a regular file: %q", name)
	}
	if checking && !exists {
		return nil, false, nil
	}

	flags := unix.O_NONBLOCK | os.O_RDONLY
	if !checking {
		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return nil, false, err
		}
		flags = unix.O_NONBLOCK | os.O_RDWR | os.O_CREATE | os.O_SYNC
	}
	f, err := root.OpenFile(name, flags, 0600)
	if err != nil {
		return nil, false, err
	}
	info, err = f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("data path must refer to a regular file: %q", name)
	}
	if err == nil && !checking && info.Size() > size {
		err = f.Truncate(size)
	}
	if err != nil {
		f.Close()
		return nil, false, err
	}
	return f, exists, nil
}

type checkFile struct {
	file        *os.File
	recordError func(error)
}

func (f *checkFile) ReadAt(p []byte, off int64) (int, error) {
	if f.file == nil {
		return 0, storage.ErrNotWritten
	}
	n, err := f.file.ReadAt(p, off)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			f.recordError(err)
		}
		return n, storage.ErrNotWritten
	}
	return n, nil
}

func (f *checkFile) WriteAt([]byte, int64) (int, error) { return 0, os.ErrPermission }

func (f *checkFile) Close() error {
	if f.file == nil {
		return nil
	}
	return f.file.Close()
}

type dataFile struct{ *os.File }

// Rain can also recheck automatically on a normal start when some files
// are missing. Newly created files remain sparse and unwritten ranges at
// EOF are incomplete, even for pieces whose expected content is all zero.
func (f dataFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.File.ReadAt(p, off)
	if errors.Is(err, io.EOF) {
		err = storage.ErrNotWritten
	}
	return n, err
}

func checkDir(dir string, torrentDir bool) error {
	stat := os.Stat
	if torrentDir {
		stat = os.Lstat
	}
	info, err := stat(dir)
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("path is not an accessible directory")
	}
	if err == nil {
		err = unix.Access(dir, unix.R_OK|unix.W_OK|unix.X_OK)
	}
	if err != nil {
		return fmt.Errorf("folder %s: %w", dir, err)
	}
	return nil
}

func makeDir(dir string, torrentDir bool) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("folder %s: %w", dir, err)
	}
	return checkDir(dir, torrentDir)
}
