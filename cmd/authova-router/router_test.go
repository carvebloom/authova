package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterConsensus(t *testing.T) {
	c := config{Kind: "mysql", Observers: []string{"a", "b", "c"}}
	votes := [3]vote{{"node1", "node1", "v1", true}, {"node2", "node1", "v1", false}, {}}
	if c.choose(votes).address != "a" {
		t.Fatal("missing elected writer")
	}
	for label, change := range map[string]func(*[3]vote){
		"writable secondary": func(v *[3]vote) { v[1].writable = true },
		"minority":           func(v *[3]vote) { v[1] = vote{} },
		"duplicate":          func(v *[3]vote) { v[1] = v[0] },
		"fenced":             func(v *[3]vote) { v[0].writable = false },
		"mixed views":        func(v *[3]vote) { v[1].generation = "v2" },
		"split vote":         func(v *[3]vote) { v[1].leader = "node2" },
		"unobserved writer":  func(v *[3]vote) { v[0].observer = "other" },
	} {
		test := votes
		change(&test)
		if c.choose(test).address != "" {
			t.Error(label)
		}
	}
	c.Kind = "valkey"
	votes[0].generation = "1"
	votes[1].generation = "1"
	if c.choose(votes).address != "" {
		t.Fatal("routed outside targets")
	}
	c.Targets = []string{"node1", "node2"}
	if c.choose(votes).address != "node1" {
		t.Fatal("allowed target rejected")
	}
	votes[0].generation = "v2"
	if c.choose(votes).address != "" {
		t.Fatal("stale epoch accepted")
	}
}

func TestSwitchFencesStreams(t *testing.T) {
	var r router
	file := filepath.Join(t.TempDir(), "epoch")
	defer r.switchTo(destination{})
	if !r.publish(t.Context(), destination{"first", strings.Repeat("1", 80)}, file) {
		t.Fatal("publish")
	}
	a, err := os.ReadFile(file)
	if err != nil || len(a) != 80 {
		t.Fatal("missing epoch")
	}
	conn, peer := net.Pipe()
	defer peer.Close()
	r.mu.Lock()
	r.active = map[net.Conn]net.Conn{conn: nil}
	r.mu.Unlock()
	if !r.publish(t.Context(), destination{"second", strings.Repeat("2", 80)}, file) {
		t.Fatal("publish next")
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
		t.Fatal("old stream not fenced")
	}
	b, err := os.ReadFile(file)
	if err != nil || string(a) == string(b) {
		t.Fatal("generation unchanged")
	}
	var restarted router
	defer restarted.switchTo(destination{})
	if restarted.publish(t.Context(), destination{"first", string(a)}, file) || restarted.publish(t.Context(), destination{"first", string(b[:16]) + string(a[16:])}, file) {
		t.Fatal("accepted older or conflicting generation")
	}
	if r.publish(t.Context(), destination{"first", strings.Repeat("3", 80)}, file+"/invalid") {
		t.Fatal("could not publish epoch")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current.address != "" {
		t.Fatal("failed publication must stop traffic")
	}
}

func TestRouterEndpoints(t *testing.T) {
	c := config{Kind: "mysql", Group: "g", Listen: "127.0.0.1:3306", Observers: []string{"10.0.0.1:3306", "10.0.0.2:3306", "10.0.0.3:3306"}}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	c.Listen = "0.0.0.0:3306"
	if c.validate() == nil {
		t.Fatal("public listener")
	}
	c.Listen = "127.0.0.1:3306"
	c.Observers[2] = c.Observers[1]
	if c.validate() == nil {
		t.Fatal("duplicate endpoint")
	}
}

func TestExpiredObservationCannotReopenRoute(t *testing.T) {
	var r router
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r.publish(ctx, destination{"stale", "1"}, "") {
		t.Fatal("expired observation accepted")
	}
}
