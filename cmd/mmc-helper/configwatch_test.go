package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pollTwice reports whether either of two consecutive polls asked to apply.
func pollTwice(w *configWatch) bool {
	first := w.poll()
	return w.poll() || first
}

func TestConfigWatchAppliesAnEditOnlyOnceItSettles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	write := func(body string, age time.Duration) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	write("{}", time.Hour)
	w := newConfigWatch(path)
	if pollTwice(w) {
		t.Fatal("an unchanged file was reported as edited")
	}
	write("{\"a\":1}", 0)
	if w.poll() {
		t.Fatal("a fresh edit was applied before it settled")
	}
	write("{\"a\":1,\"b\":2}", time.Second) // an editor still writing
	if w.poll() {
		t.Fatal("a file that changed between polls was applied")
	}
	if !w.poll() {
		t.Fatal("a settled edit was not applied")
	}
	w.settle()
	if pollTwice(w) {
		t.Fatal("an applied edit was applied again")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if pollTwice(w) {
		t.Fatal("a missing file was treated as an edit")
	}
	write("{\"c\":3}", 0)
	if w.poll() || !w.poll() {
		t.Fatal("the file recreated after an editor's save was not picked up")
	}
}

func TestConfigWatchIgnoresAFailedEditUntilItChangesAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	w := newConfigWatch(path)
	if err := os.WriteFile(path, []byte("{bad"), 0600); err != nil {
		t.Fatal(err)
	}
	w.poll()
	if !w.poll() {
		t.Fatal("edit not seen")
	}
	w.settle() // applied or not, it is not retried every second
	for range 3 {
		if w.poll() {
			t.Fatal("a bad edit was retried without another change")
		}
	}
}
