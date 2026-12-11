package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/DJJW26/hookline/internal/config"
	"github.com/DJJW26/hookline/internal/store"
)

func runInspect(args []string, out io.Writer) error {
	usage := fmt.Sprintf("Usage: hookline inspect [--limit N] [--id ID]\n"+
		"Print saved capture metadata as JSON, newest first.\n"+
		"  --limit N   Maximum captures to list (1–%d, default %d)\n"+
		"  --id ID     Select a single capture by its exact ID\n", store.InspectMaxLimit, store.InspectDefaultLimit)
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("limit", store.InspectDefaultLimit, "maximum captures to list")
	var id string
	fs.Func("id", "select a capture by its exact ID", func(value string) error {
		if value == "" {
			return errors.New("delivery ID must not be empty")
		}
		id = value
		return nil
	})
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := io.WriteString(out, usage)
			return err
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: hookline inspect [--limit N] [--id ID]")
	}
	dir, err := config.ResolveDataDir()
	if err != nil {
		return err
	}
	result, err := store.Inspect(dir, id, *limit)
	if err != nil {
		return fmt.Errorf("inspect history: %w", err)
	}
	return json.NewEncoder(out).Encode(struct {
		Version     int                     `json:"version"`
		Captures    []store.CaptureMetadata `json:"captures"`
		ScanLimited bool                    `json:"scan_limited"`
	}{1, result.Captures, result.ScanLimited})
}
