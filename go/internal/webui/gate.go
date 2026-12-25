package webui

import (
	"context"
	"sync"
)

// gate lets the image and the chat runner work side by side, until mlx-serve
// has no room for both models: the refused job then waits to be alone, and
// nothing new starts before it has had its turn.
type gate struct {
	mu      sync.Mutex
	shared  int           // jobs running side by side
	alone   bool          // one job has the Mac for itself
	waiting int           // jobs waiting for that
	changed chan struct{} // closed at every change
}

func newGate() *gate { return &gate{changed: make(chan struct{})} }

// wait calls try, with the lock held, now and after every change until it
// succeeds or ctx ends.
func (g *gate) wait(ctx context.Context, try func() bool) error {
	for {
		g.mu.Lock()
		if try() {
			g.mu.Unlock()
			return nil
		}
		ch := g.changed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

// update makes a change and wakes the waiting ones.
func (g *gate) update(change func()) {
	g.mu.Lock()
	change()
	close(g.changed)
	g.changed = make(chan struct{})
	g.mu.Unlock()
}

// pass is one runner's place in the gate. Only that runner uses it.
type pass struct {
	g             *gate
	shared, alone bool
}

// enter waits for a place beside the other runner's job.
func (p *pass) enter(ctx context.Context) error {
	return p.g.wait(ctx, func() bool {
		if p.g.alone || p.g.waiting > 0 {
			return false
		}
		p.g.shared++
		p.shared = true
		return true
	})
}

// enterAlone gives up that place and waits until no other job runs.
func (p *pass) enterAlone(ctx context.Context) error {
	p.leave()
	p.g.update(func() { p.g.waiting++ })
	err := p.g.wait(ctx, func() bool {
		if p.g.alone || p.g.shared > 0 {
			return false
		}
		p.g.alone, p.alone = true, true
		return true
	})
	p.g.update(func() { p.g.waiting-- })
	return err
}

// beside tells whether the other runner has a job running too.
func (p *pass) beside() bool {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	return p.g.shared > 1
}

// leave gives back whatever the pass holds.
func (p *pass) leave() {
	if !p.shared && !p.alone {
		return
	}
	p.g.update(func() {
		if p.shared {
			p.g.shared--
		}
		if p.alone {
			p.g.alone = false
		}
	})
	p.shared, p.alone = false, false
}
