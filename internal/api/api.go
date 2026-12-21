// Package api is the client of the XBuilder backend.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// DefaultTimeout bounds each request.
const DefaultTimeout = 30 * time.Second

// maxBodySize bounds the response bodies the client reads.
const maxBodySize = 32 << 20

// Client sends requests to a backend with an access token.
type Client struct {
	BaseURL     string
	AccessToken string
	HTTPClient  *http.Client
	UserAgent   string
}

// Error is a non-2xx response.
type Error struct {
	StatusCode int
	// Code and Message come from the {"code", "msg"} body, if any.
	Code    int
	Message string
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	if e.Code != 0 {
		return fmt.Sprintf("%s (HTTP %d, code %d)", msg, e.StatusCode, e.Code)
	}
	return fmt.Sprintf("%s (HTTP %d)", msg, e.StatusCode)
}

// IsUnauthorized reports whether err is a 401 response.
func IsUnauthorized(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.StatusCode == http.StatusUnauthorized
}

// Response is a response read in full.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Get sends GET to path, which starts with "/" and may contain a query. It
// returns the response and, if the status is not 2xx, an [*Error].
func (c *Client) Get(ctx context.Context, path string) (*Response, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("path %q must start with /", path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	hc := http.Client{Timeout: DefaultTimeout}
	if c.HTTPClient != nil {
		hc = *c.HTTPClient
	}
	// Redirects are not followed, so the token never leaves the configured
	// backend; a 3xx is returned as an [*Error].
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize))
	if err != nil {
		return nil, err
	}
	r := &Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := &Error{StatusCode: resp.StatusCode}
		var payload struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if json.Unmarshal(body, &payload) == nil {
			e.Code, e.Message = payload.Code, payload.Msg
		}
		return r, e
	}
	return r, nil
}

// User is the authenticated user.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

var idRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// GetUser returns the user the access token belongs to.
func (c *Client) GetUser(ctx context.Context) (*User, error) {
	resp, err := c.Get(ctx, "/user")
	if err != nil {
		return nil, err
	}
	var u User
	if err := json.Unmarshal(resp.Body, &u); err != nil {
		return nil, fmt.Errorf("parse GET /user response: %w", err)
	}
	if !idRE.MatchString(u.ID) {
		return nil, fmt.Errorf("GET /user returned an invalid user ID %q", u.ID)
	}
	if !idRE.MatchString(u.Username) {
		return nil, fmt.Errorf("GET /user returned an invalid username %q", u.Username)
	}
	return &u, nil
}
