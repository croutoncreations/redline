package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/relay"
)

// provisionAccount is an operator-only device authorization flow. It never
// reads a personal desktop pairing or prints either generated secret.
func provisionAccount(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return errors.New("provide a new private directory outside the repository")
	}
	issuer, err := relay.NewIssuerClient(config.DefaultIssuerURL, nil)
	if err != nil {
		return err
	}
	start, err := issuer.StartSignIn(context.Background(), "Redline review demo")
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Approve using the dedicated review account at %s\n", start.VerificationURL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(start.ExpiresIn)*time.Second)
	defer cancel()
	delay := time.Duration(start.Interval) * time.Second
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		result, err := issuer.PollSignIn(ctx, start.DeviceCode)
		switch {
		case errors.Is(err, relay.ErrSignInPending):
			continue
		case errors.Is(err, relay.ErrSignInSlowDown):
			delay += 5 * time.Second
			continue
		case err != nil:
			return err
		}
		session, err := relay.NewSessionID()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "REDLINE_DEMO_ACCOUNT_SESSION"), []byte(session), 0600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "REDLINE_DEMO_ACCOUNT_KEY"), []byte(result.LicenseKey.Value()), 0600)
	}
}
