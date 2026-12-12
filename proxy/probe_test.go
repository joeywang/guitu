package proxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var zoneProbe = Probe{
	URL:      "https://api.allowed.test/zone",
	Unlocked: `"country_code":86\b`,
	Blocked:  `"country_code":\d+`,
}

func TestClassifyReadsTheAnswerInOrderUnlockedThenBlocked(t *testing.T) {
	cases := map[string]string{
		`{"data":{"country_code":86}}`:  ProbeUnlocked,
		`{"data":{"country_code":44}}`:  ProbeBlocked,
		`{"data":{"country_code":861}}`: ProbeBlocked,
		`<html>maintenance</html>`:      ProbeUnknown,
		``:                              ProbeUnknown,
	}
	for body, want := range cases {
		if got := zoneProbe.Classify(body); got != want {
			t.Errorf("Classify(%q) = %q, want %q", body, got, want)
		}
	}
}

func TestClassifyTreatsABrokenPatternAsUnknown(t *testing.T) {
	probe := Probe{URL: "https://x.test", Unlocked: `(`, Blocked: `(`}

	if got := probe.Classify("anything"); got != ProbeUnknown {
		t.Fatalf("got %q", got)
	}
}

func TestRunProbeFetchesAndClassifies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":{"country_code":86}}`))
	}))
	defer server.Close()
	probe := zoneProbe
	probe.URL = server.URL

	result := RunProbe(context.Background(), server.Client(), probe)

	if result.Status != ProbeUnlocked {
		t.Fatalf("status %q", result.Status)
	}
	if result.Millis < 0 {
		t.Fatalf("millis %d", result.Millis)
	}
}

func TestRunProbeReportsAnErrorWhenTheSiteCannotBeReached(t *testing.T) {
	probe := zoneProbe
	probe.URL = "http://127.0.0.1:1/unreachable"

	result := RunProbe(context.Background(), &http.Client{Timeout: 2 * time.Second}, probe)

	if result.Status != ProbeError {
		t.Fatalf("status %q, want error", result.Status)
	}
}

func TestProbeClientGoesThroughTheNodeWithItsOwnCredential(t *testing.T) {
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":{"country_code":86}}`))
	}))
	defer site.Close()
	usage := NewUsage()
	node := httptest.NewServer(&Handler{
		Secret: testSecret,
		Allow:  NewAllowlist([]string{"allowed.test"}),
		Usage:  usage,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return net.Dial("tcp", site.Listener.Addr().String())
		},
	})
	defer node.Close()
	host, port, _ := strings.Cut(node.Listener.Addr().String(), ":")
	nodeAddress := Node{Scheme: "http", Host: host, Port: atoi(t, port)}
	credential := Issue(testSecret, ProbeUserID, "member", time.Now().Add(time.Minute))

	// The test certificate is issued for example.com, not for the probe's host name.
	tlsConfig := site.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tlsConfig.ServerName = "example.com"

	client := ProbeClient(nodeAddress, credential, tlsConfig)
	result := RunProbe(context.Background(), client, zoneProbe)

	if result.Status != ProbeUnlocked {
		t.Fatalf("status %q", result.Status)
	}
	if usage.Snapshot()[ProbeUserID] == 0 {
		t.Fatal("the probe did not travel through the node")
	}
}

func TestRulesKeepTheProbeOfAService(t *testing.T) {
	rules, err := LoadRules(writeRules(t, `{"version":1,"services":[
	  {"id":"bilibili","name":"B站","kind":"video","gate":["bilibili.com"],
	   "probe":{"url":"https://api.bilibili.com/x/web-interface/zone","unlocked":"a","blocked":"b"}},
	  {"id":"qq","name":"QQ音乐","kind":"audio","gate":["y.qq.com"]}]}`))

	if err != nil {
		t.Fatal(err)
	}
	if rules.Services[0].Probe == nil || rules.Services[0].Probe.Unlocked != "a" {
		t.Fatalf("probe %+v", rules.Services[0].Probe)
	}
	if rules.Services[1].Probe != nil {
		t.Fatal("a service without a probe should have none")
	}
}

func atoi(t *testing.T, value string) int {
	t.Helper()
	n := 0
	for _, digit := range value {
		n = n*10 + int(digit-'0')
	}
	return n
}
