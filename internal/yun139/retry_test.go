package yun139

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestErrorClassification(t *testing.T) {
	if !isUnauthorized(&APIError{HTTPStatus: 401}) {
		t.Error("401 should be unauthorized")
	}
	if isUnauthorized(&APIError{HTTPStatus: 500}) {
		t.Error("500 should not be unauthorized")
	}
	if isUnauthorized(errors.New("net")) {
		t.Error("bare error should not be unauthorized")
	}
	if !isServerTransient(&APIError{HTTPStatus: 500}) || !isServerTransient(&APIError{HTTPStatus: 503}) {
		t.Error("5xx should be server-transient")
	}
	if !isServerTransient(&APIError{HTTPStatus: 429}) {
		t.Error("429 should be server-transient")
	}
	if isServerTransient(&APIError{HTTPStatus: 400}) {
		t.Error("400 should not be retried")
	}
	// Bare network errors are intentionally NOT server-transient (create isn't idempotent).
	if isServerTransient(errors.New("connection reset")) {
		t.Error("bare network error must not be classified server-transient")
	}
}

type mockRT struct {
	calls int
	fn    func(n int) (int, string)
}

func (m *mockRT) RoundTrip(r *http.Request) (*http.Response, error) {
	m.calls++
	code, body := m.fn(m.calls)
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func newMockClient(rt http.RoundTripper) *Client {
	auth := base64.StdEncoding.EncodeToString([]byte("pc:15200000000:tok|a|b|9999999999999"))
	c := &Client{
		authorization: auth,
		personalHost:  "http://mock",
		http:          &http.Client{Transport: rt},
		log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	_ = c.parseAuthorization()
	return c
}

func TestRequestRetriesServerTransient(t *testing.T) {
	rt := &mockRT{fn: func(n int) (int, string) {
		if n < 3 {
			return 500, `{"success":false}`
		}
		return 200, `{"success":true}`
	}}
	c := newMockClient(rt)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.request(ctx, http.MethodPost, "http://mock/x", headerModeApp, map[string]any{}, nil); err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	if rt.calls != 3 {
		t.Fatalf("expected 3 attempts (2 retries), got %d", rt.calls)
	}
}

func TestRequestDoesNotRetryPermanent(t *testing.T) {
	rt := &mockRT{fn: func(n int) (int, string) {
		return 400, `{"success":false,"code":"bad_request"}`
	}}
	c := newMockClient(rt)
	if err := c.request(context.Background(), http.MethodPost, "http://mock/x", headerModeApp, map[string]any{}, nil); err == nil {
		t.Fatal("expected permanent error")
	}
	if rt.calls != 1 {
		t.Fatalf("permanent 4xx must not retry; got %d attempts", rt.calls)
	}
}

func TestRequestGivesUpAfterMaxAttempts(t *testing.T) {
	rt := &mockRT{fn: func(n int) (int, string) {
		return 503, `{"success":false}`
	}}
	c := newMockClient(rt)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.request(ctx, http.MethodPost, "http://mock/x", headerModeApp, map[string]any{}, nil); err == nil {
		t.Fatal("expected failure after exhausting retries")
	}
	if rt.calls != 3 {
		t.Fatalf("expected 3 attempts total, got %d", rt.calls)
	}
}
