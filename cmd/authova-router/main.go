// Command authova-router forwards local connections to an elected writer.
// It has observation privileges only and never issues promotion commands.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type credentials struct {
	User         string
	PasswordFile string
	ServerName   string
}

type config struct {
	Policy        policy
	Listen        string
	MetricsListen string
	Kind          string
	Group         string
	Observers     []string
	Targets       []string
	CAFile        string
	Monitor       credentials
	DataMonitor   credentials
	EpochFile     string
}

func (c config) validate() error {
	bad := errors.New("invalid router configuration")
	addr, err := netip.ParseAddrPort(c.Listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 || c.Group == "" || len(c.Observers) != 3 {
		return bad
	}
	if c.MetricsListen != "" {
		a, e := netip.ParseAddrPort(c.MetricsListen)
		if e != nil || !a.Addr().IsLoopback() || a.Port() == 0 || a == addr {
			return bad
		}
	}
	seen := map[netip.AddrPort]bool{}
	for _, list := range [][]string{c.Observers, c.Targets} {
		for _, s := range list {
			a, e := netip.ParseAddrPort(s)
			if e != nil || !a.Addr().IsPrivate() || a.Addr().Is4In6() || a.Addr().Zone() != "" || a.Port() == 0 || a.String() != s || seen[a] {
				return bad
			}
			seen[a] = true
		}
	}
	switch c.Kind {
	case "mysql":
		if len(c.Targets) != 0 || c.EpochFile != "" || c.DataMonitor != (credentials{}) {
			return bad
		}
	case "valkey":
		if len(c.Targets) < 2 || !filepath.IsAbs(c.EpochFile) {
			return bad
		}
	default:
		return bad
	}
	return c.Policy.validate()
}

func (c credentials) load(pool *x509.CertPool) (string, *tls.Config, error) {
	raw, err := os.ReadFile(c.PasswordFile)
	password := strings.TrimSuffix(string(raw), "\n")
	if err != nil || c.User == "" || c.ServerName == "" || password == "" || len(raw) > 4096 || strings.ContainsAny(password, "\r\n\x00") {
		return "", nil, errors.New("invalid probe credentials")
	}
	return password, &tls.Config{ServerName: c.ServerName, RootCAs: pool, MinVersion: tls.VersionTLS12}, nil
}

func run(ctx context.Context) error {
	if len(os.Args) != 2 {
		return errors.New("usage: authova-router CONFIG.json")
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		return err
	}
	defer f.Close()
	var c config
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid router JSON")
	}
	if err = c.validate(); err != nil {
		return err
	}
	pem, err := os.ReadFile(c.CAFile)
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return errors.New("invalid router CA")
	}
	probes, err := newProbes(c, pool)
	if err != nil {
		return err
	}
	defer probes.close()
	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	budgets := c.Policy.defaults()
	r := router{policy: budgets}
	r.stats.reason = "starting"
	failed := make(chan error, 2)
	if c.MetricsListen != "" {
		l, e := net.Listen("tcp", c.MetricsListen)
		if e != nil {
			return e
		}
		srv := &http.Server{Handler: r.status(), ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second}
		defer srv.Close()
		go func() { failed <- srv.Serve(l) }()
	}
	defer r.switchTo(destination{})
	go func() {
		r.serve(listener)
		if ctx.Err() == nil {
			failed <- errors.New("router listener stopped")
		}
	}()
	probeCtx, stopProbes := context.WithCancel(context.WithoutCancel(ctx))
	defer stopProbes()
	stopDrain := context.AfterFunc(ctx, func() { r.drain(listener); stopProbes() })
	defer stopDrain()
	ticker := time.NewTicker(time.Duration(budgets.ProbeIntervalMS) * time.Millisecond)
	defer ticker.Stop()
	for {
		round, cancel := context.WithTimeout(probeCtx, time.Duration(budgets.ProbeTimeoutMS)*time.Millisecond)
		start := time.Now()
		next, reason := probes.poll(round)
		r.mu.Lock()
		r.stats.rounds++
		r.stats.roundTime = time.Since(start)
		r.stats.probeClients = probes.created.Load()
		r.mu.Unlock()
		if round.Err() != nil {
			r.withdraw("timeout")
		} else if next.address == "" {
			r.withdraw(reason)
		} else {
			r.publish(round, next, c.EpochFile)
		}
		cancel()
		select {
		case <-probeCtx.Done():
			return nil
		case err := <-failed:
			return err
		case <-ticker.C:
		}
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}
