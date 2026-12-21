package store

import (
	"math"
	"sort"
	"time"
)

const dayLayout = "2006-01-02"

// DayKey formats a date the way watch_log stores it (local time).
func DayKey(t time.Time) string { return t.Format(dayLayout) }

// PaceWindowDays is how many recent days the average pace is taken over.
const PaceWindowDays = 14

// DailyMs returns real watch time per day (keyed by DayKey) from..to inclusive.
// courseID 0 means all courses.
func (s *Store) DailyMs(from, to time.Time, courseID int64) (map[string]int64, error) {
	q := `SELECT day, SUM(ms) FROM watch_log WHERE day >= ? AND day <= ?`
	args := []any{DayKey(from), DayKey(to)}
	if courseID != 0 {
		q += ` AND course_id = ?`
		args = append(args, courseID)
	}
	rows, err := s.db.Query(q+` GROUP BY day`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]int64{}
	for rows.Next() {
		var d string
		var ms int64
		if err := rows.Scan(&d, &ms); err != nil {
			return nil, err
		}
		m[d] = ms
	}
	return m, rows.Err()
}

// AllDailyMs returns every logged day.
func (s *Store) AllDailyMs() (map[string]int64, error) {
	return s.DailyMs(time.Time{}, time.Date(9999, 1, 1, 0, 0, 0, 0, time.Local), 0)
}

// CoursePaces returns each course's average daily watch time over the last
// PaceWindowDays days, including today.
func (s *Store) CoursePaces() (map[int64]int64, error) {
	from := s.Now().AddDate(0, 0, -(PaceWindowDays - 1))
	rows, err := s.db.Query(`SELECT course_id, SUM(ms) FROM watch_log WHERE day >= ? GROUP BY course_id`, DayKey(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]int64{}
	for rows.Next() {
		var id, ms int64
		if err := rows.Scan(&id, &ms); err != nil {
			return nil, err
		}
		m[id] = ms / PaceWindowDays
	}
	return m, rows.Err()
}

// Streaks returns the current and best run of consecutive days on which at
// least thresholdMs was watched (anything > 0 when thresholdMs <= 0). Today
// not yet reaching the threshold doesn't break the current streak.
func Streaks(days map[string]int64, today time.Time, thresholdMs int64) (current, best int) {
	thr := max(thresholdMs, 1)
	ok := func(t time.Time) bool { return days[DayKey(t)] >= thr }

	d := today
	if !ok(d) {
		d = d.AddDate(0, 0, -1)
	}
	for ok(d) {
		current++
		d = d.AddDate(0, 0, -1)
	}

	var keys []string
	for k, v := range days {
		if v >= thr {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	run := 0
	var prev time.Time
	for i, k := range keys {
		t, err := time.ParseInLocation(dayLayout, k, today.Location())
		if err != nil {
			continue
		}
		if i > 0 && DayKey(prev.AddDate(0, 0, 1)) == k {
			run++
		} else {
			run = 1
		}
		best = max(best, run)
		prev = t
	}
	return current, max(best, current)
}

// AvgDailyMs averages watch time over the window days ending today.
func AvgDailyMs(days map[string]int64, today time.Time, window int) int64 {
	if window <= 0 {
		return 0
	}
	var sum int64
	for i := 0; i < window; i++ {
		sum += days[DayKey(today.AddDate(0, 0, -i))]
	}
	return sum / int64(window)
}

// ETA estimates the finishing day for remainingMs at avgDailyMs per day.
// ok is false when there is no pace yet.
func ETA(remainingMs, avgDailyMs int64, today time.Time) (t time.Time, ok bool) {
	if remainingMs <= 0 {
		return today, true
	}
	if avgDailyMs <= 0 {
		return time.Time{}, false
	}
	days := int(math.Ceil(float64(remainingMs) / float64(avgDailyMs)))
	return today.AddDate(0, 0, days-1), true
}
