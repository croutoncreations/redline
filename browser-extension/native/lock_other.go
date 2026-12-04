//go:build !darwin && !linux

package main

import "errors"

func lockAccounts(string) (func(), error) {
	return nil, errors.New("adding accounts is currently supported on macOS and Linux")
}
