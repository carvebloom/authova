package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// Exercise actual loopback streams across repeated generation changes. Each
// client must lose its stream; old data must never reach the next generation.
func TestRepeatedRouteChanges(t *testing.T) {
	listen := func() net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	upstream, front := listen(), listen()
	var r router
	var wg sync.WaitGroup
	wg.Go(func() { r.serve(front) })
	wg.Go(func() {
		for {
			c, err := upstream.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				io.Copy(c, c)
			})
		}
	})
	defer func() {
		front.Close()
		r.switchTo(destination{})
		upstream.Close()
		wg.Wait()
	}()
	const rounds = 64
	for i := range rounds {
		msg := fmt.Sprintf("frame-%03d", i)
		r.switchTo(destination{upstream.Addr().String(), msg})
		c, err := net.DialTimeout("tcp", front.Addr().String(), 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err = io.WriteString(c, msg); err != nil {
			c.Close()
			t.Fatal(err)
		}
		buf := make([]byte, len(msg))
		if _, err = io.ReadFull(c, buf); err != nil || string(buf) != msg {
			c.Close()
			t.Fatalf("round %d unexpected echo: %v", i, err)
		}
		r.withdraw("insufficient_votes")
		_, err = c.Read(buf)
		c.Close()
		if err != io.EOF {
			t.Fatalf("round %d: stream not cleanly closed: %v", i, err)
		}
	}
	m, n, ok := r.snapshot()
	if m.changes != rounds-1 || n != 0 || ok {
		t.Fatal("unaccounted writer change or active connection")
	}
}

func TestDrainFencesAndTimeout(t *testing.T) {
	for _, mode := range []string{"normal", "quorum", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			r := router{policy: policy{DrainMS: 500}}
			r.switchTo(destination{"test", "1"})
			defer r.switchTo(destination{})
			r.active = map[net.Conn]net.Conn{a: nil}
			done := make(chan struct{})
			go func() { r.drain(l); close(done) }()
			deadline := time.Now().Add(time.Second)
			for {
				if _, _, up := r.snapshot(); !up {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("still admitting")
				}
				time.Sleep(time.Millisecond)
			}
			b.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			if _, err = b.Read(make([]byte, 1)); !os.IsTimeout(err) {
				t.Fatal("closed before drain")
			}
			switch mode {
			case "normal":
				a.Close()
				r.mu.Lock()
				delete(r.active, a)
				r.mu.Unlock()
			case "quorum":
				r.withdraw("insufficient_votes")
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("did not drain")
			}
			b.SetReadDeadline(time.Now().Add(time.Second))
			if _, err = b.Read(make([]byte, 1)); err != io.EOF {
				t.Fatal("leaked stream")
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if (r.stats.reason == "drain_timeout") != (mode == "timeout") {
				t.Fatal("incorrect drain outcome")
			}
		})
	}
}

func TestPolicyBounds(t *testing.T) {
	for _, p := range []policy{{MaxConnections: -1}, {MaxConnections: 4097}, {ProbeIntervalMS: 850}, {ProbeTimeoutMS: 1001}, {LeaseMS: 1850}, {LeaseMS: 2501}, {DrainMS: 30001}} {
		if p.validate() == nil {
			t.Fatalf("accepted %v", p)
		}
	}
	if (policy{}).validate() != nil || (policy{MaxConnections: 80, ProbeIntervalMS: 600, ProbeTimeoutMS: 400, LeaseMS: 1200}).validate() != nil {
		t.Fatal("valid policy refused")
	}
}

func TestMySQLDialReservesRoundTime(t *testing.T) {
	for _, tc := range []struct{ timeout, want int }{{0, 500}, {330, 220}, {100, 66}, {1800, 500}} {
		got := policy{ProbeTimeoutMS: tc.timeout}.mysqlDialBudget()
		if got.Milliseconds() != int64(tc.want) {
			t.Errorf("timeout %d: dial %v", tc.timeout, got)
		}
	}
}
