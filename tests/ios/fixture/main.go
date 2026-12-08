// Command fixture runs an isolated, loopback-only synthetic desktop for native
// iOS integration tests. It is not a hosted demo broker or a production service.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/demo"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:17446", "loopback address")
	flag.Parse()
	host, _, err := net.SplitHostPort(*listen)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		log.Fatal("fixture must listen on a loopback IP")
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	root, err := os.MkdirTemp("", "redline-ios-fixture-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(root)
	env, err := demo.CreateForProvider(context.Background(), "multi-account", "claude-main", root, time.Now())
	if err != nil {
		log.Fatal(err)
	}
	defer env.Close()
	// Account edits in integration tests can only write this disposable root.
	env.Config.AccountsFile = root + "/accounts.yaml"
	// A synthetic owner credential, never copied from an installed Redline.
	env.Config.APIToken = "ios-fixture-owner-only"
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	service := api.NewDemoServer(env.Config, env.Database, time.Now, env.Snapshots,
		demo.Discoverer{Now: time.Now}, demo.Executor{Store: env.Database, Root: root, Now: time.Now, Shutdown: ctx.Done()})
	base := "http://" + listener.Addr().String()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /fixture/pairing", func(w http.ResponseWriter, r *http.Request) {
		// Exercise the actual service's single-use pairing and device sessions.
		request := httptest.NewRequest(http.MethodPost, base+"/v1/pairing", nil)
		request.Header.Set("Authorization", "Bearer "+env.Config.APIToken)
		recorder := httptest.NewRecorder()
		service.ServeHTTP(recorder, request)
		var result struct {
			Token string `json:"pairing_token"`
		}
		if recorder.Code != http.StatusCreated || json.Unmarshal(recorder.Body.Bytes(), &result) != nil || result.Token == "" {
			http.Error(w, "pairing fixture unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"pairing_url": base + "/pair#token=" + url.QueryEscape(result.Token)})
	})
	mux.HandleFunc("GET /fixture/health", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("/", service)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	fmt.Printf("Synthetic iOS fixture ready at %s\n", strings.TrimRight(base, "/"))
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
		log.Print(err)
	}
	service.Wait()
}
