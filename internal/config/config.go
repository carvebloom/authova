// Package config validates deployment settings before opening runtime listeners.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/carvebloom/authova/internal/endpoint"
	"github.com/carvebloom/authova/internal/valkeyconfig"
)

type Config struct {
	TraceEndpoint         string
	TraceSampleRatio      float64
	WorkerMetricsListen   string
	Mode                  string
	Listen                string
	BaseURL               string
	ConsoleOrigin         string
	Dialect               string
	DSN                   string
	MigrationDSN          string
	Valkey                valkeyconfig.Config
	SMTPAddress           string
	SMTPUsername          string
	SMTPPassword          string
	SMTPFrom              string
	SMSURL                string
	SMSToken              string
	EncryptionKeyringFile string
	MasterKey             []byte
	Connections           int
	KDFConcurrency        int
	HTTPConcurrency       int
	ReportBatchRows       int
	ReportWorkers         int
	ReportPollMS          int
	Development           bool
}

func env(key, fallback string) string {
	if v := os.Getenv("AUTHOVA_" + key); v != "" {
		return v
	}
	return fallback
}
func Load() (Config, error) {
	c := Config{
		TraceEndpoint: env("TRACE_OTLP_ENDPOINT", ""), TraceSampleRatio: .01, WorkerMetricsListen: env("WORKER_METRICS_LISTEN", ""),
		EncryptionKeyringFile: env("ENCRYPTION_KEYRING_FILE", ""),
		Mode:                  env("MODE", "production"),
		Listen:                env("LISTEN", ":8080"),
		BaseURL:               strings.TrimRight(env("BASE_URL", ""), "/"),
		ConsoleOrigin:         env("CONSOLE_URL", "http://127.0.0.1:18090"),
		Dialect:               env("DATABASE_DRIVER", "mysql"),
		DSN:                   env("DATABASE_URL", ""),
		MigrationDSN:          env("MIGRATION_DATABASE_URL", ""),
		SMTPAddress:           env("SMTP_ADDRESS", ""),
		SMTPUsername:          env("SMTP_USERNAME", ""),
		SMTPPassword:          env("SMTP_PASSWORD", ""),
		SMTPFrom:              env("SMTP_FROM", "authova@example.invalid"),
		SMSURL:                env("SMS_URL", ""),
		SMSToken:              env("SMS_TOKEN", ""),
		Connections:           64,
		KDFConcurrency:        4,
		HTTPConcurrency:       1024,
	}
	if raw := env("TRACE_SAMPLE_RATIO", ""); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			return c, errors.New("TRACE_SAMPLE_RATIO must be between 0 and 1")
		}
		c.TraceSampleRatio = v
	}
	c.Development = c.Mode == "development"
	if c.Mode != "development" && c.Mode != "production" {
		return c, errors.New("AUTHOVA_MODE must be production or development")
	}
	var e error
	c.Valkey, e = valkeyconfig.FromEnv(c.Development)
	if e != nil {
		return c, e
	}
	if err := c.validateEndpoints(); err != nil {
		return c, err
	}

	if c.Dialect != "mysql" {
		return c, errors.New("AUTHOVA_DATABASE_DRIVER must be mysql")
	}
	if c.Dialect == "mysql" && (strings.HasPrefix(c.DSN, "postgres://") || strings.HasPrefix(c.DSN, "postgresql://")) {
		return c, errors.New("expected MySQL DSN")
	}
	if c.DSN == "" {
		return c, errors.New("AUTHOVA_DATABASE_URL required")
	}
	if file := env("MASTER_KEY_FILE", ""); file != "" {
		c.MasterKey, e = os.ReadFile(file)
	} else {
		c.MasterKey, e = base64.StdEncoding.DecodeString(env("MASTER_KEY", ""))
	}
	if e != nil || len(c.MasterKey) != 32 {
		return c, errors.New("32-byte master key required; use AUTHOVA_MASTER_KEY_FILE")
	}
	for key, target := range map[string]*int{"DB_CONNECTIONS": &c.Connections, "KDF_CONCURRENCY": &c.KDFConcurrency} {
		if raw := env(key, ""); raw != "" {
			v, e := strconv.Atoi(raw)
			if e != nil || v < 1 || v > 512 {
				return c, fmt.Errorf("invalid AUTHOVA_%s", key)
			}
			*target = v
		}
	}
	if raw := env("KDF_WORKSPACE_MIB", ""); raw != "" {
		mib, err := strconv.Atoi(raw)
		if err != nil || mib < 64 {
			return c, errors.New("AUTHOVA_KDF_WORKSPACE_MIB must allow at least one 64 MiB workspace")
		}
		c.KDFConcurrency = min(c.KDFConcurrency, runtime.GOMAXPROCS(0), mib/64)
	}
	if raw := env("HTTP_CONCURRENCY", ""); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 4096 {
			return c, errors.New("invalid AUTHOVA_HTTP_CONCURRENCY")
		}
		c.HTTPConcurrency = v
	}
	e = c.loadReportBudget()
	return c, e
}

// Capacity knobs may only narrow the tested worker envelope.
func (c *Config) loadReportBudget() error {
	for _, setting := range []struct {
		key                 string
		target              *int
		fallback, low, high int
	}{
		{"REPORT_BATCH_ROWS", &c.ReportBatchRows, 5000, 100, 5000},
		{"REPORT_WORKERS", &c.ReportWorkers, 2, 1, 2},
		{"REPORT_POLL_MS", &c.ReportPollMS, 250, 250, 3000},
	} {
		v, err := strconv.Atoi(env(setting.key, strconv.Itoa(setting.fallback)))
		if err != nil || v < setting.low || v > setting.high {
			return fmt.Errorf("invalid AUTHOVA_%s: expected %d..%d", setting.key, setting.low, setting.high)
		}
		*setting.target = v
	}
	return nil
}

func (c Config) validateEndpoints() error {
	if !endpoint.ValidOrigin(c.BaseURL, c.Development) {
		return errors.New("AUTHOVA_BASE_URL must be a canonical HTTPS origin (HTTP allowed in development)")
	}
	if !endpoint.ValidOrigin(c.ConsoleOrigin, c.Development) {
		return errors.New("AUTHOVA_CONSOLE_URL must be a canonical HTTPS origin (HTTP allowed in development)")
	}
	if c.SMSURL == "" {
		if c.SMSToken != "" {
			return errors.New("AUTHOVA_SMS_TOKEN requires AUTHOVA_SMS_URL")
		}
		return nil
	}
	sms, ok := endpoint.Parse(c.SMSURL)
	if !ok || c.SMSToken == "" || (sms.Scheme != "https" && !(c.Development && (sms.Hostname() == "127.0.0.1" || sms.Hostname() == "localhost"))) {
		return errors.New("AUTHOVA_SMS_URL requires HTTPS (loopback HTTP in development) and AUTHOVA_SMS_TOKEN")
	}
	return nil
}
