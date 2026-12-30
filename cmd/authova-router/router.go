package main

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type destination struct{ address, generation string }
type router struct {
	policy    policy
	draining  bool
	mu        sync.Mutex
	stats     metrics
	current   destination
	active    map[net.Conn]net.Conn
	expiry    *time.Timer
	sequence  uint64
	lastEpoch string
}

// publish invalidates open streams before exposing a new session generation.
// The Console mounts the directory read-only, not an inode pinned by a file bind.
func (r *router) publish(ctx context.Context, next destination, file string) bool {
	if next.address != "" && file != "" {
		r.mu.Lock()
		if next != r.current {
			r.replace(destination{})
		}
		r.mu.Unlock()
		// A slow disk must not block expiry of the last confirmed route.
		if !r.writeEpoch(file, next.generation) {
			r.withdraw("epoch_unavailable")
			return false
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil {
		r.stats.reason = "timeout"
		r.replace(destination{})
		return false
	}
	r.replace(next)
	return true
}

// The first 16 hex digits encode the Sentinel configuration epoch in big
// endian order. Persist the high-water mark across router restarts.
// Only the serial probe loop owns lastEpoch.
func (r *router) writeEpoch(file, next string) bool {
	if len(next) != 80 {
		return false
	}
	previous, err := os.ReadFile(file)
	if err != nil && (!errors.Is(err, os.ErrNotExist) || r.lastEpoch != "") {
		return false
	}
	if err == nil {
		if _, e := hex.DecodeString(string(previous)); len(previous) != 80 || e != nil {
			return false
		}
		if r.lastEpoch != "" && r.lastEpoch != string(previous) {
			return false
		}
		r.lastEpoch = string(previous)
		if next == r.lastEpoch {
			return true
		}
		if next[:16] <= r.lastEpoch[:16] {
			return false
		}
	}
	dir := filepath.Dir(file)
	f, err := os.CreateTemp(dir, ".epoch-*")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(next)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || os.Rename(f.Name(), file) != nil {
		return false
	}
	d, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	if d.Sync() != nil {
		return false
	}
	r.lastEpoch = next
	return true
}

func (r *router) withdraw(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.reason = reason
	r.replace(destination{})
}
func (r *router) switchTo(next destination) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.replace(next)
}
func (r *router) replace(next destination) {
	r.sequence++
	if r.expiry != nil {
		r.expiry.Stop()
	}
	r.stats.transition(next, time.Now())
	if r.current != next {
		for conn, upstream := range r.active {
			if upstream != nil {
				upstream.Close()
			}
			delete(r.active, conn)
			conn.Close()
		}
		r.current = next
		log.Printf("writer available=%t reason=%s", next.address != "", r.stats.reason)
	}
	if next.address != "" {
		seq := r.sequence
		r.expiry = time.AfterFunc(time.Duration(r.policy.defaults().LeaseMS)*time.Millisecond, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if seq == r.sequence {
				r.stats.reason = "expired"
				r.replace(destination{})
			}
		})
	}
}

func (r *router) serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		if r.draining {
			r.mu.Unlock()
			c.Close()
			continue
		}
		if r.current.address == "" || len(r.active) >= r.policy.defaults().MaxConnections {
			if r.current.address == "" {
				r.stats.rejected++
			} else {
				r.stats.saturated++
			}
			r.mu.Unlock()
			c.Close()
			continue
		}
		if r.active == nil {
			r.active = make(map[net.Conn]net.Conn)
		}
		r.active[c] = nil
		addr := r.current.address
		r.mu.Unlock()
		go r.forward(c, addr)
	}
}
func (r *router) forward(c net.Conn, addr string) {
	defer func() {
		c.Close()
		r.mu.Lock()
		delete(r.active, c)
		r.mu.Unlock()
	}()
	upstream, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		r.mu.Lock()
		r.stats.dialFailures++
		r.mu.Unlock()
		return
	}
	defer upstream.Close()
	r.mu.Lock()
	_, valid := r.active[c]
	if valid {
		r.active[c] = upstream
	}
	r.mu.Unlock()
	if !valid {
		return
	}
	// No protocol parsing, request buffering or replay across elections.
	done := make(chan struct{})
	go func() {
		io.Copy(upstream, c)
		upstream.Close()
		close(done)
	}()
	io.Copy(c, upstream)
	c.Close()
	<-done
}
