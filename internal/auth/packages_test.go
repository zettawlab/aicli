package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zettawlab/aicli/internal/config"
)

// apiClient is a logged-in client whose Console API is h.
func apiClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{
		cfg:  config.Config{APIBaseURL: srv.URL, ConsoleURL: "https://console.example"},
		http: srv.Client(),
		toks: &TokenSet{AccessToken: "tok", Expiry: time.Now().Add(time.Hour)},
	}
}

func TestSetAutoRenew(t *testing.T) {
	c := apiClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/subscriptions/s1" || string(body) != `{"auto_renew":false}` {
			t.Errorf("request = %s %s %s", r.Method, r.URL.Path, body)
		}
		_, _ = io.WriteString(w, `{"id":"s1","package_name":"Apex","auto_renew":false,"period_days":90,
			"renewal":{"price":57,"currency":"USD","shortfall":37,"outlook":"auto_renew_off"}}`)
	})
	sub, err := c.SetAutoRenew(context.Background(), "s1", false)
	if err != nil {
		t.Fatal(err)
	}
	if sub.AutoRenew || sub.EndsWhenUsedUp() || sub.Renews() || sub.Renewal.Shortfall != 37 {
		t.Errorf("subscription = %+v", sub)
	}
}

func TestSetAutoRenewUnsoldPackage(t *testing.T) {
	c := apiClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"code":"PACKAGE_UNAVAILABLE","message":"package is no longer sold"}}`)
	})
	_, err := c.SetAutoRenew(context.Background(), "s1", true)
	if err == nil || !strings.HasSuffix(err.Error(), "package is no longer sold") {
		t.Errorf("err = %v, want the API's message", err)
	}
}

func TestFetchPackages(t *testing.T) {
	c := apiClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/packages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"claude-lite","period_days":20,"allowance_count":5,"refill_hours":5},
			{"id":"codex-lite","period_days":20,"allowance_count":1,"refill_hours":null}]}`)
	})
	pkgs, err := c.FetchPackages(context.Background())
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("packages = %+v, err = %v", pkgs, err)
	}
	if p := pkgs[0]; p.Resets() != 4 || p.RefillHours == nil || *p.RefillHours != 5 {
		t.Errorf("split = %+v, want 4 resets, 5 hours apart", p.AllowanceSplit)
	}
	if p := pkgs[1]; p.Resets() != 0 || p.RefillHours != nil {
		t.Errorf("split = %+v, want no resets", p.AllowanceSplit)
	}
}

func TestFetchSubscriptionsEmpty(t *testing.T) {
	c := apiClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"data":[]}`) })
	if subs, err := c.FetchSubscriptions(context.Background()); err != nil || subs == nil || len(subs) != 0 {
		t.Errorf("subs = %v, err = %v", subs, err)
	}
}

func TestModelIsFree(t *testing.T) {
	for pricing, want := range map[string]bool{
		`{"input_price_per_1m_tokens":0,"output_price_per_1m_tokens":0}`:                                    true,
		`{"input_price_per_1m_tokens":0,"output_price_per_1m_tokens":null}`:                                 true,
		`{"input_price_per_1m_tokens":null,"output_price_per_1m_tokens":null}`:                              false,
		`{"input_price_per_1m_tokens":0,"output_price_per_1m_tokens":2}`:                                    false,
		`{"input_price_per_1m_tokens":0,"output_price_per_1m_tokens":0,"cache_read_price_per_1m_tokens":1}`: false,
	} {
		var m Model
		if err := json.Unmarshal([]byte(`{"id":"m","pricing":`+pricing+`}`), &m); err != nil {
			t.Fatal(err)
		}
		if got := m.IsFree(); got != want {
			t.Errorf("IsFree(%s) = %v, want %v", pricing, got, want)
		}
	}
}
