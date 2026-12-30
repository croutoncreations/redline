package cli_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/cli"
)

// One definition file creates one resource. Reading only the first document of
// several reported success while the rest were never created.
func TestAddRefusesAFileWithSeveralDocuments(t *testing.T) {
	for _, resource := range []string{"task", "profile"} {
		for name, definition := range map[string]string{
			"second definition": "name: first\n---\nname: second\n",
			"broken second":     "name: first\n---\nname: [\n",
			"after empty":       "name: first\n---\n---\nname: third\n",
		} {
			t.Run(resource+" "+name, func(t *testing.T) {
				posts := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					posts++
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{}`))
				}))
				defer server.Close()
				path := filepath.Join(t.TempDir(), "definitions.yaml")
				if err := os.WriteFile(path, []byte(definition), 0o600); err != nil {
					t.Fatal(err)
				}
				var stdout, stderr bytes.Buffer
				exit := cli.Run([]string{"--api", server.URL, resource, "add", "--file", path},
					&stdout, &stderr, time.Now)
				if exit != 1 || posts != 0 || !strings.Contains(stderr.String(), "decode YAML") {
					t.Fatalf("exit=%d posts=%d stdout=%q stderr=%q", exit, posts, stdout.String(), stderr.String())
				}
			})
		}
	}
}

// Document markers around one definition leave only empty documents.
func TestAddAcceptsOneDocumentWithMarkers(t *testing.T) {
	for _, definition := range []string{
		"---\nname: only\n", "name: only\n---\n", "name: only\n...\n",
		"name: only\n---\n# nothing else\n", "\ufeffname: only\n",
		"---\n---\nname: only\n",
	} {
		posts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			posts++
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		}))
		path := filepath.Join(t.TempDir(), "definition.yaml")
		if err := os.WriteFile(path, []byte(definition), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		exit := cli.Run([]string{"--api", server.URL, "task", "add", "--file", path},
			&stdout, &stderr, time.Now)
		server.Close()
		if exit != 0 || posts != 1 {
			t.Errorf("%q: exit=%d posts=%d stderr=%q", definition, exit, posts, stderr.String())
		}
	}
}
