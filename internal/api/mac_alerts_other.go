//go:build !darwin || !cgo

package api

import "errors"

const macAlertsAvailable = false

func macPreferences(string, *bool) (map[string]bool, error) {
	return nil, errors.New("Notification preferences require the Redline Mac app service.")
}
