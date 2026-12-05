package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/alexcatdad/my-mac-ci/internal/config"
)

const reloadUsage = "usage: mmc reload"

// reload checks the configuration file and waits for the running helper to
// apply it. The helper watches the file itself, so this only reports; it does
// not change what the helper may do. Use it after editing config.json.
func reload(ctx context.Context, args []string, out io.Writer, wait time.Duration) error {
	flags := flag.NewFlagSet("mmc reload", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	socket := flags.String("socket", "", "helper socket (default: the app's)")
	path := flags.String("config", "", "configuration file (default: ~/.config/mmc/config.json)")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(reloadUsage)
	}
	if *socket == "" {
		var err error
		if *socket, err = defaultSocket(); err != nil {
			return err
		}
	}
	if *path == "" {
		var err error
		if *path, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	info, err := os.Stat(*path)
	if err != nil {
		return errors.New("cannot read the configuration file")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return fmt.Errorf("the configuration is not valid, so MMC will not apply it: %w", err)
	}
	if cfg.Isolation == nil {
		return errors.New("the configuration is not valid, so MMC will not apply it: dispatch requires isolation settings")
	}
	edited := info.ModTime().UnixMilli()
	deadline := time.Now().Add(wait)
	for {
		reply, err := fetchStatus(ctx, *socket)
		if err != nil {
			return err
		}
		if reply.Health != nil && reply.Health.ConfigCheckedAt >= edited {
			if reply.Health.ConfigError != "" {
				return fmt.Errorf("MMC could not apply the configuration: %s", reply.Health.ConfigError)
			}
			_, err := fmt.Fprintln(out, "Configuration applied.")
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("MMC has not picked up the change yet (is it dispatching?)")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
