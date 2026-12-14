package domain

import (
	"testing"
	"time"
)

func TestParseVendor(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Vendor
		wantErr bool
	}{
		{name: "anthropic", input: "anthropic", want: VendorAnthropic},
		{name: "openai mixed case", input: " Open_AI ", wantErr: true},
		{name: "openai", input: "OpenAI", want: VendorOpenAI},
		{name: "unsupported", input: "copilot", wantErr: true},
		{name: "empty", input: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseVendor(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseVendor(%q) error = nil, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseVendor(%q) error = %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("ParseVendor(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestQuotaWindowMath(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	w := QuotaWindow{
		Name:     "5h",
		Used:     750,
		Limit:    1000,
		StartsAt: now.Add(-3 * time.Hour),
		ResetsAt: now.Add(2 * time.Hour),
		Unit:     "tokens",
	}
	if got := w.Remaining(); got != 250 {
		t.Errorf("Remaining() = %v, want 250", got)
	}
	if got := w.Utilization(); got != 0.75 {
		t.Errorf("Utilization() = %v, want 0.75", got)
	}
	if got := w.Elapsed(now); got != 3*time.Hour {
		t.Errorf("Elapsed() = %v, want 3h", got)
	}
	if got := w.WindowDuration(); got != 5*time.Hour {
		t.Errorf("WindowDuration() = %v, want 5h", got)
	}

	over := QuotaWindow{Used: 1200, Limit: 1000}
	if got := over.Remaining(); got != 0 {
		t.Errorf("over-limit Remaining() = %v, want 0", got)
	}
}

func TestSpendCap(t *testing.T) {
	cap := SpendCap{DailyUSD: 10}
	if !cap.Enabled() {
		t.Fatal("cap with DailyUSD=10 should be enabled")
	}
	if cap.Exceeded(9.99) {
		t.Error("cap should not be exceeded at $9.99")
	}
	if !cap.Exceeded(10) {
		t.Error("cap should be exceeded at exactly $10")
	}
	if got := cap.Remaining(12); got != 0 {
		t.Errorf("Remaining(12) = %v, want 0", got)
	}
	if got := cap.Headroom(4); got != 0.6 {
		t.Errorf("Headroom(4) = %v, want 0.6", got)
	}
	none := SpendCap{}
	if none.Enabled() || none.Exceeded(1000) {
		t.Error("zero cap should be disabled and never exceeded")
	}
}

func TestNormalizeWindowName(t *testing.T) {
	tests := map[string]string{
		"five_hour":   "5h",
		"5-hour":      "5h",
		"5h":          "5h",
		"monthly":     "monthly",
		"month":       "monthly",
		"  MONTHLY  ": "monthly",
		"weekly":      "weekly",
	}
	for input, want := range tests {
		if got := NormalizeWindowName(input); got != want {
			t.Errorf("NormalizeWindowName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestInferWindowStart(t *testing.T) {
	reset := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := InferWindowStart("five_hour", reset); !got.Equal(reset.Add(-5 * time.Hour)) {
		t.Errorf("5h inferred start = %v", got)
	}
	if got := InferWindowStart("monthly", reset); !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("monthly inferred start = %v", got)
	}
	if got := InferWindowStart("custom", reset); !got.IsZero() {
		t.Errorf("custom inferred start = %v, want zero", got)
	}
}
