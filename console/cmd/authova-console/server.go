package main

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/carvebloom/authova/internal/runtimehttp"
)

func serveHTTP(ctx context.Context, server *http.Server, b *bff) error {
	return runtimehttp.ServeReady(ctx, server, b.ready)
}

func (b *bff) ready(ctx context.Context) error {
	if _, err := b.sessionDomain(); err != nil {
		return err
	}
	if err := b.cache.Do(ctx, b.cache.B().Ping().Build()).Error(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.api.BaseURL+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := b.api.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("core unavailable")
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return err
}
