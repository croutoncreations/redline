//go:build !darwin && !linux

package cli

import (
	"io"
	"net"
	"net/http"
)

func serveLauncherSocket(*http.Server, net.Addr, string, io.Writer) {}
