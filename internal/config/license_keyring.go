//go:build windows || (linux && !android)

package config

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Use the current user's Credential Manager or Secret Service. Never fall
// back to a file when the user's vault is locked or the session is absent.
type relayKeyring struct{ account string }

const relayService = "com.croutonhq.redline.relay-license"

var vaultGate = make(chan struct{}, 1)

func newPlatformLicenseStore() LicenseStore { return relayKeyring{RelayLicenseKeychainAccount} }

// KeychainItem is the macOS-specific probe for the independent API credit store.
func KeychainItem(string, string) (LicenseStore, bool) { return nil, false }

type vaultOperation int

const (
	readLicense vaultOperation = iota
	writeLicense
	deleteLicense
)

func (s relayKeyring) access(ctx context.Context, op vaultOperation, value string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case vaultGate <- struct{}{}:
		defer func() { <-vaultGate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	result, err := s.vault(ctx, op, value)
	if errors.Is(err, ErrLicenseNotFound) {
		if op == deleteLicense {
			return "", nil
		}
		return "", ErrLicenseNotFound
	}
	if err != nil || (op == readLicense && strings.TrimSpace(result) == "") {
		return "", ErrLicenseStoreUnavailable
	}
	return result, nil
}

func (s relayKeyring) Load(ctx context.Context) (string, error) {
	return s.access(ctx, readLicense, "")
}
func (s relayKeyring) Replace(ctx context.Context, value string) error {
	if strings.TrimSpace(value) == "" || strings.ContainsRune(value, 0) {
		return errors.New("invalid relay credential; use Clear to remove it")
	}
	_, err := s.access(ctx, writeLicense, value)
	return err
}
func (s relayKeyring) Clear(ctx context.Context) error {
	_, err := s.access(ctx, deleteLicense, "")
	return err
}
