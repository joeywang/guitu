package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"guitu/proxy"
)

const lastUsageTimeout = 10 * time.Second

func stopGracefully(server *http.Server, handler *proxy.Handler, wait time.Duration, sendLastUsage func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("stopping the listener: %v", err)
	}
	if err := handler.Drain(ctx); errors.Is(err, context.DeadlineExceeded) {
		log.Printf("tunnels still open after %s were cut", wait)
	}
	reportCtx, cancelReport := context.WithTimeout(context.Background(), lastUsageTimeout)
	defer cancelReport()
	if err := sendLastUsage(reportCtx); err != nil {
		log.Printf("last usage report failed: %v", err)
	}
}

// usageReports flushes usage on every tick and once more at the stop; Reporter has no lock, so
// the two never run at once.
type usageReports struct {
	flush   func(context.Context) error
	cancel  context.CancelFunc
	stopped chan struct{}
}

func startUsageReports(flush func(context.Context) error, every time.Duration) *usageReports {
	ctx, cancel := context.WithCancel(context.Background())
	reports := &usageReports{flush: flush, cancel: cancel, stopped: make(chan struct{})}
	go func() {
		defer close(reports.stopped)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := flush(ctx); err != nil {
					log.Printf("usage report failed, will retry: %v", err)
				}
			}
		}
	}()
	return reports
}

func (r *usageReports) last(ctx context.Context) error {
	r.cancel()
	<-r.stopped
	return r.flush(ctx)
}
