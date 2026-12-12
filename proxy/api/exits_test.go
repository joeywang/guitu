package api

import (
	"net/http"
	"testing"
	"time"
)

func reportFrom(node string) map[string]any {
	return map[string]any{
		"node": node,
		"exits": []map[string]any{
			{"exit": "cn1:8443", "reachable": false, "in_use": false},
			{"exit": "cn2:8443", "reachable": true, "in_use": true},
		},
	}
}

func TestAnEntryReportsItsExitsAndAnOperatorReadsThem(t *testing.T) {
	w := newWorld(t)

	posted, _ := w.call("POST", "/v1/nodes/exits", testNodeToken, reportFrom("uk1"))
	read, body := w.call("GET", "/v1/nodes/exits", testNodeToken, nil)

	if posted.Code != http.StatusNoContent || read.Code != http.StatusOK {
		t.Fatalf("post %d, get %d", posted.Code, read.Code)
	}
	nodes, _ := body["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("body %v", body)
	}
	node, _ := nodes[0].(map[string]any)
	exits, _ := node["exits"].([]any)
	if node["node"] != "uk1" || node["stale"] != false || len(exits) != 2 {
		t.Fatalf("node %v", node)
	}
	second, _ := exits[1].(map[string]any)
	if second["exit"] != "cn2:8443" || second["reachable"] != true || second["in_use"] != true {
		t.Fatalf("second exit %v", second)
	}
}

func TestALaterReportFromTheSameEntryReplacesTheEarlierOne(t *testing.T) {
	w := newWorld(t)
	w.call("POST", "/v1/nodes/exits", testNodeToken, reportFrom("uk1"))
	w.call("POST", "/v1/nodes/exits", testNodeToken, map[string]any{
		"node": "uk1", "exits": []map[string]any{{"exit": "cn1:8443", "reachable": true, "in_use": true}},
	})

	_, body := w.call("GET", "/v1/nodes/exits", testNodeToken, nil)

	nodes, _ := body["nodes"].([]any)
	node, _ := nodes[0].(map[string]any)
	if exits, _ := node["exits"].([]any); len(nodes) != 1 || len(exits) != 1 {
		t.Fatalf("body %v", body)
	}
}

func TestExitReportsNeedTheNodeToken(t *testing.T) {
	w := newWorld(t)

	posted, _ := w.call("POST", "/v1/nodes/exits", "wrong", reportFrom("uk1"))
	read, _ := w.call("GET", "/v1/nodes/exits", "", nil)

	if posted.Code != http.StatusUnauthorized || read.Code != http.StatusUnauthorized {
		t.Fatalf("post %d, get %d, want 401 for both", posted.Code, read.Code)
	}
	if _, body := w.call("GET", "/v1/nodes/exits", testNodeToken, nil); len(body["nodes"].([]any)) != 0 {
		t.Fatalf("a report without the token was kept: %v", body)
	}
}

func TestAnExitReportWithoutANodeNameIsRefused(t *testing.T) {
	w := newWorld(t)

	posted, _ := w.call("POST", "/v1/nodes/exits", testNodeToken, reportFrom(""))

	if posted.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", posted.Code)
	}
}

func TestAnEntryThatStoppedReportingIsMarkedStale(t *testing.T) {
	w := newWorld(t)
	w.call("POST", "/v1/nodes/exits", testNodeToken, reportFrom("uk1"))
	w.clock = w.clock.Add(ExitReportFreshFor + time.Second)

	_, body := w.call("GET", "/v1/nodes/exits", testNodeToken, nil)

	node, _ := body["nodes"].([]any)[0].(map[string]any)
	if node["stale"] != true {
		t.Fatalf("node %v, want stale", node)
	}
}
