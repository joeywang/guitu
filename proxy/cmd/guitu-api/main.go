// guitu-api runs the control plane: sign in, accounts, node credentials and usage.
//
// Usage:
//
//	GUITU_SECRET=... GUITU_NODE_TOKEN=... guitu-api -db guitu.db -rules rules/rules.json
//	guitu-api -db guitu.db grant someone@example.com 30
//
// Sign in codes are mailed through Resend when RESEND_API_KEY is set, and printed to the log otherwise.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"guitu/proxy"
	"guitu/proxy/api"
)

type logMailer struct{}

func (logMailer) SendCode(to, code string) error {
	log.Printf("sign in code for %s: %s", to, code)
	return nil
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8787", "address to listen on")
	dbPath := flag.String("db", "guitu.db", "path to the SQLite database")
	rulesPath := flag.String("rules", "rules.json", "path to the rules file")
	nodeList := flag.String("nodes", "http://127.0.0.1:8080", "comma separated addresses clients use to reach the nodes")
	freeDailyMB := flag.Int64("free-daily-mb", 2048, "daily allowance of a free account in megabytes")
	probeEvery := flag.Duration("probe-every", 5*time.Minute, "how often each service is probed through each node; 0 to disable")
	fakePayments := flag.Bool("fake-payments", false, "serve a stand in pay page that takes no money, for testing")
	publicURL := flag.String("public-url", "http://127.0.0.1:8787", "address a browser uses to reach this API")
	fakeAds := flag.Bool("fake-ads", false, "serve a stand in ad page that shows no real ad, for testing")
	referralActivationMB := flag.Int64("referral-activation-mb", 20, "megabytes an invited account must use before the invite is rewarded")
	mailFrom := flag.String("mail-from", "", "sender of sign in codes, needed with RESEND_API_KEY")
	flag.Parse()

	store, err := api.OpenStore(*dbPath)
	if err != nil {
		log.Fatalf("opening database: %v", err)
	}
	defer store.Close()

	if flag.Arg(0) == "grant" {
		grant(store, flag.Arg(1), flag.Arg(2))
		return
	}

	secret, nodeToken := os.Getenv("GUITU_SECRET"), os.Getenv("GUITU_NODE_TOKEN")
	if secret == "" || nodeToken == "" {
		log.Fatal("GUITU_SECRET and GUITU_NODE_TOKEN must be set")
	}
	rules, err := proxy.LoadRules(*rulesPath)
	if err != nil {
		log.Fatalf("loading rules: %v", err)
	}

	nodes, err := proxy.ParseNodes(*nodeList)
	if err != nil {
		log.Fatalf("-nodes: %v", err)
	}
	var mailer api.Mailer = logMailer{}
	if key := os.Getenv("RESEND_API_KEY"); key != "" {
		if *mailFrom == "" {
			log.Fatal("-mail-from must be set when RESEND_API_KEY is")
		}
		mailer = api.ResendMailer{APIKey: key, From: *mailFrom}
	}
	board := api.NewStatusBoard(store)
	server := &api.Server{
		Store:          store,
		Secret:         []byte(secret),
		NodeToken:      nodeToken,
		Rules:          rules,
		Nodes:          nodes,
		Mailer:         mailer,
		Now:            time.Now,
		FreeDailyBytes: *freeDailyMB << 20,
		Board:          board,

		ReferralActivationBytes: *referralActivationMB << 20,
		PublicURL:               *publicURL,
	}
	if *fakeAds {
		server.Ads = &api.FakeAdProvider{Secret: []byte(secret + ":fake-ads"), BaseURL: *publicURL}
		log.Print("ads: stand in provider, no real ad is shown")
	}
	if *fakePayments {
		server.Payments = &api.FakeProvider{Secret: []byte(secret + ":fake-payments"), BaseURL: *publicURL}
		log.Print("payments: stand in provider, no money is taken")
	}
	if *probeEvery > 0 {
		prober := &api.Prober{Rules: rules, Nodes: nodes, Secret: []byte(secret), Board: board, Now: time.Now}
		go prober.RunEvery(context.Background(), *probeEvery)
	}
	log.Printf("guitu-api listening on %s", *listen)
	httpServer := &http.Server{Addr: *listen, Handler: server, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(httpServer.ListenAndServe())
}

func grant(store *api.Store, email, daysArg string) {
	days, err := strconv.Atoi(daysArg)
	if email == "" || err != nil || days <= 0 {
		log.Fatal("usage: guitu-api -db <path> grant <email> <days>")
	}
	until := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if err := store.GrantMembership(email, until); err != nil {
		log.Fatalf("grant failed: %v (the user must have signed in once)", err)
	}
	fmt.Printf("%s is a member until %s\n", email, until.Format("2006-01-02"))
}
