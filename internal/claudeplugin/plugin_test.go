// Package claudeplugin validates the Claude Code plugin packaging checked into
// this repository. It does not talk to Anthropic's plugin directory.
package claudeplugin

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
}

func readJSON(t *testing.T, path string, dest any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}

func TestPluginManifest(t *testing.T) {
	root := repoRoot(t)
	pluginRoot := filepath.Join(root, "plugins", "redline")
	manifestPath := filepath.Join(pluginRoot, ".claude-plugin", "plugin.json")

	var manifest map[string]any
	readJSON(t, manifestPath, &manifest)

	requiredStrings := []string{"name", "description", "version", "license", "homepage", "repository"}
	for _, key := range requiredStrings {
		value, ok := manifest[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			t.Fatalf("plugin.json %q must be a non-empty string", key)
		}
	}
	if manifest["name"] != "redline" {
		t.Fatalf("plugin name = %v, want redline", manifest["name"])
	}
	if !strings.Contains(strings.ToLower(manifest["description"].(string)), "budget-aware") {
		t.Fatalf("description should reflect Redline positioning (budget-aware): %v", manifest["description"])
	}
	author, ok := manifest["author"].(map[string]any)
	if !ok || author["name"] != "Crouton Creations" {
		t.Fatalf("author = %#v", manifest["author"])
	}
	keywords, ok := manifest["keywords"].([]any)
	if !ok || len(keywords) == 0 {
		t.Fatal("keywords must be a non-empty array")
	}
	if manifest["icon"] != "./.claude-plugin/icon.png" {
		t.Fatalf("icon = %v, want ./.claude-plugin/icon.png", manifest["icon"])
	}

	// .claude-plugin/ holds the manifest plus the directory listing icon only.
	entries, err := os.ReadDir(filepath.Join(pluginRoot, ".claude-plugin"))
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"plugin.json": true, "icon.png": true}
	for _, entry := range entries {
		if !allowed[entry.Name()] {
			t.Fatalf("unexpected file under .claude-plugin/: %s", entry.Name())
		}
	}
}

func TestPluginIconPNG(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, "plugins", "redline", ".claude-plugin", "icon.png")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const maxBytes = 2 * 1024 * 1024
	if len(raw) == 0 || len(raw) >= maxBytes {
		t.Fatalf("icon.png size = %d, want (0, %d)", len(raw), maxBytes)
	}
	if len(raw) < 24 || string(raw[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatal("icon.png must be a PNG")
	}
	width := binary.BigEndian.Uint32(raw[16:20])
	height := binary.BigEndian.Uint32(raw[20:24])
	if width != height {
		t.Fatalf("icon must be square, got %dx%d", width, height)
	}
	if width < 512 || width > 2048 {
		t.Fatalf("icon side = %d, want 512–2048", width)
	}
}

func TestMCPConfigLaunchesRedlineMCP(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, "plugins", "redline", ".mcp.json")

	var config struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Type    string   `json:"type"`
			URL     string   `json:"url"`
		} `json:"mcpServers"`
	}
	readJSON(t, path, &config)

	server, ok := config.MCPServers["redline"]
	if !ok {
		t.Fatal(".mcp.json missing mcpServers.redline")
	}
	if server.Command != "redline" {
		t.Fatalf("command = %q, want redline", server.Command)
	}
	if len(server.Args) != 1 || server.Args[0] != "mcp" {
		t.Fatalf("args = %#v, want [mcp]", server.Args)
	}
	if server.Type != "" || server.URL != "" {
		t.Fatalf("stdio server must not set type/url: %#v", server)
	}
}

func TestMarketplaceCatalog(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, ".claude-plugin", "marketplace.json")

	var marketplace struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Owner       struct {
			Name string `json:"name"`
		} `json:"owner"`
		Plugins []struct {
			Name    string `json:"name"`
			Source  string `json:"source"`
			Version string `json:"version"`
		} `json:"plugins"`
	}
	readJSON(t, path, &marketplace)

	if marketplace.Name != "redline" {
		t.Fatalf("marketplace name = %q", marketplace.Name)
	}
	if marketplace.Owner.Name == "" {
		t.Fatal("marketplace owner.name required")
	}
	if len(marketplace.Plugins) != 1 {
		t.Fatalf("plugins = %d, want 1", len(marketplace.Plugins))
	}
	plugin := marketplace.Plugins[0]
	if plugin.Name != "redline" || plugin.Source != "./plugins/redline" {
		t.Fatalf("plugin entry = %#v", plugin)
	}
	sourceDir := filepath.Join(root, "plugins", "redline")
	if _, err := os.Stat(filepath.Join(sourceDir, ".claude-plugin", "plugin.json")); err != nil {
		t.Fatalf("marketplace source missing plugin.json: %v", err)
	}
}

func TestSkillsPresentAndGrounded(t *testing.T) {
	root := repoRoot(t)
	skillsRoot := filepath.Join(root, "plugins", "redline", "skills")
	wantSkills := []string{"check-capacity", "queue-job", "setup"}

	registeredTools := mcpToolNames(t, root)
	toolMention := regexp.MustCompile(`\bredline_[a-z][a-z0-9]*(?:_[a-z0-9]+)*\b`)

	for _, name := range wantSkills {
		skillPath := filepath.Join(skillsRoot, name, "SKILL.md")
		raw, err := os.ReadFile(skillPath)
		if err != nil {
			t.Fatalf("read skill %s: %v", name, err)
		}
		text := string(raw)
		if !strings.HasPrefix(text, "---\n") {
			t.Fatalf("%s: missing YAML frontmatter", skillPath)
		}
		end := strings.Index(text[4:], "\n---\n")
		if end < 0 {
			t.Fatalf("%s: unterminated frontmatter", skillPath)
		}
		front := text[4 : 4+end]
		if !strings.Contains(front, "name: "+name) {
			t.Fatalf("%s: frontmatter name must be %q", skillPath, name)
		}
		if !strings.Contains(front, "description:") {
			t.Fatalf("%s: frontmatter description required", skillPath)
		}
		body := strings.ToLower(text[4+end+5:])
		for _, needle := range []string{"allowance", "local"} {
			if !strings.Contains(body, needle) {
				t.Fatalf("%s: expected positioning term %q in skill body", skillPath, needle)
			}
		}
		for _, match := range toolMention.FindAllString(text, -1) {
			if !registeredTools[match] {
				t.Fatalf("%s mentions unknown MCP tool %q", skillPath, match)
			}
		}
		if name == "check-capacity" && !strings.Contains(text, "redline_scheduler_evaluate") {
			t.Fatalf("%s should prefer redline_scheduler_evaluate", skillPath)
		}
		if name == "check-capacity" && !strings.Contains(text, "Never") {
			t.Fatalf("%s should forbid dispatch", skillPath)
		}
	}

	entries, err := os.ReadDir(skillsRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(wantSkills) {
		t.Fatalf("skills dirs = %d, want %d", len(entries), len(wantSkills))
	}
}

func mcpToolNames(t *testing.T, root string) map[string]bool {
	t.Helper()
	serverGo, err := os.ReadFile(filepath.Join(root, "internal", "mcpserver", "server.go"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?:readTool|mutationTool)\("([^"]+)"`)
	names := map[string]bool{}
	for _, match := range re.FindAllSubmatch(serverGo, -1) {
		names[string(match[1])] = true
	}
	if len(names) < 20 {
		t.Fatalf("expected many MCP tools in server.go, got %d", len(names))
	}
	return names
}
