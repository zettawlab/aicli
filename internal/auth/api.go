// api.go fetches account data from the Console API: usage windows, credit
// balance, and models.
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// PlanReference identifies the subscription plan in usage snapshots.
type PlanReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// UsageWindow is the live status of one usage window: rolling (4–5h,
// activity-anchored), weekly (Mon 00:00 UTC), or monthly (billing period).
// UsedPct (0–100) is always set. Limit, Currency, Used and Remaining are
// present only for pay-as-you-go (credit) users, whose single monthly window
// is their self-set cap; subscribers see the percentage only.
type UsageWindow struct {
	Kind      string    `json:"kind"`
	UsedPct   float64   `json:"used_pct"`
	Limit     *float64  `json:"limit"`
	Currency  string    `json:"currency"`
	Used      *float64  `json:"used"`
	Remaining *float64  `json:"remaining"`
	StartsAt  time.Time `json:"starts_at,omitzero"`
	ResetsAt  time.Time `json:"resets_at,omitzero"`
}

// Concurrency is in-flight request usage; Limit nil = platform default.
type Concurrency struct {
	Current int  `json:"current"`
	Limit   *int `json:"limit"`
}

// UsageLimits are the caller's effective entitlement limits. AllowedModels
// nil means every active catalog model.
type UsageLimits struct {
	ConcurrentRequests *int     `json:"concurrent_requests"`
	AllowedModels      []string `json:"allowed_models"`
}

// Usage is the GET /v1/usage snapshot: the subscription plan (nil for
// pay-as-you-go credit users), its usage windows (subscribers get exactly
// rolling, weekly, monthly in that order; credit users get none, or one
// monthly window when they set a self-limit), and entitlement limits.
type Usage struct {
	Plan        *PlanReference `json:"plan"`
	Windows     []UsageWindow  `json:"usage_windows"`
	Concurrency *Concurrency   `json:"concurrency"`
	Limits      *UsageLimits   `json:"limits"`
	AsOf        time.Time      `json:"as_of,omitzero"`
}

// Window returns the usage window of the given kind ("rolling", "weekly",
// "monthly"), or nil when absent.
func (u *Usage) Window(kind string) *UsageWindow {
	for i := range u.Windows {
		if u.Windows[i].Kind == kind {
			return &u.Windows[i]
		}
	}
	return nil
}

// Credit is the credit state from GET /v1/credit: one-time grants minus
// credit-tagged spend, the optional self-set monthly spend limit, and the
// spillover opt-in (plan windows exhausted → spend from balance instead of
// being refused).
type Credit struct {
	Balance      float64  `json:"balance"`
	Currency     string   `json:"currency"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	ExtraUsage   bool     `json:"extra_usage"`
}

// FetchUsage returns the current usage snapshot for the logged-in user.
func (c *Client) FetchUsage(ctx context.Context) (*Usage, error) {
	var usage Usage
	if err := c.getJSON(ctx, "/v1/usage", &usage); err != nil {
		return nil, fmt.Errorf("auth: usage: %w", err)
	}
	return &usage, nil
}

// FetchCredit returns the credit balance and credit settings.
func (c *Client) FetchCredit(ctx context.Context) (*Credit, error) {
	var credit Credit
	if err := c.getJSON(ctx, "/v1/credit", &credit); err != nil {
		return nil, fmt.Errorf("auth: credit: %w", err)
	}
	return &credit, nil
}

// CreditUpdate is the PATCH /v1/credit body. Zero values leave a field
// unchanged; ClearLimit sends an explicit null, removing the limit.
type CreditUpdate struct {
	MonthlyLimit *float64
	ClearLimit   bool
	ExtraUsage   *bool
}

// UpdateCreditSettings patches the self-set monthly spend limit and/or the
// spillover opt-in. The server requires at least one field.
func (c *Client) UpdateCreditSettings(ctx context.Context, in CreditUpdate) (*Credit, error) {
	if in.MonthlyLimit == nil && !in.ClearLimit && in.ExtraUsage == nil {
		return nil, fmt.Errorf("auth: credit settings: nothing to update")
	}
	// RawMessage so "leave unchanged" omits the key while ClearLimit sends
	// an explicit null (the spec treats null as clear)
	body := struct {
		MonthlyLimit json.RawMessage `json:"monthly_limit,omitempty"`
		ExtraUsage   *bool           `json:"extra_usage,omitempty"`
	}{ExtraUsage: in.ExtraUsage}
	if in.MonthlyLimit != nil {
		b, err := json.Marshal(*in.MonthlyLimit)
		if err != nil {
			return nil, err
		}
		body.MonthlyLimit = b
	} else if in.ClearLimit {
		body.MonthlyLimit = json.RawMessage("null")
	}
	resp, err := c.sendJSON(ctx, http.MethodPatch, "/v1/credit", body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auth: credit settings: %s", statusErr(resp))
	}
	var out Credit
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UsageBucket is one calendar-aligned slice of the usage time series.
// InputTokens includes cache reads and writes.
type UsageBucket struct {
	From            time.Time `json:"from"`
	To              time.Time `json:"to"`
	Requests        int64     `json:"total_requests"`
	InputTokens     int64     `json:"total_input_tokens"`
	CacheReadTokens int64     `json:"total_cache_read_tokens"`
	OutputTokens    int64     `json:"total_output_tokens"`
}

// Tokens is input plus output tokens.
func (b UsageBucket) Tokens() int64 { return b.InputTokens + b.OutputTokens }

// UsageHistory is the GET /v1/usage/history time series: one bucket per
// interval over the period, oldest first, and their sum in Totals.
type UsageHistory struct {
	Interval string        `json:"interval"`
	Timezone string        `json:"timezone"`
	Totals   UsageBucket   `json:"totals"`
	Data     []UsageBucket `json:"data"`
}

// FetchUsageHistory returns daily usage for the last 30 days, bucketed by
// local calendar day in tz (an IANA name; "" means the server default, UTC).
func (c *Client) FetchUsageHistory(ctx context.Context, tz string) (*UsageHistory, error) {
	q := url.Values{"range": {"30d"}, "interval": {"day"}}
	if tz != "" {
		q.Set("tz", tz)
	}
	var h UsageHistory
	if err := c.getJSON(ctx, "/v1/usage/history?"+q.Encode(), &h); err != nil {
		return nil, fmt.Errorf("auth: usage history: %w", err)
	}
	return &h, nil
}

// Model is a model offered through zettaw with its pricing. ID is the
// identifier passed as `model` in proxy requests; Name is for display.
// Nullable numeric fields decode as 0 when null.
type Model struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Capabilities    []string `json:"capabilities"`
	ContextWindow   int      `json:"context_window"`
	MaxOutputTokens int      `json:"max_output_tokens"`
	Pricing         struct {
		InputPrice      float64 `json:"input_price_per_1m_tokens"`
		OutputPrice     float64 `json:"output_price_per_1m_tokens"`
		CacheReadPrice  float64 `json:"cache_read_price_per_1m_tokens"`
		CacheWritePrice float64 `json:"cache_write_price_per_1m_tokens"`
		Currency        string  `json:"currency"`
		BillingUnit     string  `json:"billing_unit"`
	} `json:"pricing"`
}

// FetchModels returns the model catalog with prices via the console API
// (public endpoint: no auth token needed).
func (c *Client) FetchModels(ctx context.Context) ([]Model, error) {
	var body struct {
		Data       []Model    `json:"data"`
		Pagination Pagination `json:"pagination"`
	}
	if err := c.getJSON(ctx, "/v1/models?size=100", &body); err != nil {
		return nil, fmt.Errorf("auth: models: %w", err)
	}
	return body.Data, nil
}

// sendJSON sends an authenticated Console API request with an optional JSON
// body (nil body omits Content-Type); callers own the response body.
func (c *Client) sendJSON(ctx context.Context, method, path string, body any) (*http.Response, error) {
	access, err := c.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	base := c.cfg.APIBaseURL
	c.mu.Unlock()

	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

// getJSON performs an authenticated GET against the Console API and decodes
// the response into out.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	resp, err := c.sendJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", statusErr(resp))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// statusErr turns a non-success response into "status: body", reading up to
// 512 bytes for the error message.
func statusErr(resp *http.Response) string {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Sprintf("%s: %s", resp.Status, string(body))
}

// ProxyStatus is the availability of the AI proxy endpoint.
type ProxyStatus struct {
	URL     string
	Up      bool
	Latency time.Duration
}

// ProxyURL is the configured AI proxy base URL.
func (c *Client) ProxyURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.ProxyURL
}

// CheckProxy probes the proxy's public liveness endpoint (GET /v1/health)
// and reports reachability and round-trip latency. No auth needed.
func (c *Client) CheckProxy(ctx context.Context) ProxyStatus {
	c.mu.Lock()
	url := c.cfg.ProxyURL
	c.mu.Unlock()
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/health", nil)
	if err != nil {
		return ProxyStatus{URL: url, Up: false}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ProxyStatus{URL: url, Up: false}
	}
	defer resp.Body.Close()
	return ProxyStatus{URL: url, Up: resp.StatusCode == http.StatusOK, Latency: time.Since(start)}
}

// ErrNotLoggedIn is returned by API fetches without a stored access token.
var ErrNotLoggedIn = errNotLoggedIn{}

type errNotLoggedIn struct{}

func (errNotLoggedIn) Error() string { return "not logged in" }
