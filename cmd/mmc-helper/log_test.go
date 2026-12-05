package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelperLogIsPrivateAndRotates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper.log")
	l, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("helper log is not private")
	}
	line := strings.Repeat("x", 1000) + "\n"
	for range 1500 {
		if _, err := l.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.Stat(path + ".1")
	if err != nil || old.Size() > maxLogBytes {
		t.Fatal("log did not rotate within its limit")
	}
	if cur, err := os.Stat(path); err != nil || cur.Size() > maxLogBytes {
		t.Fatal("current log exceeds its limit")
	}
}

func TestHelperLogRefusesASymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "helper.log")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if l, err := openLog(link); err == nil {
		_ = l.Close()
		t.Fatal("followed a symlink")
	}
}
