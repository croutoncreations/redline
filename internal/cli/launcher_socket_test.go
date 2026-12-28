//go:build darwin || linux

package cli

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// Keep paths below the Darwin sockaddr_un limit even with long test names.
func launcherRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestLauncherSocketLifecycle(t *testing.T) {
	root := launcherRoot(t)
	socket, err := launcherSocket(root, 7436)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	path := filepath.Join(root, ".launcher", "7436.sock")
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("expected a private launcher directory")
	}
	if _, err := launcherSocket(root, 7436); err == nil {
		t.Fatal("replaced active socket")
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	socket.SetUnlinkOnClose(false) // simulate an unclean exit
	socket.Close()
	next, err := launcherSocket(root, 7436)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("launcher socket survived shutdown")
	}
}

func TestLauncherSocketRejectsUnsafePaths(t *testing.T) {
	root := launcherRoot(t)
	dir := filepath.Join(root, ".launcher")
	reject := func() {
		t.Helper()
		if listener, err := launcherSocket(root, 7436); err == nil {
			listener.Close()
			t.Fatal("accepted unsafe launcher path")
		}
	}
	if err := os.Symlink(launcherRoot(t), dir); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0770); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "7436.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	reject()
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep" {
		t.Fatal("replaced a non-socket file")
	}
}
