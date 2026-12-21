package web

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gnarayyan/coursetrack/internal/store"
)

// HeatCell is one day in the activity heatmap.
type HeatCell struct {
	Date   time.Time
	Ms     int64
	Level  int // 0 none … 4 goal met (or top quartile without a goal)
	Future bool
}

// HeatWeek is one column (Mon..Sun) of the heatmap.
type HeatWeek struct {
	Month string // label when this week starts a new month
	Days  [7]HeatCell
}

// Bar is one column of the 30-day chart, in SVG user units.
type Bar struct {
	X, Y, W, H float64
	Path       string // rounded top, square baseline
	Date       time.Time
	Ms         int64
	Label      string // x-axis label, only on some bars
}

type Tick struct {
	Y     float64
	Label string
}

// BarChart is the 30-day minutes chart geometry.
type BarChart struct {
	W, H, Left, Right, Top, Bottom float64
	Bars                           []Bar
	Ticks                          []Tick
	GoalY                          float64 // 0 when no goal
	GoalLabel                      string
}

const heatWeeks = 26

func level(ms, goalMs, maxMs int64) int {
	if ms <= 0 {
		return 0
	}
	ref := goalMs
	if ref <= 0 {
		ref = maxMs
	}
	if ref <= 0 {
		return 1
	}
	f := float64(ms) / float64(ref)
	switch {
	case f >= 1:
		return 4
	case f >= 0.6:
		return 3
	case f >= 0.25:
		return 2
	}
	return 1
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func (s *Server) buildStats() (map[string]any, error) {
	set, err := s.st.Settings()
	if err != nil {
		return nil, err
	}
	today := midnight(s.st.Now())
	goalMs := int64(set.GoalMin) * 60_000
	all, err := s.st.AllDailyMs()
	if err != nil {
		return nil, err
	}

	var totalMs, weekMs, maxMs int64
	for k, v := range all {
		totalMs += v
		maxMs = max(maxMs, v)
		if t, err := time.ParseInLocation("2006-01-02", k, today.Location()); err == nil && !t.Before(today.AddDate(0, 0, -6)) && !t.After(today) {
			weekMs += v
		}
	}
	cur, best := store.Streaks(all, today, goalMs)
	todayMs := all[store.DayKey(today)]

	// Heatmap: heatWeeks columns ending with the current week, Monday first.
	offset := (int(today.Weekday()) + 6) % 7 // days since Monday
	start := today.AddDate(0, 0, -offset-7*(heatWeeks-1))
	weeks := make([]HeatWeek, heatWeeks)
	activeDays := 0
	prevMonth, lastLabel := time.Month(0), -3
	for wk := range weeks {
		for d := 0; d < 7; d++ {
			day := start.AddDate(0, 0, wk*7+d)
			ms := all[store.DayKey(day)]
			weeks[wk].Days[d] = HeatCell{Date: day, Ms: ms, Level: level(ms, goalMs, maxMs), Future: day.After(today)}
			if ms > 0 && !day.After(today) {
				activeDays++
			}
		}
		// Label the first week of each month, unless the previous label is
		// too close to fit (the partial first week usually is).
		if m := weeks[wk].Days[6].Date.Month(); m != prevMonth {
			if wk-lastLabel >= 3 {
				weeks[wk].Month = weeks[wk].Days[6].Date.Format("Jan")
				lastLabel = wk
			}
			prevMonth = m
		}
	}

	chart := barChart(all, today, goalMs)

	cs, err := s.st.Courses()
	if err != nil {
		return nil, err
	}
	cards, err := s.cards(cs)
	if err != nil {
		return nil, err
	}
	var lecturesDone int
	for _, c := range cs {
		lecturesDone += c.Done
	}
	data := map[string]any{
		"TodayMs": todayMs, "GoalMs": goalMs, "GoalMin": set.GoalMin, "Streak": cur, "Best": best,
		"WeekMs": weekMs, "TotalMs": totalMs, "LecturesDone": lecturesDone, "ActiveDays": activeDays,
		"Weeks": weeks, "Chart": chart, "Cards": cards, "Today": today, "PaceDays": store.PaceWindowDays, "GoalPct": 0.0,
	}
	if goalMs > 0 {
		data["GoalPct"] = float64(todayMs) * 100 / float64(goalMs)
	}
	return data, nil
}

// niceStep picks a readable tick step in minutes.
func niceStep(maxMin float64) float64 {
	for _, s := range []float64{5, 10, 15, 30, 60, 90, 120, 180, 240} {
		if maxMin/s <= 4 {
			return s
		}
	}
	return 300
}

func minLabel(m float64) string {
	if m >= 60 && math.Mod(m, 60) == 0 {
		return fmt.Sprintf("%.0fh", m/60)
	}
	if m >= 60 {
		return fmt.Sprintf("%.1fh", m/60)
	}
	return fmt.Sprintf("%.0fm", m)
}

func barChart(all map[string]int64, today time.Time, goalMs int64) BarChart {
	const days = 30
	c := BarChart{W: 720, H: 220, Left: 40, Right: 12, Top: 14, Bottom: 26}
	plotW, plotH := c.W-c.Left-c.Right, c.H-c.Top-c.Bottom

	var maxMs int64 = goalMs
	vals := make([]int64, days)
	for i := 0; i < days; i++ {
		vals[i] = all[store.DayKey(today.AddDate(0, 0, i-days+1))]
		maxMs = max(maxMs, vals[i])
	}
	maxMin := math.Max(float64(maxMs)/60_000, 15)
	step := niceStep(maxMin)
	top := math.Ceil(maxMin/step) * step
	for v := 0.0; v <= top+0.001; v += step {
		c.Ticks = append(c.Ticks, Tick{Y: c.Top + plotH - v/top*plotH, Label: minLabel(v)})
	}

	slot := plotW / days
	bw := math.Min(24, slot-2) // 2px surface gap between neighbours
	for i, ms := range vals {
		day := today.AddDate(0, 0, i-days+1)
		h := float64(ms) / 60_000 / top * plotH
		x := c.Left + float64(i)*slot + (slot-bw)/2
		b := Bar{X: x, W: bw, H: h, Y: c.Top + plotH - h, Date: day, Ms: ms}
		if h > 0 {
			r := math.Min(4, math.Min(bw/2, h))
			base := c.Top + plotH
			b.Path = fmt.Sprintf("M%.2f %.2fV%.2fQ%.2f %.2f %.2f %.2fH%.2fQ%.2f %.2f %.2f %.2fV%.2fZ",
				x, base, b.Y+r, x, b.Y, x+r, b.Y, x+bw-r, x+bw, b.Y, x+bw, b.Y+r, base)
		}
		if i%7 == (days-1)%7 {
			b.Label = day.Format("Jan 2")
		}
		c.Bars = append(c.Bars, b)
	}
	if goalMs > 0 {
		c.GoalY = c.Top + plotH - float64(goalMs)/60_000/top*plotH
		c.GoalLabel = "Goal " + strings.TrimSpace(minLabel(float64(goalMs)/60_000))
	}
	return c
}
