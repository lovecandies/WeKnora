package utils

import (
	"net/http"
	"testing"
)

func TestApplyCustomHeaders_SkipReserved(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	req.Header.Set("Authorization", "Bearer original")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", "google-original")

	ApplyCustomHeaders(req, map[string]string{
		"Authorization":  "Bearer injected",
		"Content-Type":   "text/plain",
		"x-goog-api-key": "google-injected",
		"X-Trace-Id":     "trace-123",
		"X-Route":        "edge",
		"":               "empty-key-should-be-skipped",
	})

	if got := req.Header.Get("Authorization"); got != "Bearer original" {
		t.Fatalf("authorization overwritten: %q", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type overwritten: %q", got)
	}
	if got := req.Header.Get("x-goog-api-key"); got != "google-original" {
		t.Fatalf("x-goog-api-key overwritten: %q", got)
	}
	if got := req.Header.Get("X-Trace-Id"); got != "trace-123" {
		t.Fatalf("X-Trace-Id not injected: %q", got)
	}
	if got := req.Header.Get("X-Route"); got != "edge" {
		t.Fatalf("X-Route not injected: %q", got)
	}
}

func TestApplyCustomHeaders_AllowUnsetAuthHeaders(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	req.Header.Set("Content-Type", "application/json")

	ApplyCustomHeaders(req, map[string]string{
		"Authorization":  "Bearer custom",
		"api-key":        "custom-azure-key",
		"x-api-key":      "custom-anthropic-key",
		"x-goog-api-key": "custom-google-key",
		"Content-Type":   "text/plain",
	})

	if got := req.Header.Get("Authorization"); got != "Bearer custom" {
		t.Fatalf("authorization not applied: %q", got)
	}
	if got := req.Header.Get("api-key"); got != "custom-azure-key" {
		t.Fatalf("api-key not applied: %q", got)
	}
	if got := req.Header.Get("x-api-key"); got != "custom-anthropic-key" {
		t.Fatalf("x-api-key not applied: %q", got)
	}
	if got := req.Header.Get("x-goog-api-key"); got != "custom-google-key" {
		t.Fatalf("x-goog-api-key not applied: %q", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type overwritten: %q", got)
	}

	reqWithoutContentType, _ := http.NewRequest("GET", "https://example.com", nil)
	ApplyCustomHeaders(reqWithoutContentType, map[string]string{"Content-Type": "text/plain"})
	if got := reqWithoutContentType.Header.Get("Content-Type"); got != "" {
		t.Fatalf("content-type should stay reserved: %q", got)
	}
}

func TestApplyCustomHeaders_NilSafe(t *testing.T) {
	ApplyCustomHeaders(nil, map[string]string{"x": "y"})
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	ApplyCustomHeaders(req, nil)
	if len(req.Header) != 0 {
		t.Fatalf("unexpected headers added: %+v", req.Header)
	}
}
