// Package auth implements the CLI-side login flow: OAuth2 device-code grant
// against the zettaw IdP, token persistence, and refresh.
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/zettawlab/aicli/internal/config"
)

// TokenSet is what the CLI persists between runs.
type TokenSet struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitzero"`
	// DeviceKey is this machine's API key, created after login.
	DeviceKey *DeviceKey `json:"device_key,omitempty"`
}

// expirySkew treats a token as expired slightly early, so a request never
// leaves with a token that lapses in flight.
const expirySkew = 30 * time.Second

// Expired reports whether the access token needs a refresh (or full login).
func (t *TokenSet) Expired() bool {
	return t == nil || t.AccessToken == "" || time.Now().Add(expirySkew).After(t.Expiry)
}

// CanRefresh reports whether a refresh token is available to renew the
// access token without a new device login.
func (t *TokenSet) CanRefresh() bool {
	return t != nil && t.RefreshToken != ""
}

// UserInfo is the IdP profile of the logged-in user.
type UserInfo struct {
	Sub               string `json:"sub"`
	Name              string `json:"name"`
	GivenName         string `json:"given_name"`
	FamilyName        string `json:"family_name"`
	MiddleName        string `json:"middle_name"`
	Nickname          string `json:"nickname"`
	Username          string `json:"username"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
	Picture           string `json:"picture"`
	Profile           string `json:"profile"`
	Website           string `json:"website"`
	PreferredUsername string `json:"preferred_username"`
}

// DeviceAuthResponse is the initial reply from the device authorization endpoint.
type DeviceAuthResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// Client performs the device-code login flow and token management.
type Client struct {
	cfg  config.Config
	http *http.Client
	prov *oidc.Provider
	disc discovery
	mu   sync.Mutex
	toks *TokenSet
	// refreshMu serializes refresh grants: the IdP rotates refresh tokens,
	// so two concurrent refreshes with the same token would race.
	refreshMu sync.Mutex
}

// discovery captures the endpoints the CLI needs from the IdP document.
type discovery struct {
	DeviceAuthorizationEndpoint string `json:"device_authorization_endpoint"`
	TokenEndpoint               string `json:"token_endpoint"`
	UserinfoEndpoint            string `json:"userinfo_endpoint"`
}

// NewClient performs OIDC discovery against cfg.Issuer.
func NewClient(ctx context.Context, cfg config.Config) (*Client, error) {
	prov, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("auth: discovery for %q: %w", cfg.Issuer, err)
	}
	c := &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: 30 * time.Second},
		prov: prov,
	}
	if err := prov.Claims(&c.disc); err != nil {
		return nil, fmt.Errorf("auth: reading discovery document: %w", err)
	}
	return c, nil
}

// BeginLogin starts the device-code flow, returning the code the user must
// enter at the verification URI.
func (c *Client) BeginLogin(ctx context.Context) (*DeviceAuthResponse, error) {
	endpoint := c.disc.DeviceAuthorizationEndpoint
	if endpoint == "" {
		return nil, errors.New("auth: IdP does not advertise a device authorization endpoint")
	}

	vals := url.Values{
		"client_id": []string{c.cfg.ClientID},
		"scope":     []string{strings.Join(c.cfg.Scopes, " ")},
		// resource makes the IdP issue an audience-bound JWT access token;
		// without it Logto returns an opaque token the Console API rejects
		"resource": []string{c.cfg.Audience},
	}
	body, err := c.postForm(ctx, endpoint, vals)
	if err != nil {
		return nil, fmt.Errorf("auth: device authorization: %w", err)
	}
	var dev DeviceAuthResponse
	if err := json.Unmarshal(body, &dev); err != nil {
		return nil, fmt.Errorf("auth: decoding device authorization response: %w", err)
	}
	if dev.DeviceCode == "" || dev.UserCode == "" {
		return nil, errors.New("auth: incomplete device authorization response")
	}
	return &dev, nil
}

// PollLogin blocks, polling the token endpoint until the user approves the
// device code, it expires, or ctx is cancelled. On success it stores and
// persists the tokens.
func (c *Client) PollLogin(ctx context.Context, dev *DeviceAuthResponse) (*TokenSet, error) {
	interval := dev.Interval
	if interval < 1 {
		interval = 5
	}
	deadline := time.Now().Add(time.Duration(dev.ExpiresIn) * time.Second)
	tokenEndpoint := c.disc.TokenEndpoint

	for {
		if time.Now().After(deadline) {
			return nil, errors.New("auth: device code expired, try again")
		}
		wait := time.Duration(interval) * time.Second
		if remaining := time.Until(deadline); wait > remaining {
			wait = remaining
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}

		vals := url.Values{
			"client_id":   []string{c.cfg.ClientID},
			"grant_type":  []string{"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": []string{dev.DeviceCode},
			// resource must repeat at the token grant, or the token is opaque
			"resource": []string{c.cfg.Audience},
		}
		body, err := c.postForm(ctx, tokenEndpoint, vals)
		if err == nil {
			var tok TokenSet
			var raw struct {
				TokenSet
				ExpiresIn int `json:"expires_in"`
			}
			if err := json.Unmarshal(body, &raw); err != nil {
				return nil, fmt.Errorf("auth: decoding token response: %w", err)
			}
			tok = raw.TokenSet
			tok.Expiry = time.Now().Add(time.Duration(raw.ExpiresIn) * time.Second)
			c.mu.Lock()
			// a re-login keeps the device key; EnsureDeviceKey validates it
			if c.toks != nil {
				tok.DeviceKey = c.toks.DeviceKey
			}
			c.toks = &tok
			c.mu.Unlock()
			if err := c.Save(); err != nil {
				return &tok, fmt.Errorf("auth: logged in but failed to persist tokens: %w", err)
			}
			return &tok, nil
		}

		var terr *tokenError
		if !errors.As(err, &terr) {
			return nil, err
		}
		switch terr.code {
		case "authorization_pending":
			continue
		case "slow_down":
			if interval < 30 {
				interval++
			}
			continue
		case "expired_token":
			return nil, errors.New("auth: device code expired, try again")
		case "access_denied":
			return nil, errors.New("auth: login denied")
		default:
			return nil, fmt.Errorf("auth: token endpoint: %w", err)
		}
	}
}

// tokenError carries an OAuth2 error code from the token endpoint.
type tokenError struct {
	code        string
	description string
}

func (e *tokenError) Error() string {
	if e.description != "" {
		return fmt.Sprintf("%s (%s)", e.code, e.description)
	}
	return e.code
}

// ErrSessionExpired means the refresh token was rejected; a new device
// login is required.
var ErrSessionExpired = errors.New("auth: session expired, log in again")

// AccessToken returns a valid access token, refreshing it first when it has
// expired. Returns ErrNotLoggedIn without tokens and ErrSessionExpired when
// the refresh token is no longer accepted.
func (c *Client) AccessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	toks := c.toks
	c.mu.Unlock()
	if toks == nil || toks.AccessToken == "" {
		return "", ErrNotLoggedIn
	}
	if !toks.Expired() {
		return toks.AccessToken, nil
	}
	if err := c.Refresh(ctx); err != nil {
		return "", err
	}
	return c.Tokens().AccessToken, nil
}

// Refresh exchanges the refresh token for a new access token and persists
// the result. A no-op when another caller already refreshed. An IdP
// rejection (invalid_grant) yields ErrSessionExpired; network errors are
// returned as is and leave the stored tokens untouched.
func (c *Client) Refresh(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	c.mu.Lock()
	toks := c.toks
	c.mu.Unlock()
	if toks == nil || toks.AccessToken == "" {
		return ErrNotLoggedIn
	}
	if !toks.Expired() {
		return nil // refreshed by a concurrent caller
	}
	if !toks.CanRefresh() {
		return ErrSessionExpired
	}

	vals := url.Values{
		"client_id":     []string{c.cfg.ClientID},
		"grant_type":    []string{"refresh_token"},
		"refresh_token": []string{toks.RefreshToken},
		// without resource the IdP returns an opaque token the API rejects
		"resource": []string{c.cfg.Audience},
	}
	body, err := c.postForm(ctx, c.disc.TokenEndpoint, vals)
	if err != nil {
		var terr *tokenError
		if errors.As(err, &terr) && (terr.code == "invalid_grant" || terr.code == "invalid_client") {
			return ErrSessionExpired
		}
		return fmt.Errorf("auth: refresh: %w", err)
	}
	var raw struct {
		TokenSet
		ExpiresIn int `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("auth: decoding refresh response: %w", err)
	}
	if raw.AccessToken == "" {
		return errors.New("auth: refresh: response has no access token")
	}
	next := raw.TokenSet
	next.Expiry = time.Now().Add(time.Duration(raw.ExpiresIn) * time.Second)
	// the IdP may not rotate every field; keep what it didn't resend
	if next.RefreshToken == "" {
		next.RefreshToken = toks.RefreshToken
	}
	if next.IDToken == "" {
		next.IDToken = toks.IDToken
	}

	c.mu.Lock()
	if c.toks == nil {
		c.mu.Unlock()
		return ErrNotLoggedIn // logged out while refreshing
	}
	next.DeviceKey = c.toks.DeviceKey
	c.toks = &next
	c.mu.Unlock()
	if err := c.Save(); err != nil {
		return fmt.Errorf("auth: refreshed but failed to persist tokens: %w", err)
	}
	return nil
}

// Tokens returns the current in-memory TokenSet (nil when logged out).
func (c *Client) Tokens() *TokenSet {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.toks
}

// Load reads persisted tokens from the credentials path, if any.
func (c *Client) Load() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := os.ReadFile(c.cfg.CredentialsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("auth: reading credentials: %w", err)
	}
	var toks TokenSet
	if err := json.Unmarshal(data, &toks); err != nil {
		return fmt.Errorf("auth: parsing credentials: %w", err)
	}
	c.toks = &toks
	return nil
}

// Save writes the current tokens to the credentials path with 0600 perms.
func (c *Client) Save() error {
	c.mu.Lock()
	toks := c.toks
	path := c.cfg.CredentialsPath
	c.mu.Unlock()
	if toks == nil {
		return errors.New("auth: nothing to save")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("auth: creating config dir: %w", err)
	}
	data, err := json.MarshalIndent(toks, "", "  ")
	if err != nil {
		return fmt.Errorf("auth: encoding credentials: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("auth: writing credentials: %w", err)
	}
	return nil
}

// Logout clears in-memory and persisted tokens.
func (c *Client) Logout() error {
	c.mu.Lock()
	c.toks = nil
	path := c.cfg.CredentialsPath
	c.mu.Unlock()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("auth: removing credentials: %w", err)
	}
	return nil
}

// UserInfo returns the logged-in user's profile from the ID token. The
// access token is bound to the API resource, so the IdP's userinfo endpoint
// rejects it; the ID token carries the same profile claims. Its signature,
// issuer and audience are verified; expiry is not, since the profile is only
// displayed and refresh renews the ID token.
func (c *Client) UserInfo(ctx context.Context) (*UserInfo, error) {
	if _, err := c.AccessToken(ctx); err != nil {
		return nil, err // refreshes an expired session, renewing the ID token
	}
	toks := c.Tokens()
	if toks == nil || toks.IDToken == "" {
		return nil, errors.New("auth: no ID token; log in again")
	}
	verifier := c.prov.Verifier(&oidc.Config{ClientID: c.cfg.ClientID, SkipExpiryCheck: true})
	idt, err := verifier.Verify(ctx, toks.IDToken)
	if err != nil {
		return nil, fmt.Errorf("auth: verifying ID token: %w", err)
	}
	var ui UserInfo
	if err := idt.Claims(&ui); err != nil {
		return nil, fmt.Errorf("auth: decoding ID token claims: %w", err)
	}
	return &ui, nil
}

// postForm posts urlencoded vals and returns the response body, translating
// OAuth2 error JSON into *tokenError.
func (c *Client) postForm(ctx context.Context, endpoint string, vals url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(vals.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var terr struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		if json.Unmarshal(body, &terr) == nil && terr.Error != "" {
			return nil, &tokenError{code: terr.Error, description: terr.ErrorDescription}
		}
		return nil, fmt.Errorf("%s: %s", resp.Status, bytes.TrimSpace(body))
	}
	return body, nil
}
