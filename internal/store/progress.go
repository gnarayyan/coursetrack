package store

import (
	"database/sql"
	"errors"
)

const (
	// AutoCompleteRatio of a lecture played marks it done.
	AutoCompleteRatio = 0.9
	// Caps per heartbeat, so a bogus or delayed report can't inflate stats.
	maxMediaDeltaMs = 60_000
	maxWallDeltaMs  = 30_000
)

// HeartbeatResult reports the lecture's state after a heartbeat.
type HeartbeatResult struct {
	Done          bool  `json:"done"`
	JustCompleted bool  `json:"justCompleted"`
	WatchedMs     int64 `json:"watchedMs"`
}

// Heartbeat records playback of a lecture: the resume position, mediaDeltaMs
// of video actually played (counts toward partial progress) and wallDeltaMs
// of real time spent (counts toward daily stats). A lecture is marked done
// once AutoCompleteRatio of it has been played.
func (s *Store) Heartbeat(lectureID, positionMs, mediaDeltaMs, wallDeltaMs int64) (HeartbeatResult, error) {
	var r HeartbeatResult
	mediaDeltaMs = clamp(mediaDeltaMs, 0, maxMediaDeltaMs)
	wallDeltaMs = clamp(wallDeltaMs, 0, maxWallDeltaMs)

	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer tx.Rollback()

	var courseID, dur, watched int64
	var completed sql.NullInt64
	err = tx.QueryRow(`SELECT course_id, duration_ms, watched_ms, completed_at FROM lectures WHERE id = ? AND missing = 0`, lectureID).
		Scan(&courseID, &dur, &watched, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	now := s.Now()
	if dur > 0 {
		positionMs = clamp(positionMs, 0, dur)
		watched = min(watched+mediaDeltaMs, dur)
	} else {
		watched += mediaDeltaMs
	}
	r.Done = completed.Valid
	if !r.Done && dur > 0 && float64(watched) >= AutoCompleteRatio*float64(dur) {
		completed = sql.NullInt64{Int64: now.Unix(), Valid: true}
		r.Done, r.JustCompleted = true, true
	}
	r.WatchedMs = watched
	if _, err := tx.Exec(`UPDATE lectures SET position_ms = ?, watched_ms = ?, completed_at = ?, last_watched_at = ? WHERE id = ?`,
		positionMs, watched, completed, now.Unix(), lectureID); err != nil {
		return r, err
	}
	if wallDeltaMs > 0 {
		if _, err := tx.Exec(`INSERT INTO watch_log(day, course_id, lecture_id, ms) VALUES(?,?,?,?)
			ON CONFLICT(day, lecture_id) DO UPDATE SET ms = ms + excluded.ms`,
			now.Format(dayLayout), courseID, lectureID, wallDeltaMs); err != nil {
			return r, err
		}
	}
	return r, tx.Commit()
}

func clamp(v, lo, hi int64) int64 { return max(lo, min(v, hi)) }
