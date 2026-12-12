// guitu-proxy runs the node browsers connect to. Alone it dials destinations itself; given
// -exit it is an entry node and sends every tunnel to a guitu-exit node.
//
// Usage:
//
//	GUITU_SECRET=... guitu-proxy -listen :8080 -rules rules.json \
//	    -exit exit.example:8443 -tunnel-cert entry.pem -tunnel-key entry.key -tunnel-ca ca.pem
//	GUITU_SECRET=... guitu-proxy -listen :8080 -rules ../rules/rules.json
//	GUITU_SECRET=... GUITU_NODE_TOKEN=... guitu-proxy -listen :443 -rules rules.json \
//	    -cert cert.pem -key key.pem -report-url https://api.example/v1/nodes/usage
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"guitu/proxy"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	rulesPath := flag.String("rules", "rules.json", "path to the rules file")
	certPath := flag.String("cert", "", "TLS certificate; empty serves plain HTTP for local use")
	keyPath := flag.String("key", "", "TLS private key")
	maxTunnels := flag.Int("max-tunnels", 200, "open tunnels allowed on this node; 0 for no cap")
	maxPerUser := flag.Int("max-tunnels-per-user", 32, "open tunnels allowed per user; 0 for no cap")
	freeKbps := flag.Int64("free-rate-kbps", 4000, "speed limit for free accounts in kilobits per second; 0 for none")
	memberKbps := flag.Int64("member-rate-kbps", 8000, "speed limit for members in kilobits per second; 0 for none")
	maxIdle := flag.Duration("max-idle", 2*time.Minute, "close a tunnel that carries nothing for this long; 0 for never")
	expiryGrace := flag.Duration("expiry-grace", 5*time.Minute, "close a tunnel this long after its credential expires; 0 for never")
	reportURL := flag.String("report-url", "", "API endpoint for usage reports; empty logs usage instead")
	reportEvery := flag.Duration("report-every", time.Minute, "how often usage is reported")
	exitAddr := flag.String("exit", "", "host:port of one or more exit nodes, comma separated; set, this node is an entry node and sends every tunnel to the first exit it can reach")
	tunnelCert := flag.String("tunnel-cert", "", "this node's certificate for the tunnel to the exit")
	tunnelKey := flag.String("tunnel-key", "", "this node's private key for the tunnel to the exit")
	tunnelCA := flag.String("tunnel-ca", "", "authority that signs the exit node's certificate")
	exitCheckEvery := flag.Duration("exit-check-every", time.Minute, "how often an entry node checks every exit; 0 for never")
	exitReportURL := flag.String("exit-report-url", "", "API endpoint for what the checks find; empty only logs changes")
	name := flag.String("name", "entry", "name this node reports its exits under")
	drainTimeout := flag.Duration("drain-timeout", 30*time.Second, "on SIGTERM or interrupt, how long open tunnels get to end before they are cut")
	unsentUsage := flag.String("unsent-usage", "", "file that keeps usage the API never acknowledged across a restart; empty keeps none")
	flag.Parse()

	secret := os.Getenv("GUITU_SECRET")
	if secret == "" {
		log.Fatal("GUITU_SECRET is not set")
	}
	rules, err := proxy.LoadRules(*rulesPath)
	if err != nil {
		log.Fatalf("loading rules: %v", err)
	}

	usage := proxy.NewUsage()
	handler := &proxy.Handler{
		Secret:            []byte(secret),
		Allow:             proxy.NewAllowlist(rules.RoutedDomains()),
		Usage:             usage,
		MaxTunnels:        *maxTunnels,
		MaxTunnelsPerUser: *maxPerUser,
		MaxIdle:           *maxIdle,
		ExpiryGrace:       *expiryGrace,
		RateBytesPerSecond: map[string]int64{
			"free":   *freeKbps * 1000 / 8,
			"member": *memberKbps * 1000 / 8,
		},
	}
	if *exitAddr != "" {
		tunnelTLS, err := proxy.EntryClientTLS(*tunnelCert, *tunnelKey, *tunnelCA)
		if err != nil {
			log.Fatal(err)
		}
		exits, err := proxy.ParseExits(*exitAddr)
		if err != nil {
			log.Fatal(err)
		}
		pool := proxy.NewExitPool(exits, tunnelTLS)
		handler.Dial = pool.DialContext
		log.Printf("entry node: tunnels go to exits %s, first one first", strings.Join(exits, ","))
		if err := checkExitReporting(*exitReportURL, *exitCheckEvery); err != nil {
			log.Fatal(err)
		}
		var reporter *proxy.ExitReporter
		if *exitReportURL != "" {
			token := os.Getenv("GUITU_NODE_TOKEN")
			if token == "" {
				log.Fatal("GUITU_NODE_TOKEN is not set")
			}
			reporter = &proxy.ExitReporter{URL: *exitReportURL, Token: token, Node: *name}
		}
		if *exitCheckEvery > 0 {
			go watchExits(pool, reporter, *exitCheckEvery)
		}
	}
	flushUsage := logUsage(usage)
	keepUnsent := func() error { return nil }
	if *reportURL != "" {
		token := os.Getenv("GUITU_NODE_TOKEN")
		if token == "" {
			log.Fatal("GUITU_NODE_TOKEN is not set")
		}
		reporter := &proxy.Reporter{Usage: usage, URL: *reportURL, Token: token}
		flushUsage = reporter.Flush
		if *unsentUsage != "" {
			if err := reporter.Restore(*unsentUsage); err != nil {
				log.Printf("usage kept at the last stop not restored, left in %s: %v", *unsentUsage, err)
			}
			keepUnsent = func() error { return reporter.Keep(*unsentUsage) }
		}
	}
	reports := startUsageReports(flushUsage, *reportEvery)
	lastUsage := func(ctx context.Context) error {
		err := reports.last(ctx)
		if keepErr := keepUnsent(); keepErr != nil {
			log.Printf("unsent usage not kept for the next start: %v", keepErr)
		}
		return err
	}

	server := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       time.Minute,
		// CONNECT tunnels need connection hijacking, which HTTP/2 does not allow.
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
	}
	log.Printf("guitu-proxy listening on %s, rules v%d, %d domains",
		*listen, rules.Version, len(rules.RoutedDomains()))
	stopRequested, stopListening := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stopListening()
	served := make(chan error, 1)
	go func() {
		if *certPath != "" {
			served <- server.ListenAndServeTLS(*certPath, *keyPath)
			return
		}
		served <- server.ListenAndServe()
	}()
	select {
	case err := <-served:
		log.Fatal(err)
	case <-stopRequested.Done():
	}
	log.Printf("stopping: open tunnels get up to %s to end", *drainTimeout)
	stopGracefully(server, handler, *drainTimeout, lastUsage)
	log.Print("stopped")
}

// checkExitReporting refuses flags that ask for exit reports but switch off the checks that make them.
func checkExitReporting(reportURL string, every time.Duration) error {
	if reportURL != "" && every <= 0 {
		return errors.New("-exit-report-url needs -exit-check-every above 0; the checks are what get reported")
	}
	return nil
}

// watchExits checks every exit now and on every tick, logs an exit going down or coming back,
// and tells the API when a reporter is given.
func watchExits(pool *proxy.ExitPool, reporter *proxy.ExitReporter, every time.Duration) {
	wasReachable := map[string]bool{}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		health := pool.Check()
		for _, exit := range health {
			if before, known := wasReachable[exit.Exit]; !known || before != exit.Reachable {
				log.Printf("exit %s reachable=%t", exit.Exit, exit.Reachable)
			}
			wasReachable[exit.Exit] = exit.Reachable
		}
		if reporter != nil {
			if err := reporter.Send(context.Background(), health); err != nil {
				log.Printf("exit report failed: %v", err)
			}
		}
		<-ticker.C
	}
}

func logUsage(usage *proxy.Usage) func(context.Context) error {
	return func(context.Context) error {
		for userID, bytes := range usage.Drain() {
			log.Printf("usage user=%s bytes=%d", userID, bytes)
		}
		return nil
	}
}
