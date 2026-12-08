package mobiledemo

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/relay"
)

// LoadHostSigner reads a dedicated DEMO relay issuer seed. Never reuse a paid
// production issuer's private key. Configure only its public half on the demo
// relay. Short expiry and one phone per host are fixed, not caller-controlled.
func LoadHostSigner(path string) (func(string, time.Time) (string, error), error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 {
		return nil, errors.New("demo signing seed must be a private regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("could not open demo signing seed")
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		return nil, errors.New("demo signing seed changed while opening")
	}
	encoded, err := io.ReadAll(io.LimitReader(file, 256))
	if err != nil || len(encoded) >= 256 {
		return nil, errors.New("invalid demo signing seed")
	}
	return HostSignerFromSeed(string(encoded))
}

// HostSignerFromSeed supports runtime secret injection in isolated containers.
// The seed must belong to the dedicated demo relay, never the paid issuer.
func HostSignerFromSeed(encoded string) (func(string, time.Time) (string, error), error) {
	// Standard base64 with optional trailing newline; exactly 32 bytes of seed.
	var seed []byte
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid demo signing seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	return func(sessionID string, deadline time.Time) (string, error) {
		now := time.Now()
		if !deadline.After(now) || deadline.After(now.Add(time.Hour)) {
			return "", errors.New("invalid demo host deadline")
		}
		payload, err := json.Marshal(map[string]any{"exp": deadline.Unix(), "sid": relay.SessionSID(sessionID), "max_clients": 1})
		if err != nil {
			return "", errors.New("could not authorize demo host")
		}
		// Match the existing relay contract: standard-base64 claims followed by
		// a standard-base64 Ed25519 signature over the raw claims bytes.
		return base64.StdEncoding.EncodeToString(payload) + "." + base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload)), nil
	}, nil
}
