package store

import (
	"database/sql"
	"errors"
	"strconv"
)

// Setting keys.
const (
	SetTheme    = "theme"          // system | light | dark
	SetGoalMin  = "daily_goal_min" // minutes per day, 0 = no goal
	SetSpeed    = "speed"          // playback rate, e.g. "1.25"
	SetSubLang  = "sub_lang"       // preferred subtitle language code, "off" or ""
	SetAutoNext = "autonext"       // "1" to play the next lecture automatically
)

// Settings holds all settings with defaults applied.
type Settings struct {
	Theme    string  `json:"theme"`
	GoalMin  int     `json:"dailyGoalMin"`
	Speed    float64 `json:"speed"`
	SubLang  string  `json:"subLang"`
	AutoNext bool    `json:"autonext"`
}

var Defaults = map[string]string{
	SetTheme: "system", SetGoalMin: "30", SetSpeed: "1", SetSubLang: "off", SetAutoNext: "1",
}

// ValidSetting reports whether value is acceptable for key.
func ValidSetting(key, value string) bool {
	switch key {
	case SetTheme:
		return value == "system" || value == "light" || value == "dark"
	case SetGoalMin:
		n, err := strconv.Atoi(value)
		return err == nil && n >= 0 && n <= 24*60
	case SetSpeed:
		f, err := strconv.ParseFloat(value, 64)
		return err == nil && f >= 0.25 && f <= 4
	case SetSubLang:
		return len(value) <= 32
	case SetAutoNext:
		return value == "0" || value == "1"
	}
	return false
}

func (s *Store) Setting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return Defaults[key], nil
	}
	return v, err
}

func (s *Store) SetSetting(key, value string) error {
	if !ValidSetting(key, value) {
		return errors.New("invalid value for setting " + key)
	}
	_, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// rawSettings returns only the explicitly stored settings.
func (s *Store) rawSettings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, rows.Err()
}

func (s *Store) Settings() (Settings, error) {
	raw, err := s.rawSettings()
	if err != nil {
		return Settings{}, err
	}
	get := func(k string) string {
		if v, ok := raw[k]; ok && ValidSetting(k, v) {
			return v
		}
		return Defaults[k]
	}
	st := Settings{Theme: get(SetTheme), SubLang: get(SetSubLang), AutoNext: get(SetAutoNext) == "1"}
	st.GoalMin, _ = strconv.Atoi(get(SetGoalMin))
	st.Speed, _ = strconv.ParseFloat(get(SetSpeed), 64)
	return st, nil
}
