// Package client talks to Strato's REST API.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client sends requests to one Strato control plane. It is safe for concurrent
// use.
type Client struct {
	base      *url.URL
	http      *http.Client
	tokens    TokenSource
	userAgent string

	// retryBase is the wait before the first retry. Tests shorten it.
	retryBase time.Duration
	// pollMin and pollMax bound the wait between two looks at an operation.
	pollMin, pollMax time.Duration
}

// maxAttempts allows for about 45 seconds of a control plane that restarts.
const maxAttempts = 7

// New returns a client for the control plane at endpoint.
func New(endpoint string, tokens TokenSource, userAgent string) (*Client, error) {
	base, err := ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	return &Client{
		base:      base,
		http:      newHTTPClient(),
		tokens:    tokens,
		userAgent: userAgent,
		retryBase: 700 * time.Millisecond,
		pollMin:   250 * time.Millisecond,
		pollMax:   3 * time.Second,
	}, nil
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		// Following one would turn a POST into a GET, or carry the token to
		// another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ParseEndpoint checks the address of a control plane.
func ParseEndpoint(endpoint string) (*url.URL, error) {
	base, err := url.Parse(strings.TrimRight(strings.TrimSpace(endpoint), "/"))
	if err != nil {
		return nil, fmt.Errorf("%q is not a URL: %w", endpoint, err)
	}
	if (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return nil, fmt.Errorf("%q is not an http or https URL, such as https://strato.example.com", endpoint)
	}
	if base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("the endpoint can't have a user name, a query or a fragment")
	}
	return base, nil
}

// APIError is an answer from Strato that isn't a success.
type APIError struct {
	Method, Path string
	Status       int
	Reason       string
	Refusal      *Refusal
	retryAfter   time.Duration
}

// Refusal says why Strato's access rules turned a request down.
type Refusal struct {
	Permission string `json:"permission"`
	Cause      string `json:"cause"`
	Policies   []struct {
		Name string `json:"name"`
	} `json:"policies"`
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s %s answered %d)", e.Reason, e.Method, e.Path, e.Status)
	if e.Refusal != nil && e.Refusal.Permission != "" {
		fmt.Fprintf(&b, "\nMissing permission: %s", e.Refusal.Permission)
		for i, p := range e.Refusal.Policies {
			if i == 0 {
				b.WriteString("\nBlocked by: ")
			} else {
				b.WriteString(", ")
			}
			b.WriteString(p.Name)
		}
	}
	return b.String()
}

func hasStatus(err error, status int) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == status
}

// IsNotFound reports whether err says that the object doesn't exist.
func IsNotFound(err error) bool { return hasStatus(err, http.StatusNotFound) }

// IsConflict reports whether err says that the object's state doesn't allow the
// request.
func IsConflict(err error) bool { return hasStatus(err, http.StatusConflict) }

type requestOptions struct {
	idempotencyKey string
	query          url.Values
}

type requestOption func(*requestOptions)

// withIdempotencyKey makes a POST safe to repeat. Strato answers 400 on routes
// that don't take a key.
func withIdempotencyKey(key string) requestOption {
	return func(o *requestOptions) { o.idempotencyKey = key }
}

func withQuery(q url.Values) requestOption {
	return func(o *requestOptions) { o.query = q }
}

// do sends one request, with retries where they are safe, and decodes the
// answer into out unless that is nil.
func (c *Client) do(ctx context.Context, method, path string, in, out any, opts ...requestOption) error {
	var o requestOptions
	for _, opt := range opts {
		opt(&o)
	}
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	// A POST without a key may have done its work before the answer was lost.
	repeatable := method != http.MethodPost || o.idempotencyKey != ""

	refreshed := false
	for attempt := 1; ; attempt++ {
		token, err := c.tokens.Token(ctx)
		if err != nil {
			return err
		}
		data, sent, err := c.send(ctx, method, path, body, token, o)
		if err == nil {
			if out == nil || len(data) == 0 {
				return nil
			}
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("%s %s answered something that isn't the expected JSON: %w", method, path, err)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		var wait time.Duration
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			switch {
			case apiErr.Status == http.StatusUnauthorized && !refreshed && c.tokens.Invalidate(token):
				refreshed = true
				continue
			case apiErr.Status == http.StatusTooManyRequests:
				wait = apiErr.retryAfter
			case apiErr.Status == http.StatusBadGateway, apiErr.Status == http.StatusServiceUnavailable,
				apiErr.Status == http.StatusGatewayTimeout:
				if !repeatable {
					return err
				}
				wait = apiErr.retryAfter
			case apiErr.Status == http.StatusConflict && o.idempotencyKey != "" &&
				strings.Contains(apiErr.Reason, "idempotency key is still in progress"):
				// Our earlier attempt is still running.
			default:
				return err
			}
		} else if sent && !repeatable {
			return fmt.Errorf("%w\nStrato may have done this before the connection was lost. Look there before you apply again", err)
		}
		if attempt == maxAttempts {
			return err
		}
		if err := sleep(ctx, max(wait, c.backoff(attempt))); err != nil {
			return err
		}
	}
}

func (c *Client) backoff(attempt int) time.Duration {
	d := c.retryBase << (attempt - 1)
	return d/2 + rand.N(d/2+1)
}

// send does one attempt. sent is false only if the request can't have reached
// Strato.
func (c *Client) send(
	ctx context.Context, method, path string, body []byte, token string, o requestOptions,
) (data []byte, sent bool, err error) {
	target := *c.base
	target.Path += path
	target.RawQuery = o.query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if o.idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", o.idempotencyKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var op *net.OpError
		return nil, !(errors.As(err, &op) && op.Op == "dial"), err
	}
	defer resp.Body.Close()
	data, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, true, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return data, true, nil
	}
	return nil, true, newAPIError(resp, method, path, data)
}

func newAPIError(resp *http.Response, method, path string, data []byte) *APIError {
	e := &APIError{Method: method, Path: path, Status: resp.StatusCode}
	var body struct {
		Reason      string   `json:"reason"`
		Refusal     *Refusal `json:"refusal"`
		Error       any      `json:"error"`
		Description string   `json:"error_description"`
	}
	if json.Unmarshal(data, &body) == nil {
		e.Reason, e.Refusal = body.Reason, body.Refusal
		// OAuth's errors have a shape of their own.
		if code, ok := body.Error.(string); ok && e.Reason == "" {
			e.Reason = strings.TrimSuffix(code+": "+body.Description, ": ")
		}
	}
	if location := resp.Header.Get("Location"); resp.StatusCode/100 == 3 && location != "" {
		e.Reason = "Strato redirects to " + location + ". Use that address as the endpoint"
	}
	if e.Reason == "" {
		e.Reason = http.StatusText(resp.StatusCode)
	}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		e.retryAfter = min(time.Duration(seconds)*time.Second, time.Minute)
	}
	return e
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

const pageSize = 500

// listAll reads every page of a list.
func listAll[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	var all []T
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(len(all))}}
		for k, v := range query {
			q[k] = v
		}
		var page struct {
			Items []T `json:"items"`
			Total int `json:"total"`
		}
		if err := c.do(ctx, http.MethodGet, path, nil, &page, withQuery(q)); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if len(page.Items) == 0 || len(all) >= page.Total {
			return all, nil
		}
	}
}
