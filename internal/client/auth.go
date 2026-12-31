package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// TokenSource gives the token for each request.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	// Invalidate says that Strato refused token. It reports whether asking for
	// another one can help.
	Invalidate(token string) bool
}

// StaticToken is a token that the person got from Strato, such as an API key.
type StaticToken string

func (t StaticToken) Token(context.Context) (string, error) { return string(t), nil }
func (t StaticToken) Invalidate(string) bool                { return false }

// SubjectToken gets a token from an outside issuer, such as GitHub Actions.
type SubjectToken func(ctx context.Context) (string, error)

// SubjectTokenFromFile reads the token from a file, again for each exchange,
// because whoever writes the file replaces it before it expires.
func SubjectTokenFromFile(path string) SubjectToken {
	return func(context.Context) (string, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading the OIDC token: %w", err)
		}
		token := strings.TrimSpace(string(data))
		if token == "" {
			return "", fmt.Errorf("the OIDC token file %s is empty", path)
		}
		return token, nil
	}
}

// SubjectTokenFromEnv reads the token from an environment variable.
func SubjectTokenFromEnv(name string) SubjectToken {
	return func(context.Context) (string, error) {
		token := strings.TrimSpace(os.Getenv(name))
		if token == "" {
			return "", fmt.Errorf("the environment variable %s, which should hold the OIDC token, is empty", name)
		}
		return token, nil
	}
}

// InGitHubActions reports whether this job can ask GitHub for an OIDC token.
func InGitHubActions() bool {
	return os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL") != "" && os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN") != ""
}

// SubjectTokenFromGitHubActions asks GitHub for a token of the running job.
func SubjectTokenFromGitHubActions(audience string) SubjectToken {
	return func(ctx context.Context) (string, error) {
		target, err := url.Parse(os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"))
		if err != nil {
			return "", fmt.Errorf("ACTIONS_ID_TOKEN_REQUEST_URL: %w", err)
		}
		query := target.Query()
		query.Set("audience", audience)
		target.RawQuery = query.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN"))
		req.Header.Set("Accept", "application/json")
		resp, err := newHTTPClient().Do(req)
		if err != nil {
			return "", fmt.Errorf("asking GitHub for an OIDC token: %w", err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return "", fmt.Errorf("asking GitHub for an OIDC token: %w", err)
		}
		var body struct {
			Value string `json:"value"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(data, &body) != nil || body.Value == "" {
			return "", fmt.Errorf("GitHub gave no OIDC token (status %d)", resp.StatusCode)
		}
		return body.Value, nil
	}
}

// Exchange signs in as a service account: it swaps an outside issuer's token
// for a token of Strato's, and gets a new one before that expires.
type Exchange struct {
	base             *url.URL
	serviceAccountID string
	subject          SubjectToken
	userAgent        string
	http             *http.Client
	retryBase        time.Duration
	now              func() time.Time

	mu      sync.Mutex
	token   string
	renewAt time.Time
}

// NewExchange returns a token source for a service account.
func NewExchange(endpoint, serviceAccountID string, subject SubjectToken, userAgent string) (*Exchange, error) {
	base, err := ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	return &Exchange{
		base:             base,
		serviceAccountID: serviceAccountID,
		subject:          subject,
		userAgent:        userAgent,
		http:             newHTTPClient(),
		retryBase:        700 * time.Millisecond,
		now:              time.Now,
	}, nil
}

// Token returns the current token, or a new one if that is about to expire.
func (e *Exchange) Token(ctx context.Context) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.token != "" && e.now().Before(e.renewAt) {
		return e.token, nil
	}
	token, lifetime, err := e.exchange(ctx)
	if err != nil {
		return "", fmt.Errorf("signing in as service account %s: %w", e.serviceAccountID, err)
	}
	// A request can take a minute, and clocks differ.
	e.token, e.renewAt = token, e.now().Add(lifetime-min(lifetime/2, 2*time.Minute))
	return token, nil
}

// Invalidate drops the token if it is still the current one.
func (e *Exchange) Invalidate(token string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.token == token {
		e.token = ""
	}
	return true
}

func (e *Exchange) exchange(ctx context.Context) (string, time.Duration, error) {
	for attempt := 1; ; attempt++ {
		// Read it again each time: outside tokens live only for minutes.
		subject, err := e.subject(ctx)
		if err != nil {
			return "", 0, err
		}
		token, lifetime, err := e.exchangeOnce(ctx, subject)
		if err == nil {
			return token, lifetime, nil
		}
		var apiErr *APIError
		if ctx.Err() != nil || attempt == maxAttempts ||
			(errors.As(err, &apiErr) && apiErr.Status < 500 && apiErr.Status != http.StatusTooManyRequests) {
			return "", 0, err
		}
		wait := e.retryBase << (attempt - 1)
		if apiErr != nil {
			wait = max(wait, apiErr.retryAfter)
		}
		if err := sleep(ctx, wait); err != nil {
			return "", 0, err
		}
	}
}

func (e *Exchange) exchangeOnce(ctx context.Context, subject string) (string, time.Duration, error) {
	form := url.Values{
		"grant_type":           {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"service_account_id":   {e.serviceAccountID},
		"subject_token":        {subject},
		"subject_token_type":   {"urn:ietf:params:oauth:token-type:jwt"},
		"requested_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
	}
	const path = "/oauth/token"
	target := *e.base
	target.Path += path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", e.userAgent)
	resp, err := e.http.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, newAPIError(resp, http.MethodPost, path, data)
	}
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.AccessToken == "" || body.ExpiresIn <= 0 {
		return "", 0, errors.New("the answer has no token")
	}
	return body.AccessToken, time.Duration(body.ExpiresIn) * time.Second, nil
}
