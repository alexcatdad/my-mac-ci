package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/alexcatdad/my-mac-ci/internal/dispatch"
)

const statusUsage = "usage: mmc status [-json]"

type statusReply struct {
	State  string             `json:"state"`
	Health *dispatch.Snapshot `json:"health"`
}

func defaultSocket() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot locate home directory")
	}
	return filepath.Join(home, "Library", "Application Support", "my-mac-ci", "helper.sock"), nil
}

// status asks the running helper what it is doing. It needs the MMC app to
// be running and dispatching, and changes nothing.
func status(ctx context.Context, args []string, out io.Writer, now time.Time) error {
	flags := flag.NewFlagSet("mmc status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "print the snapshot as JSON")
	socket := flags.String("socket", "", "helper socket (default: the app's)")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(statusUsage)
	}
	if *socket == "" {
		var err error
		if *socket, err = defaultSocket(); err != nil {
			return err
		}
	}
	reply, err := fetchStatus(ctx, *socket)
	if err != nil {
		return err
	}
	if reply.Health == nil {
		return fmt.Errorf("MMC is not dispatching yet (state: %s)", reply.State)
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(reply.Health)
	}
	return render(out, reply.Health, now)
}

func fetchStatus(ctx context.Context, socket string) (statusReply, error) {
	var reply statusReply
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return reply, errors.New("MMC is not running (cannot reach the helper socket)")
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if _, err := io.WriteString(conn, "snapshot\n"); err != nil {
		return reply, errors.New("the helper did not accept the request")
	}
	if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&reply); err != nil {
		return reply, errors.New("the helper sent an unreadable reply")
	}
	return reply, nil
}

func gib(b int64) string { return fmt.Sprintf("%.1f GB", float64(b)/(1<<30)) }

func elapsed(now time.Time, unix int64) string {
	if unix <= 0 {
		return "-"
	}
	return now.Sub(time.Unix(unix, 0)).Round(time.Second).String()
}

func render(out io.Writer, h *dispatch.Snapshot, now time.Time) error {
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if h.Version != "" {
		_, _ = fmt.Fprintf(w, "Helper\t%s\n", h.Version)
	}
	_, _ = fmt.Fprintf(w, "Cap\t%d CPU / %s, in use %d CPU / %s\n", h.Cap.CPUs, gib(h.Cap.MemoryBytes), h.Cap.UsedCPUs, gib(h.Cap.UsedMemoryBytes))
	iso := string(h.Isolation.Status)
	if h.Isolation.Status != "pass" && h.Isolation.LastStatus != "" {
		iso += " (last check: " + string(h.Isolation.LastStatus) + ")"
	}
	checked := ""
	if h.Isolation.CheckedAt > 0 {
		checked = ", checked " + elapsed(now, h.Isolation.CheckedAt) + " ago"
	}
	_, _ = fmt.Fprintf(w, "Isolation\t%s%s\n", iso, checked)
	for _, c := range h.Isolation.Targets {
		if c.Status != "pass" {
			_, _ = fmt.Fprintf(w, "\t  %s: %s\n", c.Name, c.Status)
		}
	}
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "LABEL\tREPO\tSWITCH\tRUNNING\tSTARTING\tQUEUED\tSIZE\tGITHUB CONTACT")
	for _, l := range h.Labels {
		on := "on"
		if !l.Enabled {
			on = "OFF"
		}
		size := fmt.Sprintf("%d CPU / %s", l.CPUs, gib(l.MemoryBytes))
		if l.Max > 0 {
			size += fmt.Sprintf(", max %d", l.Max)
		}
		contact := "none yet"
		if l.LastContact > 0 {
			contact = elapsed(now, l.LastContact) + " ago"
		}
		if l.Stale {
			contact += " (overdue)"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\n", l.Label, l.Repo, on, l.Running, l.Starting, l.Queued, size, contact)
	}
	_, _ = fmt.Fprintln(w)
	if len(h.Jobs) == 0 {
		_, _ = fmt.Fprintln(w, "No jobs running.")
		return w.Flush()
	}
	_, _ = fmt.Fprintln(w, "RUNNER\tSTATE\tFOR\tREPO\tLABEL\tJOB")
	for _, j := range h.Jobs {
		job := "(waiting for GitHub to assign a job)"
		if j.Job != "" || j.Workflow != "" {
			job = strings.TrimSpace(filepath.Base(j.Workflow) + " · " + j.Job)
			if j.Event != "" {
				job += " (" + j.Event + ")"
			}
		}
		if j.Recovered {
			job += " [recovered after restart]"
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", j.Runner, j.State, elapsed(now, j.StartedAt), j.Repo, j.Label, job)
	}
	return w.Flush()
}
