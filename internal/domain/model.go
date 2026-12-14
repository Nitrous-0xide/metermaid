// Package domain contains MeterMaid's core quota and account models.
package domain

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Vendor identifies an AI subscription provider.
type Vendor string

const (
	VendorAnthropic Vendor = "anthropic"
	VendorOpenAI    Vendor = "openai"
)

// SupportedVendors lists providers with a concrete quota fetcher in this MVP.
var SupportedVendors = []Vendor{VendorAnthropic, VendorOpenAI}

// ParseVendor normalises and validates a vendor name.
func ParseVendor(raw string) (Vendor, error) {
	v := Vendor(strings.ToLower(strings.TrimSpace(raw)))
	for _, supported := range SupportedVendors {
		if v == supported {
			return v, nil
		}
	}
	return "", fmt.Errorf("unsupported vendor %q (supported: %s)", raw, SupportedVendorList())
}

// SupportedVendorList returns a comma-separated list of supported vendors.
func SupportedVendorList() string {
	names := make([]string, len(SupportedVendors))
	for i, v := range SupportedVendors {
		names[i] = string(v)
	}
	return strings.Join(names, ", ")
}

// QuotaWindow is one usage window for an account (for example a rolling 5-hour
// window or a monthly allowance).
//
// Unit describes what Used and Limit are measured in ("tokens", "requests",
// "usd", ...). StartsAt is the beginning of the current window and is used to
// compute elapsed time for burn-rate prediction.
type QuotaWindow struct {
	Name     string    `json:"name"`
	Used     float64   `json:"used"`
	Limit    float64   `json:"limit"`
	ResetsAt time.Time `json:"resets_at"`
	StartsAt time.Time `json:"starts_at"`
	Unit     string    `json:"unit"`
}

// Remaining returns the unused allowance in the window, never below zero.
func (w QuotaWindow) Remaining() float64 {
	remaining := w.Limit - w.Used
	if remaining < 0 || math.IsNaN(remaining) {
		return 0
	}
	return remaining
}

// Utilization returns the fraction of the window consumed (0.0-1.0+).
func (w QuotaWindow) Utilization() float64 {
	if w.Limit <= 0 {
		return 0
	}
	return w.Used / w.Limit
}

// WindowDuration returns the total configured length of the window.
func (w QuotaWindow) WindowDuration() time.Duration {
	if !w.StartsAt.IsZero() && !w.ResetsAt.IsZero() {
		return w.ResetsAt.Sub(w.StartsAt)
	}
	return 0
}

// Elapsed returns how much of the window has elapsed at now. It is not
// clamped so callers can distinguish an unstarted window.
func (w QuotaWindow) Elapsed(now time.Time) time.Duration {
	if w.StartsAt.IsZero() {
		return 0
	}
	return now.Sub(w.StartsAt)
}

// Validate checks that a quota window is internally consistent.
func (w QuotaWindow) Validate() error {
	if strings.TrimSpace(w.Name) == "" {
		return fmt.Errorf("quota window name is required")
	}
	if w.Limit <= 0 || math.IsNaN(w.Limit) || math.IsInf(w.Limit, 0) {
		return fmt.Errorf("window %q: limit must be greater than zero", w.Name)
	}
	if w.Used < 0 || math.IsNaN(w.Used) || math.IsInf(w.Used, 0) {
		return fmt.Errorf("window %q: used must be zero or greater", w.Name)
	}
	if w.ResetsAt.IsZero() {
		return fmt.Errorf("window %q: reset time is required", w.Name)
	}
	if !w.StartsAt.IsZero() && !w.StartsAt.Before(w.ResetsAt) {
		return fmt.Errorf("window %q: start time must be before reset time", w.Name)
	}
	return nil
}

// SpendCap is a hard daily spend ceiling in USD. A zero value means no cap is
// configured.
type SpendCap struct {
	DailyUSD float64 `json:"daily_usd"`
}

// Enabled reports whether a daily cap has been configured.
func (c SpendCap) Enabled() bool {
	return c.DailyUSD > 0
}

// Remaining returns the remaining daily budget after spentToday.
func (c SpendCap) Remaining(spentToday float64) float64 {
	if !c.Enabled() {
		return 0
	}
	remaining := c.DailyUSD - spentToday
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Exceeded reports whether today's spend has reached or passed the cap.
func (c SpendCap) Exceeded(spentToday float64) bool {
	return c.Enabled() && spentToday >= c.DailyUSD
}

// Headroom returns remaining daily budget as a fraction of the cap (0..1).
// It returns 1 for accounts without a cap.
func (c SpendCap) Headroom(spentToday float64) float64 {
	if !c.Enabled() {
		return 1
	}
	h := (c.DailyUSD - spentToday) / c.DailyUSD
	if h < 0 {
		return 0
	}
	if h > 1 {
		return 1
	}
	return h
}

// ProviderAccount is one configured AI subscription account and its latest
// quota windows.
type ProviderAccount struct {
	ID            int64         `json:"id"`
	Vendor        Vendor        `json:"vendor"`
	Label         string        `json:"label"`
	Windows       []QuotaWindow `json:"windows"`
	SpendCap      SpendCap      `json:"spend_cap"`
	SpendTodayUSD float64       `json:"spend_today_usd"`
	CreatedAt     time.Time     `json:"created_at"`
}

// Key returns the canonical vendor/label identifier used by the CLI.
func (a ProviderAccount) Key() string {
	return string(a.Vendor) + "/" + a.Label
}

// Validate checks the account fields before persistence.
func (a ProviderAccount) Validate() error {
	if _, err := ParseVendor(string(a.Vendor)); err != nil {
		return err
	}
	if strings.TrimSpace(a.Label) == "" {
		return fmt.Errorf("account label is required")
	}
	if a.SpendCap.DailyUSD < 0 || math.IsNaN(a.SpendCap.DailyUSD) || math.IsInf(a.SpendCap.DailyUSD, 0) {
		return fmt.Errorf("spend cap must be zero or greater")
	}
	return nil
}

// InferWindowStart returns a sensible start time for a named window when the
// usage endpoint omits starts_at.
func InferWindowStart(name string, resetsAt time.Time) time.Time {
	switch NormalizeWindowName(name) {
	case "5h":
		return resetsAt.Add(-5 * time.Hour)
	case "monthly":
		return resetsAt.AddDate(0, -1, 0)
	default:
		return time.Time{}
	}
}

// NormalizeWindowName maps vendor-specific window names to canonical names.
func NormalizeWindowName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "5h", "5-hour", "5_hour", "five_hour", "five-hour", "fivehour":
		return "5h"
	case "monthly", "month", "30d":
		return "monthly"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}
