package config

import (
	"context"
	"errors"

	"github.com/zalando/go-keyring"
)

func (s relayKeyring) vault(_ context.Context, op vaultOperation, value string) (string, error) {
	var err error
	switch op {
	case readLicense:
		value, err = keyring.Get(relayService, s.account)
	case writeLicense:
		err = keyring.Set(relayService, s.account, value)
	case deleteLicense:
		err = keyring.Delete(relayService, s.account)
	}
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrLicenseNotFound
	}
	return value, err
}
