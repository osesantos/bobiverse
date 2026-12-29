package replicant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T, h http.HandlerFunc) *Client {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &Client{BaseURL: s.URL, HTTP: s.Client()}
}

func TestRegisterSendsBody(t *testing.T) {
	var got map[string]string
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/accounts" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request %s %s auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"message":"Verification email sent."}`))
	})
	msg, err := c.Register(context.Background(), "bob@example.com", "Bob", "Europe/Lisbon")
	if err != nil || msg != "Verification email sent." {
		t.Fatalf("Register = %q, %v", msg, err)
	}
	if got["email"] != "bob@example.com" || got["name"] != "Bob" || got["timezone"] != "Europe/Lisbon" {
		t.Fatalf("body = %v", got)
	}
}

func TestRecover(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts/recover" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"message":"If that email exists, a verification link has been sent"}`))
	})
	if msg, err := c.Recover(context.Background(), "bob@example.com"); err != nil || msg == "" {
		t.Fatalf("Recover = %q, %v", msg, err)
	}
}

func TestVerifyFromLink(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts/verify/abc123" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"api_token":"fake-token","message":"ok","replicant":{"name":"bob-1","replicant_code":"C2AF4A82"}}`))
	})
	v, err := c.Verify(context.Background(), "https://api.replicant.space/v1/accounts/verify/abc123/?x=1")
	if err != nil || v.Token != "fake-token" || v.ReplicantCode != "C2AF4A82" || v.ReplicantName != "bob-1" {
		t.Fatalf("Verify = %+v, %v", v, err)
	}
}

func TestErrorEnvelope(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "47")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":429,"status":"Too Many Requests"}`))
	})
	_, err := c.Recover(context.Background(), "x@y")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 429 || ae.Message != "Too Many Requests, retry after 47s" || ae.RetryAfter != 47*time.Second {
		t.Fatalf("err = %v", err)
	}
}

func TestExpiredLink(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"error":"Verification link expired"}`))
	})
	if _, err := c.Verify(context.Background(), "tok"); err == nil || err.Error() != "replicant space: Verification link expired (HTTP 410)" {
		t.Fatalf("err = %v", err)
	}
}

func TestVerificationToken(t *testing.T) {
	for in, want := range map[string]string{
		"abc":                                      "abc",
		"  abc \n":                                 "abc",
		"https://h/v1/accounts/verify/abc":         "abc",
		"https://h/v1/accounts/verify/abc/":        "abc",
		"https://h/verify/abc?utm=1#x":             "abc",
		"https://replicant.space/verify?token=abc": "abc",
		"": "",
	} {
		if got := VerificationToken(in); got != want {
			t.Errorf("VerificationToken(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRealAPIIsBlockedInTests(t *testing.T) {
	c := New()
	c.HTTP.Transport = nil
	if _, err := c.Recover(context.Background(), "nobody@example.com"); err == nil || !strings.Contains(err.Error(), "only loopback") {
		t.Fatalf("expected the guard to block the real API, got %v", err)
	}
}

func TestMeSendsBearer(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts/me" || r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Errorf("unexpected %s auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"email":"bob@example.com","name":"Bob","timezone":"Europe/London","replicants":[{"replicant_code":"C2AF4A82","name":"bob-1","current_star":"SOL"}],"extra":1}`))
	})
	me, err := c.Me(context.Background(), " fake-token\n")
	if err != nil || me.Email != "bob@example.com" || len(me.Replicants) != 1 || me.Replicants[0].Code != "C2AF4A82" {
		t.Fatalf("Me = %+v, %v", me, err)
	}
}

func TestIsStatus(t *testing.T) {
	err := error(&APIError{Status: 404})
	if !IsStatus(err, 410, 404) || IsStatus(err, 401) || IsStatus(errors.New("x"), 404) {
		t.Fatal("IsStatus wrong")
	}
}

func TestGetAddsQueryAndBearer(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" || r.URL.Query().Get("limit") != "50" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"events":[]}`))
	})
	var out map[string]any
	if err := c.Get(context.Background(), "tok", "/v1/events", url.Values{"limit": {"50"}}, &out); err != nil {
		t.Fatal(err)
	}
}

func TestMarkReadPostsIDs(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string][]int64
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages/read" || r.Header.Get("Authorization") != "Bearer tok" || len(body["ids"]) != 1 || body["ids"][0] != 1424618 {
			t.Errorf("unexpected %s %s %v", r.Method, r.URL.Path, body)
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	if err := c.MarkRead(context.Background(), "tok", []int64{1424618}); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetPausesEveryCallAfter429(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var hits int
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	c.Budget = NewBudget(func() time.Time { return now })
	_ = c.Get(context.Background(), "tok", "/v1/events", nil, &struct{}{})
	err := c.MarkRead(context.Background(), "tok", []int64{1})
	var ae *APIError
	if hits != 1 || !errors.As(err, &ae) || ae.Status != 429 || !ae.Local {
		t.Fatalf("after a 429 the next call, read or action, must not reach the server (hits=%d, err=%v)", hits, err)
	}
	now = now.Add(31 * time.Second)
	_ = c.Get(context.Background(), "tok", "/v1/events", nil, &struct{}{})
	if hits != 2 {
		t.Fatal("calls should resume after Retry-After")
	}
}

func TestBudgetCountsBucketsSeparately(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	c := server(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	c.Budget = NewBudget(func() time.Time { return now })
	for range 3 {
		_ = c.Get(context.Background(), "tok", "/v1/events", nil, &struct{}{})
	}
	_ = c.MarkRead(context.Background(), "tok", []int64{1})
	if r, a := c.Usage(); r != 3 || a != 1 {
		t.Fatalf("usage = %d reads, %d actions", r, a)
	}
	now = now.Add(61 * time.Second)
	if r, a := c.Usage(); r != 0 || a != 0 {
		t.Fatal("usage should only count the last minute")
	}
}

func TestBudgetSpacesBursts(t *testing.T) {
	b := NewBudget(time.Now)
	start := time.Now()
	for range 6 {
		if err := b.wait(context.Background(), http.MethodPost); err != nil {
			t.Fatal(err)
		}
	}
	if time.Since(start) < 3*time.Second {
		t.Fatal("6 actions with a burst of 3 should take about 3.6s")
	}
}

func TestBudgetLetsASystemLoadAtOnce(t *testing.T) {
	b := NewBudget(time.Now)
	start := time.Now()
	for range 10 {
		if err := b.wait(context.Background(), http.MethodGet); err != nil {
			t.Fatal(err)
		}
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("ten reads, a whole system, should go out without waiting")
	}
	_ = b.wait(context.Background(), http.MethodGet)
	if time.Since(start) < 400*time.Millisecond {
		t.Fatal("the eleventh read should wait for the rate")
	}
}
