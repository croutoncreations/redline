//go:build !android

package config

import (
	"context"

	"github.com/godbus/dbus/v5"
	ss "github.com/zalando/go-keyring/secret_service"
)

// A background service cannot answer an interactive unlock prompt. Use
// bounded Secret Service calls on a private connection, never requesting
// Unlock or Prompt. Closing the connection also releases its session.
func (s relayKeyring) vault(ctx context.Context, op vaultOperation, value string) (string, error) {
	const (
		name       = "org.freedesktop.secrets"
		root       = "/org/freedesktop/secrets"
		service    = "org.freedesktop.Secret.Service"
		collection = "org.freedesktop.Secret.Collection"
		item       = "org.freedesktop.Secret.Item"
	)
	bus, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(ctx))
	if err != nil {
		return "", err
	}
	defer bus.Close()
	if err := bus.Auth(nil); err != nil {
		return "", err
	}
	if err := bus.Hello(); err != nil {
		return "", err
	}
	svc := bus.Object(name, root)
	var paths []dbus.ObjectPath
	var collections dbus.Variant
	if err := svc.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, service, "Collections").Store(&collections); err != nil {
		return "", err
	}
	if err := collections.Store(&paths); err != nil {
		return "", err
	}
	store := bus.Object(name, root+"/aliases/default")
	for _, path := range paths {
		if path == root+"/collection/login" {
			store = bus.Object(name, path)
			break
		}
	}
	var locked dbus.Variant
	if err := store.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, collection, "Locked").Store(&locked); err != nil || locked.Value() != false {
		return "", ErrLicenseStoreUnavailable
	}
	attrs := map[string]string{"service": relayService, "username": s.account}
	var match []dbus.ObjectPath
	if err := store.CallWithContext(ctx, collection+".SearchItems", 0, attrs).Store(&match); err != nil || len(match) > 1 {
		return "", ErrLicenseStoreUnavailable
	}
	if op != writeLicense && len(match) == 0 {
		return "", ErrLicenseNotFound
	}
	var prompt dbus.ObjectPath
	if op == deleteLicense {
		if err := bus.Object(name, match[0]).CallWithContext(ctx, item+".Delete", 0).Store(&prompt); err != nil || prompt != "/" {
			return "", ErrLicenseStoreUnavailable
		}
		return "", nil
	}
	var session dbus.ObjectPath
	var output dbus.Variant
	if err := svc.CallWithContext(ctx, service+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &session); err != nil {
		return "", err
	}
	if op == writeLicense {
		props := map[string]dbus.Variant{item + ".Label": dbus.MakeVariant("Redline hosted relay"), item + ".Attributes": dbus.MakeVariant(attrs)}
		var created dbus.ObjectPath
		if err := store.CallWithContext(ctx, collection+".CreateItem", 0, props, ss.NewSecret(session, value), true).Store(&created, &prompt); err != nil || prompt != "/" || created == "/" {
			return "", ErrLicenseStoreUnavailable
		}
		return "", nil
	}
	var secret ss.Secret
	if err := bus.Object(name, match[0]).CallWithContext(ctx, item+".GetSecret", 0, session).Store(&secret); err != nil {
		return "", err
	}
	return string(secret.Value), nil
}
