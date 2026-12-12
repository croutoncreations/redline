package cli

import (
	"net"
	"os"
	"syscall"
	"testing"
)

func TestAddressInUseRecognizesWinsockOnWindows(t *testing.T) {
	bindErr := func(errno syscall.Errno) error {
		return &net.OpError{Op: "listen", Net: "tcp", Err: os.NewSyscallError("bind", errno)}
	}
	for _, tc := range []struct {
		name string
		err  error
		goos string
		want bool
	}{
		{"unix EADDRINUSE", bindErr(syscall.EADDRINUSE), "linux", true},
		{"windows WSAEADDRINUSE", bindErr(wsaeaddrinuse), "windows", true},
		{"winsock code off windows", bindErr(wsaeaddrinuse), "linux", false},
		{"other bind error", bindErr(syscall.EACCES), "windows", false},
	} {
		if got := addressInUse(tc.err, tc.goos); got != tc.want {
			t.Errorf("%s: addressInUse = %v, want %v", tc.name, got, tc.want)
		}
	}
}
