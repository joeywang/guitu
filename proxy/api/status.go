package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"guitu/proxy"
)

const (
	// StatusPending means the service has a probe that has not run yet.
	StatusPending = "pending"
	// StatusUntested means the service has no probe.
	StatusUntested = "untested"
)

// UptimeWindow is how far back the uptime figure looks.
const UptimeWindow = 7 * 24 * time.Hour

// NodeFailureWindow is how far back probes are read to decide whether a node can be reached.
const NodeFailureWindow = 15 * time.Minute

// ProbeRetention is how long a probe row is kept.
const ProbeRetention = 30 * 24 * time.Hour

type nodeStatus struct {
	Node      string `json:"node"`
	Status    string `json:"status"`
	Millis    int64  `json:"millis"`
	CheckedAt int64  `json:"checked_at"`
	// Uptime is the share of probes in the window that came back unlocked; nil when none ran.
	Uptime *float64 `json:"uptime_7d,omitempty"`
	Probes int64    `json:"probes_7d,omitempty"`
}

type serviceStatus struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Kind  string       `json:"kind"`
	Nodes []nodeStatus `json:"nodes"`
}

type probePair struct{ service, node string }
type uptimeSample struct {
	expires         time.Time
	unlocked, total int64
}

// StatusBoard reads and writes probe history in the store.
type StatusBoard struct {
	store       *Store
	mu          sync.Mutex
	uptime      map[probePair]uptimeSample
	countProbes func(string, string, string, time.Time) (int64, int64, error)
}

func NewStatusBoard(store *Store) *StatusBoard {
	return &StatusBoard{store: store, countProbes: store.ProbeCounts, uptime: make(map[probePair]uptimeSample)}
}

func (b *StatusBoard) record(serviceID, node string, record ProbeRecord) {
	if err := b.store.RecordProbe(serviceID, node, record); err != nil {
		log.Printf("probe result for %s through %s not stored: %v", serviceID, node, err)
		return
	}
	b.mu.Lock()
	delete(b.uptime, probePair{serviceID, node})
	b.mu.Unlock()
}

func (b *StatusBoard) prune(now time.Time) {
	if err := b.store.DeleteProbesBefore(now.Add(-ProbeRetention)); err != nil {
		log.Printf("old probe results not deleted: %v", err)
	}
}

// unreachable reports whether every probe through the node in the failure window failed to connect.
func (b *StatusBoard) unreachable(node string, now time.Time) bool {
	errors, total, err := b.store.NodeProbeCounts(node, proxy.ProbeError, now.Add(-NodeFailureWindow))
	return err == nil && total > 0 && errors == total
}

func (b *StatusBoard) latest(serviceID, node string, now time.Time) (nodeStatus, bool) {
	record, found, err := b.store.LatestProbe(serviceID, node)
	if err != nil || !found {
		return nodeStatus{}, false
	}
	status := nodeStatus{Status: record.Status, Millis: record.Millis, CheckedAt: record.CheckedAt.Unix()}
	unlocked, total, err := b.uptimeCounts(probePair{serviceID, node}, now)
	if err == nil && total > 0 {
		uptime := float64(unlocked) / float64(total)
		status.Uptime = &uptime
		status.Probes = total
	}
	return status, true
}

// Only the rolling aggregate may lag by 30 seconds. Successful board writes
// invalidate it immediately. Keys come only from configured service/node pairs.
func (b *StatusBoard) uptimeCounts(key probePair, now time.Time) (int64, int64, error) {
	// SQLite uses one connection; serialize misses here so waiting readers reuse the result.
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.uptime[key]; ok && now.Before(v.expires) {
		return v.unlocked, v.total, nil
	}
	unlocked, total, err := b.countProbes(key.service, key.node, proxy.ProbeUnlocked, now.Add(-UptimeWindow))
	if err == nil {
		b.uptime[key] = uptimeSample{expires: now.Add(30 * time.Second), unlocked: unlocked, total: total}
	}
	return unlocked, total, err
}

// Prober checks every service that has a probe through every node.
type Prober struct {
	Rules  proxy.Rules
	Nodes  []proxy.Node
	Secret []byte
	Board  *StatusBoard
	Now    func() time.Time
	// Fetch runs one probe through one node; nil means a real request.
	Fetch func(ctx context.Context, node proxy.Node, credential proxy.Credential, probe proxy.Probe) proxy.ProbeResult
}

func (p *Prober) RunOnce(ctx context.Context) {
	fetch := p.Fetch
	if fetch == nil {
		fetch = func(ctx context.Context, node proxy.Node, credential proxy.Credential, probe proxy.Probe) proxy.ProbeResult {
			return proxy.RunProbe(ctx, proxy.ProbeClient(node, credential, nil), probe)
		}
	}
	p.Board.prune(p.Now())
	p.Board.creditYesterday(p.Rules, p.Nodes, p.Now())
	for _, service := range p.Rules.Services {
		if service.Probe == nil {
			continue
		}
		for _, node := range p.Nodes {
			now := p.Now()
			credential := proxy.Issue(p.Secret, proxy.ProbeUserID, "member", now.Add(time.Minute))
			result := fetch(ctx, node, credential, *service.Probe)
			p.Board.record(service.ID, node.Host, ProbeRecord{Status: result.Status, Millis: result.Millis, CheckedAt: now})
		}
	}
}

// RunEvery probes now and then on every tick until the context ends.
func (p *Prober) RunEvery(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		p.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reachableNodes leaves out nodes the probes cannot reach, unless that would leave none.
func (s *Server) reachableNodes(now time.Time) []proxy.Node {
	if s.Board == nil {
		return s.Nodes
	}
	var reachable []proxy.Node
	for _, node := range s.Nodes {
		if !s.Board.unreachable(node.Host, now) {
			reachable = append(reachable, node)
		}
	}
	if len(reachable) == 0 {
		return s.Nodes
	}
	return reachable
}

// publicNodeName is what the public status calls a node, so that its address is never published.
func publicNodeName(position int) string {
	return fmt.Sprintf("线路 %d", position+1)
}

func (s *Server) status(w http.ResponseWriter) {
	services := make([]serviceStatus, 0, len(s.Rules.Services))
	for _, service := range s.Rules.Services {
		entry := serviceStatus{ID: service.ID, Name: service.Name, Kind: service.Kind}
		for position, node := range s.Nodes {
			status := nodeStatus{Status: StatusUntested}
			if service.Probe != nil {
				status.Status = StatusPending
				if s.Board != nil {
					if latest, found := s.Board.latest(service.ID, node.Host, s.Now()); found {
						status = latest
					}
				}
			}
			status.Node = publicNodeName(position)
			entry.Nodes = append(entry.Nodes, status)
		}
		services = append(services, entry)
	}
	credits := []outageCredit{}
	if s.Board != nil {
		credits = s.Board.credits()
	}
	reports, err := s.reportTotals()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": services, "credits": credits, "reports": reports})
}

func (s *Server) statusPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(statusPageHTML))
}

const statusPageHTML = `<!doctype html>
<html lang="zh-Hans">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>归途 Guitu 实时状态</title>
<style>
  :root { --bg: #f6f4ef; --surface: #fff; --ink: #1d2433; --muted: #667085; --line: #e4e0d6; --ok: #15803d; --bad: #b91c1c; }
  @media (prefers-color-scheme: dark) {
    :root { --bg: #14171f; --surface: #1e2330; --ink: #eef0f4; --muted: #9aa3b5; --line: #2e3545; --ok: #4ade80; --bad: #f87171; }
  }
  body { margin: 0; background: var(--bg); color: var(--ink); font: 15px/1.5 -apple-system, "PingFang SC", "Noto Sans SC", sans-serif; }
  main { max-width: 760px; margin: 0 auto; padding: 24px 16px; }
  h1 { font-size: 22px; margin: 0 0 4px; }
  h2 { font-size: 16px; margin: 24px 0 4px; }
  p { color: var(--muted); margin: 0 0 16px; }
  .wrap { overflow-x: auto; background: var(--surface); border: 1px solid var(--line); border-radius: 12px; }
  table { border-collapse: collapse; width: 100%; min-width: 420px; }
  th, td { text-align: left; padding: 10px 14px; border-bottom: 1px solid var(--line); }
  th { font-size: 12px; color: var(--muted); }
  tr:last-child td { border-bottom: 0; }
  .unlocked { color: var(--ok); font-weight: 600; } .blocked, .error { color: var(--bad); font-weight: 600; }
  .pending, .untested, .unknown { color: var(--muted); }
</style>
</head>
<body>
<main>
  <h1>实时状态</h1>
  <p id="note">每个服务通过每条线路的实测结果。不能用的时候，这里会直接显示。</p>
  <div class="wrap"><table>
    <thead><tr><th>服务</th><th>线路</th><th>状态</th><th>耗时</th><th>近 7 天可用率</th><th>检测时间</th></tr></thead>
    <tbody id="rows"><tr><td colspan="6">加载中…</td></tr></tbody>
  </table></div>
  <h2>故障补偿记录</h2>
  <p id="credits">加载中…</p>
  <h2>用户自测汇总（近 7 天）</h2>
  <p>用户自愿提交的检测结果，只以总数公开。这些数字来自用户自己的网络，我们无法逐条核实。</p>
  <div class="wrap"><table>
    <thead><tr><th>服务</th><th>不用线路（直连）</th><th>通过我们的线路</th></tr></thead>
    <tbody id="reports"><tr><td colspan="3">加载中…</td></tr></tbody>
  </table></div>
</main>
<script>
  var LABELS = { unlocked: "可用", blocked: "不可用（被识别为海外）", error: "线路连接失败", unknown: "结果无法判断", pending: "等待检测", untested: "暂无检测方法" };
  function cell(text, className) {
    var td = document.createElement("td");
    td.textContent = text;
    if (className) td.className = className;
    return td;
  }
  function load() {
    fetch("/v1/status").then(function (r) { return r.json(); }).then(function (data) {
      var rows = document.getElementById("rows");
      rows.replaceChildren();
      data.services.forEach(function (service) {
        service.nodes.forEach(function (node) {
          var tr = document.createElement("tr");
          tr.appendChild(cell(service.name));
          tr.appendChild(cell(node.node));
          tr.appendChild(cell(LABELS[node.status] || node.status, node.status));
          tr.appendChild(cell(node.checked_at ? node.millis + " ms" : "–"));
          tr.appendChild(cell(node.probes_7d ? (node.uptime_7d * 100).toFixed(1) + "%（" + node.probes_7d + " 次检测）" : "–"));
          tr.appendChild(cell(node.checked_at ? new Date(node.checked_at * 1000).toLocaleTimeString() : "–"));
          rows.appendChild(tr);
        });
      });
      var names = {};
      data.services.forEach(function (service) { names[service.id] = service.name; });
      document.getElementById("credits").textContent = data.credits.length === 0
        ? "近 30 天没有需要补偿的故障。"
        : data.credits.map(function (credit) {
            var down = credit.services.map(function (id) { return names[id] || id; }).join("、");
            return credit.day + "：" + down + " 不可用，当天的会员已自动延长 1 天";
          }).join("；");
      var reports = document.getElementById("reports");
      reports.replaceChildren();
      data.reports.forEach(function (report) {
        var tr = document.createElement("tr");
        tr.appendChild(cell(report.name));
        tr.appendChild(cell(report.direct ? report.direct + " 份，其中 " + report.direct_blocked + " 份被限制" : "还没有"));
        tr.appendChild(cell(report.via_node ? report.via_node + " 份，其中 " + report.via_node_unlocked + " 份已解锁" : "还没有"));
        reports.appendChild(tr);
      });
    }).catch(function () {
      document.getElementById("note").textContent = "状态暂时读取不到。";
    });
  }
  load();
  setInterval(load, 60000);
</script>
</body>
</html>`
