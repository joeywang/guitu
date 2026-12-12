// guitu-exit runs the far end of the tunnel between nodes. It serves entry nodes, never browsers.
//
// Usage:
//
//	guitu-exit -listen :8443 -rules rules.json -cert exit.pem -key exit.key -ca ca.pem
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"guitu/proxy"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8443", "address to listen on")
	rulesPath := flag.String("rules", "rules.json", "path to the rules file")
	certPath := flag.String("cert", "", "this node's tunnel certificate")
	keyPath := flag.String("key", "", "this node's tunnel private key")
	caPath := flag.String("ca", "", "authority that signs entry node certificates")
	drainTimeout := flag.Duration("drain-timeout", 30*time.Second, "on SIGTERM or interrupt, how long open streams get to end before they are cut")
	flag.Parse()

	if *certPath == "" || *keyPath == "" || *caPath == "" {
		log.Fatal("-cert, -key and -ca are required: an exit node never serves without them")
	}
	tlsConfig, err := proxy.ExitServerTLS(*certPath, *keyPath, *caPath)
	if err != nil {
		log.Fatal(err)
	}
	rules, err := proxy.LoadRules(*rulesPath)
	if err != nil {
		log.Fatalf("loading rules: %v", err)
	}

	server := &http.Server{
		Addr:              *listen,
		Handler:           &proxy.ExitHandler{Allow: proxy.NewAllowlist(rules.RoutedDomains())},
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("guitu-exit listening on %s, rules v%d, %d domains",
		*listen, rules.Version, len(rules.RoutedDomains()))
	stopRequested, stopListening := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stopListening()
	served := make(chan error, 1)
	go func() { served <- server.ListenAndServeTLS("", "") }()
	select {
	case err := <-served:
		log.Fatal(err)
	case <-stopRequested.Done():
	}
	log.Printf("stopping: open streams get up to %s to end", *drainTimeout)
	if err := proxy.StopServer(server, *drainTimeout); err != nil {
		log.Printf("streams still open after %s were cut", *drainTimeout)
	}
	log.Print("stopped")
}
