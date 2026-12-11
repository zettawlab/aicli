package tui

import (
	"strings"
	"testing"
	"time"
)

func TestUntil(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Minute, "now"},
		{45 * time.Minute, "45m"},
		{134 * time.Minute, "2h 14m"},
		{76 * time.Hour, "3d 4h"},
	}
	for _, c := range cases {
		if got := until(time.Now().Add(c.d + 20*time.Second)); got != c.want {
			t.Errorf("until(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestUsageBarClamps(t *testing.T) {
	for _, pct := range []float64{-5, 0, 0.1, 50, 100, 150} {
		bar := usageBar(pct, 20)
		if n := strings.Count(bar, "▰") + strings.Count(bar, "▱"); n != 20 {
			t.Errorf("usageBar(%v) has %d slots, want 20", pct, n)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	for n, want := range map[int64]string{950: "950", 12_345: "12.3K", 38_759_066: "38.8M", 2_100_000_000: "2.1B"} {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{7: "7", 999: "999", 24873: "24,873", 1234567: "1,234,567"} {
		if got := formatCount(n); got != want {
			t.Errorf("formatCount(%d) = %q, want %q", n, got, want)
		}
	}
}
