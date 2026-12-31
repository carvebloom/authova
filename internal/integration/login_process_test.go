package integration

import (
	"encoding/json"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var processCore = flag.String("login-process-core", "", "owned Core executable, with separate TLS edge and two processes")

// The issuer belongs to the TLS frontend. The seed fixture is never a backend.
type processEdge struct {
	next     atomic.Uint64
	selected atomic.Int32 // 0 distributes, 1 or 2 directs lifecycle probes
	nodes    [2]atomic.Pointer[httputil.ReverseProxy]
	hits     [2]atomic.Int64
}

func (e *processEdge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i := int(e.selected.Load()) - 1
	if i < 0 {
		i = int(e.next.Add(1) % 2)
	}
	if strings.HasSuffix(r.URL.Path, "/password") {
		e.hits[i].Add(1)
	}
	e.nodes[i].Load().ServeHTTP(w, r)
}

type coreChild struct {
	cmd  *exec.Cmd
	done chan error
	addr string
}

func (c *coreChild) stop(t *testing.T, crash bool) {
	t.Helper()
	if c.done == nil {
		return
	}
	signal := syscall.SIGTERM
	if crash {
		signal = syscall.SIGKILL
	}
	if err := c.cmd.Process.Signal(signal); err != nil {
		t.Error("Core already gone")
	}
	select {
	case err := <-c.done:
		if crash {
			status, ok := c.cmd.ProcessState.Sys().(syscall.WaitStatus)
			if !ok || status.Signal() != syscall.SIGKILL {
				t.Error("unexpected crash result")
			}
		} else if err != nil {
			t.Error("Core drain failed")
		}
	case <-time.After(25 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.done
		t.Error("Core shutdown timed out")
	}
	c.done = nil
}

func (e *processEdge) launch(t *testing.T, f *fixture, i int) *coreChild {
	t.Helper()
	cache := os.Getenv("AUTHOVA_TEST_VALKEY_ADDRESS")
	host, _, err := net.SplitHostPort(cache)
	if err != nil || host != "127.0.0.1" {
		t.Fatal("isolated loopback Valkey required")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(*processCore, "serve")
	cmd.Env = []string{"GOMAXPROCS=4", "AUTHOVA_MODE=development", "AUTHOVA_LISTEN=" + addr,
		"AUTHOVA_BASE_URL=" + f.server.URL, "AUTHOVA_CONSOLE_URL=http://127.0.0.1:18090",
		"AUTHOVA_DATABASE_URL=" + os.Getenv("AUTHOVA_TEST_MYSQL_DSN"), "AUTHOVA_DB_CONNECTIONS=32",
		"AUTHOVA_KDF_CONCURRENCY=" + strconv.Itoa(*loginSlots), "AUTHOVA_VALKEY_ADDRESS=" + cache, "AUTHOVA_VALKEY_PASSWORD=" + os.Getenv("AUTHOVA_TEST_VALKEY_PASSWORD"),
		"AUTHOVA_MASTER_KEY_FILE=" + os.Getenv("AUTHOVA_MASTER_KEY_FILE")}
	if err := cmd.Start(); err != nil {
		t.Fatal("start Core")
	}
	c := &coreChild{cmd: cmd, done: make(chan error, 1), addr: addr}
	done := c.done
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { c.stop(t, false) })
	client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			c.done = nil
			t.Fatal("Core exited before readiness")
		default:
		}
		resp, err := client.Get("http://" + addr + "/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})
				tr := &http.Transport{MaxIdleConnsPerHost: 128}
				proxy.Transport = tr
				t.Cleanup(tr.CloseIdleConnections)
				e.nodes[i].Store(proxy)
				return c
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatal("Core readiness timed out")
	return nil
}

func (e *processEdge) lifecycle(t *testing.T, f *fixture, a, b *coreChild) {
	var grants string
	for i, c := range []*coreChild{a, b} {
		if e.hits[i].Load() == 0 {
			t.Fatal("missing process traffic")
		}
		resp, err := (&http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}).Get("http://" + c.addr + "/metrics")
		if err != nil {
			t.Fatal("metrics unavailable")
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), "authova_kdf_work_seconds_count") {
			t.Fatal("missing live process metrics")
		}
		grants += string(body)
		if !strings.Contains(string(body), "authova_token_grant_seconds_count{grant=") {
			t.Fatal("missing grant metrics")
		}
	}
	for _, grant := range []string{"authorization_code", "refresh_token"} {
		if !strings.Contains(grants, `authova_token_grant_seconds_count{grant="`+grant+`",status_class="2xx"}`) {
			t.Fatal("expected both successful grant types")
		}
	}
	e.selected.Store(1)
	code, verifier := f.code()
	e.selected.Store(2)
	status, issued := f.exchange(code, verifier)
	if status != 200 || issued.Refresh == "" {
		t.Fatal("cross-process code exchange failed")
	}
	endpoint := f.app1.Issuer + "/oauth/"
	e.selected.Store(1)
	b.stop(t, true)
	checkReplicaActive(t, f, endpoint, issued.Access, true)
	e.launch(t, f, 1)
	e.selected.Store(2)
	a.stop(t, false)
	checkReplicaActive(t, f, endpoint, issued.Access, true)
	e.launch(t, f, 0)
	e.selected.Store(1)
	logout, csrf := teamPage(t, f, f.app1.Issuer+"/ui/logout", 200)
	if status, _ = f.post(logout, url.Values{"_csrf": {csrf}, "scope": {"all"}}, false); status != 200 {
		t.Fatalf("logout %d", status)
	}
	e.selected.Store(2)
	checkReplicaActive(t, f, endpoint, issued.Access, false)
	status, issued = f.exchange(f.code())
	if status != 200 || issued.Refresh == "" {
		t.Fatal("login after logout failed")
	}
	e.selected.Store(1)
	checkReplicaActive(t, f, endpoint, issued.Access, true)
	status, _ = f.managementJSON("POST", "/users/"+f.user1.ID+"/disable", map[string]any{"reason": "cluster test"})
	if status != 200 {
		t.Fatalf("disable status %d", status)
	}
	e.selected.Store(2)
	checkReplicaActive(t, f, endpoint, issued.Access, false)
	status, body := f.post(f.app1.Issuer+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {issued.Refresh}}, true)
	var failure struct {
		Code string `json:"error"`
	}
	if status != 400 || json.Unmarshal(body, &failure) != nil || failure.Code != "invalid_grant" {
		t.Fatalf("revoked refresh status %d", status)
	}
	t.Logf("processCluster TLS twoCores password=%d,%d crash drain restart logout ban PASS", e.hits[0].Load(), e.hits[1].Load())
}
