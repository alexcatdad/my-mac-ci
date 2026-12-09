package isolation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const testImage = "registry.invalid/probe@sha256:0000000000000000000000000000000000000000000000000000000000000000"

func TestEnsureProbeImage(t *testing.T) {
	bin := t.TempDir()
	pulled := filepath.Join(t.TempDir(), "pulled")
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"image pull\") [ \"$MMC_TEST_PULL\" = ok ] && touch \"" + pulled + "\" ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "container"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	// The image is present only once the fake pull has run.
	inspect := func(context.Context, []byte, ...string) ([]byte, error) {
		if _, err := os.Stat(pulled); err != nil {
			return nil, errors.New("not found")
		}
		return nil, nil
	}

	t.Setenv("MMC_TEST_PULL", "fail")
	if ensureProbeImage(t.Context(), inspect, testImage) {
		t.Fatal("a failed pull must leave the image unavailable")
	}
	t.Setenv("MMC_TEST_PULL", "ok")
	if !ensureProbeImage(t.Context(), inspect, testImage) {
		t.Fatal("a missing image must be pulled")
	}
	if !ensureProbeImage(t.Context(), inspect, testImage) {
		t.Fatal("a cached image must be used")
	}
}
