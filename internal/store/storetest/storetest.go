// Package storetest speeds up tests that need many fresh databases.
//
// Running every schema migration on each store.Open is cheap normally but
// roughly 30x slower under the race detector, and the API tests open hundreds
// of fresh databases. Open runs the real migrations once per process, keeps
// the resulting file, and seeds each new database from it. The store package
// has its own tests for the migrations themselves.
package storetest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/croutoncreations/redline/internal/store"
)

var (
	templateOnce  sync.Once
	templateBytes []byte
	templateErr   error
)

func template() ([]byte, error) {
	templateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "redline-storetest-")
		if err != nil {
			templateErr = err
			return
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "template.db")
		db, err := store.Open(path)
		if err != nil {
			templateErr = err
			return
		}
		// Closing the last connection checkpoints the WAL into the main file.
		if err := db.Close(); err != nil {
			templateErr = err
			return
		}
		templateBytes, templateErr = os.ReadFile(path)
	})
	return templateBytes, templateErr
}

// Open behaves like store.Open. When path does not exist yet it first seeds
// the file with an already-migrated schema; an existing database is opened
// untouched so restart and upgrade tests still exercise the real path.
func Open(path string) (*store.DB, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		data, err := template()
		if err != nil {
			return nil, fmt.Errorf("build migrated template database: %w", err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
	}
	return store.Open(path)
}
