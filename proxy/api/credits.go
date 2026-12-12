package api

import (
	"log"
	"time"

	"guitu/proxy"
)

const (
	// MinProbesToJudgeADay is how many probes of one service through one node a day needs before it is judged.
	MinProbesToJudgeADay = 12
	// OutageBelowShare is the share of unlocked probes under which a service counts as down for the day.
	OutageBelowShare = 0.9
	// CreditPerOutageDay is what a member gets back for a day a service was down.
	CreditPerOutageDay = 24 * time.Hour
)

type outageCredit struct {
	Day      string   `json:"day"`
	Services []string `json:"services"`
}

// servicesDownOn lists the services whose best node stayed under the outage share between the two times.
func (b *StatusBoard) servicesDownOn(rules proxy.Rules, nodes []proxy.Node, from, to time.Time) []string {
	var down []string
	for _, service := range rules.Services {
		if service.Probe == nil {
			continue
		}
		best := -1.0
		for _, node := range nodes {
			unlocked, total, err := b.store.ProbeCountsBetween(service.ID, node.Host, proxy.ProbeUnlocked, from, to)
			if err != nil || total < MinProbesToJudgeADay {
				continue
			}
			best = max(best, float64(unlocked)/float64(total))
		}
		if best >= 0 && best < OutageBelowShare {
			down = append(down, service.ID)
		}
	}
	return down
}

// creditYesterday judges the last complete UTC day and credits members when a service was down in it.
func (b *StatusBoard) creditYesterday(rules proxy.Rules, nodes []proxy.Node, now time.Time) {
	today := now.UTC().Truncate(24 * time.Hour)
	yesterday := today.Add(-24 * time.Hour)
	down := b.servicesDownOn(rules, nodes, yesterday, today)
	if len(down) == 0 {
		return
	}
	if err := b.store.CreditOutageDay(day(yesterday), down, yesterday, now); err != nil {
		log.Printf("outage credit for %s not applied: %v", day(yesterday), err)
	}
}

func (b *StatusBoard) credits() []outageCredit {
	credits, err := b.store.OutageCredits(30)
	if err != nil || credits == nil {
		return []outageCredit{}
	}
	return credits
}
