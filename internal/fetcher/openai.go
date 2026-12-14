package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nitrous/metermaid/internal/domain"
)

// OpenAIFetcher polls an OpenAI-compatible usage endpoint.
//
// Expected GET /v1/usage response:
//
//	{
//	  "object": "usage",
//	  "windows": [
//	    {"name": "5h", "used": 210000, "limit": 800000, "unit": "tokens",
//	     "starts_at": "2026-12-14T12:00:00Z",
//	     "resets_at": "2026-12-14T17:00:00Z"},
//	    {"name": "monthly", "used": 4100000, "limit": 10000000,
//	     "resets_at": "2027-01-01T00:00:00Z"}
//	  ],
//	  "spend_usd_today": 3.10
//	}
//
// starts_at is optional; unit defaults to "tokens".
type OpenAIFetcher struct{}

// Vendor implements Fetcher.
func (OpenAIFetcher) Vendor() domain.Vendor { return domain.VendorOpenAI }

// Fetch retrieves and parses the OpenAI usage endpoint.
func (f OpenAIFetcher) Fetch(ctx context.Context, cfg Config) (Result, error) {
	headers := map[string]string{}
	if cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + cfg.APIKey
	}
	body, err := getUsage(ctx, cfg, f.Vendor(), headers)
	if err != nil {
		return Result{}, err
	}
	windows, spend, err := parseOpenAIUsage(body)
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

type openAIUsageResponse struct {
	Object        string         `json:"object"`
	Windows       []openAIWindow `json:"windows"`
	SpendUSDToday *float64       `json:"spend_usd_today"`
}

type openAIWindow struct {
	Name     string   `json:"name"`
	Used     *float64 `json:"used"`
	Limit    *float64 `json:"limit"`
	Unit     string   `json:"unit"`
	StartsAt string   `json:"starts_at"`
	ResetsAt string   `json:"resets_at"`
}

func parseOpenAIUsage(body []byte) ([]domain.QuotaWindow, float64, error) {
	var payload openAIUsageResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, 0, fmt.Errorf("decode openai usage response: %w", err)
	}

	parsed := make(map[string]domain.QuotaWindow, len(payload.Windows))
	for i, raw := range payload.Windows {
		canonical := domain.NormalizeWindowName(raw.Name)
		if canonical != "5h" && canonical != "monthly" {
			return nil, 0, fmt.Errorf("openai window[%d]: unsupported window name %q", i, raw.Name)
		}
		if _, exists := parsed[canonical]; exists {
			return nil, 0, fmt.Errorf("openai usage response has duplicate %q window", canonical)
		}
		win, err := parseOpenAIWindow(i, raw.Name, canonical, raw)
		if err != nil {
			return nil, 0, err
		}
		parsed[canonical] = win
	}

	windows := make([]domain.QuotaWindow, 0, 2)
	for _, canonical := range []string{"5h", "monthly"} {
		win, ok := parsed[canonical]
		if !ok {
			return nil, 0, fmt.Errorf("openai usage response missing %q window", canonical)
		}
		windows = append(windows, win)
	}

	spend := 0.0
	if payload.SpendUSDToday != nil {
		spend = *payload.SpendUSDToday
	}
	if spend < 0 {
		return nil, 0, fmt.Errorf("openai spend_usd_today must be zero or greater")
	}
	return windows, spend, nil
}

func parseOpenAIWindow(index int, rawName, canonical string, raw openAIWindow) (domain.QuotaWindow, error) {
	if raw.Used == nil {
		return domain.QuotaWindow{}, fmt.Errorf("openai window %q: used is required", rawName)
	}
	if raw.Limit == nil {
		return domain.QuotaWindow{}, fmt.Errorf("openai window %q: limit is required", rawName)
	}
	if raw.ResetsAt == "" {
		return domain.QuotaWindow{}, fmt.Errorf("openai window %q: resets_at is required", rawName)
	}
	resetsAt, err := time.Parse(time.RFC3339Nano, raw.ResetsAt)
	if err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("openai window %q: invalid resets_at: %w", rawName, err)
	}
	var startsAt time.Time
	if raw.StartsAt != "" {
		startsAt, err = time.Parse(time.RFC3339Nano, raw.StartsAt)
		if err != nil {
			return domain.QuotaWindow{}, fmt.Errorf("openai window %q: invalid starts_at: %w", rawName, err)
		}
	} else {
		startsAt = domain.InferWindowStart(canonical, resetsAt)
	}
	unit := raw.Unit
	if unit == "" {
		unit = "tokens"
	}

	win := domain.QuotaWindow{
		Name:     canonical,
		Used:     *raw.Used,
		Limit:    *raw.Limit,
		StartsAt: startsAt.UTC(),
		ResetsAt: resetsAt.UTC(),
		Unit:     unit,
	}
	if err := win.Validate(); err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("openai window[%d] %q: %w", index, rawName, err)
	}
	return win, nil
}
