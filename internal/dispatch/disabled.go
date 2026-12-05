package dispatch

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/alexcatdad/my-mac-ci/internal/scheduler"
)

type disabledFile struct {
	Disabled []disabledLabel `json:"disabled"`
}

type disabledLabel struct {
	Repo  string `json:"repo"`
	Label string `json:"label"`
}

// NewHealth returns a Health that remembers which labels the owner switched
// off, in a file kept beside the helper's other private state. The MMC
// configuration file is never written.
func NewHealth(disabledPath string) *Health {
	return &Health{store: disabledPath}
}

func loadDisabled(path string) []scheduler.Key {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var file disabledFile
	if err != nil || json.Unmarshal(data, &file) != nil {
		slog.Warn("disabled labels could not be read, all labels start enabled")
		return nil
	}
	keys := make([]scheduler.Key, 0, len(file.Disabled))
	for _, d := range file.Disabled {
		keys = append(keys, scheduler.Key{Repo: d.Repo, Label: d.Label})
	}
	return keys
}

func saveDisabled(path string, keys []scheduler.Key) error {
	file := disabledFile{Disabled: make([]disabledLabel, 0, len(keys))}
	for _, k := range keys {
		file.Disabled = append(file.Disabled, disabledLabel{Repo: k.Repo, Label: k.Label})
	}
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".disabled-labels-*")
	if err != nil {
		return errors.New("cannot save the label switch")
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil || tmp.Chmod(0600) != nil {
		_ = tmp.Close()
		return errors.New("cannot save the label switch")
	}
	if tmp.Close() != nil || os.Rename(tmp.Name(), path) != nil {
		return errors.New("cannot save the label switch")
	}
	return nil
}

// restoreDisabled applies the saved switches before listeners connect.
func (h *Health) restoreDisabled(c *Controller) {
	if h.store == "" {
		return
	}
	keys := loadDisabled(h.store)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		c.disabled[k] = true
	}
	store := h.store
	c.persistDisabled = func(keys []scheduler.Key) error { return saveDisabled(store, keys) }
}
