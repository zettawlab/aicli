package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zettawlab/aicli/internal/config"
)

func newRefreshClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{
		cfg: config.Config{
			ClientID:        "cli",
			Audience:        "https://api.example",
			CredentialsPath: filepath.Join(t.TempDir(), "credentials.json"),
		},
		http: srv.Client(),
		disc: discovery{TokenEndpoint: srv.URL},
	}
}

func TestAccessTokenRefreshesExpired(t *testing.T) {
	var calls atomic.Int32
	c := newRefreshClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "rt-old" ||
			r.Form.Get("resource") != "https://api.example" {
			t.Errorf("unexpected form %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-new","refresh_token":"rt-new","expires_in":3600}`))
	})
	dk := &DeviceKey{ID: "k1"}
	c.toks = &TokenSet{AccessToken: "at-old", RefreshToken: "rt-old", IDToken: "id",
		Expiry: time.Now().Add(-time.Minute), DeviceKey: dk}

	got, err := c.AccessToken(context.Background())
	if err != nil || got != "at-new" {
		t.Fatalf("AccessToken = %q, %v", got, err)
	}
	toks := c.Tokens()
	if toks.RefreshToken != "rt-new" || toks.IDToken != "id" || toks.DeviceKey != dk || toks.Expired() {
		t.Fatalf("tokens not merged: %+v", toks)
	}
	// persisted: a fresh client loading the file sees the new token
	c2 := &Client{cfg: c.cfg}
	if err := c2.Load(); err != nil || c2.Tokens().AccessToken != "at-new" {
		t.Fatalf("not persisted: %v", err)
	}
	// valid token: no further grant
	if _, err := c.AccessToken(context.Background()); err != nil || calls.Load() != 1 {
		t.Fatalf("unexpected refresh: calls=%d err=%v", calls.Load(), err)
	}
}

func TestRefreshRejectedIsSessionExpired(t *testing.T) {
	c := newRefreshClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"grant expired"}`))
	})
	c.toks = &TokenSet{AccessToken: "at", RefreshToken: "rt", Expiry: time.Now().Add(-time.Minute)}
	if _, err := c.AccessToken(context.Background()); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("err = %v, want ErrSessionExpired", err)
	}
}

func TestRefreshNetworkErrorKeepsTokens(t *testing.T) {
	c := newRefreshClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	c.toks = &TokenSet{AccessToken: "at", RefreshToken: "rt", Expiry: time.Now().Add(-time.Minute)}
	_, err := c.AccessToken(context.Background())
	if err == nil || errors.Is(err, ErrSessionExpired) {
		t.Fatalf("err = %v, want transient error", err)
	}
	if c.Tokens().RefreshToken != "rt" {
		t.Fatal("tokens dropped on transient error")
	}
}

func TestNoRefreshTokenIsSessionExpired(t *testing.T) {
	c := newRefreshClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("token endpoint called without refresh token")
	})
	c.toks = &TokenSet{AccessToken: "at", Expiry: time.Now().Add(-time.Minute)}
	if _, err := c.AccessToken(context.Background()); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("err = %v, want ErrSessionExpired", err)
	}
}
