// chart.go draws the terminal graphics shared by the usage and cache tabs:
// a daily bar chart, and the cache tab's compression meter (what rtk passes
// on vs. what it cuts).
package tui

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/rtk"
)

// chartDays is how many days the bar chart covers at most; narrower panes
// show fewer recent days.
const chartDays = 30

// chartMinDays is the fewest days worth charting.
const chartMinDays = 7

// chartRows is the bar chart height in text rows; each row has 8 levels.
const chartRows = 4

// barLevels are the partial block glyphs for 1/8 … 8/8 of a cell.
var barLevels = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// compressionMeter shows input tokens split into what reached the agent
// (dim) and what rtk cut (brand color), with the saved share as a label.
//
//	▰▰▰▰▰▰▰▰▰▰▰▰▱▱▱▱▱▱▱▱  57% cut
func compressionMeter(s *rtk.Savings, slots int) string {
	if s.InputTokens <= 0 {
		return DimStyle.Render(strings.Repeat("▱", slots)) + DimStyle.Render("  no data yet")
	}
	pct := min(max(float64(s.SavedTokens)/float64(s.InputTokens)*100, 0), 100)
	cut := int(pct/100*float64(slots) + 0.5)
	if pct > 0 && cut == 0 {
		cut = 1
	}
	return BannerStyle.Render(strings.Repeat("▰", cut)) +
		DimStyle.Render(strings.Repeat("▱", slots-cut)) +
		"  " + CodeStyle.Render(fmt.Sprintf("%.0f%%", pct)) + DimStyle.Render(" cut")
}

// dailySeries is saved tokens for the last n days ending today, oldest
// first; days rtk didn't report are 0.
func dailySeries(s *rtk.Savings, n int, today time.Time) []int64 {
	byDay := s.DailySaved()
	out := make([]int64, n)
	for i := range n {
		d := today.AddDate(0, 0, i-(n-1)).Format("2006-01-02")
		out[i] = byDay[d]
	}
	return out
}

// barChart renders values as vertical bars, rows tall, each bar one column
// with a space between. Bars use a sqrt scale so a single huge day doesn't
// flatten the rest, and any non-zero day shows at least the lowest block.
// A dim baseline sits under every column so empty days still read as days.
func barChart(vals []int64, rows int) []string {
	var peak int64
	for _, v := range vals {
		peak = max(peak, v)
	}
	levels := rows * len(barLevels)
	heights := make([]int, len(vals))
	for i, v := range vals {
		if v <= 0 || peak <= 0 {
			continue
		}
		h := int(math.Round(math.Sqrt(float64(v)/float64(peak)) * float64(levels)))
		heights[i] = max(h, 1)
	}

	lines := make([]string, rows+1)
	for r := range rows {
		// row 0 is the top; floor is how many levels lie below this row
		floor := (rows - 1 - r) * len(barLevels)
		var b strings.Builder
		for i, h := range heights {
			if i > 0 {
				b.WriteByte(' ')
			}
			switch fill := h - floor; {
			case fill <= 0:
				b.WriteByte(' ')
			case fill >= len(barLevels):
				b.WriteRune(barLevels[len(barLevels)-1])
			default:
				b.WriteRune(barLevels[fill-1])
			}
		}
		lines[r] = BannerStyle.Render(b.String())
	}
	lines[rows] = DividerStyle.Render(strings.Repeat("─", max(len(vals)*2-1, 1)))
	return lines
}

// chartDaysFor is how many days fit in width columns: two columns per day,
// plus the indent and the peak label; 0 when fewer than chartMinDays fit.
func chartDaysFor(width int) int {
	const chrome = 2 + 12 // indent + "  999.9M peak"
	n := min((width-chrome+1)/2, chartDays)
	if n < chartMinDays {
		return 0
	}
	return n
}

// dailyChart describes one "last N days" chart.
type dailyChart struct {
	// vals is one value per day, oldest first, ending today.
	vals []int64
	// unit names what is counted ("tokens", "saved"); it follows the total.
	unit string
	// empty explains an all-zero series.
	empty string
	// format renders a value for the total and peak labels.
	format func(int64) string
}

// chartHeight is the rows viewDailyChart takes: header, bars, axis, labels.
const chartHeight = 1 + chartRows + 2

// viewDailyChart renders the chart: a header with the total and active
// days, bars with the peak marked on the top row, and date labels under the
// axis. today anchors the labels.
func viewDailyChart(c dailyChart, today time.Time) string {
	days := len(c.vals)
	var peak, total int64
	active := 0
	for _, v := range c.vals {
		peak = max(peak, v)
		total += v
		if v > 0 {
			active++
		}
	}
	format := c.format
	if format == nil {
		format = formatTokens
	}

	var b strings.Builder
	b.WriteString("  " + DimStyle.Render(fmt.Sprintf("last %d days  ", days)) + CodeStyle.Render(format(total)) +
		DimStyle.Render(fmt.Sprintf(" %s · %d active days", c.unit, active)) + "\n")
	if total == 0 {
		b.WriteString("  " + DimStyle.Render(c.empty) + "\n")
		return b.String()
	}
	for i, l := range barChart(c.vals, chartRows) {
		suffix := ""
		if i == 0 {
			suffix = DimStyle.Render("  " + format(peak) + " peak")
		}
		b.WriteString("  " + l + suffix + "\n")
	}
	// axis labels: first day left, "today" right, across the bar width
	width := days*2 - 1
	start := today.AddDate(0, 0, -(days - 1)).Format("Jan 2")
	gap := max(width-len(start)-len("today"), 1)
	b.WriteString("  " + DimStyle.Render(start+strings.Repeat(" ", gap)+"today") + "\n")
	return b.String()
}

// viewSavingsChart is rtk's saved tokens per day. Empty when rtk reported no
// daily data or days < chartMinDays.
func viewSavingsChart(s *rtk.Savings, today time.Time, days int) string {
	if s.Daily == nil || days < chartMinDays {
		return ""
	}
	return viewDailyChart(dailyChart{
		vals:  dailySeries(s, days, today),
		unit:  "saved",
		empty: "nothing saved lately — agents aren't using rtk",
	}, today)
}

// historySeries is tokens per local day for the last n days ending today,
// oldest first, from the server's daily buckets; days without a bucket are 0.
func historySeries(h *auth.UsageHistory, n int, today time.Time) []int64 {
	byDay := make(map[string]int64, len(h.Data))
	for _, b := range h.Data {
		// buckets are aligned to local midnight (tz=localTZ), so the start
		// instant in local time names the day
		byDay[b.From.In(today.Location()).Format("2006-01-02")] += b.Tokens()
	}
	out := make([]int64, n)
	for i := range n {
		out[i] = byDay[today.AddDate(0, 0, i-(n-1)).Format("2006-01-02")]
	}
	return out
}

// localTZ is this machine's IANA time zone name, so server buckets line up
// with local days; "" (server default, UTC) when it can't be determined.
func localTZ() string {
	if tz := os.Getenv("TZ"); tz != "" && !strings.HasPrefix(tz, ":") {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if name := time.Local.String(); name != "Local" && name != "" {
		return name
	}
	// macOS and most Linux: /etc/localtime → …/zoneinfo/Area/City
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, after, ok := strings.Cut(target, "zoneinfo/"); ok {
			if _, err := time.LoadLocation(after); err == nil {
				return after
			}
		}
	}
	return ""
}
