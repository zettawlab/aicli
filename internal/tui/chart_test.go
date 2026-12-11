package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/zettawlab/aicli/internal/rtk"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(s string) string { return ansiRE.ReplaceAllString(s, "") }

func TestDailySeriesFillsGaps(t *testing.T) {
	today := time.Date(2026, 12, 11, 15, 0, 0, 0, time.Local)
	s := &rtk.Savings{Daily: []rtk.Day{
		{Date: "2026-12-01", SavedTokens: 9}, // outside a 7-day window
		{Date: "2026-12-09", SavedTokens: 5},
		{Date: "2026-12-11", SavedTokens: 7},
	}}
	got := dailySeries(s, 7, today)
	want := []int64{0, 0, 0, 0, 5, 0, 7}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("series = %v, want %v", got, want)
		}
	}
}

func TestBarChartShape(t *testing.T) {
	lines := barChart([]int64{0, 1, 100}, 2)
	if len(lines) != 3 {
		t.Fatalf("want 2 bar rows + axis, got %d", len(lines))
	}
	top, bottom := []rune(plain(lines[0])), []rune(plain(lines[1]))
	// columns at 0, 2, 4: empty, tiny, peak
	if top[0] != ' ' || bottom[0] != ' ' {
		t.Errorf("zero day drew a bar: %q / %q", lines[0], lines[1])
	}
	if top[2] != ' ' || bottom[2] == ' ' {
		t.Errorf("tiny non-zero day must show a low block: %q / %q", plain(lines[0]), plain(lines[1]))
	}
	if top[4] != '█' || bottom[4] != '█' {
		t.Errorf("peak must fill the chart: %q / %q", plain(lines[0]), plain(lines[1]))
	}
	if got := len([]rune(plain(lines[2]))); got != 5 {
		t.Errorf("axis width = %d, want 5", got)
	}
}

func TestChartDaysFor(t *testing.T) {
	for w, want := range map[int]int{200: chartDays, 66: 26, 20: 0} {
		if got := chartDaysFor(w); got != want {
			t.Errorf("chartDaysFor(%d) = %d, want %d", w, got, want)
		}
	}
}

func TestCompressionMeter(t *testing.T) {
	m := plain(compressionMeter(&rtk.Savings{InputTokens: 100, SavedTokens: 50}, 10))
	if !strings.HasPrefix(m, "▰▰▰▰▰▱▱▱▱▱") || !strings.Contains(m, "50% cut") {
		t.Fatalf("meter = %q", m)
	}
	if !strings.Contains(plain(compressionMeter(&rtk.Savings{}, 10)), "no data") {
		t.Fatal("empty savings should say so")
	}
}

func TestSavingsChartSkipsWithoutDaily(t *testing.T) {
	if viewSavingsChart(&rtk.Savings{}, time.Now(), 30) != "" {
		t.Fatal("no daily data must render nothing")
	}
	s := &rtk.Savings{Daily: []rtk.Day{}}
	if !strings.Contains(plain(viewSavingsChart(s, time.Now(), 30)), "nothing saved lately") {
		t.Fatal("empty window should explain itself")
	}
}
