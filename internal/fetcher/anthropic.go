package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

// AnthropicFetcher polls an Anthropic-compatible usage endpoint.
//
// Expected GET /v1/usage response:
//
//	{
//	  "windows": {
//	    "five_hour": {"used_tokens": 640000, "limit_tokens": 1000000,
//	                  "starts_at": "2026-12-14T15:00:00Z",
//	                  "resets_at": "2026-12-14T20:00:00Z"},
//	    "monthly":   {"used_tokens": 6250000, "limit_tokens": 12000000,
//	                  "resets_at": "2027-01-01T00:00:00Z"}
//	  },
//	  "spend_usd_today": 6.35
//	}
//
// starts_at is optional; when omitted it is inferred from resets_at.
type AnthropicFetcher struct{}

// Vendor implements Fetcher.
func (AnthropicFetcher) Vendor() domain.Vendor { return domain.VendorAnthropic }

// Fetch retrieves and parses the Anthropic usage endpoint.
func (f AnthropicFetcher) Fetch(ctx context.Context, cfg Config) (Result, error) {
	headers := map[string]string{
		"anthropic-version": "2023-06-01",
	}
	if cfg.APIKey != "" {
		headers["x-api-key"] = cfg.APIKey
	}
	body, err := getUsage(ctx, cfg, f.Vendor(), headers)
	if err != nil {
		return Result{}, err
	}
	windows, spend, err := parseAnthropicUsage(body)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Vendor:        f.Vendor(),
		FetchedAt:     time.Now().UTC(),
		SpendTodayUSD: spend,
		Windows:       windows,
	}, nil
}

type anthropicUsageResponse struct {
	Windows       map[string]anthropicWindow `json:"windows"`
	SpendUSDToday *float64                   `json:"spend_usd_today"`
}

type anthropicWindow struct {
	UsedTokens  *float64 `json:"used_tokens"`
	LimitTokens *float64 `json:"limit_tokens"`
	StartsAt    string   `json:"starts_at"`
	ResetsAt    string   `json:"resets_at"`
}

func parseAnthropicUsage(body []byte) ([]domain.QuotaWindow, float64, error) {
	var payload anthropicUsageResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, 0, fmt.Errorf("decode anthropic usage response: %w", err)
	}

	windows := make([]domain.QuotaWindow, 0, 2)
	for _, spec := range []struct {
		key       string
		canonical string
	}{
		{key: "five_hour", canonical: "5h"},
		{key: "monthly", canonical: "monthly"},
	} {
		raw, ok := payload.Windows[spec.key]
		if !ok {
			return nil, 0, fmt.Errorf("anthropic usage response missing %q window", spec.key)
		}
		win, err := parseAnthropicWindow(spec.key, spec.canonical, raw)
		if err != nil {
			return nil, 0, err
		}
		windows = append(windows, win)
	}

	spend := 0.0
	if payload.SpendUSDToday != nil {
		spend = *payload.SpendUSDToday
	}
	if spend < 0 {
		return nil, 0, fmt.Errorf("anthropic spend_usd_today must be zero or greater")
	}
	return windows, spend, nil
}

func parseAnthropicWindow(key, canonical string, raw anthropicWindow) (domain.QuotaWindow, error) {
	if raw.UsedTokens == nil {
		return domain.QuotaWindow{}, fmt.Errorf("anthropic window %q: used_tokens is required", key)
	}
	if raw.LimitTokens == nil {
		return domain.QuotaWindow{}, fmt.Errorf("anthropic window %q: limit_tokens is required", key)
	}
	if raw.ResetsAt == "" {
		return domain.QuotaWindow{}, fmt.Errorf("anthropic window %q: resets_at is required", key)
	}
	resetsAt, err := time.Parse(time.RFC3339Nano, raw.ResetsAt)
	if err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("anthropic window %q: invalid resets_at: %w", key, err)
	}
	var startsAt time.Time
	if raw.StartsAt != "" {
		startsAt, err = time.Parse(time.RFC3339Nano, raw.StartsAt)
		if err != nil {
			return domain.QuotaWindow{}, fmt.Errorf("anthropic window %q: invalid starts_at: %w", key, err)
		}
	} else {
		startsAt = domain.InferWindowStart(canonical, resetsAt)
	}

	win := domain.QuotaWindow{
		Name:     canonical,
		Used:     *raw.UsedTokens,
		Limit:    *raw.LimitTokens,
		StartsAt: startsAt.UTC(),
		ResetsAt: resetsAt.UTC(),
		Unit:     "tokens",
	}
	if err := win.Validate(); err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("anthropic window %q: %w", key, err)
	}
	return win, nil
}
