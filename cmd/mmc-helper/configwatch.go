package main

import (
	"os"
	"syscall"
)

// fileKey identifies one version of the configuration file.
type fileKey struct {
	mtime, size int64
	inode       uint64
}

func statKey(path string) (fileKey, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileKey{}, false
	}
	key := fileKey{mtime: info.ModTime().UnixNano(), size: info.Size()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		key.inode = uint64(st.Ino)
	}
	return key, true
}

// configWatch notices edits to the configuration file. An edit counts once
// the file looks the same on two consecutive polls, so a half-written file
// from an editor is not applied. A missing file is ignored.
type configWatch struct {
	path          string
	applied, seen fileKey
	haveApplied   bool
	statFile      func(string) (fileKey, bool)
}

func newConfigWatch(path string) *configWatch {
	w := &configWatch{path: path, statFile: statKey}
	w.applied, w.haveApplied = w.statFile(path)
	return w
}

// poll reports whether the file changed and has settled since it was last
// applied. Call settle after acting on it, whether or not the apply worked,
// so a bad edit is reported once rather than retried every second.
func (w *configWatch) poll() bool {
	key, ok := w.statFile(w.path)
	if !ok {
		w.seen = fileKey{}
		return false
	}
	if w.haveApplied && key == w.applied {
		w.seen = fileKey{}
		return false
	}
	if key != w.seen {
		w.seen = key
		return false
	}
	return true
}

func (w *configWatch) settle() {
	w.applied, w.haveApplied = w.seen, true
	w.seen = fileKey{}
}

// settleNow marks the file's current version as applied, for a reload that
// did not come from a poll.
func (w *configWatch) settleNow() {
	w.applied, w.haveApplied = w.statFile(w.path)
	w.seen = fileKey{}
}
