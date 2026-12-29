package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Push struct {
	RelayURL      string `yaml:"relay_url"`
	AuthTokenFile string `yaml:"auth_token_file"`
}

func (p Push) Validate() error {
	if p.RelayURL == "" {
		return nil
	}
	u, err := url.Parse(p.RelayURL)
	// A rejected URL is described, not echoed: it may carry credentials.
	fault := ""
	switch {
	case err != nil:
		fault = "it is not a valid URL"
	case u.Host == "" || u.Opaque != "":
		fault = "it has no host (start it with https://)"
	case u.User != nil:
		fault = "it contains credentials"
	case u.RawQuery != "":
		fault = "it contains a query string"
	case u.Fragment != "":
		fault = "it contains a fragment"
	}
	if fault != "" {
		return fmt.Errorf("push.relay_url must be an absolute HTTPS URL without credentials, query, or fragment; %s", fault)
	}
	ip := net.ParseIP(u.Hostname())
	loopback := strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return fmt.Errorf("push.relay_url requires HTTPS (HTTP is allowed only on loopback), got %s://%s", u.Scheme, u.Host)
	}
	if p.AuthTokenFile == "" {
		return fmt.Errorf("push.auth_token_file is required when push.relay_url is set; give the absolute path of a mode 0600 file holding the shared secret")
	}
	info, err := os.Stat(p.AuthTokenFile)
	if err != nil {
		return p.authTokenFileError("inspect", err)
	}
	if !info.Mode().IsRegular() {
		found := "a special file"
		if info.IsDir() {
			found = "a directory"
		}
		return fmt.Errorf("push.auth_token_file must be a regular file, but the configured path is %s", found)
	}
	// Windows reports fixed permission bits regardless of the file's ACL.
	if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode != 0600 {
		return fmt.Errorf("push.auth_token_file has mode %04o, want 0600; run chmod 600 on that file", mode)
	}
	return nil
}

// authTokenFileError reports why the secret file could not be used without the
// configured path: a secret pasted where the path belongs would reach the logs.
func (p Push) authTokenFileError(action string, err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	hint := ""
	if !filepath.IsAbs(p.AuthTokenFile) {
		hint = " (the configured value is not an absolute path; use one)"
	}
	return fmt.Errorf("cannot %s the file named by push.auth_token_file: %w%s", action, err, hint)
}

// ReadAuthToken reads the shared secret at startup without including its path
// or content in errors. It is never serialized into config or API responses.
func (p Push) ReadAuthToken() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	bytes, err := os.ReadFile(p.AuthTokenFile)
	if err != nil {
		return "", p.authTokenFileError("read", err)
	}
	token := strings.TrimSpace(string(bytes))
	if token == "" {
		return "", fmt.Errorf("push.auth_token_file is empty; write the shared secret to it on one line")
	}
	if strings.ContainsAny(token, "\r\n") {
		return "", fmt.Errorf("push.auth_token_file holds more than one line; it must hold only the shared secret, on one line")
	}
	return token, nil
}
