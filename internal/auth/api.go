// api.go fetches account data from the Console API: package usage, credit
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
	"strings"
	"time"
)

// PackageReference identifies the subscription package in usage snapshots.
type PackageReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Concurrency is in-flight request usage; Limit nil = no limit.
type Concurrency struct {
	Current int  `json:"current"`
	Limit   *int `json:"limit"`
}

// Allowances says which allowance a package is on. A package has Total of them,
// used one after another; Number is the current one, from 1. The next starts
// once the current one is used up, but not before NextAt, which is nil on the
// last. Packages over 30 days get all of them again every 30 days.
type Allowances struct {
	Number int        `json:"number"`
	Total  int        `json:"total"`
	NextAt *time.Time `json:"next_at"`
}

// PackageUsage is one package the caller holds and how much of its current
// allowance is used. UsedPct is 0-100. ResetsAt is when a full allowance is
// certain to start: the next one while the package waits for it, else the next
// 30 days of a longer package. It is nil when there is neither, and the package
// then ends at EndsAt, or sooner once its last allowance is used up.
type PackageUsage struct {
	SubscriptionID string           `json:"subscription_id"`
	Package        PackageReference `json:"package"`
	UsedPct        float64          `json:"used_pct"`
	ResetsAt       *time.Time       `json:"resets_at"`
	Allowances     Allowances       `json:"allowances"`
	EndsAt         time.Time        `json:"ends_at"`
	Concurrency    Concurrency      `json:"concurrency"`
	AllowedModels  []string         `json:"allowed_models"`
}

// ResetsLeft is how many more times the usage starts again: the allowances
// after the current one.
func (p *PackageUsage) ResetsLeft() int {
	if p.Allowances.NextAt == nil {
		return 0
	}
	return max(p.Allowances.Total-p.Allowances.Number, 0)
}

// Waiting reports whether the current allowance is used up and the next one is
// scheduled. The server then sends its start as both ResetsAt and NextAt.
func (p *PackageUsage) Waiting() bool {
	next := p.Allowances.NextAt
	return next != nil && p.ResetsAt != nil && p.ResetsAt.Equal(*next)
}

// CreditUsage is the credit wallet as a source of usage. The monthly fields
// describe the user's self-set limit; all three are nil without one.
// Concurrency counts the requests credit is paying for.
type CreditUsage struct {
	Currency     string      `json:"currency"`
	MonthlyLimit *float64    `json:"monthly_limit"`
	MonthlySpent *float64    `json:"monthly_spent"`
	ResetsAt     *time.Time  `json:"resets_at"`
	Concurrency  Concurrency `json:"concurrency"`
}

// Usage is the GET /v1/usage snapshot: the packages the caller holds, in the
// order they pay for requests (empty without a package), and the credit wallet
// when it can pay (no package, or extra usage turned on), else nil.
type Usage struct {
	Packages []PackageUsage `json:"packages"`
	Credit   *CreditUsage   `json:"credit"`
	AsOf     time.Time      `json:"as_of,omitzero"`
}

// Payer is what pays for the caller's requests to a model.
type Payer int

const (
	PayerNone    Payer = iota // nothing: the proxy refuses the request
	PayerPackage              // a held package includes the model
	PayerCredit               // the credit balance, as far as it goes
	PayerFree                 // the model costs nothing
)

// PayerFor reports what pays for model m. Credit pays without a package, and for
// a package holder who turned on extra usage; the server then sends u.Credit.
// Free models are only for users who hold a package or paid for one before, which
// is not known here for a user without a package.
func (u *Usage) PayerFor(m Model) Payer {
	if m.IsFree() {
		return PayerFree
	}
	for _, p := range u.Packages {
		for _, id := range p.AllowedModels {
			if strings.EqualFold(id, m.ID) {
				return PayerPackage
			}
		}
	}
	if len(u.Packages) == 0 || u.Credit != nil {
		return PayerCredit
	}
	return PayerNone
}

// Credit is the credit state from GET /v1/credit: one-time grants minus
// credit-tagged spend, the optional self-set monthly spend limit, and the
// extra usage opt-in (no package can pay → spend from balance instead of being
// refused).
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
// extra usage opt-in. The server requires at least one field.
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
// Nullable numeric fields decode as 0 when null, except the input and output
// price: nil means not priced yet, 0 means free.
type Model struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Capabilities    []string `json:"capabilities"`
	ContextWindow   int      `json:"context_window"`
	MaxOutputTokens int      `json:"max_output_tokens"`
	Pricing         struct {
		InputPrice      *float64 `json:"input_price_per_1m_tokens"`
		OutputPrice     *float64 `json:"output_price_per_1m_tokens"`
		CacheReadPrice  float64  `json:"cache_read_price_per_1m_tokens"`
		CacheWritePrice float64  `json:"cache_write_price_per_1m_tokens"`
		Currency        string   `json:"currency"`
		BillingUnit     string   `json:"billing_unit"`
	} `json:"pricing"`
}

// IsFree reports whether requests to m cost nothing: its input price is set to
// 0 and no other rate charges anything.
func (m Model) IsFree() bool {
	p := m.Pricing
	return p.InputPrice != nil && m.TokenPrice() == 0 && p.CacheReadPrice == 0 && p.CacheWritePrice == 0
}

// TokenPrice is the input plus the output price, a missing one counting as 0.
func (m Model) TokenPrice() float64 {
	var sum float64
	for _, p := range []*float64{m.Pricing.InputPrice, m.Pricing.OutputPrice} {
		if p != nil {
			sum += *p
		}
	}
	return sum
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

// statusErr turns a non-success response into the API's error message, or into
// "status: body" when the body is not an API error.
func statusErr(resp *http.Response) string {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var apiErr struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &apiErr) == nil && apiErr.Error.Message != "" {
		return apiErr.Error.Message
	}
	body = body[:min(len(body), 512)]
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
