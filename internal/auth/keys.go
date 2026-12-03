// keys.go manages the user's API keys through the Console API: list, create,
// and delete. Raw key material is returned only at creation.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// KeyStatus is the derived state of an API key.
type KeyStatus string

const (
	KeyActive  KeyStatus = "active"
	KeyExpired KeyStatus = "expired"
	KeyRevoked KeyStatus = "revoked"
)

// ApiKey is one of the caller's API keys. The raw key never appears here —
// only KeyPrefix, for identification in lists.
type ApiKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	Status     KeyStatus  `json:"status"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// ApiKeyList is the paginated result of listing keys.
type ApiKeyList struct {
	Data       []ApiKey   `json:"data"`
	Pagination Pagination `json:"pagination"`
}

// Pagination describes the page position of a list response.
type Pagination struct {
	Page  int `json:"page"`
	Size  int `json:"size"`
	Total int `json:"total"`
	Pages int `json:"pages"`
}

// ErrKeyNotFound is returned by GetKey when the key does not exist (or is
// owned by another user).
var ErrKeyNotFound = errors.New("auth: key not found")

// GetKey fetches one of the caller's keys by ID.
func (c *Client) GetKey(ctx context.Context, id string) (*ApiKey, error) {
	resp, err := c.sendJSON(ctx, http.MethodGet, "/v1/keys/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrKeyNotFound
	default:
		return nil, fmt.Errorf("auth: get key: %s", statusErr(resp))
	}
	var k ApiKey
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&k); err != nil {
		return nil, err
	}
	return &k, nil
}

// FetchKeys lists the logged-in user's API keys, newest first.
func (c *Client) FetchKeys(ctx context.Context) ([]ApiKey, error) {
	var list ApiKeyList
	if err := c.getJSON(ctx, "/v1/keys?size=100&sort=-created_at", &list); err != nil {
		return nil, fmt.Errorf("auth: keys: %w", err)
	}
	return list.Data, nil
}

// CreateKey defines what a new key needs: a unique label and a future expiry.
// expiresAt is always sent in UTC.
type CreateKey struct {
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expires_at"`
}

// CreatedKey is the create response: the key metadata plus the raw key, shown
// exactly once.
type CreatedKey struct {
	ApiKey
	Key string `json:"key"`
}

// CreateKey creates an API key. The raw key in the response is the only time
// the full material is visible; the server stores only a hash.
func (c *Client) CreateKey(ctx context.Context, in CreateKey) (*CreatedKey, error) {
	resp, err := c.sendJSON(ctx, http.MethodPost, "/v1/keys", in)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("auth: create key: %s", statusErr(resp))
	}
	var out CreatedKey
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteKey permanently deletes an API key by ID. Deletion is immediate and
// permanent (spec: deleteApiKey): the key stops authenticating and vanishes
// from the caller's lists — a later GET on the id returns 404. 404 on delete
// is idempotent success.
func (c *Client) DeleteKey(ctx context.Context, id string) error {
	resp, err := c.sendJSON(ctx, http.MethodDelete, "/v1/keys/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("auth: delete key: %s", statusErr(resp))
	}
	return nil
}
