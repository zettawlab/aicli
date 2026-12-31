// packages.go covers the package catalog and the caller's subscriptions: what is
// sold, what the caller holds, and whether a held package renews.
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

// shortPackageDays is the longest package whose allowances are for the whole
// period. Such a package ends or renews as soon as the last one is used up; a
// longer one gets them all again every 30 days and never ends early.
const shortPackageDays = 30

// AllowanceSplit is how a package's usage is split into allowances, used one
// after another. RefillHours is the least time from the start of one to the
// start of the next; nil with a single allowance.
type AllowanceSplit struct {
	AllowanceCount int  `json:"allowance_count"`
	RefillHours    *int `json:"refill_hours"`
}

// Resets is how many times the usage starts again: every allowance but the
// first.
func (s AllowanceSplit) Resets() int { return max(s.AllowanceCount-1, 0) }

// IsLong reports whether a package of this many days gets its allowances again
// every 30 days, rather than once for the whole period.
func IsLong(periodDays int) bool { return periodDays > shortPackageDays }

// Package is a package on sale. Price is charged once for PeriodDays.
type Package struct {
	AllowanceSplit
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
	RenewalPackageUnavailable  RenewalOutlook = "package_unavailable"
)

// Renewal is the outlook for the end of the current period. Price is the
// package's latest price, which can differ from what was paid; Shortfall is what
// the credit balance lacks to cover it.
type Renewal struct {
	Price     float64        `json:"price"`
	Currency  string         `json:"currency"`
	Shortfall float64        `json:"shortfall"`
	Outlook   RenewalOutlook `json:"outlook"`
}

// Subscription is a package the caller holds, as it was bought. Renewal is nil
// when the server cannot compute it right now.
type Subscription struct {
	AllowanceSplit
	ID                 string    `json:"id"`
	PackageID          string    `json:"package_id"`
	PackageName        string    `json:"package_name"`
	PriceAmount        float64   `json:"price_amount"`
	PriceCurrency      string    `json:"price_currency"`
	PeriodDays         int       `json:"period_days"`
	ConcurrentRequests int       `json:"concurrent_requests"`
	Features           []string  `json:"features"`
	EndsAt             time.Time `json:"ends_at"`
	AutoRenew          bool      `json:"auto_renew"`
	Renewal            *Renewal  `json:"renewal"`
}

// EndsWhenUsedUp reports whether the period is also over once the last
// allowance is used up, so a renewal can be charged before EndsAt.
func (s *Subscription) EndsWhenUsedUp() bool { return !IsLong(s.PeriodDays) }

// Renews reports whether the package is expected to renew when its period is over.
func (s *Subscription) Renews() bool {
	return s.Renewal != nil && s.Renewal.Outlook == RenewalWillRenew
}

// FetchPackages returns every package on sale, in display order. Sent with the
// caller's token, so SoldOut is computed for them.
func (c *Client) FetchPackages(ctx context.Context) ([]Package, error) {
	var body struct {
		Data []Package `json:"data"`
	}
	if err := c.getJSON(ctx, "/v1/packages", &body); err != nil {
		return nil, fmt.Errorf("auth: packages: %w", err)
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

// CheckoutURL is the web page where the caller buys a package.
func (c *Client) CheckoutURL(packageID string) string {
	return c.cfg.ConsoleURL + "/checkout/" + url.PathEscape(packageID)
}
