package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/valkey-io/valkey-go"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	sdk "github.com/carvebloom/authova/console/internal/coreapi"
	"github.com/carvebloom/authova/console/internal/diagnostic"
	"github.com/carvebloom/authova/console/internal/valkeyconfig"
	"github.com/carvebloom/authova/internal/endpoint"
)

type session struct {
	Refresh, AppKey, ClientID string
	TokenExpires              time.Time
	Token, CSRF               string
	Operator                  sdk.Operator
	Expires                   time.Time
	RefreshPending            bool `json:"refresh_pending,omitempty"`
}

var errSessionMissing = errors.New("authentication required")

type bff struct {
	staticFS    fs.FS
	epochFile   string
	maxInflight int64
	inflight    atomic.Int64
	api         *sdk.Client
	cache       valkey.Client
	key         []byte
	origin      string
	development bool
}

func response(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(sdk.Problem{Type: "urn:authova:problem:" + code, Status: status, Title: http.StatusText(status), Code: code, RequestID: w.Header().Get("X-Request-ID")})
}
func main() {
	defer func() {
		if v := recover(); v != nil {
			diagnostic.Panic(context.Background(), "console", v)
			os.Exit(1)
		}
	}()
	slog.SetDefault(slog.New(diagnostic.Handler{Next: slog.NewJSONHandler(os.Stderr, nil)}))
	if e := run(); e != nil {
		diagnostic.Log(context.Background(), "console", "startup", e)
		os.Exit(1)
	}
}
func run() error {
	origin := os.Getenv("AUTHOVA_CONSOLE_URL")
	dev := os.Getenv("AUTHOVA_MODE") == "development"
	if !endpoint.ValidOrigin(origin, dev) {
		return errors.New("canonical console HTTPS origin required")
	}
	key, e := os.ReadFile(os.Getenv("AUTHOVA_CONSOLE_KEY_FILE"))
	if e != nil || len(key) != 32 {
		return errors.New("console session key file must contain 32 bytes")
	}
	api, e := sdk.New(os.Getenv("AUTHOVA_BASE_URL"))
	if e != nil {
		return e
	}
	if !endpoint.ValidOrigin(api.BaseURL, dev) {
		return errors.New("canonical core origin required")
	}
	vc, e := valkeyconfig.FromEnv(dev)
	if e != nil {
		return e
	}
	options, e := vc.Options()
	if e != nil {
		return e
	}
	cache, e := valkey.NewClient(options)
	if e != nil {
		return diagnostic.Wrap(e, "console", "connect")
	}
	defer cache.Close()
	assets := os.Getenv("AUTHOVA_CONSOLE_ASSETS")
	if assets == "" {
		assets = "console/web/dist"
	}
	if _, e = os.Stat(filepath.Join(assets, "index.html")); e != nil {
		return diagnostic.Wrap(e, "console", "startup")
	}
	assetRoot, e := os.OpenRoot(assets)
	if e != nil {
		return diagnostic.Wrap(e, "console", "startup")
	}
	defer assetRoot.Close()
	listen := os.Getenv("AUTHOVA_CONSOLE_LISTEN")
	if listen == "" {
		listen = ":8090"
	}
	handler := &bff{epochFile: os.Getenv("AUTHOVA_VALKEY_EPOCH_FILE"), api: api, cache: cache, key: key, origin: origin, staticFS: assetRoot.FS(), development: dev}
	server := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	slog.Info("console listening", "address", listen)
	return serveHTTP(ctx, server, handler)
}

func decodeJSON(r *http.Request, target any) error {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		return errors.New("JSON content type required")
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("one JSON value required")
	}
	return nil
}
