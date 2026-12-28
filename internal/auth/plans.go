// plans.go covers the plan catalog and the caller's subscriptions: what is
// sold, what the caller holds, and whether a held plan renews.
package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// shortPlanDays is the longest plan whose included usage covers the whole
// period. Such a plan ends or renews as soon as its usage is used up; a longer
// one gets its usage again every 30 days and never ends early.
const shortPlanDays = 30

// Plan is a plan on sale. Price is charged once for PeriodDays.
type Plan struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	PeriodDays  int      `json:"period_days"`
	Price       float64  `json:"price"`
	Currency    string   `json:"currency"`
	Features    []string `json:"features"`
	Limits      struct {
		ConcurrentRequests int      `json:"concurrent_requests"`
		AllowedModels      []string `json:"allowed_models"`
	} `json:"limits"`
	SoldOut bool `json:"sold_out"`
}

// RenewalOutlook is what happens when a subscription's period is over.
type RenewalOutlook string

const (
	RenewalWillRenew           RenewalOutlook = "will_renew"
	RenewalInsufficientBalance RenewalOutlook = "insufficient_balance"
	RenewalAutoRenewOff        RenewalOutlook = "auto_renew_off"
	RenewalPlanUnavailable     RenewalOutlook = "plan_unavailable"
)

// Renewal is the outlook for the end of the current period. Price is the
// plan's latest price, which can differ from what was paid; Shortfall is what
// the credit balance lacks to cover it.
type Renewal struct {
	Price     float64        `json:"price"`
	Currency  string         `json:"currency"`
	Shortfall float64        `json:"shortfall"`
	Outlook   RenewalOutlook `json:"outlook"`
}

// Subscription is a plan the caller holds, as it was bought. Renewal is nil
// when the server cannot compute it right now.
type Subscription struct {
	ID                 string    `json:"id"`
	PlanID             string    `json:"plan_id"`
	PlanName           string    `json:"plan_name"`
	PriceAmount        float64   `json:"price_amount"`
	PriceCurrency      string    `json:"price_currency"`
	PeriodDays         int       `json:"period_days"`
	ConcurrentRequests int       `json:"concurrent_requests"`
	Features           []string  `json:"features"`
	EndsAt             time.Time `json:"ends_at"`
	AutoRenew          bool      `json:"auto_renew"`
	Renewal            *Renewal  `json:"renewal"`
}

// EndsWhenUsedUp reports whether the period is also over once the included
// usage is used up, so a renewal can be charged before EndsAt.
func (s *Subscription) EndsWhenUsedUp() bool { return s.PeriodDays <= shortPlanDays }

// Renews reports whether the plan is expected to renew when its period is over.
func (s *Subscription) Renews() bool {
	return s.Renewal != nil && s.Renewal.Outlook == RenewalWillRenew
}

// FetchPlans returns every plan on sale, in display order. Sent with the
// caller's token, so SoldOut is computed for them.
func (c *Client) FetchPlans(ctx context.Context) ([]Plan, error) {
	var body struct {
		Data []Plan `json:"data"`
	}
	if err := c.getJSON(ctx, "/v1/plans", &body); err != nil {
		return nil, fmt.Errorf("auth: plans: %w", err)
	}
	return body.Data, nil
}

// FetchSubscriptions returns the caller's current subscriptions, the one that
// ends first coming first. The result is non-nil when the call succeeds.
func (c *Client) FetchSubscriptions(ctx context.Context) ([]Subscription, error) {
	body := struct {
		Data []Subscription `json:"data"`
	}{}
	if err := c.getJSON(ctx, "/v1/subscriptions", &body); err != nil {
		return nil, fmt.Errorf("auth: subscriptions: %w", err)
	}
	if body.Data == nil {
		body.Data = []Subscription{}
	}
	return body.Data, nil
}

// SetAutoRenew turns renewal from the credit balance on or off for one of the
// caller's subscriptions and returns it updated.
func (c *Client) SetAutoRenew(ctx context.Context, id string, on bool) (*Subscription, error) {
	body := struct {
		AutoRenew bool `json:"auto_renew"`
	}{on}
	resp, err := c.sendJSON(ctx, http.MethodPatch, "/v1/subscriptions/"+url.PathEscape(id), body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auto-renew: %s", statusErr(resp))
	}
	var sub Subscription
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sub); err != nil {
		return nil, fmt.Errorf("auto-renew: %w", err)
	}
	return &sub, nil
}

// CheckoutURL is the web page where the caller buys a plan.
func (c *Client) CheckoutURL(planID string) string {
	return c.cfg.ConsoleURL + "/checkout/" + url.PathEscape(planID)
}
