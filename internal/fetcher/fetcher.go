// Package fetcher defines the quota-fetcher interface and concrete HTTP
// implementations for Anthropic and OpenAI usage endpoints.
//
// Fetchers never read or persist environment credentials themselves. All
// endpoint URLs, tokens, and HTTP clients are injected through Config.
package fetcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

const (
	usagePath        = "/v1/usage"
	maxResponseBytes = 1 << 20
	defaultTimeout   = 10 * time.Second
)

// Config is injected into a fetcher for a single request. APIKey is held in
// memory only and is never stored by MeterMaid.
type Config struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// Result is a normalised quota observation returned by a fetcher.
type Result struct {
	Vendor        domain.Vendor
	FetchedAt     time.Time
	SpendTodayUSD float64
	Windows       []domain.QuotaWindow
}

// Fetcher polls one vendor's usage source.
type Fetcher interface {
	Vendor() domain.Vendor
	Fetch(ctx context.Context, cfg Config) (Result, error)
}

// ForVendor returns the concrete fetcher for a vendor.
func ForVendor(v domain.Vendor) (Fetcher, error) {
	switch v {
	case domain.VendorAnthropic:
		return AnthropicFetcher{}, nil
	case domain.VendorOpenAI:
		return OpenAIFetcher{}, nil
	default:
		return nil, fmt.Errorf("unsupported vendor %q (supported: %s)", v, domain.SupportedVendorList())
	}
}

func resolveURL(base string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", fmt.Errorf("usage endpoint URL is required")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid usage endpoint URL %q", base)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("unsupported endpoint scheme %q", parsed.Scheme)
	}
	trimmed := strings.TrimRight(base, "/")
	if strings.HasSuffix(trimmed, usagePath) {
		return trimmed, nil
	}
	return trimmed + usagePath, nil
}

func getUsage(ctx context.Context, cfg Config, vendor domain.Vendor, headers map[string]string) ([]byte, error) {
	endpoint, err := resolveURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build %s usage request: %w", vendor, err)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s usage: %w", vendor, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s usage response: %w", vendor, err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%s usage response exceeds %d bytes", vendor, maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		if snippet == "" {
			return nil, fmt.Errorf("%s usage endpoint returned %s", vendor, resp.Status)
		}
		return nil, fmt.Errorf("%s usage endpoint returned %s: %s", vendor, resp.Status, snippet)
	}
	return body, nil
}
