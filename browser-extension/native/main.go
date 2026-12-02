// Redline's native messaging host. It exposes no HTTP listener and never
// returns credentials to the extension. stdout is exclusively framed JSON.
package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/config"
)

const maxMessage = 64 << 10
const candidateTTL = 10 * time.Minute

var errAccountsBusy = errors.New("accounts file is busy")

var orgPattern = regexp.MustCompile(`^org-[A-Za-z0-9_-]{1,64}$`)

type request struct {
	Action       string `json:"action"`
	ID           string `json:"id,omitempty"`
	Vendor       string `json:"vendor,omitempty"`
	Organization string `json:"organization,omitempty"`
	Key          string `json:"key,omitempty"`
	Candidate    string `json:"candidate,omitempty"`
	Label        string `json:"label,omitempty"`
}
type response struct {
	Code  string `json:"code,omitempty"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Data  any    `json:"data,omitempty"`
}
type account struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Vendor       string `json:"vendor"`
	Organization string `json:"organization"`
	Status       string `json:"status"`
	External     bool   `json:"external"`
	Disabled     bool   `json:"disabled"`
}
type candidate struct {
	Token        string   `json:"token"`
	Vendor       string   `json:"vendor"`
	Organization string   `json:"organization"`
	Name         string   `json:"name"`
	Matches      []string `json:"matches"`
	key          string
	expires      time.Time
}
type host struct {
	mu         sync.Mutex
	configPath string
	store      apicredits.SecretStore
	openai     apicredits.Client
	console    apicredits.ConsoleClient
	pending    map[string]candidate
	now        func() time.Time
}

func main() {
	flags := flag.NewFlagSet("redline-browser-host", flag.ContinueOnError)
	path := flags.String("config", "", "absolute path to the Redline service configuration")
	if flags.Parse(os.Args[1:]) != nil || *path == "" {
		os.Exit(1)
	}
	h := &host{configPath: *path, store: apicredits.DefaultSecretStore(*path), pending: map[string]candidate{}, now: time.Now}
	if err := serve(os.Stdin, os.Stdout, h.handle); err != nil {
		os.Exit(1)
	}
}

func serve(in io.Reader, out io.Writer, handle func(request) response) error {
	for {
		var size uint32
		if err := binary.Read(in, binary.NativeEndian, &size); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if size == 0 || size > maxMessage {
			return errors.New("invalid frame length")
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(in, body); err != nil {
			return err
		}
		var req request
		reply := response{Error: "Invalid request."}
		if json.Unmarshal(body, &req) == nil {
			reply = handle(req)
		}
		data, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		if err := binary.Write(out, binary.NativeEndian, uint32(len(data))); err != nil {
			return err
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
	}
}

func (h *host) load() (config.Config, map[string]config.Provider, error) {
	cfg, err := config.Load(h.configPath)
	if err != nil {
		return cfg, nil, errors.New("Cannot load Redline configuration. Check the host's installed config path.")
	}
	providers := map[string]config.Provider{}
	for id, p := range cfg.Providers {
		if p.IsAPICredits() {
			providers[id] = p
		}
	}
	for id, p := range cfg.DisabledAccounts {
		if p.ProviderConfig().IsAPICredits() {
			providers[id] = p.ProviderConfig()
		}
	}
	return cfg, providers, nil
}

func (h *host) fetch(ctx context.Context, vendor, org, key string) error {
	cred := apicredits.Credential{SessionKey: key, OrganizationID: org}
	if vendor == "openai" {
		_, err := h.openai.Fetch(ctx, cred)
		return err
	}
	if vendor == "anthropic" {
		_, err := h.console.Fetch(ctx, cred)
		return err
	}
	return errors.New("unknown vendor")
}

// secretStatus never confuses a locked Keychain with an expired or missing login.
func secretStatus(err error) string {
	if errors.Is(err, config.ErrKeychainInteractionRequired) {
		return "locked"
	}
	if errors.Is(err, apicredits.ErrSecretNotFound) {
		return "missing"
	}
	if err != nil {
		return "unavailable"
	}
	return "saved"
}
func (h *host) checkKey(ctx context.Context, p config.Provider, key string) string {
	err := h.fetch(ctx, p.APICreditsVendor(), p.EffectiveAPICredits().OrganizationID, key)
	if errors.Is(err, apicredits.ErrSessionExpired) || errors.Is(err, apicredits.ErrConsoleSessionExpired) || errors.Is(err, apicredits.ErrNotSessionKey) || errors.Is(err, apicredits.ErrNotConsoleSessionKey) {
		return "expired"
	}
	if err != nil {
		return "unverified"
	}
	return "valid"
}
func (h *host) accountRows(ctx context.Context, cfg config.Config, providers map[string]config.Provider, unlock bool) []account {
	rows := []account{}
	for id, p := range providers {
		settings := p.EffectiveAPICredits()
		rows = append(rows, account{ID: id, Label: p.Label, Vendor: p.APICreditsVendor(), Organization: settings.OrganizationID, External: settings.SessionKeyFile != "", Disabled: cfg.DisabledAccounts[id].ID != ""})
	}
	slices.SortFunc(rows, func(a, b account) int { return strings.Compare(a.ID, b.ID) })
	quiet := config.WithoutKeychainInteraction(ctx)
	stopPrompts := false
	for i := range rows {
		row := &rows[i]
		p := providers[row.ID]
		key, err := apicredits.ResolveSecret(quiet, h.store, row.Vendor, row.ID, apicredits.SecretSessionKey, p.EffectiveAPICredits().SessionKeyFile)
		// Only the explicit unlock request can prompt, and only for items that
		// could not be read quietly. One canceled/failed approval ends the batch.
		if unlock && !stopPrompts && errors.Is(err, config.ErrKeychainInteractionRequired) {
			key, err = apicredits.ResolveSecret(ctx, h.store, row.Vendor, row.ID, apicredits.SecretSessionKey, p.EffectiveAPICredits().SessionKeyFile)
			if err != nil {
				stopPrompts = true
			}
		}
		row.Status = secretStatus(err)
		if unlock && err == nil {
			row.Status = h.checkKey(ctx, p, key)
		}
	}
	return rows
}

func (h *host) handle(req request) response {
	h.mu.Lock()
	defer h.mu.Unlock()
	for token, c := range h.pending {
		if !h.now().Before(c.expires) {
			delete(h.pending, token)
		}
	}
	if req.Action == "discard" {
		clear(h.pending)
		return response{OK: true}
	}
	cfg, providers, err := h.load()
	if err != nil {
		return response{Error: err.Error(), Code: "config_unavailable"}
	}
	timeout := 45 * time.Second
	if req.Action == "unlock" || req.Action == "save" || req.Action == "add" {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	switch req.Action {
	case "list":
		return response{OK: true, Data: h.accountRows(ctx, cfg, providers, false)}
	case "unlock":
		return response{OK: true, Data: h.accountRows(ctx, cfg, providers, true)}
	case "check":
		p, ok := providers[req.ID]
		if !ok {
			return response{Error: "Account no longer exists."}
		}
		key, err := apicredits.ResolveSecret(config.WithoutKeychainInteraction(ctx), h.store, p.APICreditsVendor(), req.ID, apicredits.SecretSessionKey, p.EffectiveAPICredits().SessionKeyFile)
		status := secretStatus(err)
		if err == nil {
			status = h.checkKey(ctx, p, key)
		}
		return response{OK: true, Data: status}
	case "inspect":
		// A new observation supersedes every prior capture, even on failure.
		clear(h.pending)
		if !validKey(req.Vendor, req.Key) {
			return response{Error: "Dashboard session was not recognized."}
		}
		orgs := []apicredits.ConsoleOrganization{}
		if req.Vendor == "anthropic" {
			org, err := h.console.APIOrganization(ctx, req.Key)
			var several *apicredits.SeveralConsoleOrganizationsError
			if errors.As(err, &several) {
				orgs = several.Organizations
			} else if err != nil {
				return response{Error: "Could not verify this Console session. Open the dashboard and try again."}
			} else {
				orgs = append(orgs, org)
			}
		} else {
			if !orgPattern.MatchString(req.Organization) {
				return response{Error: "Select an OpenAI organization and open its Credit grants page, then retry."}
			}
			orgs = append(orgs, apicredits.ConsoleOrganization{UUID: req.Organization, Name: req.Organization})
		}
		rows := []candidate{}
		for _, org := range orgs {
			if len(rows) >= 20 {
				break
			}
			if err := h.fetch(ctx, req.Vendor, org.UUID, req.Key); err != nil {
				continue
			}
			token := make([]byte, 16)
			if _, err := rand.Read(token); err != nil {
				return response{Error: "Could not prepare the session."}
			}
			c := candidate{Token: hex.EncodeToString(token), Vendor: req.Vendor, Organization: org.UUID, Name: org.DisplayName(), Matches: []string{}, key: req.Key, expires: h.now().Add(candidateTTL)}
			for id, p := range providers {
				if p.APICreditsVendor() == c.Vendor && sameOrg(c.Vendor, p.EffectiveAPICredits().OrganizationID, c.Organization) {
					c.Matches = append(c.Matches, id)
				}
			}
			slices.Sort(c.Matches)
			h.pending[c.Token] = c
			tokenID := c.Token
			time.AfterFunc(candidateTTL, func() { h.mu.Lock(); defer h.mu.Unlock(); delete(h.pending, tokenID) })
			rows = append(rows, c)
		}
		if len(rows) == 0 {
			return response{Error: "No API credit organization could be verified. Check dashboard access or try again later."}
		}
		return response{OK: true, Data: rows}
	case "save", "add":
		c, ok := h.pending[req.Candidate]
		if !ok {
			return response{Error: "Session capture expired. Connect the dashboard again."}
		}
		// Revalidate immediately before writing, including organization access.
		if err := h.fetch(ctx, c.Vendor, c.Organization, c.key); err != nil {
			return response{Error: "Session could not be verified again. No changes were made."}
		}
		if req.Action == "save" {
			p, ok := providers[req.ID]
			if !ok || p.APICreditsVendor() != c.Vendor || !sameOrg(c.Vendor, p.EffectiveAPICredits().OrganizationID, c.Organization) {
				return response{Error: "This organization does not match that account. No session was replaced."}
			}
			if p.EffectiveAPICredits().SessionKeyFile != "" {
				return response{Error: "This account uses session_key_file. Update it through your secret manager."}
			}
			if err := h.store.Replace(ctx, req.ID, apicredits.SecretSessionKey, c.key); err != nil {
				return response{Error: "Could not save the session in Redline's secret store."}
			}
			delete(h.pending, req.Candidate)
			return response{OK: true, Data: "Session saved. Redline reads it on its next credit poll."}
		}
		if err := config.ValidateAccountID(req.ID); err != nil {
			return response{Error: "Use an account ID of 1–63 lowercase letters, digits, dots, underscores or hyphens; start with a letter or digit."}
		}
		// Serialize extension-host writers across browsers. Existing Redline CLI/API
		// writers do not use this lock, so reload immediately before committing.
		unlock, err := lockAccounts(cfg.AccountsFilePath())
		if errors.Is(err, errAccountsBusy) {
			return response{Error: "Account configuration is busy. Retry shortly."}
		}
		if err != nil {
			return response{Error: "Could not access Redline’s accounts file. Check its location and directory permissions."}
		}
		defer unlock()
		cfg, _, err = h.load()
		if err != nil {
			return response{Error: err.Error(), Code: "config_unavailable"}
		}
		saved, err := config.ReadManagedAccounts(cfg.AccountsFilePath())
		if err != nil {
			return response{Error: "Could not read managed accounts."}
		}
		if _, ok := cfg.Providers[req.ID]; ok {
			return response{Error: "Account ID already exists."}
		}
		for _, a := range saved {
			if a.ID == req.ID {
				return response{Error: "Account ID already exists."}
			}
		}
		for _, p := range cfg.Providers {
			if p.APICreditsVendor() == c.Vendor && sameOrg(c.Vendor, p.EffectiveAPICredits().OrganizationID, c.Organization) {
				return response{Error: "Organization is already configured. Refresh accounts and save its session instead."}
			}
		}
		for _, a := range saved {
			p := a.ProviderConfig()
			if p.APICreditsVendor() == c.Vendor && sameOrg(c.Vendor, p.EffectiveAPICredits().OrganizationID, c.Organization) {
				return response{Error: "Organization is already configured. Refresh accounts and save its session instead."}
			}
		}
		provider := config.ProviderAPICredits
		if c.Vendor == "anthropic" {
			provider = config.ProviderAnthropicAPICredits
		}
		next := append(slices.Clone(saved), config.ManagedAccount{ID: req.ID, Provider: provider, Label: strings.TrimSpace(req.Label), APICredits: &config.APICredits{OrganizationID: c.Organization}})
		if _, err := cfg.WithManagedAccounts(next); err != nil {
			return response{Error: "Account settings conflict with Redline configuration. Choose another ID or label."}
		}
		// Do not clobber an orphaned API/session secret left by a removed account.
		for _, kind := range []string{apicredits.SecretSessionKey, apicredits.SecretAPIKey} {
			if _, err := h.store.Load(ctx, req.ID, kind); !errors.Is(err, apicredits.ErrSecretNotFound) {
				return response{Error: "This ID has existing or unavailable secrets. Choose a new account ID."}
			}
		}
		if err := h.store.Replace(ctx, req.ID, apicredits.SecretSessionKey, c.key); err != nil {
			return response{Error: "Could not save the session. Account was not added."}
		}
		if err := config.WriteManagedAccounts(cfg.AccountsFilePath(), next); err != nil {
			_ = h.store.Clear(ctx, req.ID, apicredits.SecretSessionKey)
			return response{Error: "Could not write managed accounts. Account was not added."}
		}
		delete(h.pending, req.Candidate)
		return response{OK: true, Data: "Account added. Restart Redline to begin monitoring. Add an API key with redline account set-api-key only if you want it to run jobs."}
	default:
		return response{Error: "Unknown host action."}
	}
}

func sameOrg(vendor, a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if vendor == "anthropic" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
func validKey(vendor, key string) bool {
	if len(key) > 16<<10 || len(key) < 10 || strings.ContainsAny(key, " \t\r\n;\x00") {
		return false
	}
	if vendor == "anthropic" {
		return strings.HasPrefix(key, apicredits.ConsoleSessionKeyPrefix)
	}
	return vendor == "openai" && strings.HasPrefix(key, "sess-")
}
