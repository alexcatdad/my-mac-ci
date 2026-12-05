package main

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

const maxLogBytes = 1 << 20

// rotatingLog appends to one private file and keeps a single previous
// generation, so the log cannot grow without bound.
type rotatingLog struct {
	mu   sync.Mutex
	path string
	file *os.File
	size int64
}

func openLog(path string) (*rotatingLog, error) {
	l := &rotatingLog{path: path}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *rotatingLog) open() error {
	file, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errors.New("cannot open the helper log")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		_ = file.Close()
		return errors.New("cannot open the helper log")
	}
	_ = file.Chmod(0600)
	l.file, l.size = file, info.Size()
	return nil
}

func (l *rotatingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size+int64(len(p)) > maxLogBytes {
		_ = l.file.Close()
		if err := os.Rename(l.path, l.path+".1"); err != nil {
			_ = os.Remove(l.path)
		}
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.file.Write(p)
	l.size += int64(n)
	return n, err
}

func (l *rotatingLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}

// logToFile sends the helper's log to helper.log in its private directory.
// The app discards the helper's stderr, so without this the log is lost.
func logToFile(dir string) io.Closer {
	if !privateDirectory(dir) {
		return io.NopCloser(nil)
	}
	l, err := openLog(filepath.Join(dir, "helper.log"))
	if err != nil {
		return io.NopCloser(nil)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(l, nil)))
	return l
}
