package proxy

import (
	"context"
	"sync"
)

// openTunnels lets a stopping node wait for its tunnels and cut the ones still open at its deadline.
type openTunnels struct {
	mu       sync.Mutex
	draining bool
	cut      bool
	open     map[*tunnel]struct{}
	running  sync.WaitGroup
}

type tunnel struct {
	owner      *openTunnels
	end        func()
	cancelDial context.CancelFunc
}

// dialContext is parent, ended also by a cut, so a stop never waits on a slow dial.
func (t *tunnel) dialContext(parent context.Context) context.Context {
	ctx, cancel := context.WithCancel(parent)
	t.owner.mu.Lock()
	t.cancelDial = cancel
	alreadyCut := t.owner.cut
	t.owner.mu.Unlock()
	if alreadyCut {
		cancel()
	}
	return ctx
}

func (o *openTunnels) admit() (*tunnel, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.draining {
		return nil, false
	}
	if o.open == nil {
		o.open = map[*tunnel]struct{}{}
	}
	t := &tunnel{owner: o}
	o.open[t] = struct{}{}
	o.running.Add(1)
	return t, true
}

// onCut sets how the tunnel is closed; a tunnel cut while it was still dialing closes at once.
func (t *tunnel) onCut(end func()) {
	t.owner.mu.Lock()
	t.end = end
	alreadyCut := t.owner.cut
	t.owner.mu.Unlock()
	if alreadyCut {
		end()
	}
}

func (t *tunnel) done() {
	t.owner.mu.Lock()
	delete(t.owner.open, t)
	cancelDial := t.cancelDial
	t.owner.mu.Unlock()
	if cancelDial != nil {
		cancelDial()
	}
	t.owner.running.Done()
}

func (o *openTunnels) startDraining() {
	o.mu.Lock()
	o.draining = true
	o.mu.Unlock()
}

func (o *openTunnels) cutAll() {
	o.mu.Lock()
	o.cut = true
	var ends []func()
	for t := range o.open {
		if t.cancelDial != nil {
			ends = append(ends, t.cancelDial)
		}
		if t.end != nil {
			ends = append(ends, t.end)
		}
	}
	o.mu.Unlock()
	for _, end := range ends {
		end()
	}
}

// Drain refuses new tunnels and waits for the open ones to end. When ctx ends first it cuts the
// rest, waits until their bytes are counted, and returns ctx's error.
func (h *Handler) Drain(ctx context.Context) error {
	h.tunnels.startDraining()
	ended := make(chan struct{})
	go func() {
		h.tunnels.running.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return nil
	case <-ctx.Done():
	}
	h.tunnels.cutAll()
	<-ended
	return ctx.Err()
}
