package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/DJJW26/hookline/internal/fixture"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/sign"
)

func runFixture(args []string, out io.Writer) error {
	const usage = "hookline fixture replay --file PATH --target URL [--expect-status 200] [--timeout 15s] [--sign PROVIDER]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, "Usage:", usage)
		return nil
	}
	if len(args) == 0 || args[0] != "replay" {
		return errors.New("usage: " + usage)
	}
	fs := flag.NewFlagSet("fixture replay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	file := fs.String("file", "", "fixture file")
	target := fs.String("target", "", "loopback HTTP(S) base URL")
	expected := fs.Int("expect-status", 200, "expected HTTP status")
	timeout := fs.Duration("timeout", 15*time.Second, "request timeout")
	provider := fs.String("sign", "", "re-sign with "+strings.Join(sign.Supported(), ", "))
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, "Usage:", usage)
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || *file == "" || *target == "" {
		return errors.New("usage: " + usage)
	}
	if *expected < 200 || *expected > 599 || *timeout <= 0 || *timeout > time.Minute {
		return errors.New("expected status must be 200–599 and timeout must be positive and at most 1m")
	}
	if err := replay.ValidateTarget(*target); err != nil {
		return err
	}
	u, err := url.Parse(*target)
	if err != nil {
		return errors.New("invalid fixture replay target")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() || u.User != nil {
		return errors.New("fixture replay requires an explicit loopback IP, such as http://127.0.0.1:3000, without URL credentials")
	}
	if err := checkSignProvider(*provider); err != nil {
		return err
	}
	secret := os.Getenv("HOOKLINE_SIGN_SECRET")
	if *provider != "" && secret == "" {
		return errors.New("set HOOKLINE_SIGN_SECRET to the test signing secret")
	}
	info, err := os.Stat(*file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("fixture path must point to a regular file")
	}
	input, err := os.Open(*file)
	if err != nil {
		return err
	}
	defer input.Close()
	f, err := fixture.Decode(input)
	if err != nil {
		return fmt.Errorf("load fixture: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	var opts []replay.Option
	if *provider != "" {
		opts = append(opts, replay.WithSigning(sign.Params{Provider: *provider, Secret: secret, Time: time.Now()}))
	}
	res, err := replay.Do(ctx, *target, f.Delivery(), opts...)
	if err != nil {
		// Replay errors can contain the request URL. Fixtures may have a
		// sensitive query, so keep CI diagnostics free of request data.
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("fixture replay timed out")
		}
		return errors.New("fixture replay failed before a complete response was read")
	}
	if res.StatusCode != *expected {
		return fmt.Errorf("fixture returned HTTP %d, expected %d", res.StatusCode, *expected)
	}
	fmt.Fprintf(out, "fixture replay matched HTTP %d\n", res.StatusCode)
	return nil
}
