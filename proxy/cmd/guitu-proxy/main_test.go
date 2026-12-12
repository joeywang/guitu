package main

import (
	"testing"
	"time"
)

func TestAnExitReportNeedsTheChecksThatProduceIt(t *testing.T) {
	if err := checkExitReporting("https://api.example/v1/nodes/exits", 0); err == nil {
		t.Fatal("a report URL with checks switched off was accepted, so nothing would ever be reported")
	}
}

func TestExitReportingFlagsThatWork(t *testing.T) {
	cases := []struct {
		reportURL string
		every     time.Duration
	}{
		{"https://api.example/v1/nodes/exits", time.Minute},
		{"", time.Minute},
		{"", 0},
	}
	for _, c := range cases {
		if err := checkExitReporting(c.reportURL, c.every); err != nil {
			t.Errorf("checkExitReporting(%q, %v): %v", c.reportURL, c.every, err)
		}
	}
}
