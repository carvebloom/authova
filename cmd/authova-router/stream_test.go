package main

import (
	"fmt"
	"io"
	"net"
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
