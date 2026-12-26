// redline-demo-broker is a disposable synthetic desktop host for mobile beta
// testing. Deploy behind HTTPS; its listener is loopback-only by default.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	settings "github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/mobiledemo"
	"github.com/croutoncreations/redline/internal/relay"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:7447", "HTTP listener behind your HTTPS ingress")
	publicURL := flag.String("public-url", "", "public HTTPS broker origin, e.g. https://redline-demo.croutonhq.com")
	relayURL := flag.String("relay-url", "", "public HTTPS relay origin")
	signingSeed := flag.String("signing-seed-file", "", "private base64 seed for a dedicated demo relay issuer")
	selfHosted := flag.Bool("self-hosted-relay", false, "explicitly permit a relay that does not require host entitlements")
	lifetime := flag.Duration("lifetime", 30*time.Minute, "maximum demo session lifetime (up to one hour)")
	maxSessions := flag.Int("max-sessions", 8, "maximum live or starting synthetic desktops")
	creations := flag.Int("creations-per-window", 5, "session creations per IP per ten minutes")
	perClient := flag.Int("sessions-per-client", 2, "live sessions one IP may hold at once")
	trustedProxies := flag.String("trusted-proxies", "", "comma-separated ingress CIDRs allowed to supply CF-Connecting-IP")
	allowContainer := flag.Bool("container-listen", false, "allow a non-loopback listener only inside an isolated container")
	provision := flag.String("provision-account", "", "authorize a dedicated review account into a new private directory and exit")
	flag.Parse()
	if *provision != "" {
		if err := provisionAccount(*provision); err != nil {
			log.Fatal(err)
		}
		return
	}
	host, err := mobiledemo.ValidPublicURL(*publicURL)
	if err != nil {
		log.Fatal(err)
	}
	bindHost, _, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatal("invalid listener")
	}
	if ip := net.ParseIP(bindHost); !*allowContainer && (ip == nil || !ip.IsLoopback()) {
		log.Fatal("non-loopback listeners require explicit container mode")
	}
	environmentSeed := os.Getenv("REDLINE_DEMO_SIGNING_SEED")
	_ = os.Unsetenv("REDLINE_DEMO_SIGNING_SEED")
	if *signingSeed != "" && environmentSeed != "" {
		log.Fatal("choose a seed file or runtime secret, not both")
	}
	if *selfHosted && (*signingSeed != "" || environmentSeed != "") {
		log.Fatal("choose signed or self-hosted relay mode, not both")
	}
	config := mobiledemo.Config{PublicHost: host, RelayURL: *relayURL, Lifetime: *lifetime,
		MaxSessions: *maxSessions, CreationsPerWindow: *creations, SessionsPerClient: *perClient, AllowUnentitled: *selfHosted}
	key, hasKey := os.LookupEnv("REDLINE_DEMO_ACCOUNT_KEY")
	session, hasSession := os.LookupEnv("REDLINE_DEMO_ACCOUNT_SESSION")
	_ = os.Unsetenv("REDLINE_DEMO_ACCOUNT_KEY")
	_ = os.Unsetenv("REDLINE_DEMO_ACCOUNT_SESSION")
	if hasKey || hasSession {
		if *relayURL != settings.DefaultHostedRelayURL {
			log.Fatal("review account requires the matching hosted relay")
		}
		issuer, err := relay.NewIssuerClient(settings.DefaultIssuerURL, nil)
		if err != nil {
			log.Fatal(err)
		}
		config.Account = &mobiledemo.ReviewAccount{Issuer: issuer, Credential: relay.NewSecret(strings.TrimSpace(key)), Session: strings.TrimSpace(session)}
	}
	if *signingSeed != "" {
		config.SignHost, err = mobiledemo.LoadHostSigner(*signingSeed)
		if err != nil {
			log.Fatal(err)
		}
	}
	if environmentSeed != "" {
		config.SignHost, err = mobiledemo.HostSignerFromSeed(environmentSeed)
		if err != nil {
			log.Fatal(err)
		}
	}
	for _, value := range strings.Split(*trustedProxies, ",") {
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			log.Fatal("invalid trusted proxy CIDR")
		}
		config.TrustedProxies = append(config.TrustedProxies, prefix)
	}
	root, err := os.MkdirTemp("", "redline-mobile-demo-")
	if err != nil {
		log.Fatal("could not create isolated state root")
	}
	defer os.RemoveAll(root)
	config.StateRoot = root
	broker, err := mobiledemo.New(config)
	if err != nil {
		log.Fatal(err)
	}
	defer broker.Close()
	server := &http.Server{Addr: *listen, Handler: broker, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
		broker.Close()
	}()
	fmt.Fprintln(os.Stdout, "Redline synthetic mobile broker starting; session contents and credentials are not logged.")
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Print("broker listener stopped")
	}
}
