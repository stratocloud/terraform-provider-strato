package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testClient returns a client of a fake Strato, without waits.
func testClient(t *testing.T, tokens TokenSource, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c, err := New(server.URL, tokens, "test")
	if err != nil {
		t.Fatal(err)
	}
	c.retryBase, c.pollMin, c.pollMax = time.Millisecond, time.Millisecond, time.Millisecond
	return c
}

func fail(w http.ResponseWriter, status int, body string) {
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func TestErrorsNameTheReasonAndTheMissingPermission(t *testing.T) {
	c := testClient(t, StaticToken("t"), func(w http.ResponseWriter, _ *http.Request) {
		fail(w, 403, `{"error":true,"reason":"Not allowed","refusal":{"permission":"network:read","cause":"blocked","policies":[{"name":"no-net"}]}}`)
	})
	_, err := c.GetNetwork(context.Background(), "N")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"Not allowed", "403", "network:read", "no-net"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q doesn't contain %q", err, want)
		}
	}
}

func TestRetries(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name     string
		status   int
		body     string
		call     func(*Client) error
		attempts int32
	}{
		{"a read after 503", 503, "", func(c *Client) error { _, err := c.GetNetwork(ctx, "N"); return err }, 3},
		{"a create without a key after 503", 503, "", func(c *Client) error {
			_, err := c.CreateNetwork(ctx, CreateNetwork{})
			return err
		}, 1},
		{"a create without a key after 429", 429, "", func(c *Client) error {
			_, err := c.CreateNetwork(ctx, CreateNetwork{})
			return err
		}, 3},
		{"a create with a key after 503", 503, "", func(c *Client) error {
			_, err := c.CreateFloatingIP(ctx, CreateFloatingIP{})
			return err
		}, 3},
		{"a create whose first attempt still runs", 409, `{"reason":"A request with this idempotency key is still in progress"}`,
			func(c *Client) error { _, err := c.CreateFloatingIP(ctx, CreateFloatingIP{}); return err }, 3},
		{"any other conflict", 409, `{"reason":"in use"}`, func(c *Client) error { return c.DeleteNetwork(ctx, "N") }, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var attempts atomic.Int32
			keys := map[string]bool{}
			c := testClient(t, StaticToken("t"), func(w http.ResponseWriter, r *http.Request) {
				keys[r.Header.Get("Idempotency-Key")] = true
				if attempts.Add(1) < 3 {
					fail(w, test.status, test.body)
					return
				}
				_, _ = io.WriteString(w, `{"id":"N"}`)
			})
			err := test.call(c)
			if got := attempts.Load(); got != test.attempts {
				t.Errorf("%d attempts, expected %d (%v)", got, test.attempts, err)
			}
			if (err == nil) != (test.attempts == 3) {
				t.Errorf("unexpected result: %v", err)
			}
			if len(keys) != 1 {
				t.Errorf("the attempts used different keys: %v", keys)
			}
		})
	}
}

func TestLostAnswerToACreateIsNotRepeated(t *testing.T) {
	var attempts atomic.Int32
	c := testClient(t, StaticToken("t"), func(http.ResponseWriter, *http.Request) {
		attempts.Add(1)
		panic(http.ErrAbortHandler)
	})
	_, err := c.CreateNetwork(context.Background(), CreateNetwork{})
	if err == nil || !strings.Contains(err.Error(), "may have done this") {
		t.Errorf("unexpected error: %v", err)
	}
	if attempts.Load() != 1 {
		t.Errorf("%d attempts", attempts.Load())
	}
}

func TestRedirectIsAnError(t *testing.T) {
	c := testClient(t, StaticToken("t"), func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://strato.example.com"+r.URL.Path, http.StatusMovedPermanently)
	})
	_, err := c.GetNetwork(context.Background(), "N")
	if err == nil || !strings.Contains(err.Error(), "redirects to https://strato.example.com") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDeletingWhatIsGoneSucceeds(t *testing.T) {
	c := testClient(t, StaticToken("t"), func(w http.ResponseWriter, _ *http.Request) { fail(w, 404, `{"reason":"Not Found"}`) })
	for name, err := range map[string]error{
		"network": c.DeleteNetwork(context.Background(), "N"),
		"VM":      c.DeleteVM(context.Background(), "V"),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestListsReadEveryPage(t *testing.T) {
	c := testClient(t, StaticToken("t"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("project_id") != "P" {
			t.Errorf("the page lost the filter: %s", r.URL)
		}
		items := []Network{{ID: "1"}, {ID: "2"}}
		if r.URL.Query().Get("offset") == "2" {
			items = []Network{{ID: "3"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "total": 3})
	})
	networks, err := c.ListNetworks(context.Background(), "P")
	if err != nil || len(networks) != 3 || networks[2].ID != "3" {
		t.Errorf("got %v, %v", networks, err)
	}
}

func TestWaitingForAnOperation(t *testing.T) {
	var polls atomic.Int32
	c := testClient(t, StaticToken("t"), func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/operations/good":
			status := "pending"
			if polls.Add(1) == 3 {
				status = "succeeded"
			}
			fmt.Fprintf(w, `{"status":%q}`, status)
		case "/api/operations/bad":
			_, _ = io.WriteString(w, `{"id":"bad","kind":"create","status":"failed","error":"No host has room"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"pending"}`)
		}
	})
	if err := c.Wait(context.Background(), "good"); err != nil || polls.Load() != 3 {
		t.Errorf("%d polls, %v", polls.Load(), err)
	}
	var failed *OperationError
	if err := c.Wait(context.Background(), "bad"); !errors.As(err, &failed) || !strings.Contains(err.Error(), "No host has room") {
		t.Errorf("unexpected error: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.Wait(ctx, "slow"); err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Errorf("unexpected error: %v", err)
	}
}

// signIn is a fake /oauth/token that counts its tokens.
func signIn(t *testing.T, w http.ResponseWriter, r *http.Request, count *atomic.Int32) {
	t.Helper()
	for field, want := range map[string]string{
		"grant_type":           "urn:ietf:params:oauth:grant-type:token-exchange",
		"service_account_id":   "account",
		"subject_token":        "outside",
		"subject_token_type":   "urn:ietf:params:oauth:token-type:jwt",
		"requested_token_type": "urn:ietf:params:oauth:token-type:access_token",
	} {
		if got := r.PostFormValue(field); got != want {
			t.Errorf("%s is %q, expected %q", field, got, want)
		}
	}
	fmt.Fprintf(w, `{"access_token":"token-%d","token_type":"Bearer","expires_in":3600}`, count.Add(1))
}

func exchangeClient(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, signIns *atomic.Int32)) (*Client, *Exchange, *atomic.Int32) {
	t.Helper()
	var signIns atomic.Int32
	c := testClient(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			signIn(t, w, r, &signIns)
			return
		}
		handler(w, r, &signIns)
	})
	exchange, err := NewExchange(c.base.String(), "account", func(context.Context) (string, error) { return "outside", nil }, "test")
	if err != nil {
		t.Fatal(err)
	}
	c.tokens = exchange
	return c, exchange, &signIns
}

func TestExchangedTokenIsReusedUntilItIsAboutToExpire(t *testing.T) {
	c, exchange, signIns := exchangeClient(t, func(w http.ResponseWriter, r *http.Request, signIns *atomic.Int32) {
		if got, want := r.Header.Get("Authorization"), fmt.Sprintf("Bearer token-%d", signIns.Load()); got != want {
			t.Errorf("Authorization is %q, expected %q", got, want)
		}
		_, _ = io.WriteString(w, `{}`)
	})
	now := time.Now()
	exchange.now = func() time.Time { return now }
	for _, step := range []struct {
		after time.Duration
		want  int32
	}{{0, 1}, {57 * time.Minute, 1}, {59 * time.Minute, 2}} {
		exchange.now = func() time.Time { return now.Add(step.after) }
		if _, err := c.GetNetwork(context.Background(), "N"); err != nil {
			t.Fatal(err)
		}
		if signIns.Load() != step.want {
			t.Errorf("%d sign-ins after %s, expected %d", signIns.Load(), step.after, step.want)
		}
	}
}

func TestRefusedTokenIsExchangedAgainOnce(t *testing.T) {
	c, _, signIns := exchangeClient(t, func(w http.ResponseWriter, r *http.Request, _ *atomic.Int32) {
		if r.URL.Path == "/api/networks/never" || r.Header.Get("Authorization") == "Bearer token-1" {
			fail(w, 401, `{"reason":"Unauthorized"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})
	if _, err := c.GetNetwork(context.Background(), "N"); err != nil || signIns.Load() != 2 {
		t.Errorf("%d sign-ins, %v", signIns.Load(), err)
	}
	if _, err := c.GetNetwork(context.Background(), "never"); err == nil || signIns.Load() != 3 {
		t.Errorf("%d sign-ins, %v", signIns.Load(), err)
	}
}

func TestSignInErrorNamesTheCause(t *testing.T) {
	c := testClient(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		fail(w, 400, `{"error":"invalid_grant","error_description":"The issuer is not trusted"}`)
	})
	exchange, _ := NewExchange(c.base.String(), "account", func(context.Context) (string, error) { return "secret-token", nil }, "test")
	_, err := exchange.Token(context.Background())
	if err == nil || !strings.Contains(err.Error(), "invalid_grant: The issuer is not trusted") || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSubjectTokens(t *testing.T) {
	ctx := context.Background()
	t.Run("from a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "token")
		source := SubjectTokenFromFile(file)
		for _, token := range []string{"one", "two"} {
			if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := source(ctx); err != nil || got != token {
				t.Errorf("got %q, %v", got, err)
			}
		}
	})
	t.Run("from the environment", func(t *testing.T) {
		t.Setenv("MY_TOKEN", "")
		if _, err := SubjectTokenFromEnv("MY_TOKEN")(ctx); err == nil {
			t.Error("an empty variable gave a token")
		}
		t.Setenv("MY_TOKEN", "one")
		if got, err := SubjectTokenFromEnv("MY_TOKEN")(ctx); err != nil || got != "one" {
			t.Errorf("got %q, %v", got, err)
		}
	})
	t.Run("from GitHub Actions", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer job" || r.URL.Query().Get("audience") != "https://strato" ||
				r.URL.Query().Get("api-version") != "2" {
				t.Errorf("unexpected request: %s", r.URL)
			}
			_, _ = io.WriteString(w, `{"value":"jwt"}`)
		}))
		defer server.Close()
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", server.URL+"/?api-version=2&audience=other")
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "job")
		if got, err := SubjectTokenFromGitHubActions("https://strato")(ctx); err != nil || got != "jwt" {
			t.Errorf("got %q, %v", got, err)
		}
	})
}

func TestEndpoints(t *testing.T) {
	for endpoint, ok := range map[string]bool{
		"https://strato.example.com":     true,
		"https://strato.example.com/":    true,
		"http://localhost:8080":          true,
		"strato.example.com":             false,
		"https://user@strato.example":    false,
		"https://strato.example.com/?a=": false,
		"":                               false,
	} {
		if _, err := ParseEndpoint(endpoint); (err == nil) != ok {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
}
