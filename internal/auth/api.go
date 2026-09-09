// api.go fetches account data from the Console API: plan, usage, models.
package auth

import (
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
	Name        string `json:"name"`
	InputPrice  string `json:"input_price"`
	OutputPrice string `json:"output_price"`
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

// FetchModels returns the model catalog with prices.
func (c *Client) FetchModels(ctx context.Context) ([]Model, error) {
	var models []Model
	if err := c.getJSON(ctx, "/v1/models", &models); err != nil {
		return nil, fmt.Errorf("auth: models: %w", err)
	}
	return models, nil
}

// getJSON performs an authenticated GET against the Console API and decodes
// the response into out.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	c.mu.Lock()
	toks := c.toks
	base := c.cfg.APIBaseURL
	c.mu.Unlock()
	if toks == nil || toks.AccessToken == "" {
		return ErrNotLoggedIn
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+toks.AccessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: %s", resp.Status, string(body))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// ErrNotLoggedIn is returned by API fetches without a stored access token.
var ErrNotLoggedIn = errNotLoggedIn{}

type errNotLoggedIn struct{}

func (errNotLoggedIn) Error() string { return "not logged in" }
