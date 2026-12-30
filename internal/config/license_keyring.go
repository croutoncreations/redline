//go:build windows || (linux && !android)

package config

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"
)

// Use the current user's Credential Manager or Secret Service. Never fall
// back to a file when the user's vault is locked or the session is absent.
type relayKeyring struct{ account string }

const relayService = "com.croutonhq.redline.relay-license"

var keyringMu sync.Mutex

func newPlatformLicenseStore() LicenseStore { return relayKeyring{RelayLicenseKeychainAccount} }

// KeychainItem is the macOS-specific probe for the independent API credit store.
func KeychainItem(string, string) (LicenseStore, bool) { return nil, false }

func (s relayKeyring) Load(ctx context.Context) (string, error) {
	keyringMu.Lock()
	defer keyringMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	value, err := keyring.Get(relayService, s.account)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrLicenseNotFound
	}
	if err != nil || strings.TrimSpace(value) == "" {
		return "", ErrLicenseStoreUnavailable
	}
	return value, nil
}

func (s relayKeyring) Replace(ctx context.Context, value string) error {
	if strings.TrimSpace(value) == "" || strings.ContainsRune(value, 0) {
		return errors.New("invalid relay credential; use Clear to remove it")
	}
	keyringMu.Lock()
	defer keyringMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := keyring.Set(relayService, s.account, value); err != nil {
		return ErrLicenseStoreUnavailable
	}
	return nil
}

func (s relayKeyring) Clear(ctx context.Context) error {
	keyringMu.Lock()
	defer keyringMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := keyring.Delete(relayService, s.account); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return ErrLicenseStoreUnavailable
	}
	return nil
}
