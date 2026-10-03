package community

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func day(s string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02", s, time.Local)
	return t
}

func TestStreaksSkipWeekends(t *testing.T) {
	// Thu, Fri, (weekend activity ignored), Mon, Tue; then a gap; then Thu.
	dates := []time.Time{day("2026-09-24"), day("2026-09-25"), day("2026-09-26"), day("2026-09-28"), day("2026-09-29"), day("2026-10-01")}
	streak, longest := calculateStreaks(dates)
	require.Equal(t, 1, streak)
	require.Equal(t, 4, longest)
	// Saturday 2026-10-03: reference day is Friday 10-02; last activity Thursday counts.
	require.Equal(t, 1, currentStreak(dates, streak, day("2026-10-03")))
	require.Equal(t, 0, currentStreak(dates, streak, day("2026-10-06")))
	require.Equal(t, 0, currentStreak(nil, 0, day("2026-10-06")))
}

func TestHeatmapShape(t *testing.T) {
	now := day("2026-10-03") // Saturday
	start, n := heatmapRange(now, 200)
	require.Equal(t, time.Sunday, start.Weekday())
	require.Equal(t, now, start.AddDate(0, 0, n))
	counts := map[string]int{}
	for i := 0; i <= n; i++ {
		counts[start.AddDate(0, 0, i).Format("2006-01-02")] = 0
	}
	counts["2026-10-01"] = 2
	out := heatmapResult(start, n, counts)
	require.Equal(t, 2, out["total_activities"])
	weeks := out["weeks"].(int)
	require.Equal(t, (n+6)/7, weeks)
	require.Len(t, out["labels"], weeks)
	rows := out["heatmap_data"].([]map[string]any)
	require.Equal(t, "Sun", rows[0]["name"])
	thu := rows[4]["data"].([]map[string]any)
	last := thu[len(thu)-1]
	require.Equal(t, "2026-10-01", last["date"])
	require.Equal(t, "2 activities on 01 Oct", last["label"])
}

func TestChartResultBuckets(t *testing.T) {
	rows := []chartRow{{day: day("2026-09-02"), count: 2}, {day: day("2026-09-03"), count: 1}}
	b := chartResult(rows, "Daily", day("2026-09-01"), day("2026-09-04"), "Count")
	require.Len(t, b, 4)
	require.Equal(t, int64(0), b[0].value)
	require.Equal(t, int64(2), b[1].value)
	w := chartResult(rows, "Weekly", day("2026-09-01"), day("2026-09-10"), "Count")
	require.Equal(t, day("2026-09-05"), w[0].date)
	require.Equal(t, int64(3), w[0].value)
}
