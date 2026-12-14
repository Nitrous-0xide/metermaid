package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

func mustTime(t *testing.T, raw string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("parse test time %q: %v", raw, err)
	}
	return parsed.UTC()
}

func TestParseAnthropicUsage(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantWindows []domain.QuotaWindow
		wantSpend   float64
		wantErr     string
	}{
		{
			name: "valid with explicit and inferred starts",
			body: `{
				"windows": {
					"five_hour": {
						"used_tokens": 640000,
						"limit_tokens": 1000000,
						"starts_at": "2026-12-14T15:00:00Z",
						"resets_at": "2026-12-14T20:00:00Z"
					},
					"monthly": {
						"used_tokens": 6250000,
						"limit_tokens": 12000000,
						"resets_at": "2027-01-01T00:00:00Z"
					}
				},
				"spend_usd_today": 6.35
			}`,
			wantWindows: []domain.QuotaWindow{
				{
					Name: "5h", Used: 640000, Limit: 1000000,
					StartsAt: mustTime(t, "2026-12-14T15:00:00Z"),
					ResetsAt: mustTime(t, "2026-12-14T20:00:00Z"),
					Unit:     "tokens",
				},
				{
					Name: "monthly", Used: 6250000, Limit: 12000000,
					StartsAt: mustTime(t, "2026-12-01T00:00:00Z"),
					ResetsAt: mustTime(t, "2027-01-01T00:00:00Z"),
					Unit:     "tokens",
				},
			},
			wantSpend: 6.35,
		},
		{
			name: "infers starts and defaults spend",
			body: `{
				"windows": {
					"five_hour": {"used_tokens": 10, "limit_tokens": 100, "resets_at": "2026-12-14T20:00:00+00:00"},
					"monthly": {"used_tokens": 20, "limit_tokens": 1000, "resets_at": "2027-01-01T00:00:00Z"}
				}
			}`,
			wantWindows: []domain.QuotaWindow{
				{
					Name: "5h", Used: 10, Limit: 100,
					StartsAt: mustTime(t, "2026-12-14T15:00:00Z"),
					ResetsAt: mustTime(t, "2026-12-14T20:00:00Z"),
					Unit:     "tokens",
				},
				{
					Name: "monthly", Used: 20, Limit: 1000,
					StartsAt: mustTime(t, "2026-12-01T00:00:00Z"),
					ResetsAt: mustTime(t, "2027-01-01T00:00:00Z"),
					Unit:     "tokens",
				},
			},
			wantSpend: 0,
		},
		{
			name:    "missing five_hour window",
			body:    `{"windows":{"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: `missing "five_hour"`,
		},
		{
			name:    "missing monthly window",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":10,"resets_at":"2026-12-14T20:00:00Z"}}}`,
			wantErr: `missing "monthly"`,
		},
		{
			name:    "missing used_tokens",
			body:    `{"windows":{"five_hour":{"limit_tokens":10,"resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "used_tokens is required",
		},
		{
			name:    "missing limit_tokens",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "limit_tokens is required",
		},
		{
			name:    "invalid resets_at",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":10,"resets_at":"tomorrow"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "invalid resets_at",
		},
		{
			name:    "invalid starts_at",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":10,"starts_at":"nope","resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "invalid starts_at",
		},
		{
			name:    "starts after resets",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":10,"starts_at":"2026-12-14T21:00:00Z","resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "start time must be before reset time",
		},
		{
			name:    "negative usage",
			body:    `{"windows":{"five_hour":{"used_tokens":-1,"limit_tokens":10,"resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "used must be zero or greater",
		},
		{
			name:    "zero limit",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":0,"resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`,
			wantErr: "limit must be greater than zero",
		},
		{
			name:    "negative spend",
			body:    `{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":10,"resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}},"spend_usd_today":-0.5}`,
			wantErr: "spend_usd_today",
		},
		{
			name:    "malformed json",
			body:    `{"windows":`,
			wantErr: "decode anthropic usage response",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			windows, spend, err := parseAnthropicUsage([]byte(tt.body))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("parseAnthropicUsage() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseAnthropicUsage() error = %v", err)
			}
			if !reflect.DeepEqual(windows, tt.wantWindows) {
				t.Errorf("windows = %+v, want %+v", windows, tt.wantWindows)
			}
			if spend != tt.wantSpend {
				t.Errorf("spend = %v, want %v", spend, tt.wantSpend)
			}
		})
	}
}

func TestParseOpenAIUsage(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantWindows []domain.QuotaWindow
		wantSpend   float64
		wantErr     string
	}{
		{
			name: "valid array normalized and ordered",
			body: `{
				"object": "usage",
				"windows": [
					{"name": "monthly", "used": 4100000, "limit": 10000000, "resets_at": "2027-01-01T00:00:00Z"},
					{"name": "five_hour", "used": 210000, "limit": 800000, "unit": "tokens",
					 "starts_at": "2026-12-14T12:00:00Z", "resets_at": "2026-12-14T17:00:00Z"}
				],
				"spend_usd_today": 3.10
			}`,
			wantWindows: []domain.QuotaWindow{
				{
					Name: "5h", Used: 210000, Limit: 800000,
					StartsAt: mustTime(t, "2026-12-14T12:00:00Z"),
					ResetsAt: mustTime(t, "2026-12-14T17:00:00Z"),
					Unit:     "tokens",
				},
				{
					Name: "monthly", Used: 4100000, Limit: 10000000,
					StartsAt: mustTime(t, "2026-12-01T00:00:00Z"),
					ResetsAt: mustTime(t, "2027-01-01T00:00:00Z"),
					Unit:     "tokens",
				},
			},
			wantSpend: 3.10,
		},
		{
			name: "alternate window names and custom unit",
			body: `{
				"object": "usage",
				"windows": [
					{"name": "5-hour", "used": 5, "limit": 10, "unit": "requests", "resets_at": "2026-12-14T17:00:00Z"},
					{"name": "month", "used": 50, "limit": 100, "resets_at": "2027-01-01T00:00:00Z"}
				]
			}`,
			wantWindows: []domain.QuotaWindow{
				{
					Name: "5h", Used: 5, Limit: 10,
					StartsAt: mustTime(t, "2026-12-14T12:00:00Z"),
					ResetsAt: mustTime(t, "2026-12-14T17:00:00Z"),
					Unit:     "requests",
				},
				{
					Name: "monthly", Used: 50, Limit: 100,
					StartsAt: mustTime(t, "2026-12-01T00:00:00Z"),
					ResetsAt: mustTime(t, "2027-01-01T00:00:00Z"),
					Unit:     "tokens",
				},
			},
			wantSpend: 0,
		},
		{
			name:    "missing monthly window",
			body:    `{"windows":[{"name":"5h","used":1,"limit":10,"resets_at":"2026-12-14T17:00:00Z"}]}`,
			wantErr: `missing "monthly"`,
		},
		{
			name:    "missing 5h window",
			body:    `{"windows":[{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: `missing "5h"`,
		},
		{
			name: "duplicate normalized window",
			body: `{"windows":[
				{"name":"5h","used":1,"limit":10,"resets_at":"2026-12-14T17:00:00Z"},
				{"name":"five_hour","used":2,"limit":10,"resets_at":"2026-12-14T17:00:00Z"},
				{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "duplicate",
		},
		{
			name:    "unsupported window name",
			body:    `{"windows":[{"name":"weekly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "unsupported window name",
		},
		{
			name:    "missing used",
			body:    `{"windows":[{"name":"5h","limit":10,"resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "used is required",
		},
		{
			name:    "missing limit",
			body:    `{"windows":[{"name":"5h","used":1,"resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "limit is required",
		},
		{
			name:    "invalid resets_at",
			body:    `{"windows":[{"name":"5h","used":1,"limit":10,"resets_at":"bad"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "invalid resets_at",
		},
		{
			name:    "invalid starts_at",
			body:    `{"windows":[{"name":"5h","used":1,"limit":10,"starts_at":"bad","resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "invalid starts_at",
		},
		{
			name:    "starts after resets",
			body:    `{"windows":[{"name":"5h","used":1,"limit":10,"starts_at":"2026-12-14T18:00:00Z","resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "start time must be before reset time",
		},
		{
			name:    "negative usage",
			body:    `{"windows":[{"name":"5h","used":-1,"limit":10,"resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "used must be zero or greater",
		},
		{
			name:    "zero limit",
			body:    `{"windows":[{"name":"5h","used":1,"limit":0,"resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}]}`,
			wantErr: "limit must be greater than zero",
		},
		{
			name:    "negative spend",
			body:    `{"windows":[{"name":"5h","used":1,"limit":10,"resets_at":"2026-12-14T17:00:00Z"},{"name":"monthly","used":1,"limit":10,"resets_at":"2027-01-01T00:00:00Z"}],"spend_usd_today":-1}`,
			wantErr: "spend_usd_today",
		},
		{
			name:    "malformed json",
			body:    `[`,
			wantErr: "decode openai usage response",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			windows, spend, err := parseOpenAIUsage([]byte(tt.body))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("parseOpenAIUsage() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseOpenAIUsage() error = %v", err)
			}
			if !reflect.DeepEqual(windows, tt.wantWindows) {
				t.Errorf("windows = %+v, want %+v", windows, tt.wantWindows)
			}
			if spend != tt.wantSpend {
				t.Errorf("spend = %v, want %v", spend, tt.wantSpend)
			}
		})
	}
}

func TestFetchHTTP(t *testing.T) {
	anthropicPayload := `{
		"windows": {
			"five_hour": {"used_tokens": 640000, "limit_tokens": 1000000, "starts_at": "2026-12-14T15:00:00Z", "resets_at": "2026-12-14T20:00:00Z"},
			"monthly": {"used_tokens": 6250000, "limit_tokens": 12000000, "resets_at": "2027-01-01T00:00:00Z"}
		},
		"spend_usd_today": 6.35
	}`
	openAIPayload := `{
		"object": "usage",
		"windows": [
			{"name": "5h", "used": 210000, "limit": 800000, "starts_at": "2026-12-14T12:00:00Z", "resets_at": "2026-12-14T17:00:00Z"},
			{"name": "monthly", "used": 4100000, "limit": 10000000, "resets_at": "2027-01-01T00:00:00Z"}
		],
		"spend_usd_today": 3.10
	}`

	tests := []struct {
		name       string
		fetcher    Fetcher
		payload    string
		wantVendor domain.Vendor
		wantSpend  float64
		checkReq   func(t *testing.T, r *http.Request)
	}{
		{
			name:       "anthropic",
			fetcher:    AnthropicFetcher{},
			payload:    anthropicPayload,
			wantVendor: domain.VendorAnthropic,
			wantSpend:  6.35,
			checkReq: func(t *testing.T, r *http.Request) {
				if got := r.Header.Get("x-api-key"); got != "injected-token" {
					t.Errorf("x-api-key = %q", got)
				}
				if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
					t.Errorf("anthropic-version = %q", got)
				}
			},
		},
		{
			name:       "openai",
			fetcher:    OpenAIFetcher{},
			payload:    openAIPayload,
			wantVendor: domain.VendorOpenAI,
			wantSpend:  3.10,
			checkReq: func(t *testing.T, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer injected-token" {
					t.Errorf("Authorization = %q", got)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("method = %s, want GET", r.Method)
				}
				if r.URL.Path != "/v1/usage" {
					t.Errorf("path = %s, want /v1/usage", r.URL.Path)
				}
				if got := r.Header.Get("Accept"); got != "application/json" {
					t.Errorf("Accept = %q", got)
				}
				tt.checkReq(t, r)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.payload))
			}))
			defer server.Close()

			before := time.Now().UTC()
			res, err := tt.fetcher.Fetch(context.Background(), Config{
				BaseURL:    server.URL,
				APIKey:     "injected-token",
				HTTPClient: server.Client(),
			})
			if err != nil {
				t.Fatalf("Fetch() error = %v", err)
			}
			if res.Vendor != tt.wantVendor {
				t.Errorf("Vendor = %q, want %q", res.Vendor, tt.wantVendor)
			}
			if len(res.Windows) != 2 {
				t.Fatalf("windows len = %d, want 2", len(res.Windows))
			}
			if res.Windows[0].Name != "5h" || res.Windows[1].Name != "monthly" {
				t.Errorf("window order = %q, %q", res.Windows[0].Name, res.Windows[1].Name)
			}
			if res.SpendTodayUSD != tt.wantSpend {
				t.Errorf("spend = %v, want %v", res.SpendTodayUSD, tt.wantSpend)
			}
			if res.FetchedAt.Before(before.Add(-time.Second)) || res.FetchedAt.After(time.Now().UTC().Add(time.Second)) {
				t.Errorf("FetchedAt = %v outside expected range", res.FetchedAt)
			}
		})
	}
}

func TestFetchErrors(t *testing.T) {
	t.Run("non-2xx status", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "slow down", http.StatusTooManyRequests)
		}))
		defer server.Close()
		_, err := AnthropicFetcher{}.Fetch(context.Background(), Config{BaseURL: server.URL})
		if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "slow down") {
			t.Fatalf("Fetch() error = %v, want status and body", err)
		}
	})

	t.Run("malformed response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not json"))
		}))
		defer server.Close()
		_, err := OpenAIFetcher{}.Fetch(context.Background(), Config{BaseURL: server.URL})
		if err == nil || !strings.Contains(err.Error(), "decode openai usage response") {
			t.Fatalf("Fetch() error = %v", err)
		}
	})

	t.Run("missing endpoint", func(t *testing.T) {
		_, err := AnthropicFetcher{}.Fetch(context.Background(), Config{})
		if err == nil || !strings.Contains(err.Error(), "endpoint URL is required") {
			t.Fatalf("Fetch() error = %v", err)
		}
	})

	t.Run("invalid scheme", func(t *testing.T) {
		_, err := AnthropicFetcher{}.Fetch(context.Background(), Config{BaseURL: "ftp://example.test"})
		if err == nil || !strings.Contains(err.Error(), "unsupported endpoint scheme") {
			t.Fatalf("Fetch() error = %v", err)
		}
	})

	t.Run("response too large", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+1)))
		}))
		defer server.Close()
		_, err := AnthropicFetcher{}.Fetch(context.Background(), Config{BaseURL: server.URL})
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("Fetch() error = %v", err)
		}
	})

	t.Run("full usage URL accepted", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/usage" {
				t.Errorf("path = %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"windows":{"five_hour":{"used_tokens":1,"limit_tokens":10,"resets_at":"2026-12-14T20:00:00Z"},"monthly":{"used_tokens":1,"limit_tokens":10,"resets_at":"2027-01-01T00:00:00Z"}}}`))
		}))
		defer server.Close()
		res, err := AnthropicFetcher{}.Fetch(context.Background(), Config{BaseURL: server.URL + "/v1/usage"})
		if err != nil || len(res.Windows) != 2 {
			t.Fatalf("Fetch() result = %+v, err = %v", res, err)
		}
	})
}

func TestForVendor(t *testing.T) {
	f, err := ForVendor(domain.VendorAnthropic)
	if err != nil || f.Vendor() != domain.VendorAnthropic {
		t.Fatalf("ForVendor(anthropic) = %v, %v", f, err)
	}
	f, err = ForVendor(domain.VendorOpenAI)
	if err != nil || f.Vendor() != domain.VendorOpenAI {
		t.Fatalf("ForVendor(openai) = %v, %v", f, err)
	}
	if _, err := ForVendor(domain.Vendor("copilot")); err == nil {
		t.Fatal("ForVendor(copilot) should fail")
	}
}
