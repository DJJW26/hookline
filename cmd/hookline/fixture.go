package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/DJJW26/hookline/internal/config"
	"github.com/DJJW26/hookline/internal/fixture"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/sign"
)

func runFixture(args []string, out io.Writer) error {
	const usage = "hookline fixture replay --file PATH --target URL [--expect-status 200] [--timeout 15s] [--sign PROVIDER] [--retry-attempts 1] [--retry-delay 100ms] [--duplicate-deliveries 0]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, "Usage:", usage)
		return err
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
	attempts := fs.Int("retry-attempts", 1, "total attempts, 1–5; retry transport failures and HTTP 408, 429, 5xx")
	delay := fs.Duration("retry-delay", 100*time.Millisecond, "initial retry and duplicate delay, 1ms–5s; retry delay doubles")
	duplicates := fs.Int("duplicate-deliveries", 0, "extra deliveries after expected 2xx, 0–4; each must match expected status")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, "Usage:", usage)
			return err
		}
		return err
	}
	if fs.NArg() != 0 || *file == "" || *target == "" {
		return errors.New("usage: " + usage)
	}
	if *expected < 200 || *expected > 599 || *timeout <= 0 || *timeout > time.Minute {
		return errors.New("expected status must be 200–599 and timeout must be positive and at most 1m")
	}
	if *attempts < 1 || *attempts > 5 || *delay < time.Millisecond || *delay > 5*time.Second || *duplicates < 0 || *duplicates > 4 {
		return errors.New("retry attempts must be 1–5, retry delay 1ms–5s, and duplicate deliveries 0–4")
	}
	if *duplicates > 0 && *expected >= 300 {
		return errors.New("duplicate deliveries require an expected 2xx status")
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
	if err := config.ValidateSignProvider(*provider); err != nil {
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
	defer func() { _ = input.Close() }() // Read-only input.
	f, err := fixture.Decode(input)
	if err != nil {
		return fmt.Errorf("load fixture: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	// Decode once, preserving the fixture's request bytes and identity on every
	// send. Rebuild signing options at send time, including duplicate sends.
	d := f.Delivery()
	sends := 0
	send := func() (replay.Result, error) {
		sends++
		var opts []replay.Option
		if *provider != "" {
			opts = append(opts, replay.WithSigning(sign.Params{Provider: *provider, Secret: secret, Time: time.Now()}))
		}
		return replay.Do(ctx, *target, d, opts...)
	}
	var res replay.Result
	for attempt := 0; attempt < *attempts; attempt++ {
		if attempt > 0 {
			if err = fixtureReplayWait(ctx, *delay*time.Duration(1<<uint(attempt-1))); err != nil {
				break
			}
		}
		res, err = send()
		// An expected response succeeds even if it is a transient status the
		// caller explicitly wants to assert. Other non-transient statuses stop.
		if err == nil && (res.StatusCode == *expected || !fixtureRetryStatus(res.StatusCode)) {
			break
		}
		if err != nil && !fixtureRetryError(err) {
			break
		}
	}
	if err := fixtureReplayResultError(res, *expected, err); err != nil {
		return err
	}
	for duplicate := range *duplicates {
		// Deliberate duplicates test application idempotency after success.
		// They use a fixed delay and are never retried themselves.
		err = fixtureReplayWait(ctx, *delay)
		if err == nil {
			res, err = send()
		}
		if err := fixtureReplayResultError(res, *expected, err); err != nil {
			return fmt.Errorf("duplicate delivery %d of %d: %w", duplicate+1, *duplicates, err)
		}
	}
	if *attempts > 1 || *duplicates > 0 {
		_, err = fmt.Fprintf(out, "fixture replay matched HTTP %d across %d deliveries\n", res.StatusCode, sends)
		return err
	}
	_, err = fmt.Fprintf(out, "fixture replay matched HTTP %d\n", res.StatusCode)
	return err
}

func fixtureReplayResultError(res replay.Result, expected int, err error) error {
	if err != nil {
		// Replay errors can contain the request URL. Fixtures may have a
		// sensitive query, so keep CI diagnostics free of request data.
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("fixture replay timed out")
		}
		return errors.New("fixture replay failed before a complete response was read")
	}
	if res.StatusCode != expected {
		return fmt.Errorf("fixture returned HTTP %d, expected %d", res.StatusCode, expected)
	}
	return nil
}

func fixtureRetryStatus(status int) bool {
	return status == 408 || status == 429 || status >= 500 && status <= 599
}

func fixtureRetryError(err error) bool {
	var transportError *url.Error
	var networkError net.Error
	return errors.As(err, &transportError) || errors.As(err, &networkError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func fixtureReplayWait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}
