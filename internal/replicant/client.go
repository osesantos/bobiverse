// Package replicant is the client for the Replicant Space HTTP API.
package replicant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.replicant.space"

// Client calls the API. Nothing is retried here; callers decide, knowing which calls are safe to repeat.
// With a Budget every request is spaced and counted; a nil Budget (tests) sends immediately.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	Budget  *Budget
}

func New() *Client {
	return &Client{BaseURL: DefaultBaseURL, HTTP: &http.Client{Timeout: 15 * time.Second}, Budget: NewBudget(time.Now)}
}

// Usage reports requests sent in the last minute; zero without a Budget.
func (c *Client) Usage() (reads, actions int) {
	if c.Budget == nil {
		return 0, 0
	}
	return c.Budget.Usage()
}

type Verification struct {
	Token         string
	ReplicantName string
	ReplicantCode string
}

// Register creates an account; the server emails a verification link.
func (c *Client) Register(ctx context.Context, email, name, timezone string) (string, error) {
	body := map[string]string{"email": email, "name": name}
	if timezone != "" {
		body["timezone"] = timezone
	}
	var out struct{ Message string }
	return out.Message, c.do(ctx, http.MethodPost, "/v1/accounts", body, &out)
}

// Recover emails a new verification link; verifying it invalidates the old token.
func (c *Client) Recover(ctx context.Context, email string) (string, error) {
	var out struct{ Message string }
	return out.Message, c.do(ctx, http.MethodPost, "/v1/accounts/recover", map[string]string{"email": email}, &out)
}

// Verify exchanges the emailed verification token (or the whole link) for the API token.
func (c *Client) Verify(ctx context.Context, linkOrToken string) (Verification, error) {
	tok := VerificationToken(linkOrToken)
	if tok == "" {
		return Verification{}, errors.New("verification link is empty")
	}
	var out struct {
		APIToken  string `json:"api_token"`
		Replicant *struct {
			Name string `json:"name"`
			Code string `json:"replicant_code"`
		} `json:"replicant"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/accounts/verify/"+url.PathEscape(tok), nil, &out); err != nil {
		return Verification{}, err
	}
	if out.APIToken == "" {
		return Verification{}, errors.New("verification succeeded but returned no api token")
	}
	v := Verification{Token: out.APIToken}
	if out.Replicant != nil {
		v.ReplicantName, v.ReplicantCode = out.Replicant.Name, out.Replicant.Code
	}
	return v, nil
}

// Me is the account behind a token, from GET /v1/accounts/me.
type Me struct {
	Email      string `json:"email"`
	Name       string `json:"name"`
	Timezone   string `json:"timezone"`
	Replicants []struct {
		Code string `json:"replicant_code"`
		Name string `json:"name"`
		Star string `json:"current_star"`
	} `json:"replicants"`
}

// Me is a read-only call that proves a token works and says whose it is.
func (c *Client) Me(ctx context.Context, token string) (Me, error) {
	var out Me
	return out, c.doAuth(ctx, http.MethodGet, "/v1/accounts/me", strings.TrimSpace(token), nil, &out)
}

// Get is an authenticated read; reads are the only calls the live feed makes.
func (c *Client) Get(ctx context.Context, token, path string, query url.Values, out any) error {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return c.doAuth(ctx, http.MethodGet, path, strings.TrimSpace(token), nil, out)
}

// Send sends one action (POST, or PATCH for device settings). It is never retried: game commands are not idempotent.
func (c *Client) Send(ctx context.Context, token, method, path string, body, out any) error {
	return c.doAuth(ctx, method, path, strings.TrimSpace(token), body, out)
}

// MarkRead marks inbox messages as read; repeating it changes nothing, but like every write it is not retried.
func (c *Client) MarkRead(ctx context.Context, token string, ids []int64) error {
	var out struct{ Status string }
	return c.doAuth(ctx, http.MethodPost, "/v1/messages/read", strings.TrimSpace(token), map[string][]int64{"ids": ids}, &out)
}

// IsStatus reports whether err is an API error with one of the given HTTP statuses.
func IsStatus(err error, codes ...int) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	for _, c := range codes {
		if ae.Status == c {
			return true
		}
	}
	return false
}

// VerificationToken takes a ?token= value or the last path segment of a pasted link, or the input as-is.
func VerificationToken(s string) string {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		if t := u.Query().Get("token"); t != "" {
			return t
		}
		s = u.Path
	}
	s = strings.TrimRight(s, "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// APIError carries the status and the {"error": ...} message the API returns.
type APIError struct {
	Status     int
	Message    string
	RetryAfter time.Duration
	Local      bool // refused by the Budget without contacting the server
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("replicant space: HTTP %d", e.Status)
	}
	return fmt.Sprintf("replicant space: %s (HTTP %d)", e.Message, e.Status)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	return c.doAuth(ctx, method, path, "", in, out)
}

func (c *Client) doAuth(ctx context.Context, method, path, token string, in, out any) error {
	if c.Budget != nil {
		if err := c.Budget.wait(ctx, method); err != nil {
			return err
		}
	}
	var body *bytes.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	} else {
		body = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct {
			Error  string `json:"error"`
			Status string `json:"status"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		msg := e.Error
		if msg == "" {
			msg = e.Status
		}
		ae := &APIError{Status: res.StatusCode, Message: msg}
		if res.StatusCode == http.StatusTooManyRequests {
			if secs, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
				ae.RetryAfter = time.Duration(secs) * time.Second
				ae.Message += fmt.Sprintf(", retry after %ds", secs)
			}
			if c.Budget != nil {
				c.Budget.pause(ae.RetryAfter)
			}
		}
		return ae
	}
	return json.NewDecoder(res.Body).Decode(out)
}
