// hostedfixture exposes a test-only HTTPS edge for the real relay Worker and
// disposable broker. Its throwaway CA is trusted only in a dedicated simulator.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/croutoncreations/redline/internal/mobiledemo"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:17447", "loopback HTTPS edge")
	upstream := flag.String("relay-upstream", "http://127.0.0.1:18788", "local wrangler relay")
	certDir := flag.String("certificate-dir", "", "output directory for the public test CA")
	seedFile := flag.String("signing-seed-file", "", "test-only relay issuer seed")
	flag.Parse()
	host, port, err := net.SplitHostPort(*listen)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		log.Fatal("loopback listener required")
	}
	parsed, err := url.Parse(*upstream)
	if err != nil || parsed.Scheme != "http" || net.ParseIP(parsed.Hostname()) == nil || !net.ParseIP(parsed.Hostname()).IsLoopback() {
		log.Fatal("local relay required")
	}
	if *certDir == "" {
		log.Fatal("certificate output directory required")
	}
	certificate, ca := makeCertificate()
	if err := os.WriteFile(filepath.Join(*certDir, "test-ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca}), 0600); err != nil {
		log.Fatal(err)
	}
	root, err := os.MkdirTemp("", "redline-hosted-fixture-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(root)
	pool := x509.NewCertPool()
	cert, _ := x509.ParseCertificate(ca)
	pool.AddCert(cert)
	publicHost := "redline.localhost:" + port
	config := mobiledemo.Config{StateRoot: root, PublicHost: publicHost, RelayURL: "https://" + publicHost + "/relay",
		Lifetime: 5 * time.Minute, MaxSessions: 8, CreationsPerWindow: 100,
		HTTPClient: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}}
	config.SignHost, err = mobiledemo.LoadHostSigner(*seedFile)
	if err != nil {
		log.Fatal(err)
	}
	broker, err := mobiledemo.New(config)
	if err != nil {
		log.Fatal(err)
	}
	defer broker.Close()
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "local test relay unavailable", 503)
	}
	mux := http.NewServeMux()
	mux.Handle("/relay/", http.StripPrefix("/relay", proxy))
	mux.Handle("/", broker)
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{Handler: mux, TLSConfig: &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	fmt.Println("Hosted test edge ready at https://" + publicHost + mobiledemo.SessionPath)
	if err := server.Serve(tls.NewListener(listener, server.TLSConfig)); err != nil && err != http.ErrServerClosed {
		log.Print("test edge stopped")
	}
}

func makeCertificate() (tls.Certificate, []byte) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Redline disposable simulator test CA"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	ca, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	leafTemplate := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "redline.localhost"},
		DNSNames: []string{"redline.localhost", "localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(12 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leaf, err := x509.CreateCertificate(rand.Reader, leafTemplate, caTemplate, &leafKey.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		log.Fatal(err)
	}
	certificate, err := tls.X509KeyPair(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}))
	if err != nil {
		log.Fatal(err)
	}
	return certificate, ca
}
