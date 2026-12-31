package main

import (
	"errors"
	"net"
	"time"
)

// Zero values preserve the original probe and admission budgets.
type policy struct {
	MaxConnections  int
	ProbeIntervalMS int
	ProbeTimeoutMS  int
	LeaseMS         int
	DrainMS         int
}

func (p policy) defaults() policy {
	if p.MaxConnections == 0 {
		p.MaxConnections = 512
	}
	if p.ProbeIntervalMS == 0 {
		p.ProbeIntervalMS = 1000
	}
	if p.ProbeTimeoutMS == 0 {
		p.ProbeTimeoutMS = 850
	}
	if p.LeaseMS == 0 {
		p.LeaseMS = 2500
	}
	if p.DrainMS == 0 {
		p.DrainMS = 15000
	}
	return p
}

// Leave time for quorum evaluation even when one TCP dial is blackholed.
func (p policy) mysqlDialBudget() time.Duration {
	return min(500*time.Millisecond, time.Duration(p.defaults().ProbeTimeoutMS)*time.Millisecond*2/3)
}

func (p policy) validate() error {
	p = p.defaults()
	// Never allow a stale writer for longer than the original safety bound.
	if p.MaxConnections < 1 || p.MaxConnections > 4096 || p.ProbeIntervalMS < 250 || p.ProbeIntervalMS > 2000 ||
		p.ProbeTimeoutMS < 100 || p.ProbeTimeoutMS >= p.ProbeIntervalMS ||
		p.LeaseMS <= p.ProbeIntervalMS+p.ProbeTimeoutMS || p.LeaseMS > 2500 ||
		p.DrainMS < 100 || p.DrainMS > 30000 {
		return errors.New("invalid router budgets")
	}
	return nil
}

// Close admission first. The normal probe loop continues during graceful
// shutdown, so a lost quorum or expired lease still fences every stream.
func (r *router) drain(l net.Listener) {
	r.mu.Lock()
	r.draining = true
	r.mu.Unlock()
	l.Close()
	timer := time.NewTimer(time.Duration(r.policy.defaults().DrainMS) * time.Millisecond)
	defer timer.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, n, _ := r.snapshot(); n == 0 {
			return
		}
		select {
		case <-timer.C:
			r.withdraw("drain_timeout")
			return
		case <-tick.C:
		}
	}
}
