package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/croutoncreations/redline/internal/agyusage"
	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/artifacts"
	"github.com/croutoncreations/redline/internal/calibration"
	"github.com/croutoncreations/redline/internal/capacity"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/cursorusage"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/discovery"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/duet"
	"github.com/croutoncreations/redline/internal/execution"
	"github.com/croutoncreations/redline/internal/grokbot"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/hermes"
	"github.com/croutoncreations/redline/internal/launchmetrics"
	"github.com/croutoncreations/redline/internal/muse"
	"github.com/croutoncreations/redline/internal/nativeusage"
	"github.com/croutoncreations/redline/internal/notification"
	"github.com/croutoncreations/redline/internal/openusage"
	"github.com/croutoncreations/redline/internal/pairing"
	"github.com/croutoncreations/redline/internal/primer"
	"github.com/croutoncreations/redline/internal/profilelogin"
	"github.com/croutoncreations/redline/internal/push"
	"github.com/croutoncreations/redline/internal/relay"
	"github.com/croutoncreations/redline/internal/resetreminder"
	"github.com/croutoncreations/redline/internal/resetsignal"
	autoscheduler "github.com/croutoncreations/redline/internal/scheduler"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/tasktemplate"
	"github.com/croutoncreations/redline/internal/tokenlog"
	"github.com/croutoncreations/redline/internal/usage"
	"github.com/croutoncreations/redline/internal/workspace"
	"github.com/google/uuid"
)

type Executor interface {
	Execute(context.Context, domain.Run, domain.Task, domain.ExecutionProfile) error
}

type Notifier interface {
	Notify(context.Context, domain.NotificationEvent) error
}

type HarnessDiscoverer interface {
	Discover(context.Context) discovery.Catalog
}

type relayManagement interface {
	Status() config.RelayStatus
	Configure(context.Context, config.RelayConfigureRequest) (config.RelayStatus, error)
	Devices(context.Context) ([]relay.Activation, error)
	DeactivateDevice(context.Context, string) error
	Portal(context.Context) (*url.URL, error)
	Deactivate(context.Context) (config.RelayStatus, error)
	StartSignIn(context.Context, string) (config.RelaySignInStatus, error)
	SignInStatus() config.RelaySignInStatus
	CancelSignIn() config.RelaySignInStatus
}

type HermesDiscoverer interface {
	Discover(context.Context, domain.RuntimeConnection) (hermes.Discovery, error)
	ListJobs(context.Context, domain.RuntimeConnection) ([]hermes.Job, error)
	TriggerJob(context.Context, domain.RuntimeConnection, string) (hermes.Job, error)
}

type Server struct {
	macAlertSettings   macAlertSettings
	efficiencyCapacity efficiencyCapacityCache
	// config is the configuration at startup. Read cfg() instead: live
	// replaces it once accounts change.
	config config.Config
	live   atomic.Pointer[config.Config]
	// accountGate is held for reading while a job or reset is committed to
	// (holdAccount), and for writing while accounts are replaced.
	accountGate sync.RWMutex
	// loopContext is StartScheduler's context, guarded by startMu.
	loopContext        context.Context
	store              *store.DB
	now                func() time.Time
	executor           Executor
	notifier           Notifier
	push               *push.Dispatcher
	revision           workspace.RevisionResolver
	artifacts          artifacts.Reader
	schedulerMu        sync.Mutex
	scheduler          *autoscheduler.Loop
	usageMonitor       *autoscheduler.Loop
	profileLogins      *profileLogins
	creditsSessions    creditsSessionAlerts
	resetSignalLoop    *autoscheduler.Loop
	resetSignalFetcher resetsignal.Fetcher
	resetSignalSleep   func(context.Context, time.Duration) error
	resetSignalSources []resetsignal.Source
	resetFiresaleMu    sync.Mutex
	// legacyDevice* is the shared session that legacy master-token cookies
	// migrate to; see legacyDeviceSession.
	// dashboardStreamInterval overrides the event-stream tick (tests only).
	dashboardStreamInterval time.Duration
	legacyDeviceMu          sync.Mutex
	legacyDeviceToken       string
	legacyDeviceID          string
	resetSignalMu           sync.Mutex
	resetPollMu             sync.Mutex
	// resetSignalState is Codex's; antigravitySignalState is Antigravity's.
	resetSignalState       resetsignal.State
	antigravitySignalState resetsignal.State
	resetNextRead          map[string]time.Time
	resetDeferred          map[string]resetsignal.SourceError
	resetLastResults       map[string]resetsignal.SourceResult
	discovery              HarnessDiscoverer
	// cursorAccounts confirms the Cursor CLI and app share one account
	// before a Cursor account's usage is read.
	cursorAccounts cursorusage.AccountCheck
	// antigravity reads provider: antigravity accounts through the agy CLI.
	antigravity *agyusage.UsageSource
	primer      *primer.Service
	hermes      HermesDiscoverer
	// grokCallbacks completes in-flight grok-bot harness waits when Growth Bot
	// POSTs /v1/external/grok-bot/callback with the per-job Bearer token.
	grokCallbacks *grokbot.Registry
	// grokCallbackSlots bounds concurrent public callback body reads.
	// grokCallbackTokens admits one in-flight body per pending callback token,
	// so a replayed token cannot occupy the whole pool.
	// grokCallbackConnections counts in-flight bodies per runtime connection,
	// so one webhook cannot fill the shared callback pool.
	// tunnelRejectSlots bounds concurrent body reads for other requests that
	// arrive on the public callback tunnel and are refused before the API.
	// grokCallbackBodyTimeout overrides the public body-read deadline in tests.
	grokCallbackSlots       chan struct{}
	grokCallbackTokenMu     sync.Mutex
	grokCallbackTokens      map[string]struct{}
	grokCallbackConnections map[string]int
	tunnelRejectSlots       chan struct{}
	grokCallbackBodyTimeout time.Duration
	usageSources            *usage.Manager
	// cursorUsage is display-only Cursor and Grok Bot tracking. It is kept
	// apart from usageSources so it can never reach scheduling decisions.
	cursorUsage *cursorusage.Tracker
	// apiCredits reads API credit balances for openai- and anthropic-api-credits
	// accounts; apiCreditSecrets holds their session and API keys, which
	// never leave this machine.
	apiCredits       *apicredits.UsageSource
	apiCreditSecrets apicredits.SecretStore
	// discoverMu is taken before catalogMu, which guards discovery and the
	// catalog fields. catalogGeneration counts changes to discovery.
	discoverMu        sync.Mutex
	catalogGeneration int
	catalogMu         sync.Mutex
	catalog           discovery.Catalog
	catalogAt         time.Time
	mux               *http.ServeMux
	workers           sync.WaitGroup
	loopWorkers       sync.WaitGroup
	startMu           sync.Mutex
	started           bool
	launches          dashboardLaunches
	pairingMu         sync.Mutex
	pairing           map[string]time.Time
	// redeemed remembers a spent token for a short while after the fact, so
	// the surface that showed the code can learn the phone got in. Without
	// this a redeem was a deletion and nothing more: the sheet kept showing
	// a dead code and had no way to say "paired".
	redeemed         map[string]time.Time
	relayRuntime     config.RelayRuntime
	relayManager     relayManagement
	mintPairingToken func() (string, error)
	manualFiresaleMu sync.Mutex

	redeemer            bankedResetRedeemer
	atLimitResets       atLimitResetReader
	redemptionDisabled  bool
	redemptionMu        sync.Mutex
	redemptionsInFlight map[string]bool

	dashboardHealthCache      statusCache[struct{}, domain.OperationalHealth]
	dashboardCalibrationCache statusCache[string, calibration.Estimate]
}

// redeemedMemory is how long a spent token stays reportable as redeemed.
// Longer than the sheet's poll interval by a wide margin, and long enough
// that a redeem in the token's last second is not read as an expiry by the
// next poll; short enough that the map cannot grow without bound.
//
// A minute is enough only because every surface that shows a code mints a
// fresh token each time it opens (the menu-bar sheet does so in
// PairDeviceWindowController.show; the CLI runs once). Nothing asks about a
// token it did not just mint, so nothing needs the answer later than this.
// A surface that kept a token across opens would need a longer memory, and
// this is the line to change -- together with
// PairDeviceModel.redeemMemoryMargin in the macOS app, which must not exceed
// it: a sheet that polls longer than the service remembers reads a real
// redeem as expired.
//
// Kept in memory with the tokens themselves, so a service restart forgets a
// redeem along with everything else: a sheet open across a restart reads
// "expired" for a code the phone actually spent. The phone is paired either
// way; the sheet is merely wrong about it once.
const redeemedMemory = time.Minute

func NewServer(cfg config.Config, database *store.DB, now func() time.Time) *Server {
	notifier := configuredNotifier(cfg, database, now)
	callbacks := grokbot.NewRegistry()
	defaultExecutor := execution.Executor{
		Store: database, Workspaces: workspace.Manager{OutputDirectory: cfg.ArtifactsDirectory()},
		Harness: &harness.Adapter{
			Contexts: database,
			GrokBot:  grokbot.Client{Waiters: callbacks},
		},
		Notifier: notifier, UsageRecorder: tokenlog.RunUsageRecorder{Store: database},
		OutputDirectory: cfg.ArtifactsDirectory(), Now: now,
	}
	server := newServer(cfg, database, now, defaultExecutor, workspace.GitRevisionResolver{}, notifier)
	server.grokCallbacks = callbacks
	return server
}

// NewServerWithRelayRuntime injects the service-owned resolved relay boundary.
// NewServer remains compatible for relay-off callers through an explicit off
// adapter and never infers runtime state from bootstrap fields.
func NewServerWithRelayRuntime(cfg config.Config, database *store.DB, now func() time.Time, runtime config.RelayRuntime) *Server {
	server := NewServer(cfg, database, now)
	if runtime != nil {
		server.relayRuntime = runtime
	}
	return server
}

// NewServerWithRelayManager installs the service-owned management boundary.
// Handlers receive no Keychain or issuer dependency of their own.
func NewServerWithRelayManager(cfg config.Config, database *store.DB, now func() time.Time, manager *config.RelayManager) *Server {
	server := NewServerWithRelayRuntime(cfg, database, now, manager)
	server.relayManager = manager
	return server
}

// cursorAccountCheck defers to the server's current Cursor account check.
type cursorAccountCheck struct{ server *Server }

func (c cursorAccountCheck) Verify(ctx context.Context) error {
	if c.server.cursorAccounts == nil {
		return nil
	}
	return c.server.cursorAccounts.Verify(ctx)
}

// SetCursorAccountCheck replaces the check that the Cursor CLI and the
// Cursor app are signed in to the same account. Tests use it to avoid
// depending on this machine's Cursor sign-ins.
func (s *Server) SetCursorAccountCheck(check cursorusage.AccountCheck) { s.cursorAccounts = check }

// SetAgyRunner replaces how the agy CLI is run when reading Antigravity
// usage. Tests use it to avoid depending on this machine's agy sign-in.
func (s *Server) SetAgyRunner(run agyusage.Runner) {
	if s.antigravity != nil {
		s.antigravity.Run = run
	}
}

// SetAPICredits replaces the credit grants client and secret store (tests).
func (s *Server) SetAPICredits(client apicredits.Client, secrets apicredits.SecretStore) {
	s.apiCredits.Client = client
	s.apiCredits.Secrets = secrets
	s.apiCreditSecrets = secrets
}

// SetConsoleCredits replaces the Claude Console credits client (tests).
func (s *Server) SetConsoleCredits(client apicredits.ConsoleClient) {
	s.apiCredits.Console = client
}

func NewServerWithHarnessDiscoverer(cfg config.Config, database *store.DB, now func() time.Time, discoverer HarnessDiscoverer) *Server {
	server := NewServer(cfg, database, now)
	server.discovery = discoverer
	return server
}

// NewDemoServer constructs an API with deterministic in-memory usage and
// discovery adapters. Unlike NewServer it never instantiates provider clients
// or host discovery, making demo mode safe for recordings and screenshots.
func NewDemoServer(
	cfg config.Config,
	database *store.DB,
	now func() time.Time,
	snapshots map[string]decision.UsageSnapshot,
	discoverer HarnessDiscoverer,
	executor Executor,
) *Server {
	server := newServer(cfg, database, now, executor, demoRevisionResolver{}, nil)
	server.redemptionDisabled = true
	server.macAlertSettings.demo = maps.Clone(macAlertDefaults)
	server.redeemer = nil
	source := staticUsageSource{snapshots: snapshots, accounts: cfg.Providers}
	server.usageSources = usage.NewManager(source, source, now)
	// Demo mode never reads real Cursor data, nor runs Claude Code.
	server.cursorUsage = nil
	server.profileLogins = nil
	server.discovery = discoverer
	server.hermes = disabledDemoHermes{}
	server.primer.Pinger = disabledDemoPinger{}
	for accountID, provider := range cfg.Providers {
		_, _, _ = server.usageSources.Fetch(context.Background(), accountID, provider)
	}
	return server
}

type staticUsageSource struct {
	snapshots map[string]decision.UsageSnapshot
	// accounts identifies which account a Fetch is for: the Source contract
	// passes the provider configuration, not the account id, and two demo
	// accounts of one provider differ by their metering identity.
	accounts map[string]config.Provider
}

type demoRevisionResolver struct{}

func (demoRevisionResolver) Resolve(context.Context, domain.ExecutionProfile) (string, error) {
	return "demo-revision-current", nil
}

type disabledDemoPinger struct{}

func (disabledDemoPinger) Ping(context.Context, domain.PrimerSettings) (string, error) {
	return "", fmt.Errorf("window primer pings are disabled in demo mode")
}

type disabledDemoHermes struct{}

func (disabledDemoHermes) Discover(context.Context, domain.RuntimeConnection) (hermes.Discovery, error) {
	return hermes.Discovery{}, fmt.Errorf("hermes discovery is disabled in demo mode")
}
func (disabledDemoHermes) ListJobs(context.Context, domain.RuntimeConnection) ([]hermes.Job, error) {
	return nil, fmt.Errorf("hermes job lookup is disabled in demo mode")
}
func (disabledDemoHermes) TriggerJob(context.Context, domain.RuntimeConnection, string) (hermes.Job, error) {
	return hermes.Job{}, fmt.Errorf("hermes job execution is disabled in demo mode")
}

func (staticUsageSource) Name() string { return "demo" }
func (s staticUsageSource) Fetch(_ context.Context, provider config.Provider) (decision.UsageSnapshot, []byte, error) {
	identity := config.MeteringIdentity(provider)
	for id, configured := range s.accounts {
		if !strings.EqualFold(configured.Provider, provider.Provider) || config.MeteringIdentity(configured) != identity {
			continue
		}
		if snapshot, ok := s.snapshots[id]; ok {
			raw, _ := json.Marshal(snapshot)
			return snapshot, raw, nil
		}
	}
	if len(s.accounts) > 0 {
		// Never another account's numbers: an account without a fixture
		// has no data.
		return decision.UsageSnapshot{}, nil, fmt.Errorf("demo snapshot for this account is unavailable")
	}
	for _, snapshot := range s.snapshots {
		if strings.EqualFold(snapshot.Provider, provider.Provider) {
			raw, _ := json.Marshal(snapshot)
			return snapshot, raw, nil
		}
	}
	return decision.UsageSnapshot{}, nil, fmt.Errorf("demo snapshot for %q is unavailable", provider.Provider)
}

func NewServerWithExecutor(
	cfg config.Config,
	database *store.DB,
	now func() time.Time,
	executor Executor,
) *Server {
	return NewServerWithDependencies(cfg, database, now, executor, workspace.GitRevisionResolver{})
}

func NewServerWithDependencies(
	cfg config.Config,
	database *store.DB,
	now func() time.Time,
	executor Executor,
	revision workspace.RevisionResolver,
) *Server {
	return newServer(cfg, database, now, executor, revision, configuredNotifier(cfg, database, now))
}

func newServer(
	cfg config.Config,
	database *store.DB,
	now func() time.Time,
	executor Executor,
	revision workspace.RevisionResolver,
	notifier Notifier,
) *Server {
	server := &Server{
		config: cfg, store: database, now: now, executor: executor, revision: revision, notifier: notifier,
		pairing:  make(map[string]time.Time),
		redeemed: make(map[string]time.Time),
		relayRuntime: config.NewRelayCoordinator(config.ResolvedRelay{
			RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
			Readiness:         config.RelayReadinessOff,
		}),
		mintPairingToken:        randomPairingToken,
		artifacts:               artifacts.Reader{Root: cfg.ArtifactsDirectory()},
		discovery:               discovery.Service{Now: now, AgyPath: configuredAgyPath(cfg)},
		hermes:                  hermes.Client{},
		grokCallbacks:           grokbot.NewRegistry(),
		grokCallbackSlots:       make(chan struct{}, grokBotCallbackMaxInFlight),
		grokCallbackTokens:      make(map[string]struct{}),
		grokCallbackConnections: make(map[string]int),
		tunnelRejectSlots:       make(chan struct{}, grokBotCallbackMaxInFlight),
	}
	if service, ok := notifier.(notification.Service); ok {
		server.push = service.Push
		if server.push != nil {
			server.push.AllowMobile = server.mobileEventAllowed
			server.push.AllowIOS = server.iosNotificationAllowed
		}
	}
	credentials := nativeusage.NewDefaultCredentials()
	server.redeemer = nativeusage.NewRedeemer(credentials)
	nativeSource := nativeusage.Client{Credentials: credentials, Now: now}
	// provider: cursor accounts read Cursor's monthly subscription pools
	// through these wrappers; every other provider passes straight through.
	// The account check reads through server.cursorAccounts so tests can
	// replace it after construction; production compares the Cursor app's
	// and the Cursor CLI's signed-in accounts.
	server.cursorAccounts = cursorusage.NewLocalAccountCheck(now)
	openUsageWithCursor, nativeWithCursor := cursorusage.NewUsageSources(openusage.Source{}, nativeSource, now,
		cursorAccountCheck{server})
	// API credits accounts read the OpenAI platform or the Claude Console.
	// They are pinned to the native source, so only it needs the wrapper;
	// the pointer lets tests swap the clients after construction.
	apicredits.CaptureSessionKeyEnv()
	server.apiCreditSecrets = apicredits.DefaultSecretStore(cfg.ConfigPath)
	if hasAPICreditsAccount(cfg) {
		if problem := apicredits.KeychainProblem(); problem != "" {
			log.Printf("redline api credits: %s", problem)
		}
	}
	// provider: antigravity accounts read Google Antigravity's quota through
	// the signed-in agy CLI; every other provider passes straight through.
	nativeWithAntigravity := agyusage.NewUsageSource(nativeWithCursor, now)
	server.antigravity = nativeWithAntigravity
	server.apiCredits = &apicredits.UsageSource{Next: muse.Source{Next: duet.Source{Next: nativeWithAntigravity, Now: now}, Now: now}, Client: apicredits.Client{Now: now},
		Console: apicredits.ConsoleClient{Now: now}, Secrets: server.apiCreditSecrets}
	server.usageSources = usage.NewManager(openUsageWithCursor, apiCreditsSource{server}, now)
	// Wrapping hides the native source's banked-reset lookup; keep it.
	server.usageSources.BankedResets = nativeSource
	server.profileLogins = newProfileLogins(cfg, credentials, profilelogin.ClaudeRenewer{}, func(ctx context.Context, account string) bool {
		// Unknown counts as busy: never start a second Claude Code on an
		// account that might be running one.
		active, err := database.ActiveRunCount(ctx, account)
		return err != nil || active > 0
	}, now)
	server.atLimitResets = nativeSource

	if maxSnapshotAge, err := cfg.SnapshotAge(); err == nil {
		server.usageSources.MaxSnapshotAge = maxSnapshotAge
	}
	// Persist rate-limit lockouts beside the on-disk database, which the
	// store has already opened (and so created) by now. A path with no file
	// behind it is in-memory or a test placeholder; persisting there would
	// scatter the lockout file into the working tree.
	if databasePath, err := filepath.Abs(cfg.Database); err == nil {
		if info, statErr := os.Stat(databasePath); statErr == nil && info.Mode().IsRegular() {
			server.usageSources.SetLockoutPath(filepath.Join(filepath.Dir(databasePath), "usage-lockouts.json"))
		}
	}
	server.cursorUsage = newCursorTracker(cfg, func() string { return server.cfg().CursorOpenUsageURL() }, now)
	server.usageSources.SkipBankedResetProviders = skipBankedResets(cfg)
	interval, _ := cfg.SchedulerInterval()
	providers := make([]string, 0, len(cfg.Providers))
	for provider := range cfg.Providers {
		providers = append(providers, provider)
	}
	server.scheduler = autoscheduler.NewLoop(cfg.Scheduler.Enabled, interval, providers, server.dispatchAutomatic)
	monitorInterval, _ := cfg.UsageMonitorInterval()
	server.usageMonitor = autoscheduler.NewLoop(cfg.UsageMonitor.Enabled, monitorInterval, providers, server.monitorProvider)
	server.scheduler.LogFailures(autoscheduler.FailureLog{Name: "scheduler", Redact: openusage.RedactEmails,
		Hint: func(account string) string {
			return "check dispatch history: `redline scheduler attempts --provider " + account + "`"
		}})
	server.usageMonitor.LogFailures(autoscheduler.FailureLog{Name: "usage monitor", Redact: openusage.RedactEmails,
		Hint: func(account string) string {
			return "to retry usage collection now: `redline usage refresh --provider " + account + "`"
		}})
	server.primer = server.newPrimerService()
	resetInterval, _ := cfg.ResetSignalsInterval()
	server.resetSignalFetcher = resetsignal.Fetcher{Now: now}
	server.resetSignalSleep = waitResetSignalStartup
	server.resetSignalLoop = autoscheduler.NewLoop(cfg.ResetSignalsEnabled(), resetInterval, resetsignal.Providers(), server.pollResetSignals)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/resets", server.resets)
	mux.HandleFunc("GET /v1/reset-signals", server.resetSignals)
	mux.HandleFunc("POST /v1/reset-signals/firesale", server.resetSignalFiresale)
	mux.HandleFunc("GET /v1/firesales", server.manualFiresales)
	mux.HandleFunc("POST /v1/firesales", server.startManualFiresale)
	mux.HandleFunc("DELETE /v1/firesales/{account}", server.stopManualFiresale)
	mux.HandleFunc("GET /v1/health", server.health)
	mux.HandleFunc("GET /v1/health/details", server.healthDetails)
	mux.HandleFunc("GET /v1/dashboard", server.dashboard)
	mux.HandleFunc("POST /v1/dashboard/launch", server.createDashboardLaunch)
	mux.HandleFunc("GET /v1/accounts", server.listAccounts)
	mux.HandleFunc("POST /v1/accounts", server.createAccount)
	mux.HandleFunc("POST /v1/accounts/reload", server.reloadAccounts)
	mux.HandleFunc("PATCH /v1/accounts/{account}", server.updateAccount)
	mux.HandleFunc("DELETE /v1/accounts/{account}", server.deleteAccount)
	mux.HandleFunc("GET /v1/accounts/discover/{provider}", server.discoverAccounts)
	mux.HandleFunc("GET /v1/dashboard/events", server.dashboardEvents)
	mux.HandleFunc("GET /v1/cursor-usage", server.cursorUsageReport)
	mux.HandleFunc("POST /v1/pairing", server.createPairingToken)
	mux.HandleFunc("GET /v1/pairing/status", ownerOnly(server.pairingStatus))
	mux.HandleFunc("POST /v1/pairing/redeem", server.redeemPairingToken)
	mux.HandleFunc("GET /v1/relay/status", ownerOnly(server.relayStatus))
	mux.HandleFunc("POST /v1/relay/configure", ownerOnly(server.configureRelay))
	mux.HandleFunc("GET /v1/relay/devices", ownerOnly(server.relayDevices))
	mux.HandleFunc("DELETE /v1/relay/devices/{id}", ownerOnly(server.deactivateRelayDevice))
	mux.HandleFunc("POST /v1/relay/portal", ownerOnly(server.relayPortal))
	mux.HandleFunc("POST /v1/relay/deactivate", ownerOnly(server.deactivateRelay))
	mux.HandleFunc("POST /v1/relay/signin", ownerOnly(server.startRelaySignIn))
	mux.HandleFunc("GET /v1/relay/signin", ownerOnly(server.relaySignInStatus))
	mux.HandleFunc("DELETE /v1/relay/signin", ownerOnly(server.cancelRelaySignIn))
	mux.HandleFunc("GET /v1/devices", server.listDevices)
	mux.HandleFunc("POST /v1/devices/session", server.exchangeDeviceSession)
	mux.HandleFunc("DELETE /v1/devices/{id}", server.revokeDevice)
	mux.HandleFunc("POST /v1/providers/{provider}/refresh", server.refresh)
	mux.HandleFunc("POST /v1/providers/{provider}/banked-resets/redeem", server.redeemBankedReset)
	mux.HandleFunc("GET /v1/providers/{provider}/banked-resets/redemptions", server.bankedResetRedemptions)
	mux.HandleFunc("GET /v1/providers/{provider}/banked-resets/choice", server.bankedResetChoice)
	mux.HandleFunc("GET /v1/providers/{provider}/banked-resets/settings", server.bankedResetSettings)
	mux.HandleFunc("PUT /v1/providers/{provider}/banked-resets/settings", server.updateBankedResetSettings)
	mux.HandleFunc("DELETE /v1/providers/{provider}/banked-resets/settings", server.clearBankedResetSettings)
	mux.HandleFunc("GET /v1/providers/{provider}/status", server.status)
	mux.HandleFunc("GET /v1/providers/{provider}/candidates", server.providerCandidates)
	mux.HandleFunc("GET /v1/providers/{provider}/calibration", server.providerCalibration)
	mux.HandleFunc("GET /v1/providers/{provider}/capacity", server.providerCapacity)
	mux.HandleFunc("POST /v1/providers/{provider}/token-sync", server.syncProviderTokens)
	mux.HandleFunc("POST /v1/providers/{provider}/decision", server.providerDecision)
	mux.HandleFunc("PATCH /v1/providers/{provider}/policy", server.updateProviderPolicy)
	mux.HandleFunc("PATCH /v1/providers/{provider}/concurrency", server.updateProviderConcurrency)
	mux.HandleFunc("GET /v1/providers/{provider}/primer", server.primerStatus)
	mux.HandleFunc("PATCH /v1/providers/{provider}/primer", server.updatePrimer)
	mux.HandleFunc("POST /v1/providers/{provider}/primer/run", server.runPrimer)
	mux.HandleFunc("GET /v1/providers/{provider}/primer/history", server.primerHistory)
	mux.HandleFunc("POST /v1/providers/{provider}/{control}", server.providerControl)
	mux.HandleFunc("GET /v1/profiles", server.listProfiles)
	mux.HandleFunc("GET /v1/profile-options", server.profileOptions)
	mux.HandleFunc("POST /v1/profiles", server.createProfile)
	mux.HandleFunc("GET /v1/profiles/{profile}", server.getProfile)
	mux.HandleFunc("PATCH /v1/profiles/{profile}", server.updateProfile)
	mux.HandleFunc("DELETE /v1/profiles/{profile}", server.deleteProfile)
	mux.HandleFunc("GET /v1/runtime-connections/imports", server.discoverRuntimeImports)
	mux.HandleFunc("GET /v1/runtime-connections", server.listRuntimeConnections)
	mux.HandleFunc("POST /v1/runtime-connections", server.createRuntimeConnection)
	mux.HandleFunc("GET /v1/runtime-connections/{connection}", server.getRuntimeConnection)
	mux.HandleFunc("PATCH /v1/runtime-connections/{connection}", server.updateRuntimeConnection)
	mux.HandleFunc("DELETE /v1/runtime-connections/{connection}", server.deleteRuntimeConnection)
	mux.HandleFunc("POST /v1/runtime-connections/{connection}/discover", server.discoverRuntimeConnection)
	mux.HandleFunc("GET /v1/runtime-connections/{connection}/jobs", server.listRuntimeJobs)
	mux.HandleFunc("POST /v1/runtime-connections/{connection}/jobs/{job}/run", server.triggerRuntimeJob)
	mux.HandleFunc("POST /v1/external/grok-bot/callback", server.grokBotCallback)
	mux.HandleFunc("GET /v1/agent-contexts", server.listAgentContexts)
	mux.HandleFunc("POST /v1/agent-contexts", server.createAgentContext)
	mux.HandleFunc("GET /v1/agent-contexts/{context}", server.getAgentContext)
	mux.HandleFunc("PATCH /v1/agent-contexts/{context}", server.updateAgentContext)
	mux.HandleFunc("DELETE /v1/agent-contexts/{context}", server.deleteAgentContext)
	mux.HandleFunc("GET /v1/tasks", server.listTasks)
	mux.HandleFunc("GET /v1/task-templates", server.listTaskTemplates)
	mux.HandleFunc("POST /v1/tasks", server.createTask)
	mux.HandleFunc("GET /v1/tasks/{task}", server.getTask)
	mux.HandleFunc("PATCH /v1/tasks/{task}", server.updateTask)
	mux.HandleFunc("DELETE /v1/tasks/{task}", server.deleteTask)
	mux.HandleFunc("POST /v1/tasks/{task}/{control}", server.taskControl)
	mux.HandleFunc("POST /v1/tasks/{task}/dispatch", server.dispatchTask)
	mux.HandleFunc("POST /v1/scheduler/evaluate", server.evaluateScheduler)
	mux.HandleFunc("POST /v1/scheduler/execute", server.executeScheduler)
	mux.HandleFunc("GET /v1/scheduler/status", server.schedulerStatus)
	mux.HandleFunc("POST /v1/scheduler/enable", server.setScheduling)
	mux.HandleFunc("POST /v1/scheduler/disable", server.setScheduling)
	mux.HandleFunc("GET /v1/usage-monitor/status", server.usageMonitorStatus)
	mux.HandleFunc("GET /v1/scheduler/decisions", server.listDecisions)
	mux.HandleFunc("GET /v1/scheduler/attempts", server.listAttempts)
	mux.HandleFunc("GET /v1/metrics/launch", server.launchMetrics)
	mux.HandleFunc("GET /v1/metrics/rollovers", server.rolloverMetrics)
	mux.HandleFunc("GET /v1/metrics/efficiency", server.efficiencyMetrics)
	mux.HandleFunc("GET /v1/runs", server.listRuns)
	mux.HandleFunc("GET /v1/runs/completions", server.listRunCompletions)
	mux.HandleFunc("GET /v1/runs/{run}/events", server.listRunEvents)
	mux.HandleFunc("GET /v1/runs/{run}/logs", server.getRunLogs)
	mux.HandleFunc("POST /v1/runs/{run}/read", server.markRunActivityRead)
	mux.HandleFunc("POST /v1/runs/read-all", server.markAllRunActivityRead)
	mux.HandleFunc("GET /v1/runs/{run}", server.getRun)
	mux.HandleFunc("GET /v1/push/registration", server.getPushRegistration)
	mux.HandleFunc("PUT /v1/push/registration", server.putPushRegistration)
	mux.HandleFunc("DELETE /v1/push/registration", server.deletePushRegistration)
	mux.HandleFunc("GET /v1/push/registrations", server.listPushRegistrations)
	mux.HandleFunc("GET /v1/notifications/mac", server.macAlerts)
	mux.HandleFunc("PATCH /v1/notifications/mac", server.macAlerts)
	mux.HandleFunc("GET /v1/notifications", server.listNotifications)
	mux.HandleFunc("POST /v1/notifications/test", server.testNotification)
	mux.HandleFunc("GET /{$}", server.dashboardPage)
	mux.HandleFunc("GET /dashboard", server.dashboardPage)
	mux.HandleFunc("GET /efficiency", server.dashboardPage)
	mux.HandleFunc("GET /m", server.dashboardPage)
	mux.HandleFunc("GET /pair", server.pairingPage)
	mux.HandleFunc("GET /sw.js", server.mobileServiceWorker)
	mux.HandleFunc("GET /assets/{asset}", server.dashboardAsset)
	mux.HandleFunc("GET /assets/mobile/{asset}", server.mobileDashboardAsset)
	server.mux = mux
	return server
}

func configuredNotifier(cfg config.Config, database *store.DB, now func() time.Time) notification.Service {
	var transport push.Transport = push.Disabled{Reason: "push.relay_url is empty"}
	if cfg.Push.RelayURL != "" {
		token, err := cfg.Push.ReadAuthToken()
		if err != nil {
			log.Printf("push disabled until restart: %v", err)
			transport = push.Disabled{Reason: `the push settings failed to load at startup (see "push disabled" in this log)`}
		} else {
			transport = &push.RelayTransport{BaseURL: cfg.Push.RelayURL, AuthToken: token}
		}
	}
	return notification.Service{
		Push:    push.NewDispatcher(database, sessionIssuer(cfg.APIToken), transport, log.Default()),
		Enabled: cfg.Notifications.Enabled, Events: cfg.NotificationEvents(), Store: database,
		Sink:    notification.CommandSink{Command: cfg.Notifications.Command},
		Timeout: cfg.NotificationTimeout(), Now: now,
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	if r.URL.Path == "/v1/relay/portal" {
		w.Header().Set("Cache-Control", "no-store")
	}
	if loopbackHost(r.Host) && strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")) != "" {
		// A tunnel can present a loopback Host together with X-Forwarded-Proto.
		// Bound that refusal the same way as any other public-tunnel reject.
		if !s.boundPublicTunnelReject(w, r) {
			writeJSON(w, http.StatusServiceUnavailable, problem{Error: "too many public tunnel requests in flight"})
			return
		}
		defer s.releaseTunnelRejectSlot()
		writeJSON(w, http.StatusForbidden, problem{Error: "reverse proxies must preserve a configured trusted host"})
		return
	}
	// Growth Bot callbacks arrive via a temporary public tunnel (cloudflared
	// etc.) whose Host is not a Tailscale MagicDNS name. Auth is the per-job
	// callback token only, so skip the trusted-host gate for this path.
	if publicGrokBotCallback(r) {
		s.mux.ServeHTTP(w, r)
		return
	}
	if !allowedHost(r.Host, s.cfg().API.TrustedHosts) {
		// Production sets only ReadHeaderTimeout. An unread body on this
		// refusal is drained by the server with no deadline, so a public
		// tunnel client could pin the connection. Bound that read first.
		if !s.boundPublicTunnelReject(w, r) {
			writeJSON(w, http.StatusServiceUnavailable, problem{Error: "too many public tunnel requests in flight"})
			return
		}
		defer s.releaseTunnelRejectSlot()
		writeJSON(w, http.StatusForbidden, problem{Error: "Redline does not trust this host"})
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !sameOrigin(origin, r) {
		writeJSON(w, http.StatusForbidden, problem{Error: "cross-origin Redline API requests are not allowed"})
		return
	}
	if s.serveDashboardLaunch(w, r) {
		return
	}
	if publicPairingRequest(r) {
		s.mux.ServeHTTP(w, r)
		return
	}
	if s.cfg().APIToken != "" {
		if s.bootstrapDashboardSession(w, r) {
			return
		}
		principal, err := s.authorized(r)
		if err != nil {
			writeError(w, err)
			return
		}
		if !principal.valid() {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Redline"`)
			if r.Method == http.MethodGet && isDashboardPath(r.URL.Path) && strings.Contains(r.Header.Get("Accept"), "text/html") {
				s.serveDashboardSignIn(w, r)
				return
			}
			writeJSON(w, http.StatusUnauthorized, problem{Error: "Redline API authentication is required"})
			return
		}
		// Legacy cookies migrate without interrupting the current request.
		if principal.legacy {
			token, id, err := s.legacyDeviceSession(r)
			if err != nil {
				writeError(w, err)
				return
			}
			principal.token, principal.deviceID = token, id
		}
		r = r.WithContext(context.WithValue(r.Context(), principalContextKey{}, principal))
		// Slide the expiry forward while the browser keeps using the dashboard.
		if principal.viaCookie {
			s.setDashboardSessionCookie(w, r, principal.token)
			// Downstream handlers set their own Cache-Control, so re-assert
			// no-store when the headers are actually written.
			w = &noStoreWriter{ResponseWriter: w}
		}
	}
	if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/v1/relay/devices/") && !validRelayActivationRequestPath(r) {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: "activation id is malformed"})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/android/") {
		s.serveAndroid(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/ios/") {
		s.serveIOS(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func validRelayActivationRequestPath(r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.Fragment != "" {
		return false
	}
	const prefix = "/v1/relay/devices/"
	escaped := r.URL.EscapedPath()
	if strings.Contains(strings.ToLower(escaped), "%") {
		return false
	}
	id := strings.TrimPrefix(escaped, prefix)
	if id == "" || len(id) > 512 {
		return false
	}
	for _, character := range id {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '_' || character == '-' {
			continue
		}
		return false
	}
	return true
}

const apiSessionCookie = "redline_api_session"

func publicPairingRequest(r *http.Request) bool {
	return (r.Method == http.MethodGet && (r.URL.Path == "/pair" || r.URL.Path == "/assets/mobile/pair.js" || r.URL.Path == "/assets/mobile/mobile.css")) ||
		(r.Method == http.MethodPost && r.URL.Path == "/v1/pairing/redeem")
}

func randomPairingToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func (s *Server) relayStatus(w http.ResponseWriter, _ *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.relayManager.Status())
}

func (s *Server) configureRelay(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	var request config.RelayConfigureRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: err.Error()})
		return
	}
	status, err := s.relayManager.Configure(r.Context(), request)
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) relayDevices(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	devices, err := s.relayManager.Devices(r.Context())
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	if devices == nil {
		devices = []relay.Activation{}
	}
	writeJSON(w, http.StatusOK, struct {
		Devices []relay.Activation `json:"devices"`
	}{Devices: devices})
}

func (s *Server) deactivateRelayDevice(w http.ResponseWriter, r *http.Request) {
	if !validRelayActivationRequestPath(r) {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: "activation id is malformed"})
		return
	}
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	if err := s.relayManager.DeactivateDevice(r.Context(), r.PathValue("id")); err != nil {
		writeRelayManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) relayPortal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	portal, err := s.relayManager.Portal(r.Context())
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		URL string `json:"url"`
	}{URL: portal.String()})
}

func (s *Server) deactivateRelay(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	status, err := s.relayManager.Deactivate(r.Context())
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) startRelaySignIn(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	var request struct {
		Label string `json:"label"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: err.Error()})
		return
	}
	status, err := s.relayManager.StartSignIn(r.Context(), request.Label)
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) relaySignInStatus(w http.ResponseWriter, _ *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.relayManager.SignInStatus())
}

func (s *Server) cancelRelaySignIn(w http.ResponseWriter, _ *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.relayManager.CancelSignIn())
}

func writeRelayManagementError(w http.ResponseWriter, err error) {
	code, status := "internal_error", http.StatusInternalServerError
	var management *config.RelayManagementError
	if errors.As(err, &management) {
		code = management.Code
		switch code {
		case "invalid_request":
			status = http.StatusBadRequest
		case "invalid_key":
			status = http.StatusUnprocessableEntity
		case "needs_license", "lapsed", "no_seat", "not_hosted", "deactivation_pending", "license_key_required":
			status = http.StatusConflict
		case "activation_not_found", "not_found":
			status = http.StatusNotFound
		case "activation_conflict", "conflict":
			status = http.StatusConflict
		case "rate_limited":
			status = http.StatusTooManyRequests
		case "invalid_response":
			status = http.StatusBadGateway
		case "issuer_unavailable", "unavailable", "secure_store_unavailable", "state_unavailable", "controller_unavailable", "compensation_failed", "management_closing", "pending":
			status = http.StatusServiceUnavailable
		}
	}
	writeJSON(w, status, problem{Code: code, Error: err.Error()})
}

func (s *Server) createPairingToken(w http.ResponseWriter, r *http.Request) {
	if !requireOwner(w, r) {
		return
	}
	var request struct {
		Host      string `json:"host"`
		Port      int    `json:"port"`
		RelayOnly bool   `json:"relay_only"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodePairingJSON(r, &request); err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "invalid pairing request: " + err.Error()})
			return
		}
	}
	options := pairing.Options{Host: request.Host, Port: request.Port, RelayOnly: request.RelayOnly || r.URL.Query().Get("relay_only") == "1"}
	// Derive both the public status and the route plan from exactly one
	// immutable snapshot. A second independent Status() call could observe a
	// newer generation and advertise its URL/session while only the readiness
	// happens to match, silently mixing two different configurations.
	snapshot := s.relayRuntime.Current()
	publicRelayState := snapshot.Readiness
	if s.relayManager != nil {
		publicRelayState = config.NewRelayStatus(snapshot).State
	}
	if publicRelayState != snapshot.Readiness {
		snapshot.Readiness = publicRelayState
		snapshot.Dial = false
		snapshot.Connected = false
	}
	plan, planErr := pairing.PlanRoutes(s.cfg().API.TrustedHosts, snapshot, options)
	noRoute := errors.Is(planErr, pairing.ErrNoRoute)
	if planErr != nil && !noRoute {
		var callerError *pairing.CallerError
		if errors.As(planErr, &callerError) {
			var unavailable *pairing.RelayUnavailableError
			if errors.As(callerError, &unavailable) {
				writeJSON(w, http.StatusBadRequest, problem{Code: string(unavailable.Reason), Error: callerError.Error()})
				return
			}
			writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: callerError.Error()})
			return
		}
		writeError(w, fmt.Errorf("plan pairing code: %w", planErr))
		return
	}
	var prepared pairing.PreparedPlan
	if !noRoute {
		var err error
		prepared, err = pairing.PrepareIdentity(plan, relay.DefaultKeypairPath(s.cfg().Relay.KeypairPath, s.cfg().Database))
		if err != nil {
			writeError(w, fmt.Errorf("prepare pairing identity: %w", err))
			return
		}
	}

	token, err := s.mintPairingToken()
	if err != nil {
		writeError(w, fmt.Errorf("generate pairing token: %w", err))
		return
	}
	expiresAt := s.now().UTC().Add(10 * time.Minute)
	s.pairingMu.Lock()
	s.sweepPairingLocked()
	s.pairing[token] = expiresAt
	s.pairingMu.Unlock()

	// The service composes the code, so the CLI, the menu bar and any later
	// surface all show the same one. Each used to build its own, and when the
	// format grew relay fields one of them was not told.
	//
	// A desktop with no route still gets its token: the web /pair page on
	// this machine redeems it from a browser. It just gets no URL, and the
	// empty route list says why.
	response := struct {
		Token        string                     `json:"pairing_token"`
		ExpiresAt    time.Time                  `json:"expires_at"`
		PairingURL   string                     `json:"pairing_url,omitempty"`
		Routes       []pairing.Route            `json:"routes"`
		Endpoint     string                     `json:"endpoint,omitempty"`
		RelayStatus  string                     `json:"relay_status"`
		RelayRefusal pairing.RelayRefusalReason `json:"relay_refusal,omitempty"`
	}{Token: token, ExpiresAt: expiresAt, Routes: []pairing.Route{}, RelayStatus: string(publicRelayState), RelayRefusal: plan.RelayRefusal}

	if !noRoute {
		code := prepared.Render(token)
		response.PairingURL = code.URL
		response.Routes = code.Routes
		response.Endpoint = code.Endpoint
	}
	writeJSON(w, http.StatusCreated, response)
}

func (s *Server) consumePairingToken(token string) bool {
	s.pairingMu.Lock()
	defer s.pairingMu.Unlock()
	expiresAt, ok := s.pairing[token]
	if ok {
		delete(s.pairing, token)
	}
	live := ok && expiresAt.After(s.now())
	if live {
		s.redeemed[token] = s.now().Add(redeemedMemory)
	}
	return live
}

// sweepPairingLocked forgets tokens and redeem records that are past their
// time. Called under pairingMu wherever the maps are written.
func (s *Server) sweepPairingLocked() {
	now := s.now()
	for token, expiry := range s.pairing {
		if !expiry.After(now) {
			delete(s.pairing, token)
		}
	}
	for token, until := range s.redeemed {
		if !until.After(now) {
			delete(s.redeemed, token)
		}
	}
}

// pairingStatus reports where a pairing token is in its life: pending,
// redeemed, or expired (which also covers "never issued" -- the two are
// indistinguishable and the remedy is the same, a new code).
//
// The token travels in a header. It is a full-access credential for ten
// minutes, and a path or query string lands in access logs. The caller must
// also hold the API token: knowing a pairing token is meant to let a phone
// spend it, not to unlock questions on the desktop.
func (s *Server) pairingStatus(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.Header.Get("X-Redline-Pairing-Token"))
	if token == "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "X-Redline-Pairing-Token header is required"})
		return
	}
	s.pairingMu.Lock()
	s.sweepPairingLocked()
	_, pending := s.pairing[token]
	_, redeemed := s.redeemed[token]
	s.pairingMu.Unlock()

	status := "expired"
	switch {
	case redeemed:
		status = "redeemed"
	case pending:
		status = "pending"
	}
	writeJSON(w, http.StatusOK, struct {
		Status string `json:"status"`
	}{Status: status})
}

func (s *Server) redeemPairingToken(w http.ResponseWriter, r *http.Request) {
	if !loopbackHost(r.Host) && requestScheme(r) != "https" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "remote Redline dashboard pairing requires HTTPS"})
		return
	}
	var request struct {
		Token string `json:"pairing_token"`
		Name  string `json:"name"`
		Kind  string `json:"kind"`
	}
	if err := decodePairingJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.Kind == "" {
		request.Kind = "browser"
	}
	if request.Kind != "browser" && request.Kind != "mobile" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "kind must be browser or mobile"})
		return
	}
	request.Name = cleanDeviceName(request.Name)
	if request.Name == "" {
		request.Name = "Paired device"
	}
	if request.Token == "" || !s.consumePairingToken(request.Token) {
		writeJSON(w, http.StatusUnauthorized, problem{Error: "invalid or expired Redline pairing token"})
		return
	}
	token, _, err := s.newDeviceSession(r, request.Name, request.Kind)
	if err != nil {
		writeError(w, err)
		return
	}
	// Pairing clients read the credential from Set-Cookie; preserve the 204 contract.
	s.setDashboardSessionCookie(w, r, token)
	w.WriteHeader(http.StatusNoContent)
}

// dashboardSessionTTL keeps a paired mobile browser signed in across app
// restarts; a session cookie would be dropped whenever the PWA is evicted.
const dashboardSessionTTL = 30 * 24 * time.Hour

// noStoreWriter re-asserts Cache-Control: no-store when the response headers
// are finally written. Setting the header before dispatching to the mux is not
// enough: handlers such as serveDashboardFile call Header().Set("Cache-Control",
// "no-cache"), which replaces rather than merges and would silently downgrade a
// token-bearing response to one an intermediary is allowed to store.
type noStoreWriter struct {
	http.ResponseWriter
	written bool
}

// assertNoStore runs before anything that can commit the response, since the
// header is only mutable until the first byte is written.
func (w *noStoreWriter) assertNoStore() {
	if !w.written {
		w.written = true
		w.Header().Set("Cache-Control", "no-store")
	}
}

func (w *noStoreWriter) WriteHeader(status int) {
	w.assertNoStore()
	w.ResponseWriter.WriteHeader(status)
}

func (w *noStoreWriter) Write(data []byte) (int, error) {
	w.assertNoStore()
	return w.ResponseWriter.Write(data)
}

// Flush preserves streaming for Server-Sent Events, which wrap this writer. A
// flush before the first write commits the header block on its own, so the
// header has to be asserted here too.
func (w *noStoreWriter) Flush() {
	w.assertNoStore()
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer, so wrapping
// never silently disables features such as per-write deadlines on long-lived
// event streams.
func (w *noStoreWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) setDashboardSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	// A response carrying the session cookie must never be stored by an
	// intermediary: the cookie value is a device token, so a shared cache could
	// hand it to another client. Enforce that here rather than relying on the
	// caller to remember, so the invariant travels with the Set-Cookie itself.
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name: apiSessionCookie, Value: token, Path: "/",
		HttpOnly: true, Secure: !loopbackHost(r.Host), SameSite: http.SameSiteStrictMode,
		Expires: s.now().UTC().Add(dashboardSessionTTL), MaxAge: int(dashboardSessionTTL / time.Second),
	})
}

func (s *Server) bootstrapDashboardSession(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || !isDashboardPath(r.URL.Path) {
		return false
	}
	accessToken := r.URL.Query().Get("access_token")
	if accessToken == "" {
		return false
	}
	if !loopbackHost(r.Host) && requestScheme(r) != "https" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "remote Redline dashboard pairing requires HTTPS"})
		return true
	}
	if !loopbackHost(r.Host) {
		writeJSON(w, http.StatusBadRequest, problem{Error: "remote Redline dashboard pairing requires the pairing page"})
		return true
	}
	if !secureTokenEqual(accessToken, s.cfg().APIToken) {
		writeJSON(w, http.StatusUnauthorized, problem{Error: "invalid Redline dashboard token"})
		return true
	}
	// Opened on this machine with the owner token, unlike a paired device.
	token, _, err := s.createDeviceSession(r, store.DeviceSession{Name: "Browser", Kind: "browser", LocalDashboard: true})
	if err != nil {
		writeError(w, err)
		return true
	}
	s.setDashboardSessionCookie(w, r, token)
	clean := *r.URL
	query := clean.Query()
	query.Del("access_token")
	clean.RawQuery = query.Encode()
	http.Redirect(w, r, clean.String(), http.StatusSeeOther)
	return true
}

func secureTokenEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func loopbackHost(hostPort string) bool {
	host := hostPort
	if parsed, _, err := net.SplitHostPort(hostPort); err == nil {
		host = parsed
	}
	host = strings.Trim(host, "[]")
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

func allowedHost(hostPort string, trusted []string) bool {
	if loopbackHost(hostPort) {
		return true
	}
	host := hostPort
	if parsed, _, err := net.SplitHostPort(hostPort); err == nil {
		host = parsed
	}
	host = strings.Trim(host, "[]")
	for _, candidate := range trusted {
		// An entry may carry the port a phone should pair on. That is advice
		// for composing the pairing code, not a constraint on which port a
		// request may arrive by: Tailscale Serve terminates TLS and forwards
		// on loopback, so the port the request names is not the one it came
		// in on anyway.
		if parsed, _, err := net.SplitHostPort(candidate); err == nil {
			candidate = parsed
		}
		if strings.EqualFold(host, candidate) {
			return true
		}
	}
	return false
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	if strings.EqualFold(forwarded, "https") && loopbackRemote(r.RemoteAddr) {
		return "https"
	}
	return "http"
}

func loopbackRemote(address string) bool {
	host := address
	if parsed, _, err := net.SplitHostPort(address); err == nil {
		host = parsed
	}
	return net.ParseIP(strings.Trim(host, "[]")).IsLoopback()
}

func sameOrigin(origin string, r *http.Request) bool {
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	return strings.EqualFold(parsed.Scheme, requestScheme(r)) && strings.EqualFold(parsed.Host, r.Host)
}

func (s *Server) listTaskTemplates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, tasktemplate.Catalog())
}

func (s *Server) StartScheduler(ctx context.Context) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.started {
		return
	}
	s.started = true
	s.loopContext = ctx
	if err := s.reconcileResetSignalFiresales(ctx); err != nil {
		log.Printf("redline reset firesale startup reconciliation: %v", err)
	}
	s.loopWorkers.Add(1)
	go func() {
		defer s.loopWorkers.Done()
		s.scheduler.RunControllable(ctx)
	}()
	s.loopWorkers.Add(1)
	go func() {
		defer s.loopWorkers.Done()
		s.usageMonitor.Run(ctx)
	}()
	// The primer is independent of automatic dispatch: it only acts for
	// providers whose primer the operator has enabled. Attempts a previous
	// process left running are failed before any request can start a new
	// one, so a live ping is never mistaken for an interrupted one.
	if err := s.primer.Recover(ctx); err != nil {
		log.Printf("window primer: %v", err)
	}
	s.loopWorkers.Add(1)
	go func() {
		defer s.loopWorkers.Done()
		s.primer.Run(ctx)
	}()
	if s.cursorUsage != nil {
		s.loopWorkers.Add(1)
		go func() {
			defer s.loopWorkers.Done()
			s.cursorUsage.Run(ctx)
		}()
	}
	if s.cfg().ResetSignalsEnabled() {
		s.loopWorkers.Add(1)
		go func() { defer s.loopWorkers.Done(); s.runResetSignals(ctx) }()
	}
}

func (s *Server) Wait() {
	s.loopWorkers.Wait()
	s.workers.Wait()
	if s.push != nil {
		s.push.Close()
	}
}

func (s *Server) schedulerStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.scheduler.Status())
}

func (s *Server) usageMonitorStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.usageMonitor.Status())
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	// resume_retry tells clients that retry honors resume_account; older
	// services ignore the field and would leave the account paused.
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "dashboard_launch": "v1", "resume_retry": "v1"})
}

func (s *Server) healthDetails(w http.ResponseWriter, r *http.Request) {
	window := 24 * time.Hour
	var err error
	if configured := r.URL.Query().Get("window"); configured != "" {
		window, err = parseDuration(configured)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "window must be a positive duration"})
			return
		}
	}
	health, err := s.store.OperationalHealth(r.Context(), s.now(), window)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, health)
}

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var deliveries []domain.NotificationDelivery
	var err error
	if r.URL.Query().Has("after_id") {
		afterID, parseErr := strconv.ParseInt(r.URL.Query().Get("after_id"), 10, 64)
		if parseErr != nil || afterID < 0 {
			writeJSON(w, http.StatusBadRequest, problem{Error: "after_id must be a nonnegative int64"})
			return
		}
		if mobileScoped(r.Context()) {
			deliveries, err = s.mobileDeliveries(r.Context(), afterID, limit)
		} else {
			deliveries, err = s.store.ListNotificationDeliveriesAfter(r.Context(), afterID, limit)
		}
	} else {
		if mobileScoped(r.Context()) {
			s.mobileLatestDelivery(w, r)
			return
		}
		deliveries, err = s.store.ListNotificationDeliveries(r.Context(), limit)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.notificationsForRequest(r, deliveries))
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	if mobileScoped(r.Context()) {
		p, ok := s.cfg().Providers[r.PathValue("provider")]
		if !ok || hiddenMobileAccount(r, p.Provider) {
			http.NotFound(w, r)
			return
		}
		// Claude status lines are read when composing the dashboard. A Codex
		// auto source may fall back to the private native collector.
		if desktopOnlyUsage(p) || (strings.EqualFold(p.Provider, "codex") && !p.CodexAppServer && p.EffectiveUsageSource() != "openusage") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	snapshot, _, err := s.fetchAndStore(r.Context(), r.PathValue("provider"))
	if mobileScoped(r.Context()) {
		if err != nil {
			writeJSON(w, http.StatusBadGateway, problem{Error: "Usage refresh failed. Check this account on your computer."})
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider")
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
		return
	}
	source := s.usageSources.Status(providerID)
	snapshot, _, err := s.store.LatestSnapshotFromSource(r.Context(), providerID, configured.Provider, source.Active)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, problem{Error: noSnapshotMessage(providerID, source.LastError)})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

// noSnapshotMessage explains a configured account that has nothing to report
// yet, including why when collecting it has already failed.
func noSnapshotMessage(providerID, lastError string) string {
	message := fmt.Sprintf("no usage snapshot yet for provider account %q", providerID)
	if lastError == "" {
		return message + fmt.Sprintf("; run `redline usage refresh --provider %s` to collect one", providerID)
	}
	return message + ": " + openusage.RedactEmails(lastError) + "; run `redline account list` for how to connect it"
}

func (s *Server) providerCalibration(w http.ResponseWriter, r *http.Request) {
	estimate, err := s.calibration(r.Context(), r.PathValue("provider"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, estimate)
}

func (s *Server) providerCapacity(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider")
	if _, ok := s.cfg().Providers[providerID]; !ok {
		writeJSON(w, http.StatusNotFound, problem{Error: fmt.Sprintf("provider %q is not configured", providerID)})
		return
	}
	estimate, err := s.capacityEstimate(r.Context(), providerID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, estimate)
}

func (s *Server) capacityEstimate(ctx context.Context, providerID string) (capacity.EstimateResult, error) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return capacity.EstimateResult{}, fmt.Errorf("provider %q is not configured", providerID)
	}
	snapshots, err := s.store.ListSnapshots(ctx, providerID, configured.Provider, 5000)
	if err != nil {
		return capacity.EstimateResult{}, err
	}
	var after time.Time
	if len(snapshots) > 0 {
		after = snapshots[0].ObservedAt.Add(-time.Nanosecond)
	}
	observations, err := s.store.ListTokenObservations(ctx, providerID, configured.Provider, after, time.Time{})
	if err != nil {
		return capacity.EstimateResult{}, err
	}
	calibrated, err := s.calibration(ctx, providerID)
	if err != nil {
		return capacity.EstimateResult{}, err
	}
	return capacity.Estimate(configured.Provider, snapshots, observations, calibrated.EffectiveCost, s.now()), nil
}

type tokenSyncResult struct {
	Provider          string    `json:"provider"`
	Read              int       `json:"read"`
	Inserted          int       `json:"inserted"`
	OwnedRunsInserted int       `json:"owned_runs_inserted,omitempty"`
	Cursor            time.Time `json:"cursor,omitempty"`
}

func (s *Server) syncProviderTokens(w http.ResponseWriter, r *http.Request) {
	result, err := s.syncTokens(r.Context(), r.PathValue("provider"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) syncTokens(ctx context.Context, providerID string) (tokenSyncResult, error) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return tokenSyncResult{}, fmt.Errorf("provider %q is not configured", providerID)
	}
	ownedInserted, err := s.syncOwnedRunTokens(ctx, providerID)
	if err != nil {
		return tokenSyncResult{}, err
	}
	gatepostPath := strings.TrimSpace(s.cfg().UsageMonitor.GatepostDatabase)
	if gatepostPath == "" {
		return tokenSyncResult{Provider: configured.Provider, OwnedRunsInserted: ownedInserted}, nil
	}
	// Gatepost records which provider spent tokens, not which account or
	// login. Its sessions are attributed only to the provider's single
	// account, and only when that account reads the default login: tokens
	// from the default login (or another profile) must never land on a
	// profile or OpenUsage-card account and skew its calibration. A single
	// enabled account is not proof on its own; a disabled account or a
	// profile may still have spent them.
	if s.accountsOfProvider(configured.Provider) > 1 || s.hasDisabledAccountOf(configured.Provider) ||
		config.MeteringIdentity(configured) != "default:"+strings.ToLower(strings.TrimSpace(configured.Provider)) {
		return tokenSyncResult{Provider: configured.Provider, OwnedRunsInserted: ownedInserted}, nil
	}
	resolvedGatepostPath, err := tokenlog.ExpandHome(gatepostPath)
	if err != nil {
		return tokenSyncResult{}, err
	}
	if _, statErr := os.Stat(resolvedGatepostPath); os.IsNotExist(statErr) {
		// Gatepost is an optional, unreleased companion tool. A configured but
		// missing database is not an error on every monitor cycle: log and
		// report zero Gatepost insertions instead of failing.
		log.Printf("redline %s usage_monitor: gatepost_database %q not found, skipping Gatepost import", providerID, gatepostPath)
		return tokenSyncResult{Provider: configured.Provider, OwnedRunsInserted: ownedInserted}, nil
	} else if statErr != nil {
		return tokenSyncResult{}, fmt.Errorf("inspect Gatepost database %q: %w", resolvedGatepostPath, statErr)
	}
	directCursor, err := s.store.LatestTokenObservationTime(ctx, providerID, configured.Provider, "gatepost")
	if err != nil {
		return tokenSyncResult{}, err
	}
	// Re-read a small overlap so records sharing a timestamp with the cursor are
	// not missed when Gatepost appends to an active session. Stable source IDs
	// make the overlap idempotent.
	queryAfter := directCursor
	if !queryAfter.IsZero() {
		queryAfter = queryAfter.Add(-time.Minute)
	}
	observations, err := tokenlog.LoadGatepost(ctx, s.cfg().UsageMonitor.GatepostDatabase, configured.Provider, queryAfter)
	if err != nil {
		return tokenSyncResult{}, err
	}
	piCursor, err := s.store.LatestTokenObservationTime(ctx, providerID, configured.Provider, "gatepost-pi")
	if err != nil {
		return tokenSyncResult{}, err
	}
	piAfter := piCursor
	if !piAfter.IsZero() {
		piAfter = piAfter.Add(-time.Minute)
	}
	piObservations, err := tokenlog.LoadGatepostPi(ctx, s.cfg().UsageMonitor.GatepostDatabase, configured.Provider, piAfter)
	if err != nil {
		return tokenSyncResult{}, err
	}
	observations = append(observations, piObservations...)
	for index := range observations {
		observations[index].Account = providerID
	}
	inserted, err := s.store.SaveTokenObservations(ctx, observations)
	if err != nil {
		return tokenSyncResult{}, err
	}
	latest := directCursor
	if piCursor.After(latest) {
		latest = piCursor
	}
	for _, observation := range observations {
		if observation.ObservedAt.After(latest) {
			latest = observation.ObservedAt
		}
	}
	return tokenSyncResult{
		Provider: configured.Provider, Read: len(observations), Inserted: inserted,
		OwnedRunsInserted: ownedInserted, Cursor: latest,
	}, nil
}

// syncOwnedRunTokens recovers usage from completed Redline runs. The stable
// redline-run source IDs make this safe to repeat on every monitor cycle and
// ensure a service restart cannot permanently lose an owned run's accounting.
func (s *Server) syncOwnedRunTokens(ctx context.Context, providerID string) (int, error) {
	runs, err := s.store.ListRuns(ctx, 1000)
	if err != nil {
		return 0, err
	}
	recorder := tokenlog.RunUsageRecorder{Store: s.store}
	inserted := 0
	for _, run := range runs {
		if run.ProviderAccountID != providerID || run.CompletedAt == nil || run.OutputFile == "" ||
			(run.State != domain.RunCompleted && run.State != domain.RunFailed) {
			continue
		}
		if _, err := os.Stat(run.OutputFile); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return inserted, fmt.Errorf("inspect run %q usage artifact: %w", run.ID, err)
		}
		task, err := s.store.GetTask(ctx, run.TaskID)
		if err != nil {
			return inserted, fmt.Errorf("load run %q task for usage recovery: %w", run.ID, err)
		}
		profile, err := s.store.GetProfile(ctx, task.ExecutionProfileID)
		if err != nil {
			return inserted, fmt.Errorf("load run %q profile for usage recovery: %w", run.ID, err)
		}
		count, err := recorder.RecordRunUsage(ctx, run, profile, run.OutputFile, *run.CompletedAt)
		if err != nil {
			return inserted, fmt.Errorf("recover run %q usage: %w", run.ID, err)
		}
		inserted += count
	}
	return inserted, nil
}

// hasDisabledAccountOf reports a switched-off managed account of a
// provider type: its past sessions may still be in provider-wide logs.
func (s *Server) hasDisabledAccountOf(provider string) bool {
	for _, account := range s.cfg().DisabledAccounts {
		if strings.EqualFold(account.Provider, provider) {
			return true
		}
	}
	return false
}

// accountsOfProvider counts configured accounts of one provider type.
func (s *Server) accountsOfProvider(provider string) int {
	count := 0
	for _, configured := range s.cfg().Providers {
		if strings.EqualFold(configured.Provider, provider) {
			count++
		}
	}
	return count
}

func (s *Server) monitorProvider(ctx context.Context, providerID string) error {
	if _, ok := s.cfg().Providers[providerID]; !ok {
		return nil // switched off or removed since this cycle began
	}
	if s.cfg().Providers[providerID].IsDuet() && duet.Expired(s.now()) {
		return nil
	}
	// Renew a Claude Code profile's login before it lapses, so the fetch
	// below never finds it expired.
	s.keepProfileLoginFresh(ctx, providerID, false)
	snapshot, configured, usageErr := s.fetchAndStore(ctx, providerID)
	if usageErr != nil && s.renewIfExpired(ctx, providerID, usageErr) {
		snapshot, configured, usageErr = s.fetchAndStore(ctx, providerID)
	}
	s.noteCreditsSession(ctx, providerID, s.cfg().Providers[providerID], usageErr)
	if usageErr == nil {
		s.handleExpiringBankedResets(ctx, providerID, configured, snapshot)
	}
	// The three steps run regardless of each other, so each error names its own.
	if usageErr != nil {
		usageErr = fmt.Errorf("collect usage: %w", usageErr)
	}
	_, tokenErr := s.syncTokens(ctx, providerID)
	if tokenErr != nil {
		tokenErr = fmt.Errorf("sync token usage: %w", tokenErr)
	}
	firesaleErr := s.reconcileManualFiresales(ctx)
	if firesaleErr != nil {
		firesaleErr = fmt.Errorf("reconcile manual firesales: %w", firesaleErr)
	}
	return errors.Join(usageErr, tokenErr, firesaleErr)
}

// handleExpiringBankedResets spends a due reset if the account's settings say
// so, then sends due reminders for whatever is still unspent. Spending comes
// first so a reminder never asks for a reset this cycle is about to use. If the
// settings cannot be read it does neither, and the next monitor cycle tries again.
func (s *Server) handleExpiringBankedResets(ctx context.Context, providerID string, configured config.Provider, snapshot decision.UsageSnapshot) {
	effective, _, err := s.effectiveBankedResets(ctx, providerID, configured)
	if err != nil {
		log.Printf("redline %s banked reset settings failed: %v", providerID, err)
		return
	}
	if err := s.redeemExpiringBankedReset(ctx, providerID, effective, snapshot); err != nil {
		log.Printf("redline %s automatic banked reset redemption failed: %v", providerID, err)
	}
	// A redemption can take a while. Read the settings again so reminders
	// respect a change saved meanwhile.
	current, ok := s.cfg().Providers[providerID]
	if !ok || !sameLogin(configured, current) || configured.EffectiveUsageSource() != current.EffectiveUsageSource() {
		return
	}
	effective, _, err = s.effectiveBankedResets(ctx, providerID, current)
	if err != nil {
		log.Printf("redline %s banked reset settings failed: %v", providerID, err)
		return
	}
	// Redeem mode only suppresses redeem-now for resets automatic redemption
	// will actually attempt; on error, every reset falls back to notify.
	handled, err := s.automaticallyRedeemable(ctx, providerID, effective, snapshot)
	if err != nil {
		log.Printf("redline %s automatic banked reset selection failed: %v", providerID, err)
	}
	attempts, err := s.store.AutomaticBankedResetRedemptions(ctx, providerID)
	if err != nil {
		log.Printf("redline %s automatic banked reset history failed: %v", providerID, err)
	}
	completed, err := s.store.RedeemedBankedResetRedemptions(ctx, providerID)
	if err != nil {
		log.Printf("redline %s spent banked reset lookup failed: %v", providerID, err)
	}
	spent := spentBankedResets(completed, snapshot.BankedResetDetails, snapshot.ObservedAt, attempts)
	now := s.now()
	reminders := resetreminder.Checker{
		Enabled: s.resetRemindersEnabled(),
		Store:   s.store, Notifier: s.notifier,
		CountOutdated: redeemedSince(completed, snapshot.ObservedAt),
		Spent:         func(reset decision.BankedReset) bool { return spent[reset.ID] },
		AutoRedeems: func(reset decision.BankedReset) bool {
			return handled[reset.ID] && !s.automaticRedemptionOverdue(effective, reset, now)
		},
	}
	if err := reminders.Check(ctx, providerID, effective, snapshot, now); err != nil {
		log.Printf("redline %s banked reset reminders failed: %v", providerID, err)
	}
}

// automaticRedemptionOverdue reports whether a reset is close enough to expiry
// that automatic redemption should already have used it. Retries continue, but
// the owner is told while there is still time to redeem it by hand: 30 minutes
// before expiry, or half the redeem lead if that is shorter, and always by the
// last monitor cycle expected before expiry.
func (s *Server) automaticRedemptionOverdue(provider config.Provider, reset decision.BankedReset, now time.Time) bool {
	margin := min(provider.BankedResetRedeemLead()/2, 30*time.Minute)
	if interval, err := s.cfg().UsageMonitorInterval(); err == nil {
		// Allow a minute for the next cycle to start and reach this account.
		margin = max(margin, interval+time.Minute)
	}
	return reset.ExpiresAt != nil && !now.Before(reset.ExpiresAt.Add(-margin))
}

func (s *Server) providerDecision(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider")
	snapshot, result, err := s.evaluateProvider(r.Context(), providerID)
	if err != nil {
		writeError(w, err)
		return
	}
	paused, err := s.store.ProviderPaused(r.Context(), providerID)
	if err != nil {
		writeError(w, err)
		return
	}
	// The budget read stays visible, but the decision is what dispatch does.
	if paused {
		result.Decision, result.Mode, result.Reason = decision.Wait, decision.ModePaused, "provider is paused"
	} else if reason := config.RunLoginUnknown(s.cfg().Providers[providerID]); reason != "" {
		result.Decision, result.Mode, result.Reason = decision.Wait, decision.ModeLoginUnknown, reason
	}
	writeJSON(w, http.StatusOK, decisionResponse{Snapshot: snapshot, Result: result})
}

func (s *Server) providerControl(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, ok := s.cfg().Providers[provider]; !ok {
		writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
		return
	}
	control := r.PathValue("control")
	if control != "pause" && control != "resume" {
		writeJSON(w, http.StatusNotFound, problem{Error: "unknown provider control"})
		return
	}
	paused := control == "pause"
	if err := s.store.SetProviderPaused(r.Context(), provider, paused); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider_account_id": provider, "paused": paused})
}

type providerPolicySelection struct {
	Policy     string        `json:"policy"`
	Source     string        `json:"source"`
	Definition config.Policy `json:"-"`
}

// errPolicyNotConfigured marks a selection that names a policy the config no
// longer defines, which a stored override does after that policy is renamed or
// removed. The selection still carries the name and its source.
var errPolicyNotConfigured = errors.New("is not configured")

type providerConcurrencySelection struct {
	MaxConcurrentRuns        int    `json:"max_concurrent_runs"`
	DefaultMaxConcurrentRuns int    `json:"default_max_concurrent_runs"`
	Source                   string `json:"source"`
}

func (s *Server) effectiveProviderConcurrency(
	ctx context.Context,
	providerID string,
) (providerConcurrencySelection, error) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return providerConcurrencySelection{}, fmt.Errorf("provider %q is not configured", providerID)
	}
	defaultLimit := configured.EffectiveMaxConcurrentRuns()
	override, err := s.store.ProviderMaxConcurrentRuns(ctx, providerID)
	if err != nil {
		return providerConcurrencySelection{}, err
	}
	if override > 0 && !configured.IsMuse() && !configured.IsDuet() {
		return providerConcurrencySelection{
			MaxConcurrentRuns: override, DefaultMaxConcurrentRuns: defaultLimit, Source: "override",
		}, nil
	}
	return providerConcurrencySelection{
		MaxConcurrentRuns: defaultLimit, DefaultMaxConcurrentRuns: defaultLimit, Source: "config",
	}, nil
}

func (s *Server) updateProviderConcurrency(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, ok := s.cfg().Providers[provider]; !ok {
		writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
		return
	}
	var request struct {
		MaxConcurrentRuns *int `json:"max_concurrent_runs"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.MaxConcurrentRuns == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "max_concurrent_runs is required"})
		return
	}
	if s.cfg().Providers[provider].IsMuse() && *request.MaxConcurrentRuns > 1 {
		writeJSON(w, http.StatusBadRequest, problem{Error: "Muse runs one job at a time"})
		return
	}
	if s.cfg().Providers[provider].IsDuet() && *request.MaxConcurrentRuns > 1 {
		writeJSON(w, http.StatusBadRequest, problem{Error: "Duet runs one job at a time"})
		return
	}
	if *request.MaxConcurrentRuns < 0 {
		writeJSON(w, http.StatusBadRequest, problem{Error: "max_concurrent_runs cannot be negative"})
		return
	}
	if err := s.store.SetProviderMaxConcurrentRuns(r.Context(), provider, *request.MaxConcurrentRuns); err != nil {
		writeError(w, err)
		return
	}
	selection, err := s.effectiveProviderConcurrency(r.Context(), provider)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, selection)
}

func (s *Server) effectiveProviderPolicy(ctx context.Context, providerID string) (providerPolicySelection, error) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return providerPolicySelection{}, fmt.Errorf("provider %q is not configured", providerID)
	}
	name, source := configured.Policy, "provider"
	override, err := s.store.ProviderPolicy(ctx, providerID)
	if err != nil {
		return providerPolicySelection{}, err
	}
	if override != "" {
		name, source = override, "override"
	} else if name == "" {
		name, source = s.cfg().ActivePolicy, "global"
	}
	policy, ok := s.cfg().Policies[name]
	if !ok {
		return providerPolicySelection{Policy: name, Source: source},
			fmt.Errorf("policy %q %w", name, errPolicyNotConfigured)
	}
	return providerPolicySelection{Policy: name, Source: source, Definition: policy}, nil
}

func (s *Server) updateProviderPolicy(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")
	if _, ok := s.cfg().Providers[provider]; !ok {
		writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
		return
	}
	var request struct {
		Policy *string `json:"policy"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.Policy == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "policy is required"})
		return
	}
	name := strings.TrimSpace(*request.Policy)
	if name != "" {
		if _, ok := s.cfg().Policies[name]; !ok {
			writeJSON(w, http.StatusBadRequest, problem{Error: "policy is not configured"})
			return
		}
	}
	if err := s.store.SetProviderPolicy(r.Context(), provider, name); err != nil {
		writeError(w, err)
		return
	}
	selection, err := s.effectiveProviderPolicy(r.Context(), provider)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, selection)
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	var profile domain.ExecutionProfile
	if err := decodeJSON(r, &profile); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if profile.ID == "" {
		profile.ID = uuid.NewString()
	}
	if _, ok := s.cfg().Providers[profile.ProviderAccountID]; !ok {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider_account_id is not configured"})
		return
	}
	// Held through the write so an account removal cannot pass its "no
	// profile uses this" check between this one and the insert.
	accountsMu.Lock()
	defer accountsMu.Unlock()
	if reason := s.accountLeaving(profile.ProviderAccountID); reason != "" {
		writeJSON(w, http.StatusConflict, problem{Code: "account_conflict", Error: reason})
		return
	}
	if err := workspace.ValidateCleanupPolicy(profile.CleanupPolicy); err != nil {
		writeError(w, err)
		return
	}
	if err := s.validateProfileRuntime(r.Context(), profile); err != nil {
		writeError(w, err)
		return
	}
	profile.CreatedAt = s.now().UTC()
	if err := s.store.CreateProfile(r.Context(), profile, profile.CreatedAt); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, profile)
}

type profileUpdateRequest struct {
	ProviderAccountID *string   `json:"provider_account_id"`
	AgentContextID    *string   `json:"agent_context_id"`
	HarnessType       *string   `json:"harness_type"`
	Model             *string   `json:"model"`
	BudgetModelGroup  *string   `json:"budget_model_group"`
	HarnessCommand    *string   `json:"harness_command"`
	HarnessArgs       *[]string `json:"harness_args"`
	WorkspaceProvider *string   `json:"workspace_provider"`
	WorkspaceArgs     *[]string `json:"workspace_args"`
	Repository        *string   `json:"repository"`
	BaseBranch        *string   `json:"base_branch"`
	RequireClean      *bool     `json:"require_clean"`
	CleanupPolicy     *string   `json:"cleanup_policy"`
	PrepareCommand    *string   `json:"prepare_command"`
	FinalizeCommand   *string   `json:"finalize_command"`
	// OnUsageLimitCommand: an empty string clears it.
	OnUsageLimitCommand  *string `json:"on_usage_limit_command"`
	RetryAfterUsageLimit *bool   `json:"retry_after_usage_limit"`
}

func (s *Server) getProfile(w http.ResponseWriter, r *http.Request) {
	profile, err := s.store.GetProfile(r.Context(), r.PathValue("profile"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	var request profileUpdateRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	profile, err := s.store.GetProfile(r.Context(), r.PathValue("profile"))
	if err != nil {
		writeError(w, err)
		return
	}
	if request.ProviderAccountID != nil {
		profile.ProviderAccountID = *request.ProviderAccountID
	}
	if request.AgentContextID != nil {
		profile.AgentContextID = *request.AgentContextID
	}
	if request.HarnessType != nil {
		profile.HarnessType = *request.HarnessType
	}
	if request.Model != nil {
		profile.Model = *request.Model
	}
	if request.BudgetModelGroup != nil {
		profile.BudgetModelGroup = *request.BudgetModelGroup
	}
	if request.HarnessCommand != nil {
		profile.HarnessCommand = *request.HarnessCommand
	}
	if request.HarnessArgs != nil {
		profile.HarnessArgs = *request.HarnessArgs
	}
	if request.WorkspaceProvider != nil {
		profile.WorkspaceProvider = *request.WorkspaceProvider
	}
	if request.WorkspaceArgs != nil {
		profile.WorkspaceArgs = *request.WorkspaceArgs
	}
	if request.Repository != nil {
		profile.Repository = *request.Repository
	}
	if request.BaseBranch != nil {
		profile.BaseBranch = *request.BaseBranch
	}
	if request.RequireClean != nil {
		profile.RequireClean = *request.RequireClean
	}
	if request.CleanupPolicy != nil {
		// Checked only when sent, so a profile saved before this check can
		// still have its other fields edited.
		if err := workspace.ValidateCleanupPolicy(*request.CleanupPolicy); err != nil {
			writeError(w, err)
			return
		}
		profile.CleanupPolicy = *request.CleanupPolicy
	}
	if request.PrepareCommand != nil {
		profile.PrepareCommand = *request.PrepareCommand
	}
	if request.FinalizeCommand != nil {
		profile.FinalizeCommand = *request.FinalizeCommand
	}
	if request.OnUsageLimitCommand != nil {
		profile.OnUsageLimitCommand = *request.OnUsageLimitCommand
	}
	if request.RetryAfterUsageLimit != nil {
		profile.RetryAfterUsageLimit = *request.RetryAfterUsageLimit
	}
	if _, ok := s.cfg().Providers[profile.ProviderAccountID]; !ok {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider_account_id is not configured"})
		return
	}
	// Held through the write so an account removal cannot pass its "no
	// profile uses this" check between this one and the insert.
	accountsMu.Lock()
	defer accountsMu.Unlock()
	if reason := s.accountLeaving(profile.ProviderAccountID); reason != "" {
		writeJSON(w, http.StatusConflict, problem{Code: "account_conflict", Error: reason})
		return
	}
	if err := s.validateProfileRuntime(r.Context(), profile); err != nil {
		writeError(w, err)
		return
	}
	if err := s.store.UpdateProfile(r.Context(), profile); err != nil {
		writeError(w, err)
		return
	}
	updated, err := s.store.GetProfile(r.Context(), profile.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) validateProfileRuntime(ctx context.Context, profile domain.ExecutionProfile) error {
	if err := harness.ValidateHarnessArgs(profile.HarnessType, profile.HarnessArgs); err != nil {
		return err
	}
	if err := profileHarnessFitsAccount(profile, s.cfg().Providers[profile.ProviderAccountID]); err != nil {
		return err
	}
	if s.cfg().DemoScenario == "" {
		if err := workspace.ValidateLocalRepository(ctx, profile); err != nil {
			return err
		}
	}
	if profile.HarnessType == "hermes" && profile.AgentContextID == "" {
		return fmt.Errorf("agent_context_id is required for a Hermes execution profile")
	}
	if profile.HarnessType == "grok-bot" && profile.AgentContextID == "" {
		return fmt.Errorf("agent_context_id is required for a Grok Bot execution profile")
	}
	if profile.AgentContextID == "" {
		return nil
	}
	agentContext, err := s.store.GetAgentContext(ctx, profile.AgentContextID)
	if err != nil {
		return err
	}
	connection, err := s.store.GetRuntimeConnection(ctx, agentContext.RuntimeConnectionID)
	if err != nil {
		return err
	}
	if profile.HarnessType == "hermes" && connection.Runtime != "hermes" {
		return fmt.Errorf("a Hermes runtime connection is required for a Hermes execution profile")
	}
	if profile.HarnessType == "grok-bot" && connection.Runtime != "grok-bot" {
		return fmt.Errorf("a Grok Bot runtime connection is required for a Grok Bot execution profile")
	}
	if profile.HarnessType == "grok-bot" && profile.WorkspaceProvider != "runtime-owned" {
		return fmt.Errorf("workspace_provider must be runtime-owned for Grok Bot execution profiles")
	}
	return nil
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteProfile(r.Context(), r.PathValue("profile")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.store.ListProfiles(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, profiles)
}

type taskRequest struct {
	RequireSchedulerOff bool                `json:"require_scheduler_off,omitempty"`
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Prompt              string              `json:"prompt"`
	PromptFile          string              `json:"prompt_file"`
	Priority            int                 `json:"priority"`
	ExecutionProfileID  string              `json:"execution_profile_id"`
	RuntimeJobID        string              `json:"runtime_job_id"`
	Type                domain.TaskType     `json:"type"`
	MinInterval         string              `json:"min_interval"`
	FiresaleMinInterval string              `json:"firesale_min_interval"`
	RequireRepoChange   bool                `json:"require_repo_change"`
	DispatchTier        domain.DispatchTier `json:"dispatch_tier"`
	Enabled             *bool               `json:"enabled"`
}

type taskUpdateRequest struct {
	Name                *string              `json:"name"`
	Prompt              *string              `json:"prompt"`
	PromptFile          *string              `json:"prompt_file"`
	Priority            *int                 `json:"priority"`
	ExecutionProfileID  *string              `json:"execution_profile_id"`
	RuntimeJobID        *string              `json:"runtime_job_id"`
	Type                *domain.TaskType     `json:"type"`
	MinInterval         *string              `json:"min_interval"`
	FiresaleMinInterval *string              `json:"firesale_min_interval"`
	RequireRepoChange   *bool                `json:"require_repo_change"`
	DispatchTier        *domain.DispatchTier `json:"dispatch_tier"`
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var request taskRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	interval := time.Duration(0)
	var err error
	if request.MinInterval != "" {
		interval, err = parseDuration(request.MinInterval)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "invalid min_interval"})
			return
		}
	}
	firesaleInterval := time.Duration(0)
	if request.FiresaleMinInterval != "" {
		firesaleInterval, err = parseDuration(request.FiresaleMinInterval)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "invalid firesale_min_interval"})
			return
		}
	}
	id := request.ID
	if id == "" {
		id = uuid.NewString()
	}
	task := domain.Task{
		ID: id, Name: request.Name, Prompt: request.Prompt, PromptFile: request.PromptFile,
		Priority: request.Priority, ExecutionProfileID: request.ExecutionProfileID,
		RuntimeJobID: request.RuntimeJobID,
		Type:         request.Type, MinInterval: interval, FiresaleMinInterval: firesaleInterval, RequireRepoChange: request.RequireRepoChange, DispatchTier: request.DispatchTier,
	}
	profile, err := s.store.GetProfile(r.Context(), task.ExecutionProfileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusBadRequest, problem{Error: "execution_profile_id is not configured"})
		} else {
			writeError(w, err)
		}
		return
	}
	if err := normalizeAndValidateTaskInput(&task, profile); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.Enabled != nil && !*request.Enabled {
		task.State = domain.Disabled
	}
	s.schedulerMu.Lock()
	// Serialize the user's queue-only precondition with live scheduling changes.
	if request.RequireSchedulerOff && s.scheduler.Status().Enabled {
		s.schedulerMu.Unlock()
		writeJSON(w, http.StatusConflict, problem{Error: "Scheduling was turned on. Job not saved. Review the activation choice before saving."})
		return
	}
	err = s.store.CreateTask(r.Context(), task, s.now())
	s.schedulerMu.Unlock()
	if err != nil {
		writeError(w, err)
		return
	}
	created, err := s.store.GetTask(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListTasks(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) {
		s.listIOSTasks(w, r, tasks)
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.store.GetTask(r.Context(), r.PathValue("task"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	var request taskUpdateRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	task, err := s.store.GetTask(r.Context(), r.PathValue("task"))
	if err != nil {
		writeError(w, err)
		return
	}
	if request.Name != nil {
		task.Name = *request.Name
	}
	if request.Prompt != nil {
		task.Prompt = *request.Prompt
	}
	if request.PromptFile != nil {
		task.PromptFile = *request.PromptFile
	}
	if request.Priority != nil {
		task.Priority = *request.Priority
	}
	if request.ExecutionProfileID != nil {
		task.ExecutionProfileID = *request.ExecutionProfileID
	}
	if request.RuntimeJobID != nil {
		task.RuntimeJobID = *request.RuntimeJobID
	}
	if request.Type != nil {
		task.Type = *request.Type
	}
	if request.MinInterval != nil {
		task.MinInterval = 0
		if *request.MinInterval != "" {
			task.MinInterval, err = parseDuration(*request.MinInterval)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, problem{Error: "invalid min_interval"})
				return
			}
		}
	}
	if request.FiresaleMinInterval != nil {
		task.FiresaleMinInterval = 0
		if *request.FiresaleMinInterval != "" {
			task.FiresaleMinInterval, err = parseDuration(*request.FiresaleMinInterval)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, problem{Error: "invalid firesale_min_interval"})
				return
			}
		}
	}
	if request.RequireRepoChange != nil {
		task.RequireRepoChange = *request.RequireRepoChange
	}
	if request.DispatchTier != nil {
		task.DispatchTier = *request.DispatchTier
	}
	profile, err := s.store.GetProfile(r.Context(), task.ExecutionProfileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusBadRequest, problem{Error: "execution_profile_id is not configured"})
		} else {
			writeError(w, err)
		}
		return
	}
	if err := normalizeAndValidateTaskInput(&task, profile); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if err := s.store.UpdateTask(r.Context(), task, s.now()); err != nil {
		writeError(w, err)
		return
	}
	updated, err := s.store.GetTask(r.Context(), task.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func normalizeAndValidateTaskInput(task *domain.Task, profile domain.ExecutionProfile) error {
	// Dispatch selects raw nonempty overrides before fallbacks. Clear blank
	// overrides so execution uses the same input that passed validation.
	for _, input := range []*string{&task.Prompt, &task.PromptFile, &task.RuntimeJobID} {
		if strings.TrimSpace(*input) == "" {
			*input = ""
		}
	}
	if task.Prompt != "" || task.PromptFile != "" ||
		(profile.HarnessType == "hermes" && task.RuntimeJobID != "") {
		return nil
	}
	return fmt.Errorf("prompt or prompt_file is required")
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTask(r.Context(), r.PathValue("task")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) taskControl(w http.ResponseWriter, r *http.Request) {
	control := r.PathValue("control")
	if control != "enable" && control != "disable" && control != "retry" {
		writeJSON(w, http.StatusNotFound, problem{Error: "unknown task control"})
		return
	}
	var request struct {
		ResumeAccount string `json:"resume_account"`
	}
	if control == "retry" {
		// Clients may send no body at all, which decodes as io.EOF.
		if err := decodeJSON(r, &request); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
			return
		}
	}
	if account := request.ResumeAccount; account != "" {
		if _, ok := s.cfg().Providers[account]; !ok || (iosScoped(r) && !s.iosAllowedAccount(account)) {
			writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
			return
		}
	}
	if iosScoped(r) {
		profile, resumeID, err := s.iosTaskBinding(r.Context(), r.PathValue("task"))
		if err == nil && request.ResumeAccount != "" {
			err = s.store.ResumeAndRetryTask(r.Context(), r.PathValue("task"), request.ResumeAccount, s.now(), &profile, resumeID)
		} else if err == nil {
			err = s.store.SetTaskControlForProfile(r.Context(), r.PathValue("task"), control, s.now(), profile, resumeID)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"updated": true})
		return
	}
	var err error
	if request.ResumeAccount != "" {
		err = s.store.ResumeAndRetryTask(r.Context(), r.PathValue("task"), request.ResumeAccount, s.now(), nil, "")
	} else {
		err = s.store.SetTaskControl(r.Context(), r.PathValue("task"), control, s.now())
	}
	if err != nil {
		writeError(w, err)
		return
	}
	task, err := s.store.GetTask(r.Context(), r.PathValue("task"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

type schedulerRequest struct {
	ProviderAccountID string `json:"provider_account_id"`
	CurrentRevision   string `json:"current_revision"`
	RequestedTaskID   string `json:"-"`
}

type schedulerResponse struct {
	// ProviderFiresale is captured before per-request admission denials clear Result.Firesale:
	// it reflects the provider's state, not this attempt's outcome.
	ProviderFiresale *bool                  `json:"provider_firesale,omitempty"`
	Snapshot         decision.UsageSnapshot `json:"snapshot"`
	Result           decision.Result        `json:"result"`
	Trigger          string                 `json:"trigger,omitempty"`
	SelectedTask     *domain.Task           `json:"selected_task,omitempty"`
	Run              *domain.Run            `json:"run,omitempty"`
}

func (s *Server) executeScheduler(w http.ResponseWriter, r *http.Request) {
	var request schedulerRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.ProviderAccountID == "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider_account_id is required"})
		return
	}
	response, admitted, err := s.dispatch(r.Context(), request, "manual")
	if err != nil {
		writeError(w, err)
		return
	}
	if response.Result.Mode == decision.ModePaused {
		writeJSON(w, http.StatusConflict, problem{Error: "provider is paused"})
		return
	}
	status := http.StatusOK
	if admitted {
		status = http.StatusAccepted
	}
	writeJSON(w, status, response)
}

type candidateView struct {
	TaskID   string `json:"task_id"`
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
	// EligibleAt is when a cooldown lifts, so a client can render the wait in
	// its own words and timezone. Reason states the same thing in prose;
	// parsing a timestamp back out of that sentence would make the wording an
	// accidental API.
	EligibleAt *time.Time `json:"eligible_at,omitempty"`
}

type candidatesResponse struct {
	GeneratedAt        time.Time       `json:"generated_at"`
	ProviderAccountID  string          `json:"provider_account_id"`
	DispatchAvailable  bool            `json:"dispatch_available"`
	ProviderReason     string          `json:"provider_reason"`
	SnapshotObservedAt *time.Time      `json:"snapshot_observed_at,omitempty"`
	SnapshotStale      bool            `json:"snapshot_stale"`
	SelectedTaskID     string          `json:"selected_task_id,omitempty"`
	Candidates         []candidateView `json:"candidates"`
}

type profileRevision struct {
	revision string
	err      error
}

func (s *Server) providerCandidates(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider")
	configured, ok := s.cfg().Providers[providerID]
	if !ok || (androidScoped(r.Context()) && !androidAccountVisible(configured.Provider)) {
		writeJSON(w, http.StatusNotFound, problem{Error: fmt.Sprintf("provider %q is not configured", providerID)})
		return
	}
	tasks, err := s.store.DispatchCandidates(r.Context(), providerID)
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) {
		visible, err := s.iosTaskAccounts(r.Context(), tasks)
		if err != nil {
			writeError(w, err)
			return
		}
		tasks = slices.DeleteFunc(tasks, func(t domain.Task) bool { return visible[t.ID] != providerID })
	}
	response := candidatesResponse{GeneratedAt: s.now().UTC(), ProviderAccountID: providerID,
		Candidates: make([]candidateView, 0, len(tasks))}
	snapshot, _, err := s.store.LatestSnapshot(r.Context(), providerID, configured.Provider)
	if errors.Is(err, store.ErrNotFound) {
		response.ProviderReason = "no usage snapshot has been collected yet"
		for _, task := range tasks {
			response.Candidates = append(response.Candidates, candidateView{
				TaskID: task.ID, Name: task.Name, Priority: task.Priority, Reason: response.ProviderReason,
			})
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	base, err := s.evaluateStoredProvider(r.Context(), providerID, snapshot)
	if err != nil {
		writeError(w, err)
		return
	}
	response.SnapshotObservedAt = &snapshot.ObservedAt
	maxAge, _ := s.cfg().SnapshotAge()
	age := s.now().Sub(snapshot.ObservedAt)
	response.SnapshotStale = age > maxAge || age < 0 || snapshot.SourceStale
	response.DispatchAvailable = base.Decision != decision.Unknown && !response.SnapshotStale
	if !response.DispatchAvailable {
		response.ProviderReason = base.Reason
	}
	paused, err := s.store.ProviderPaused(r.Context(), providerID)
	if err != nil {
		writeError(w, err)
		return
	}
	if paused {
		response.DispatchAvailable = false
		response.ProviderReason = "provider is paused"
	} else if reason := config.RunLoginUnknown(s.cfg().Providers[providerID]); reason != "" {
		response.DispatchAvailable = false
		response.ProviderReason = reason
	} else if active, countErr := s.store.ActiveRunCount(r.Context(), providerID); countErr != nil {
		writeError(w, countErr)
		return
	} else if concurrency, limitErr := s.effectiveProviderConcurrency(r.Context(), providerID); limitErr != nil {
		writeError(w, limitErr)
		return
	} else if cap := providerDispatchCap(s.cfg().Providers[providerID], concurrency.MaxConcurrentRuns, base); active >= cap {
		response.DispatchAvailable = false
		response.ProviderReason = fmt.Sprintf("provider concurrency limit %d reached", cap)
	} else if hold := creditsInFlightHold(s.cfg().Providers[providerID], snapshot, active); hold != "" && base.Decision == decision.Admit {
		response.DispatchAvailable = false
		response.ProviderReason = hold
	}
	revisions := make(map[string]profileRevision)
	for _, task := range tasks {
		verdict, evaluateErr := s.evaluateCandidate(r.Context(), providerID, task, "", snapshot, base, revisions)
		if evaluateErr != nil {
			writeError(w, evaluateErr)
			return
		}
		eligible, reason := verdict.Eligible, verdict.Reason
		if eligible && verdict.Profile.HarnessType == "grok-bot" {
			eligible = false
			reason = "Grok Bot jobs are dispatched manually"
		}
		view := candidateView{TaskID: task.ID, Name: task.Name, Priority: task.Priority,
			Eligible: eligible, Reason: reason, EligibleAt: verdict.EligibleAt}
		response.Candidates = append(response.Candidates, view)
		if response.DispatchAvailable && response.SelectedTaskID == "" && view.Eligible {
			response.SelectedTaskID = task.ID
		}
	}
	// Keep job eligibility and manual controls, not timing or reasons derived
	// from a desktop-only meter.
	if androidScoped(r.Context()) && !mobileReadingAllowed(configured, snapshot) && s.cfg().DemoScenario == "" {
		response.SnapshotObservedAt = nil
		response.SnapshotStale = false
		if response.ProviderReason != "" {
			response.ProviderReason = "Check this account on your computer."
		}
		for i := range response.Candidates {
			c := &response.Candidates[i]
			c.EligibleAt = nil
			if c.Reason != "" {
				c.Reason = "Check this job on your computer."
			}
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) dispatchTask(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		contents, err := io.ReadAll(io.LimitReader(r.Body, 1024))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "read task dispatch request: " + err.Error()})
			return
		}
		if strings.TrimSpace(string(contents)) != "" {
			writeJSON(w, http.StatusBadRequest, problem{Error: "task dispatch does not accept a request body"})
			return
		}
	}
	task, err := s.store.GetTask(r.Context(), r.PathValue("task"))
	if err != nil {
		writeError(w, err)
		return
	}
	profile, err := s.store.GetProfile(r.Context(), task.ExecutionProfileID)
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) && !s.iosTaskMatches(r.Context(), task, profile) {
		writeError(w, store.ErrNotFound)
		return
	}
	if !task.Enabled || task.State != domain.Queued {
		reason := "task is disabled"
		if task.Enabled {
			reason = fmt.Sprintf("task state is %q, not queued", task.State)
		}
		now := s.now().UTC()
		if _, err := s.store.RecordDispatchAttempt(r.Context(), domain.DispatchAttempt{
			ProviderAccountID: profile.ProviderAccountID, Trigger: "manual-task",
			RequestedTaskID: task.ID, Outcome: domain.DispatchWait,
			Decision: string(decision.Wait), Reason: reason, StartedAt: now, CompletedAt: now,
		}); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusConflict, problem{Error: reason})
		return
	}
	response, admitted, err := s.dispatch(r.Context(), schedulerRequest{
		ProviderAccountID: profile.ProviderAccountID, RequestedTaskID: task.ID,
	}, "manual-task")
	if err != nil {
		writeError(w, err)
		return
	}
	if response.Result.Mode == decision.ModePaused {
		writeJSON(w, http.StatusConflict, problem{Error: "provider is paused"})
		return
	}
	status := http.StatusOK
	if admitted {
		status = http.StatusAccepted
	}
	if mobileScoped(r.Context()) {
		reason := response.Result.Reason
		p, ok := s.cfg().Providers[profile.ProviderAccountID]
		if s.cfg().DemoScenario == "" && (!ok || !mobileReadingAllowed(p, response.Snapshot)) {
			reason = "Check the job on your computer for details."
			if admitted {
				reason = "Job started."
			}
		}
		result := map[string]any{"result": map[string]any{"decision": response.Result.Decision, "mode": response.Result.Mode, "reason": reason}}
		if response.Run != nil {
			result["run"] = map[string]string{"id": response.Run.ID}
		}
		writeJSON(w, status, result)
		return
	}
	writeJSON(w, status, response)
}

func (s *Server) dispatchAutomatic(ctx context.Context, provider string) error {
	if _, ok := s.cfg().Providers[provider]; !ok {
		return nil // switched off or removed since this cycle began
	}
	if s.cfg().Providers[provider].IsDuet() && duet.Expired(s.now()) {
		return nil
	}
	if err := s.reconcileManualFiresales(ctx); err != nil {
		log.Printf("redline manual firesale reconciliation: %v", err)
	}
	concurrency, err := s.effectiveProviderConcurrency(ctx, provider)
	if err != nil {
		return err
	}
	limit := concurrency.MaxConcurrentRuns
	for index := 0; index < limit; index++ {
		response, admitted, err := s.dispatch(ctx, schedulerRequest{ProviderAccountID: provider}, "automatic")
		if response.ProviderFiresale != nil && *response.ProviderFiresale {
			limit = max(limit, s.cfg().Providers[provider].FiresaleMaxConcurrentRuns)
		}
		if err != nil {
			return err
		}
		if !admitted {
			return nil
		}
	}
	return nil
}

func (s *Server) dispatch(
	ctx context.Context,
	request schedulerRequest,
	trigger string,
) (response schedulerResponse, admitted bool, dispatchErr error) {
	startedAt := s.now().UTC()
	before, existed := s.cfg().Providers[request.ProviderAccountID]
	response, admitted, dispatchErr = s.dispatchCore(ctx, request, trigger)
	// Service or request shutdown can cancel an in-flight usage fetch or database
	// read. Some SQLite paths return only the driver's error text rather than
	// wrapping context.Canceled, so recognize that exact terminal cause too.
	// Cancellation is a lifecycle event, not a failed dispatch.
	if isContextCancellation(dispatchErr) {
		return response, false, dispatchErr
	}
	// Nor is an account switched off or given another login part way through.
	if now, ok := s.cfg().Providers[request.ProviderAccountID]; dispatchErr != nil && existed && (!ok || !sameLogin(before, now)) {
		response.Result = decision.Result{Decision: decision.Wait, Reason: "The account was changed or switched off during this check"}
		dispatchErr = nil
	}
	attempt := domain.DispatchAttempt{
		ProviderAccountID: request.ProviderAccountID, Trigger: trigger,
		RequestedTaskID: request.RequestedTaskID,
		StartedAt:       startedAt, CompletedAt: s.now().UTC(),
		Decision: string(response.Result.Decision), Mode: string(response.Result.Mode),
		Reason: response.Result.Reason,
	}
	switch {
	case dispatchErr != nil:
		attempt.Outcome = domain.DispatchError
		attempt.Error = dispatchErr.Error()
	case admitted:
		attempt.Outcome = domain.DispatchAdmitted
	case response.Result.Decision == decision.Admit:
		attempt.Outcome = domain.DispatchNoTask
		if response.Result.TaskSelectionReason != "" {
			attempt.Reason = response.Result.TaskSelectionReason
		}
	default:
		attempt.Outcome = domain.DispatchWait
	}
	if response.SelectedTask != nil {
		attempt.SelectedTaskID = response.SelectedTask.ID
	}
	if response.Run != nil {
		attempt.RunID = response.Run.ID
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.store.RecordDispatchAttempt(recordCtx, attempt); err != nil {
		log.Printf("redline %s dispatch attempt history failed: %v", request.ProviderAccountID, err)
		if dispatchErr == nil && !admitted {
			dispatchErr = err
		}
	}
	if dispatchErr != nil && s.notifier != nil {
		event := domain.NotificationEvent{
			Version: 1, Type: domain.EventSchedulerError, OccurredAt: s.now().UTC(),
			ProviderAccountID: request.ProviderAccountID, Message: "Redline scheduler dispatch failed",
			Data: map[string]string{"trigger": trigger, "error": dispatchErr.Error()},
		}
		if err := s.notifier.Notify(ctx, event); err != nil {
			log.Printf("redline %s scheduler error notification failed: %v", request.ProviderAccountID, err)
		}
	}
	return response, admitted, dispatchErr
}

func isContextCancellation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return true
	}
	message := err.Error()
	return message == context.Canceled.Error() ||
		strings.HasSuffix(message, ": "+context.Canceled.Error())
}

// An unused starter account is still monitored so signing in works without
// restarting. Its initial login state is not a failed job dispatch.
func (s *Server) unusedStarterAccount(ctx context.Context, id string, provider config.Provider, err error) bool {
	if id != provider.Provider+"-main" || (provider.Provider != "claude" && provider.Provider != "codex") ||
		provider.ClaudeConfigDir != "" || provider.OpenUsageCard != "" {
		return false
	}
	// Auto mode probes OpenUsage before falling back to the native login.
	probeUnavailable := provider.EffectiveUsageSource() == "auto" && errors.Is(err, syscall.ECONNREFUSED)
	if !probeUnavailable && usage.FailureReason(err) != usage.ReasonSignedOut {
		return false
	}
	if _, _, previous := s.store.LatestSnapshot(ctx, id, provider.Provider); !errors.Is(previous, store.ErrNotFound) {
		return false
	}
	candidates, queryErr := s.store.DispatchCandidates(ctx, id)
	return queryErr == nil && len(candidates) == 0
}

func (s *Server) dispatchCore(
	ctx context.Context,
	request schedulerRequest,
	trigger string,
) (schedulerResponse, bool, error) {
	response := schedulerResponse{Trigger: trigger}
	if s.cfg().Providers[request.ProviderAccountID].IsDuet() && duet.Expired(s.now()) {
		response.Result = decision.Result{Decision: decision.Wait, Reason: "Claude Duet promotion has ended"}
		return response, false, nil
	}
	paused, err := s.store.ProviderPaused(ctx, request.ProviderAccountID)
	if err != nil {
		return response, false, err
	}
	if paused {
		response.Result = decision.Result{Decision: decision.Wait, Mode: decision.ModePaused, Reason: "provider is paused"}
		return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
	}
	configuredProvider, configured := s.cfg().Providers[request.ProviderAccountID]
	if !configured {
		return response, false, fmt.Errorf("provider %q is not configured", request.ProviderAccountID)
	}
	if iosScopedContext(ctx) && iosRestricted(configuredProvider.Provider) {
		return response, false, store.ErrNotFound
	}
	// Every dispatch path (automatic, manual, a requested task) passes here.
	// A run on an account whose login is unknown would start as the default
	// login and spend its allowance, whatever this account's numbers say.
	if reason := config.RunLoginUnknown(configuredProvider); reason != "" {
		response.Result = decision.Result{Decision: decision.Wait, Mode: decision.ModeLoginUnknown, Reason: reason}
		return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
	}
	// An API credits run is given its account's own API key; without one
	// it would inherit whatever key the service has and bill an unknown
	// organization. Checked before usage is read, like the login above.
	var runAPIKey string
	if configuredProvider.IsAPICredits() {
		key, reason := s.apiCreditsRunKey(ctx, request.ProviderAccountID, configuredProvider)
		if reason != "" {
			response.Result = decision.Result{Decision: decision.Wait, Mode: decision.ModeLoginUnknown, Reason: reason}
			return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
		}
		runAPIKey = key
	}
	active, err := s.store.ActiveRunCount(ctx, request.ProviderAccountID)
	if err != nil {
		return response, false, err
	}
	concurrency, err := s.effectiveProviderConcurrency(ctx, request.ProviderAccountID)
	if err != nil {
		return response, false, err
	}
	maxConcurrent := concurrency.MaxConcurrentRuns
	if active >= maxConcurrent && configuredProvider.FiresaleMaxConcurrentRuns <= maxConcurrent {
		response.Result = decision.Result{Decision: decision.Wait, Mode: decision.ModeActive,
			Reason: fmt.Sprintf("provider concurrency limit %d reached", maxConcurrent)}
		return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
	}
	response.Snapshot, response.Result, err = s.evaluateProvider(ctx, request.ProviderAccountID)
	if err != nil {
		if trigger == "automatic" && active == 0 && s.unusedStarterAccount(ctx, request.ProviderAccountID, configuredProvider, err) {
			response.Result = decision.Result{Decision: decision.Wait, Reason: "No queued jobs for this unconnected account"}
			return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
		}
		return response, false, err
	}
	firesale := response.Result.Firesale
	if response.Result.Decision != decision.Unknown {
		response.ProviderFiresale = &firesale
	}
	maxConcurrent = providerDispatchCap(configuredProvider, maxConcurrent, response.Result)
	if reason := creditsInFlightHold(configuredProvider, response.Snapshot, active); reason != "" && response.Result.Decision == decision.Admit {
		response.Result.Decision = decision.Wait
		response.Result.Reason = reason
		response.Result.Firesale = false
		return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
	}
	if active >= maxConcurrent {
		response.Result.Decision = decision.Wait
		response.Result.Mode = decision.ModeActive
		response.Result.Reason = fmt.Sprintf("provider concurrency limit %d reached", maxConcurrent)
		response.Result.Firesale = false
		return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
	}
	task, profile, revision, selectedResult, err := s.selectTask(
		ctx, request.ProviderAccountID, request.CurrentRevision, response.Snapshot, response.Result,
		request.RequestedTaskID,
	)
	response.Result = selectedResult
	if errors.Is(err, store.ErrNotFound) {
		return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
	}
	if err != nil {
		return response, false, err
	}
	if iosScopedContext(ctx) && (!s.iosTaskMatches(ctx, task, profile) || profile.ProviderAccountID != request.ProviderAccountID) {
		return response, false, store.ErrNotFound
	}
	// Checked again before admission: a profile saved before the account
	// was bound to a directory must not spend another login's allowance.
	if err := profileHarnessFitsAccount(profile, configuredProvider); err != nil {
		return response, false, err
	}
	response.SelectedTask = &task
	limits := store.AdmissionLimits{SelectedTask: &task, OverrideUsageLimitWait: trigger != "automatic" && request.RequestedTaskID == task.ID, Provider: maxConcurrent, Pools: configuredProvider.PoolConcurrency, ProviderFiresale: firesale,
		MaxActiveForReservation: creditsReservationLimit(configuredProvider, response.Snapshot)}
	if profile.AgentContextID != "" {
		agentContext, contextErr := s.store.GetAgentContext(ctx, profile.AgentContextID)
		if contextErr != nil {
			return response, false, contextErr
		}
		connection, connectionErr := s.store.GetRuntimeConnection(ctx, agentContext.RuntimeConnectionID)
		if connectionErr != nil {
			return response, false, connectionErr
		}
		limits.AgentContextID = agentContext.ID
		limits.AgentContext = agentContext.MaxConcurrentRuns
		limits.RuntimeConnectionID = connection.ID
		limits.RuntimeConnection = connection.MaxConcurrentRuns
	}
	// A manual run must not appear between the guarded first-job history
	// check and activation. Automatic cycles already hold the loop's cycle
	// lock, which SetEnabled waits for while holding schedulerMu.
	if trigger != "automatic" {
		s.schedulerMu.Lock()
	}
	var run domain.Run
	release, err := s.holdAccount(request.ProviderAccountID, configuredProvider)
	if err == nil {
		run, err = s.store.AdmitTaskWithLimits(
			ctx, uuid.NewString(), task.ID, request.ProviderAccountID, revision, response.Result.RequiredPools,
			limits, s.now(),
		)
		release()
	}
	if trigger != "automatic" {
		s.schedulerMu.Unlock()
	}
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			response.Result.Decision = decision.Wait
			response.Result.Firesale = false
			response.Result.Mode = decision.ModeActive
			response.Result.Reason = err.Error()
			response.Result.TaskSelectionReason = "task or available concurrency changed before admission"
			return response, false, s.recordSchedulerResponse(ctx, request.ProviderAccountID, response)
		}
		return response, false, err
	}
	response.Run = &run
	if err := s.recordSchedulerResponse(ctx, request.ProviderAccountID, response); err != nil {
		log.Printf("redline run %s decision history failed: %v", run.ID, err)
	}
	// A run on an account bound to a Claude Code profile directory must use
	// that login, or it would spend the default account's allowance while
	// being scheduled against this one's.
	profile = profileForAccount(profile, configuredProvider)
	if runAPIKey != "" {
		profile.APICreditsVendor = configuredProvider.APICreditsVendor()
		profile.APICreditsKey = runAPIKey
		profile.APICreditsOrganization = configuredProvider.EffectiveAPICredits().OrganizationID
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		if err := s.executor.Execute(context.Background(), run, task, profile); err != nil {
			log.Printf("redline run %s execution bookkeeping failed: %v", run.ID, err)
		}
		s.triggerAfterRun(run)
	}()
	return response, true, nil
}

// profileHarnessFitsAccount refuses running anything but Claude Code on an
// account bound to a Claude Code profile directory: only Claude Code is
// started with that profile's login, so any other harness would spend the
// default login (or whichever one the service inherited) while being
// scheduled against this account.
func profileHarnessFitsAccount(profile domain.ExecutionProfile, account config.Provider) error {
	if account.CodexHome != "" && profile.HarnessType != "codex-cli" {
		return errors.New("a Codex profile requires the codex-cli harness")
	}
	// An Antigravity account's quota is spent only by the agy CLI, and each
	// account is one model group: the profile's model must draw on it.
	// Every other harness bills a different provider, and the agy harness
	// on any other account would spend quota that account cannot see.
	if account.IsMuse() != (profile.HarnessType == "muse") {
		return fmt.Errorf("Muse accounts and the muse harness must be used together")
	}
	if account.IsMuse() && ((profile.Model != "" && profile.Model != "default") || profile.HarnessCommand != "" || len(profile.HarnessArgs) > 0 || profile.AgentContextID != "" || profile.BudgetModelGroup != "") {
		return store.Invalid("Muse uses the linked assistant and default model with no harness command, arguments, agent context or model group")
	}
	if account.IsDuet() != (profile.HarnessType == "duet") {
		return fmt.Errorf("Duet accounts and the duet harness must be used together")
	}
	if account.IsDuet() && ((profile.Model != "" && profile.Model != "default") || len(profile.HarnessArgs) > 0 || profile.HarnessCommand != "") {
		return store.Invalid("Duet uses the app's model and accepts no harness arguments or command")
	}
	if account.IsAntigravity() != (profile.HarnessType == harness.HarnessAntigravity) {
		if account.IsAntigravity() {
			return fmt.Errorf("account %q is Google Antigravity: its harness must be antigravity, because only agy spends its quota; %q bills elsewhere",
				profile.ProviderAccountID, profile.HarnessType)
		}
		return fmt.Errorf("the antigravity harness spends Google Antigravity quota, so its account must be an antigravity account; %q runs only on an antigravity account, and it is not one", profile.ProviderAccountID)
	}
	if account.IsAntigravity() {
		pool := account.EffectiveAntigravityPool()
		switch config.AntigravityModelPool(profile.Model) {
		case pool:
			return nil
		case "":
			return fmt.Errorf("account %q is the Antigravity %s pool: the profile must name an agy model from it (see `agy models`), and its model must be a gemini-… model on the Gemini pool or a claude-… or gpt-… model on the Claude and GPT pool, for example %s; %q is neither",
				profile.ProviderAccountID, pool, antigravityExampleModel(pool), profile.Model)
		default:
			return fmt.Errorf("account %q is the Antigravity %s pool, but model %q draws on the other pool: the model must be from this pool, such as %s, or the profile must use the account for that pool",
				profile.ProviderAccountID, pool, profile.Model, antigravityExampleModel(pool))
		}
	}
	// API credits pay only for direct API calls made with the account's
	// key, which Redline injects into pi and command runs (and, on a Claude
	// account, claude-code runs). Anything else would be scheduled against
	// money it never spends.
	anthropic := account.APICreditsVendor() == config.APICreditsVendorAnthropic
	if account.IsAPICredits() && !account.HarnessSpendsAPICredits(profile.HarnessType) {
		if anthropic {
			return fmt.Errorf("account %q is Claude API credits: its harness must be claude-code, pi or command, because only those runs are given its API key; %q bills elsewhere",
				profile.ProviderAccountID, profile.HarnessType)
		}
		return fmt.Errorf("account %q is OpenAI API credits: its harness must be pi or command, because only those runs are given its API key; %q bills elsewhere "+
			"(Codex usage through API keys is not covered by the benefit)", profile.ProviderAccountID, profile.HarnessType)
	}
	// pi bills whichever provider its model names, and only openai/* (or
	// anthropic/* on a Claude account) uses the injected key; its default
	// model and subscription routes such as openai-codex/* or anthropic-cli/*
	// would never touch the credits.
	// A bare provider prefix ("anthropic/") names no model.
	if account.IsAPICredits() && profile.HarnessType == "pi" {
		model := strings.TrimSpace(profile.Model)
		if anthropic && !piModelUnder(model, "anthropic/") {
			return fmt.Errorf("account %q is Claude API credits: a pi profile model on it must be an anthropic/… model (for example anthropic/claude-sonnet-4-6), "+
				"because only those calls bill its API key; %q would bill something else", profile.ProviderAccountID, profile.Model)
		}
		if !anthropic && !piModelUnder(model, "openai/") {
			return fmt.Errorf("account %q is OpenAI API credits: a pi profile model on it must be an openai/… model (for example openai/gpt-5.6-sol), "+
				"because only those calls bill its API key; %q would bill something else", profile.ProviderAccountID, profile.Model)
		}
	}
	if account.IsAPICredits() {
		if err := harness.ValidateCreditsHarnessArgs(profile.HarnessType, account.APICreditsVendor(), profile.HarnessArgs); err != nil {
			return fmt.Errorf("account %q: %w", profile.ProviderAccountID, err)
		}
	}
	if strings.TrimSpace(account.ClaudeConfigDir) == "" || profile.HarnessType == "claude-code" {
		return nil
	}
	return store.Invalid("account %q reads Claude Code profile %s, so its execution profiles must use the claude-code harness, not %q",
		profile.ProviderAccountID, config.DisplayClaudeConfigDir(account.ClaudeConfigDir), profile.HarnessType)
}

// configuredAgyPath is the agy_path the Antigravity accounts use, for
// discovery, or "" when none sets one. Accounts are added together by
// `redline account add-antigravity`, so they share a path; the first by id
// is used if they differ.
func configuredAgyPath(cfg config.Config) string {
	ids := make([]string, 0, len(cfg.Providers))
	for id, provider := range cfg.Providers {
		if provider.IsAntigravity() && provider.AgyBinary() != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	return cfg.Providers[ids[0]].AgyBinary()
}

func antigravityExampleModel(pool string) string {
	if pool == config.AntigravityPoolPartner {
		return "claude-sonnet-5-5-medium"
	}
	return "gemini-4-neon-medium"
}

// piModelUnder reports whether model is provider-prefixed with a non-empty
// model id after the prefix.
func piModelUnder(model, prefix string) bool {
	id, ok := strings.CutPrefix(model, prefix)
	return ok && strings.TrimSpace(id) != ""
}

// profileForAccount is the profile a run starts with: the stored profile
// plus the run's account login. Only claude-code runs read the profile
// directory; the field is ignored by every other harness.
func profileForAccount(profile domain.ExecutionProfile, account config.Provider) domain.ExecutionProfile {
	profile.CodexHome = account.CodexHome
	if account.CodexAppServer && profile.CodexHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			profile.CodexHome = filepath.Join(home, ".codex")
		}
	}
	profile.ClaudeConfigDir = ""
	profile.APICreditsVendor, profile.APICreditsKey, profile.APICreditsOrganization = "", "", ""
	profile.MuseIdentity = account.MuseIdentity
	profile.DuetIdentity = account.DuetIdentity
	profile.AgyPath = ""
	if strings.EqualFold(strings.TrimSpace(account.Provider), "claude") {
		profile.ClaudeConfigDir = config.NormalizeClaudeConfigDir(account.ClaudeConfigDir)
	}
	if account.IsAntigravity() {
		profile.AgyPath = account.AgyBinary()
	}
	return profile
}

// apiCreditsRunKey is the API key an API credits account's runs use, or a
// reason work must hold. It never comes from the service's environment.
func (s *Server) apiCreditsRunKey(ctx context.Context, accountID string, account config.Provider) (string, string) {
	key, err := apicredits.ResolveSecret(ctx, s.apiCreditSecrets, account.APICreditsVendor(), accountID, apicredits.SecretAPIKey,
		account.EffectiveAPICredits().APIKeyFile)
	claude := account.APICreditsVendor() == config.APICreditsVendorAnthropic
	what, prefix, looksRight := "OpenAI API key", "sk-…", strings.HasPrefix(key, "sk-")
	if claude {
		what, prefix, looksRight = "Claude API key", apicredits.ClaudeAPIKeyPrefixesText(), apicredits.IsClaudeAPIKey(key)
	}
	switch {
	case errors.Is(err, apicredits.ErrSecretNotFound):
		return "", fmt.Sprintf("no %s is saved for runs on this account; run `redline account set-api-key %s`", what, accountID)
	case err != nil:
		return "", "the " + what + " for runs could not be read: " + err.Error()
	case !looksRight:
		return "", "the saved " + what + " does not look like an API key (" + prefix + ")"
	case !claude && strings.HasPrefix(key, "sk-ant-"):
		return "", "the saved OpenAI API key is a Claude (Anthropic) key; save an OpenAI sk-… key with `redline account set-api-key " + accountID + "`"
	}
	return key, ""
}

// apiCreditsSource routes native usage reads through the server's API
// credits source, read at call time so tests can replace its client.
type apiCreditsSource struct{ server *Server }

func (a apiCreditsSource) Name() string { return a.server.apiCredits.Name() }
func (a apiCreditsSource) Fetch(ctx context.Context, provider config.Provider) (decision.UsageSnapshot, []byte, error) {
	return a.server.apiCredits.Fetch(ctx, provider)
}

func (s *Server) triggerAfterRun(run domain.Run) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finished, err := s.store.GetRun(ctx, run.ID)
	if err != nil || (finished.State != domain.RunCompleted && finished.State != domain.RunFailed) {
		return
	}
	firesale, err := s.store.LatestAutomaticFiresale(ctx, run.ProviderAccountID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("redline %s firesale state lookup failed: %v", run.ProviderAccountID, err)
	}
	if err == nil && firesale {
		s.scheduler.Trigger()
	}
}

func (s *Server) selectTask(
	ctx context.Context, provider, suppliedRevision string,
	snapshot decision.UsageSnapshot, base decision.Result,
	requestedTaskID string,
) (domain.Task, domain.ExecutionProfile, string, decision.Result, error) {
	return s.selectTaskCached(ctx, provider, suppliedRevision, snapshot, base, requestedTaskID,
		make(map[string]profileRevision))
}

type candidateVerdict struct {
	Profile  domain.ExecutionProfile
	Revision string
	Result   decision.Result
	Eligible bool
	Reason   string
	// EligibleAt is set when the block is a cooldown with a known end.
	EligibleAt *time.Time
}

func (s *Server) evaluateCandidate(
	ctx context.Context, provider string, task domain.Task, suppliedRevision string,
	snapshot decision.UsageSnapshot, base decision.Result, revisions map[string]profileRevision,
) (candidateVerdict, error) {
	verdict := candidateVerdict{Result: base}
	interval := task.MinInterval
	if base.Firesale && task.FiresaleMinInterval > 0 {
		interval = task.FiresaleMinInterval
	}
	if task.LastCompletedAt != nil && interval > 0 {
		eligibleAt := task.LastCompletedAt.Add(interval)
		if s.now().Before(eligibleAt) {
			verdict.Reason = "cooldown until " + eligibleAt.UTC().Format(time.RFC3339)
			stamp := eligibleAt.UTC()
			verdict.EligibleAt = &stamp
			return verdict, nil
		}
	}
	if task.RetryNotBefore != nil && s.now().Before(*task.RetryNotBefore) {
		stamp := task.RetryNotBefore.UTC()
		verdict.Reason = "waiting for the usage limit to reset at " + stamp.Format(time.RFC3339)
		verdict.EligibleAt = &stamp
		return verdict, nil
	}
	profile, err := s.store.GetProfile(ctx, task.ExecutionProfileID)
	if err != nil {
		return verdict, err
	}
	verdict.Profile = profile
	// A profile whose harness cannot run on this account (saved before the
	// account was bound to a profile directory, or a codex profile on an
	// API credits account) is passed over with its reason, so the rest of
	// the queue still runs.
	if err := profileHarnessFitsAccount(profile, s.cfg().Providers[provider]); err != nil {
		verdict.Reason = err.Error()
		return verdict, nil
	}
	verdict.Revision = suppliedRevision
	if verdict.Revision == "" && profile.Repository != "" {
		cached, ok := revisions[profile.ID]
		if !ok {
			cached.revision, cached.err = s.revision.Resolve(ctx, profile)
			revisions[profile.ID] = cached
		}
		if cached.err == nil {
			verdict.Revision = cached.revision
		} else if task.RequireRepoChange {
			verdict.Reason = "repository revision could not be read: " + cached.err.Error()
			return verdict, nil
		}
	}
	if task.RequireRepoChange {
		switch {
		case verdict.Revision == "":
			verdict.Reason = "repository revision is unavailable"
			return verdict, nil
		case verdict.Revision == task.LastSuccessfulSourceRevision:
			verdict.Reason = "repository has not changed since the last successful run"
			return verdict, nil
		}
	}
	result, eligible, reason := s.evaluateCandidateBudget(provider, snapshot, base, profile)
	verdict.Result = result
	if !eligible {
		verdict.Reason = reason
		if verdict.Reason == "" {
			verdict.Reason = base.Reason
		}
		return verdict, nil
	}
	if reason, err := s.concurrencyRejection(ctx, provider, result.RequiredPools); err != nil {
		return verdict, err
	} else if reason != "" {
		verdict.Reason = reason
		return verdict, nil
	}
	if !result.UnlockedTier.Unlocks(task.DispatchTier) {
		verdict.Reason = fmt.Sprintf("requires %s pressure; %s is currently unlocked", task.DispatchTier, result.UnlockedTier)
		return verdict, nil
	}
	verdict.Eligible = true
	return verdict, nil
}

func (s *Server) selectTaskCached(
	ctx context.Context, provider, suppliedRevision string,
	snapshot decision.UsageSnapshot, base decision.Result,
	requestedTaskID string, revisions map[string]profileRevision,
) (domain.Task, domain.ExecutionProfile, string, decision.Result, error) {
	tasks, err := s.store.DispatchCandidates(ctx, provider)
	if err != nil {
		return domain.Task{}, domain.ExecutionProfile{}, "", base, err
	}
	rejections := make([]decision.CandidateRejection, 0)
	for _, task := range tasks {
		if requestedTaskID != "" && task.ID != requestedTaskID {
			continue
		}
		if requestedTaskID != "" {
			// Asking for the task by id overrides a usage-limit wait;
			// budget checks still apply.
			task.RetryNotBefore = nil
		}
		verdict, err := s.evaluateCandidate(ctx, provider, task, suppliedRevision, snapshot, base, revisions)
		if err != nil {
			return domain.Task{}, domain.ExecutionProfile{}, "", base, err
		}
		// Grok Bot weekly quota is not a scheduling signal. Automatic selection
		// leaves those jobs queued until an operator dispatches them by hand.
		if requestedTaskID == "" && verdict.Profile.HarnessType == "grok-bot" {
			verdict.Eligible = false
			verdict.Reason = "Grok Bot jobs are dispatched manually"
		}
		if !verdict.Eligible {
			rejections = appendCandidateRejection(rejections, task.ID, verdict.Reason)
			continue
		}
		verdict.Result.CandidateRejections = rejections
		verdict.Result.TaskSelectionReason = "selected highest-priority eligible task"
		return task, verdict.Profile, verdict.Revision, verdict.Result, nil
	}
	base.CandidateRejections = rejections
	base.TaskSelectionReason = "no queued tasks are eligible"
	if requestedTaskID != "" && len(rejections) > 0 {
		base.Reason = rejections[0].Reason
	}
	return domain.Task{}, domain.ExecutionProfile{}, "", base,
		fmt.Errorf("%w: no eligible task for provider %q", store.ErrNotFound, provider)
}

func (s *Server) concurrencyRejection(ctx context.Context, providerID string, pools []string) (string, error) {
	configured := s.cfg().Providers[providerID]
	for _, pool := range pools {
		limit, limited := configured.PoolConcurrency[pool]
		if !limited {
			continue
		}
		active, err := s.store.ActivePoolClaimCount(ctx, providerID, pool)
		if err != nil {
			return "", err
		}
		if active >= limit {
			return fmt.Sprintf("allowance pool %q concurrency limit %d reached", pool, limit), nil
		}
	}
	return "", nil
}

func appendCandidateRejection(
	rejections []decision.CandidateRejection,
	taskID, reason string,
) []decision.CandidateRejection {
	if reason == "" || len(rejections) >= 20 {
		return rejections
	}
	return append(rejections, decision.CandidateRejection{TaskID: taskID, Reason: reason})
}

func (s *Server) evaluateCandidateBudget(
	providerID string,
	snapshot decision.UsageSnapshot,
	base decision.Result,
	profile domain.ExecutionProfile,
) (decision.Result, bool, string) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return base, false, "provider is not configured"
	}
	group, routing, err := configured.ResolveModelGroup(profile.Model, profile.BudgetModelGroup)
	if err != nil {
		return base, false, err.Error()
	}
	required := []string{"weekly"}
	if snapshot.Short != nil {
		required = append([]string{"session"}, required...)
	}
	sessionOnly := configured.SessionOnlyApplies(snapshot.WeeklyUnavailable)
	if sessionOnly {
		required = []string{"session"}
	}
	if snapshot.WeeklyUnavailable && !sessionOnly {
		// No weekly number exists, so none is reported -- a weekly pool row
		// with Remaining 0 would read as exhausted. Held, whatever base says.
		held := base
		if held.Decision != decision.Unknown {
			held.Decision = decision.Unknown
			held.Reason = "weekly limit not reported"
		}
		return decorateBudgetResult(held, profile.Model, routing, required, nil, nil), false,
			"weekly limit not reported; dispatch holds until a policy exists for this account type"
	}
	basePool, remaining := "weekly", snapshot.Weekly.Remaining
	if sessionOnly {
		basePool, remaining = "session", 1
		if snapshot.Short != nil {
			remaining = snapshot.Short.Remaining
		}
	}
	poolResults := []decision.PoolResult{{
		Pool: basePool, Decision: base.Decision, Mode: base.Mode, Reason: base.Reason,
		Remaining: remaining, UnlockedTier: base.UnlockedTier,
	}}
	triggering := make([]string, 0, 2)
	if base.Decision == decision.Admit {
		triggering = append(triggering, basePool)
	}
	if base.Decision == decision.Unknown {
		return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
			"shared allowance decision is unknown: " + base.Reason
	}
	policy := s.cfg().Policies[base.Policy]
	// A model's weekly headroom must never spend the session-only reserve.
	if sessionOnly && base.Decision != decision.Admit {
		return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false, base.Reason
	}
	if !sessionOnly && snapshot.Short != nil && snapshot.Short.Remaining <= policy.RollingReserve {
		return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
			"shared session reserve is protected"
	}
	if !sessionOnly && snapshot.Weekly.Remaining <= 0 {
		return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
			"shared weekly allowance is exhausted"
	}
	if group != "" {
		// Spark has a separate short window as well as a weekly one. It is not
		// the account's short window, but a Spark task consumes it, so background
		// work must leave the same rolling reserve for interactive Spark use.
		// Other model groups (currently Fable) have only a weekly allowance and
		// must not grow a made-up short-window requirement.
		groupDefinition := configured.EffectiveModelGroups()[group]
		requiresShort := slices.Contains(groupDefinition.RequiredAllowanceRoles, "short")
		shortKey := "model:" + group + ":short"
		short, hasShort := snapshot.Allowance(shortKey)
		// A group that declares a short window fails closed when the collector
		// cannot read it; the requirement is policy data, not a provider name
		// embedded in the scheduler.
		if requiresShort && !hasShort {
			required = append(required, shortKey)
			return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
				shortKey + " allowance is missing"
		}
		if requiresShort && hasShort {
			required = append(required, shortKey)
			shortDecision := decision.Admit
			shortReason := "model short reserve available"
			if short.Remaining <= policy.RollingReserve {
				shortDecision = decision.Wait
				shortReason = "model short reserve is protected"
			}
			poolResults = append(poolResults, decision.PoolResult{
				Pool: shortKey, Decision: shortDecision, Mode: decision.ModeSlots,
				Reason: shortReason, Remaining: short.Remaining,
			})
			if shortDecision == decision.Wait {
				return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
					shortKey + " reserve is protected"
			}
		}

		for _, role := range []string{"weekly", "monthly"} {
			if !slices.Contains(groupDefinition.RequiredAllowanceRoles, role) {
				continue
			}
			poolKey := "model:" + group + ":" + role
			required = append(required, poolKey)
			allowance, found := snapshot.Allowance(poolKey)
			if !found {
				return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
					poolKey + " allowance is missing"
			}
			if allowance.Remaining <= 0 {
				return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
					poolKey + " allowance is exhausted"
			}
			// A monthly pool is a subscription allowance whose overflow is
			// billed as on-demand spend. Starting a run on its last scrap
			// spends past the subscription, so the pool keeps a floor: the
			// policy's reserve for the person, or one run's estimated cost,
			// whichever is larger.
			if role == "monthly" {
				floor := max(policy.RollingReserve, configured.WindowWeeklyCost)
				if allowance.Remaining <= floor {
					poolResults = append(poolResults, decision.PoolResult{
						Pool: poolKey, Decision: decision.Wait, Mode: decision.ModeSlots,
						Reason: "monthly pool reserve is protected", Remaining: allowance.Remaining,
					})
					return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
						poolKey + " reserve is protected"
				}
			}
			if !allowance.ResetsAt.After(s.now()) {
				return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
					poolKey + " reset is not in the future"
			}
			thresholds, thresholdErr := policy.DecisionThresholds()
			weeklyOnly, weeklyOnlyErr := policy.WeeklyOnlyDecisionThresholds()
			maxAge, ageErr := s.cfg().SnapshotAge()
			if thresholdErr != nil || weeklyOnlyErr != nil || ageErr != nil {
				return base, false, "model-specific pace policy is invalid"
			}
			if snapshot.Short != nil || snapshot.ShortWindowNotStarted {
				// The model pool is evaluated as a weekly-only snapshot, but the
				// account still has a five-hour window; weekly-only thresholds
				// must not loosen its admission.
				weeklyOnly = nil
			}
			poolSnapshot := decision.UsageSnapshot{
				Provider: snapshot.Provider, ObservedAt: snapshot.ObservedAt,
				Weekly: decision.UsageWindow{Remaining: allowance.Remaining, ResetsAt: allowance.ResetsAt,
					PeriodSeconds: allowance.PeriodDurationSeconds},
				Source: snapshot.Source, Confidence: snapshot.Confidence,
			}
			// A forced (manual or announcement) firesale on the account
			// overrides pacing for its pools too; the monthly reserve above,
			// exhaustion and freshness checks still apply.
			forced := base.FiresaleTrigger != "" // set only by a forced firesale
			poolDecision := decision.Evaluate(decision.Input{
				Snapshot: poolSnapshot, WindowWeeklyCost: configured.WindowWeeklyCost,
				TriggerMargin: policy.TriggerMargin, RollingReserve: policy.RollingReserve,
				PaceGapTrigger: policy.PaceGapTrigger, FiresaleTrigger: policy.FiresaleTrigger,
				ForceFiresale: forced, ForceFiresaleTrigger: base.FiresaleTrigger,
				PaceThresholds: thresholds, WeeklyOnlyPaceThresholds: weeklyOnly, Now: s.now(), MaxSnapshotAge: maxAge,
			})
			poolResults = append(poolResults, decision.PoolResult{
				Pool: poolKey, Decision: poolDecision.Decision, Mode: poolDecision.Mode,
				Reason: poolDecision.Reason, Remaining: allowance.Remaining, UnlockedTier: poolDecision.UnlockedTier,
			})
			if poolDecision.Decision == decision.Unknown {
				return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
					poolKey + " decision is unknown: " + poolDecision.Reason
			}
			if poolDecision.Decision == decision.Admit {
				triggering = append(triggering, poolKey)
			} else if role == "monthly" {
				// A weekly model pool (Fable) is extra headroom on top of the
				// account window, so either may admit. A monthly pool is the
				// allowance the run actually draws from: when it says wait, the
				// account window admitting must not override it, or the run
				// spends a pool that is ahead of pace.
				return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false,
					poolKey + " is waiting: " + poolDecision.Reason
			}

		}
	}
	if len(triggering) == 0 {
		return decorateBudgetResult(base, profile.Model, routing, required, triggering, poolResults), false, ""
	}
	result := base
	if base.Decision != decision.Admit {
		result.Decision = decision.Admit
		result.Mode = decision.ModePace
		result.Reason = "model-specific allowance meets pace threshold"
	}
	for _, pool := range poolResults {
		if !sessionOnly && pool.UnlockedTier.Rank() > result.UnlockedTier.Rank() {
			result.UnlockedTier = pool.UnlockedTier
		}
	}
	return decorateBudgetResult(result, profile.Model, routing, required, triggering, poolResults), true, ""
}

func hasAPICreditsAccount(cfg config.Config) bool {
	for _, provider := range cfg.Providers {
		if provider.IsAPICredits() {
			return true
		}
	}
	return false
}

// creditsInFlightHold is why an API credits account must not start another
// run, or "". The floor is checked when a run starts, so runs already in
// flight could each still spend; each reserves run_cost_estimate, and a new
// run starts only while the balance after those reservations stays above the
// floor. With nothing in flight this changes nothing.
func creditsInFlightHold(provider config.Provider, snapshot decision.UsageSnapshot, active int) string {
	if !provider.IsAPICredits() || active <= 0 || snapshot.Credits == nil {
		return ""
	}
	settings := provider.EffectiveAPICredits()
	reserved := float64(active) * settings.RunCostEstimate
	left := snapshot.Credits.PromoRemaining - reserved
	if left > settings.MinPromoBalance {
		return ""
	}
	return fmt.Sprintf("$%.2f of promotional credit is reserved for %d run(s) in flight; waiting for one to finish before starting another",
		reserved, active)
}

// creditsReservationLimit is how many runs an API credits account may have in
// flight when another is admitted (the admission re-checks it atomically), or
// 0 for no limit: any account that isn't credits, or no reservation.
func creditsReservationLimit(provider config.Provider, snapshot decision.UsageSnapshot) int {
	if !provider.IsAPICredits() || snapshot.Credits == nil {
		return 0
	}
	settings := provider.EffectiveAPICredits()
	if settings.RunCostEstimate <= 0 {
		return 0
	}
	// Runs in flight n may start another only while
	// promo - n*estimate > floor, i.e. n < (promo-floor)/estimate.
	headroom := (snapshot.Credits.PromoRemaining - settings.MinPromoBalance) / settings.RunCostEstimate
	limit := int(math.Ceil(headroom))
	return max(limit, 1)
}

func providerDispatchCap(provider config.Provider, effective int, base decision.Result) int {
	if base.Firesale {
		return max(effective, provider.FiresaleMaxConcurrentRuns)
	}
	return effective
}

func decorateBudgetResult(
	result decision.Result, model, routing string, required, triggering []string, pools []decision.PoolResult,
) decision.Result {
	result.Model = model
	result.ModelRouting = routing
	result.RequiredPools = append([]string(nil), required...)
	result.TriggeringPools = append([]string(nil), triggering...)
	result.PoolResults = append([]decision.PoolResult(nil), pools...)
	return result
}

func (s *Server) recordSchedulerResponse(ctx context.Context, provider string, response schedulerResponse) error {
	previousFiresale := false
	if response.Trigger == "automatic" && response.ProviderFiresale != nil {
		previous, err := s.store.LatestAutomaticPressureFiresale(ctx, provider)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		previousFiresale = previous
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return err
	}
	record := domain.SchedulerDecision{ProviderAccountID: provider, DecisionJSON: encoded}
	if response.SelectedTask != nil {
		record.SelectedTaskID = response.SelectedTask.ID
	}
	_, err = s.store.RecordSchedulerDecision(ctx, record, s.now())
	if err == nil && response.Trigger == "automatic" && response.ProviderFiresale != nil && response.Result.FiresaleTrigger != "reset_announcement" && response.Result.FiresaleTrigger != "manual" && previousFiresale != *response.ProviderFiresale && s.notifier != nil {
		eventType := domain.EventFiresaleEnded
		if *response.ProviderFiresale {
			eventType = domain.EventFiresaleStarted
		}
		event := domain.NotificationEvent{
			Version: 1, Type: eventType, OccurredAt: s.now().UTC(), ProviderAccountID: provider,
			Data: map[string]string{
				"pace_gap":               strconv.FormatFloat(response.Result.PaceGap, 'f', -1, 64),
				"overflow":               strconv.FormatFloat(response.Result.Overflow, 'f', -1, 64),
				"effective_reset_at":     response.Result.EffectiveResetAt.UTC().Format(time.RFC3339),
				"effective_reset_source": string(response.Result.EffectiveResetSource),
				"unlocked_tier":          string(response.Result.UnlockedTier),
			},
		}
		event.Data["overflow_available"] = strconv.FormatBool(response.Result.Mode == decision.ModeSlots)
		event = notification.WithMessage(event, s.cfg().Providers[provider].Provider)
		if notifyErr := s.notifier.Notify(ctx, event); notifyErr != nil {
			log.Printf("redline %s firesale notification failed: %v", provider, notifyErr)
		}
	}
	return err
}

func (s *Server) listRunCompletions(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Get("baseline") == "true" {
		cursor, err := s.store.LatestCompletedRunCursor(r.Context())
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"cursor": cursor, "runs": []domain.Run{}})
		return
	}
	limit := 100
	if raw := query.Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			writeJSON(w, http.StatusBadRequest, problem{Error: "limit must be between 1 and 100"})
			return
		}
	}
	cursor := int64(0)
	if raw := query.Get("after"); raw != "" {
		var err error
		cursor, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || cursor < 0 {
			writeJSON(w, http.StatusBadRequest, problem{Error: "after must be a nonnegative completion cursor"})
			return
		}
	}
	runs, next, err := s.store.ListCompletedRuns(r.Context(), cursor, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": s.runsForRequest(r, runs), "cursor": next})
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var accept func(domain.Run) bool
	if iosScoped(r) {
		var err error
		accept, err = s.iosRunFilter(r.Context())
		if err != nil {
			writeError(w, err)
			return
		}
	}
	runs, err := s.store.ListRunsMatching(r.Context(), limit, accept)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.runsForRequest(r, runs))
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.GetRun(r.Context(), r.PathValue("run"))
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) && !s.iosRunVisible(r.Context(), run) {
		writeError(w, store.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, s.runForRequest(r, run))
}

func (s *Server) markRunActivityRead(w http.ResponseWriter, r *http.Request) {
	if !s.iosCheckRun(w, r) {
		return
	}
	if err := s.store.MarkRunActivityRead(r.Context(), r.PathValue("run"), s.now()); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"read": true})
}

func (s *Server) markAllRunActivityRead(w http.ResponseWriter, r *http.Request) {
	var err error
	if iosScoped(r) {
		var accept func(domain.Run) bool
		accept, err = s.iosRunFilter(r.Context())
		if err == nil {
			err = s.store.MarkMatchingRunActivityRead(r.Context(), s.now(), accept)
		}
	} else {
		err = s.store.MarkAllRunActivityRead(r.Context(), s.now())
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"read": true})
}

func (s *Server) listRunEvents(w http.ResponseWriter, r *http.Request) {
	if !s.iosCheckRun(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.store.ListRunEvents(r.Context(), r.PathValue("run"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	run, err := s.store.GetRun(r.Context(), r.PathValue("run"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.eventsForRequest(r, run, events))
}

func (s *Server) getRunLogs(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.GetRun(r.Context(), r.PathValue("run"))
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) && !s.iosRunVisible(r.Context(), run) {
		writeError(w, store.ErrNotFound)
		return
	}
	stream := r.URL.Query().Get("stream")
	if stream == "" {
		stream = "stdout"
	}
	var path string
	switch stream {
	case "stdout":
		path = run.OutputFile
	case "stderr":
		path = run.ErrorFile
	case "prepare_stdout":
		path = workspace.ArtifactPath(s.cfg().ArtifactsDirectory(), run.ID, "prepare", "stdout")
	case "prepare_stderr":
		path = workspace.ArtifactPath(s.cfg().ArtifactsDirectory(), run.ID, "prepare", "stderr")
	case "finalize_stdout":
		path = workspace.ArtifactPath(s.cfg().ArtifactsDirectory(), run.ID, "finalize", "stdout")
	case "finalize_stderr":
		path = workspace.ArtifactPath(s.cfg().ArtifactsDirectory(), run.ID, "finalize", "stderr")
	case "usage_limit_stdout":
		path = workspace.ArtifactPath(s.cfg().ArtifactsDirectory(), run.ID, "usage_limit", "stdout")
	case "usage_limit_stderr":
		path = workspace.ArtifactPath(s.cfg().ArtifactsDirectory(), run.ID, "usage_limit", "stderr")
	default:
		writeJSON(w, http.StatusBadRequest, problem{Error: "unsupported log stream"})
		return
	}
	if path == "" {
		writeJSON(w, http.StatusNotFound, problem{Error: stream + " artifact is not available"})
		return
	}
	if s.hideGrokBotLogs(r, run, stream) {
		writeJSON(w, http.StatusOK, artifacts.Tail{Content: grokBotOwnerOnlyText})
		return
	}
	tailBytes := int64(32 * 1024)
	if configured := r.URL.Query().Get("tail_bytes"); configured != "" {
		tailBytes, err = strconv.ParseInt(configured, 10, 64)
		if err != nil || tailBytes <= 0 {
			writeJSON(w, http.StatusBadRequest, problem{Error: "tail_bytes must be a positive integer"})
			return
		}
	}
	tail, err := s.artifacts.ReadTail(path, tailBytes)
	if errors.Is(err, artifacts.ErrOutsideRoot) {
		writeJSON(w, http.StatusForbidden, problem{Error: err.Error()})
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		if stream != "stdout" && stream != "stderr" {
			writeJSON(w, http.StatusOK, artifacts.Tail{})
			return
		}
		writeJSON(w, http.StatusNotFound, problem{Error: "artifact file does not exist"})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tail)
}

type decisionResponse struct {
	Snapshot decision.UsageSnapshot `json:"snapshot"`
	Result   decision.Result        `json:"result"`
}

func (s *Server) evaluateScheduler(w http.ResponseWriter, r *http.Request) {
	var request schedulerRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.ProviderAccountID == "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider_account_id is required"})
		return
	}
	paused, err := s.store.ProviderPaused(r.Context(), request.ProviderAccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	held := decision.Result{Decision: decision.Wait, Mode: decision.ModePaused, Reason: "provider is paused"}
	if !paused {
		if reason := config.RunLoginUnknown(s.cfg().Providers[request.ProviderAccountID]); reason != "" {
			held = decision.Result{Decision: decision.Wait, Mode: decision.ModeLoginUnknown, Reason: reason}
			paused = true
		}
	}
	if paused {
		response := schedulerResponse{Result: held}
		encoded, _ := json.Marshal(response)
		_, err := s.store.RecordSchedulerDecision(r.Context(), domain.SchedulerDecision{
			ProviderAccountID: request.ProviderAccountID, DecisionJSON: encoded,
		}, s.now())
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	snapshot, result, err := s.evaluateProvider(r.Context(), request.ProviderAccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	response := schedulerResponse{Snapshot: snapshot, Result: result}
	task, _, _, selectedResult, err := s.selectTask(
		r.Context(), request.ProviderAccountID, request.CurrentRevision, snapshot, result,
		"",
	)
	response.Result = selectedResult
	if err == nil {
		response.SelectedTask = &task
	} else if !errors.Is(err, store.ErrNotFound) {
		writeError(w, err)
		return
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		writeError(w, err)
		return
	}
	record := domain.SchedulerDecision{
		ProviderAccountID: request.ProviderAccountID,
		DecisionJSON:      encoded,
	}
	if response.SelectedTask != nil {
		record.SelectedTaskID = response.SelectedTask.ID
	}
	if _, err := s.store.RecordSchedulerDecision(r.Context(), record, s.now()); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) listDecisions(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	decisions, err := s.store.ListSchedulerDecisions(r.Context(), provider, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, decisions)
}

func (s *Server) listAttempts(w http.ResponseWriter, r *http.Request) {
	provider := r.URL.Query().Get("provider")
	if provider == "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider is required"})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	attempts, err := s.store.ListDispatchAttempts(r.Context(), provider, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, attempts)
}

func (s *Server) launchMetrics(w http.ResponseWriter, r *http.Request) {
	until := s.now().UTC()
	if value := strings.TrimSpace(r.URL.Query().Get("until")); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "until must be RFC3339"})
			return
		}
		until = parsed.UTC()
	}
	days := 21
	if value := strings.TrimSpace(r.URL.Query().Get("days")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 365 {
			writeJSON(w, http.StatusBadRequest, problem{Error: "days must be between 1 and 365"})
			return
		}
		days = parsed
	}
	since := until.Add(-time.Duration(days) * 24 * time.Hour)
	providerFilter := strings.TrimSpace(r.URL.Query().Get("provider"))
	if providerFilter != "" {
		if _, ok := s.cfg().Providers[providerFilter]; !ok {
			writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
			return
		}
	}
	attempts, err := s.store.ListDispatchAttemptsRange(r.Context(), "automatic", since, until)
	if err != nil {
		writeError(w, err)
		return
	}
	filtered := attempts[:0]
	runs := make(map[string]domain.Run)
	providerIDs := make([]string, 0, len(s.cfg().Providers))
	for providerID := range s.cfg().Providers {
		if providerFilter == "" || providerID == providerFilter {
			providerIDs = append(providerIDs, providerID)
		}
	}
	sort.Strings(providerIDs)
	for _, attempt := range attempts {
		if providerFilter != "" && attempt.ProviderAccountID != providerFilter {
			continue
		}
		filtered = append(filtered, attempt)
		if attempt.RunID == "" {
			continue
		}
		run, err := s.store.GetRun(r.Context(), attempt.RunID)
		if err != nil {
			writeError(w, fmt.Errorf("load admitted run %q: %w", attempt.RunID, err))
			return
		}
		runs[run.ID] = run
	}
	observationsByRun := make(map[string][]capacity.TokenObservation)
	capacities := make(map[string]launchmetrics.ProviderCapacity)
	for _, providerID := range providerIDs {
		configured := s.cfg().Providers[providerID]
		observations, err := s.store.ListTokenObservationsBySource(
			r.Context(), providerID, configured.Provider, "redline-run", since, until,
		)
		if err != nil {
			writeError(w, err)
			return
		}
		for _, observation := range observations {
			runID := observation.SourceID
			if separator := strings.IndexByte(runID, ':'); separator >= 0 {
				runID = runID[:separator]
			}
			if _, belongs := runs[runID]; belongs {
				observationsByRun[runID] = append(observationsByRun[runID], observation)
			}
		}
		providerCapacity := launchmetrics.ProviderCapacity{UsageProvider: configured.Provider}
		estimate, estimateErr := s.capacityEstimate(r.Context(), providerID)
		if estimateErr != nil {
			providerCapacity.UnavailableReason = estimateErr.Error()
		} else {
			providerCapacity.Confidence = estimate.Confidence
			if estimate.Weekly != nil {
				providerCapacity.Accounting = estimate.Weekly.Accounting
			}
		}
		capacities[providerID] = providerCapacity
	}
	shortWindows := make(map[string][]store.ShortWindowReading)
	for _, providerID := range providerIDs {
		readings, err := s.store.ListShortWindowReadings(r.Context(), providerID, s.cfg().Providers[providerID].Provider, since, until)
		if err != nil {
			writeError(w, err)
			return
		}
		if len(readings) > 0 {
			shortWindows[providerID] = readings
		}
	}
	report := launchmetrics.Build(launchmetrics.Input{
		Since: since, Until: until, Providers: providerIDs, Attempts: filtered,
		Runs: runs, RunObservations: observationsByRun, Capacity: capacities,
		ShortWindows: shortWindows,
	})
	runUsage, err := s.store.ListRunUsage(r.Context(), since, until)
	if err != nil {
		writeError(w, err)
		return
	}
	report.ProfileUsage = launchmetrics.BuildProfileUsage(runUsage, providerFilter)
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) evaluateProvider(
	ctx context.Context,
	providerID string,
) (decision.UsageSnapshot, decision.Result, error) {
	snapshot, _, err := s.fetchAndStore(ctx, providerID)
	if err != nil {
		return decision.UsageSnapshot{}, decision.Result{}, err
	}
	result, err := s.evaluateStoredProvider(ctx, providerID, snapshot)
	return snapshot, result, err
}

func (s *Server) evaluateStoredProvider(
	ctx context.Context, providerID string, snapshot decision.UsageSnapshot,
) (decision.Result, error) {
	selection, err := s.effectiveProviderPolicy(ctx, providerID)
	if err != nil {
		return decision.Result{}, err
	}
	input, err := s.providerDecisionInput(ctx, providerID, snapshot, selection)
	if err != nil {
		return decision.Result{}, err
	}
	result := decision.Evaluate(input)
	result.Policy = selection.Policy
	return result, nil
}

func (s *Server) providerDecisionInput(
	ctx context.Context, providerID string, snapshot decision.UsageSnapshot, selection providerPolicySelection,
) (decision.Input, error) {
	return s.providerDecisionInputWithCalibration(ctx, providerID, snapshot, selection, s.calibration)
}

func (s *Server) providerDecisionInputWithCalibration(
	ctx context.Context, providerID string, snapshot decision.UsageSnapshot, selection providerPolicySelection,
	calibrate func(context.Context, string) (calibration.Estimate, error),
) (decision.Input, error) {
	thresholds, err := selection.Definition.DecisionThresholds()
	if err != nil {
		return decision.Input{}, err
	}
	weeklyOnly, err := selection.Definition.WeeklyOnlyDecisionThresholds()
	if err != nil {
		return decision.Input{}, err
	}
	maxAge, err := s.cfg().SnapshotAge()
	if err != nil {
		return decision.Input{}, err
	}
	estimate, err := calibrate(ctx, providerID)
	if err != nil {
		return decision.Input{}, err
	}
	events, err := s.providerResetEvents(ctx, providerID, snapshot)
	if err != nil {
		return decision.Input{}, err
	}
	manual, err := s.manualFiresaleActive(ctx, providerID)
	if err != nil {
		return decision.Input{}, err
	}
	forcedTrigger := ""
	if manual {
		forcedTrigger = "manual"
	}
	configured := s.cfg().Providers[providerID]
	return decision.Input{
		SessionOnly: configured.WeeklyPolicy == "session_only", SessionReserve: configured.EffectiveSessionReserve(),
		Snapshot: snapshot, WindowWeeklyCost: estimate.EffectiveCost,
		WindowWeeklyCostSource: string(estimate.Source), CalibrationConfidence: string(estimate.Confidence),
		TriggerMargin: selection.Definition.TriggerMargin, RollingReserve: selection.Definition.RollingReserve,
		PaceGapTrigger: selection.Definition.PaceGapTrigger, FiresaleTrigger: selection.Definition.FiresaleTrigger,
		ForceFiresale:        manual || s.hasResetAnnouncementEvent(events),
		ForceFiresaleTrigger: forcedTrigger,
		ResetEvents:          events,
		PaceThresholds:       thresholds, WeeklyOnlyPaceThresholds: weeklyOnly, Now: s.now(), MaxSnapshotAge: maxAge,
	}, nil
}

func (s *Server) calibration(ctx context.Context, providerID string) (calibration.Estimate, error) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return calibration.Estimate{}, fmt.Errorf("provider %q is not configured", providerID)
	}
	snapshots, err := s.store.ListSnapshots(ctx, providerID, configured.Provider, 500)
	if err != nil {
		return calibration.Estimate{}, err
	}
	return calibration.EstimateWindowWeeklyCost(
		configured.Provider, snapshots, configured.WindowWeeklyCost, s.now(),
	), nil
}

func (s *Server) fetchAndStore(
	ctx context.Context,
	providerID string,
) (decision.UsageSnapshot, config.Provider, error) {
	configured, ok := s.cfg().Providers[providerID]
	if !ok {
		return decision.UsageSnapshot{}, config.Provider{}, fmt.Errorf("provider %q is not configured", providerID)
	}
	snapshot, raw, err := s.usageSources.Fetch(apicredits.WithAccount(ctx, providerID), providerID, configured)
	if err != nil {
		return decision.UsageSnapshot{}, config.Provider{}, err
	}
	// Every snapshot is recorded against the account it was collected for,
	// so two accounts of one provider never read each other's numbers.
	snapshot.Account = providerID
	// The account may have been switched off, or pointed at another login,
	// while this was being read.
	if now, ok := s.cfg().Providers[providerID]; !ok || !sameLogin(configured, now) {
		return decision.UsageSnapshot{}, config.Provider{}, fmt.Errorf("%w: account %q was changed while its usage was being read", store.ErrConflict, providerID)
	}
	if err := s.store.SaveSnapshot(ctx, snapshot, raw); err != nil {
		return decision.UsageSnapshot{}, config.Provider{}, err
	}
	return snapshot, configured, nil
}

type problem struct {
	Code  string `json:"code,omitempty"`
	Error string `json:"error"`
}

type jsonDecodePolicy struct {
	maxBodyBytes  int64
	hideReadError bool
	tooLargeError string
}

func decodeJSON(r *http.Request, target any) error {
	const maxBodyBytes = 1 << 20
	return decodeJSONBody(r, target, jsonDecodePolicy{
		maxBodyBytes:  maxBodyBytes,
		tooLargeError: fmt.Sprintf("request body exceeds %d bytes", maxBodyBytes),
	})
}

// Pairing requests are deliberately smaller than general API requests. Keep
// their established client-facing errors while sharing the strict decoder.
func decodePairingJSON(r *http.Request, target any) error {
	return decodeJSONBody(r, target, jsonDecodePolicy{
		maxBodyBytes:  16 << 10,
		hideReadError: true,
		tooLargeError: "request is too large",
	})
}

func decodeJSONBody(r *http.Request, target any, policy jsonDecodePolicy) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, policy.maxBodyBytes+1))
	if err != nil {
		if policy.hideReadError {
			return fmt.Errorf("invalid JSON: could not read request")
		}
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if int64(len(body)) > policy.maxBodyBytes {
		return fmt.Errorf("invalid JSON: %s", policy.tooLargeError)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("invalid JSON: request must contain one object")
	}
	return nil
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, store.ErrNotFound) {
		status = http.StatusNotFound
	} else if errors.Is(err, store.ErrConflict) {
		status = http.StatusConflict
	} else if errors.Is(err, store.ErrInvalid) {
		status = http.StatusBadRequest
	} else if strings.Contains(err.Error(), "not configured") {
		status = http.StatusNotFound
	} else if strings.Contains(err.Error(), "required") || strings.Contains(err.Error(), "must be") ||
		strings.Contains(err.Error(), "unsupported") {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, problem{Error: err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func parseDuration(value string) (time.Duration, error) {
	if strings.HasSuffix(value, "d") {
		days, err := strconv.ParseFloat(strings.TrimSuffix(value, "d"), 64)
		if err != nil || math.IsNaN(days) || math.IsInf(days, 0) || days <= 0 ||
			days > float64(math.MaxInt64)/float64(24*time.Hour) {
			return 0, fmt.Errorf("invalid duration")
		}
		duration := time.Duration(days * float64(24*time.Hour))
		if duration <= 0 {
			return 0, fmt.Errorf("invalid duration")
		}
		return duration, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("invalid duration")
	}
	return duration, nil
}
