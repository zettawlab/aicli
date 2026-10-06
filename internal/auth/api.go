// api.go fetches account data from the Console API: plan, usage, models.
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Plan is the user's current subscription plan.
type Plan struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreditLimit float64   `json:"credit_limit"`
	RenewsAt    time.Time `json:"renews_at,omitzero"`
}

// Usage is credit consumption for the current billing period.
type Usage struct {
	Credits     float64        `json:"credits"`
	PeriodStart *time.Time     `json:"period_start,omitzero"`
	PeriodEnd   *time.Time     `json:"period_end,omitzero"`
	ByModel     []UsageByModel `json:"by_model"`
}

// UsageByModel breaks credits down per model.
type UsageByModel struct {
	Model   string  `json:"model"`
	Credits float64 `json:"credits"`
}

// Model is a model offered through zettaw with its pricing.
type Model struct {
	Name          string   `json:"name"`
	DisplayName   string   `json:"display_name"`
	Capabilities  []string `json:"capabilities"`
	ContextWindow int      `json:"context_window"`
	Pricing       struct {
		InputPrice  float64 `json:"input_price_per_1m_tokens"`
		OutputPrice float64 `json:"output_price_per_1m_tokens"`
	} `json:"pricing"`
}

// FetchPlan returns the current plan for the logged-in user.
func (c *Client) FetchPlan(ctx context.Context) (*Plan, error) {
	var plan Plan
	if err := c.getJSON(ctx, "/v1/me/plan", &plan); err != nil {
		return nil, fmt.Errorf("auth: plan: %w", err)
	}
	return &plan, nil
}

// FetchUsage returns credit usage for the current billing period.
func (c *Client) FetchUsage(ctx context.Context) (*Usage, error) {
	var usage Usage
	if err := c.getJSON(ctx, "/v1/me/usage", &usage); err != nil {
		return nil, fmt.Errorf("auth: usage: %w", err)
	}
	return &usage, nil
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
	c.mu.Lock()
	toks := c.toks
	base := c.cfg.APIBaseURL
	c.mu.Unlock()
	if toks == nil || toks.AccessToken == "" {
		return nil, ErrNotLoggedIn
	}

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
	req.Header.Set("Authorization", "Bearer "+toks.AccessToken)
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

// CheckProxy probes the AI proxy endpoint with a lightweight request and
// reports reachability and round-trip latency. No auth needed.
func (c *Client) CheckProxy(ctx context.Context) ProxyStatus {
	c.mu.Lock()
	url := c.cfg.ProxyURL
	c.mu.Unlock()
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ProxyStatus{URL: url, Up: false}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ProxyStatus{URL: url, Up: false}
	}
	defer resp.Body.Close()
	// any HTTP response counts as up; we only care that the endpoint answers
	return ProxyStatus{URL: url, Up: true, Latency: time.Since(start)}
}

// ErrNotLoggedIn is returned by API fetches without a stored access token.
var ErrNotLoggedIn = errNotLoggedIn{}

type errNotLoggedIn struct{}

func (errNotLoggedIn) Error() string { return "not logged in" }
