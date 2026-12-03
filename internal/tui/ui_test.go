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
