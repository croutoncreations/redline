//go:build darwin || linux

package cli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// The launcher must never send an owner credential to whoever happens to
// own a TCP port. Bind only after acquiring the service port, and keep the
// socket in the same trust boundary as the token. The HTTP server handles
// authentication and drains both listeners together on shutdown.
func serveLauncherSocket(server *http.Server, addr net.Addr, root string, stderr io.Writer) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		return
	}
	listener, err := launcherSocket(root, tcp.Port)
	if err != nil {
		// An unsuitable custom config directory must not break the main service.
		fmt.Fprintf(stderr, "Redline launcher socket unavailable: %v\n", err)
		return
	}
	go func() { _ = server.Serve(listener) }()
}

func launcherSocket(root string, port int) (*net.UnixListener, error) {
	if err := checkLauncherDir(root, 0022); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, ".launcher")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := checkLauncherDir(dir, 0077); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, strconv.Itoa(port)+".sock")
	addr := &net.UnixAddr{Net: "unix", Name: path}
	listener, err := net.ListenUnix("unix", addr)
	if !errors.Is(err, syscall.EADDRINUSE) {
		return listener, err
	}
	// A crash can leave a stale socket. Never replace a symlink, ordinary
	// file, or a listener already serving this config on another interface.
	info, statErr := os.Lstat(path)
	if statErr != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, err
	}
	conn, dialErr := net.DialTimeout("unix", path, 250*time.Millisecond)
	if dialErr == nil {
		conn.Close()
		return nil, err
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return nil, err
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}
	return net.ListenUnix("unix", addr)
}

func checkLauncherDir(path string, forbidden os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Mode().Perm()&forbidden != 0 {
		return fmt.Errorf("unsafe launcher directory %q", path)
	}
	return nil
}
