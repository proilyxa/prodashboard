package store

import (
	"database/sql"
	"time"
)

const maxDataDays = 400

func (s *Store) DataDays(from, to time.Time, loc *time.Location) ([]time.Time, error) {
	if loc == nil {
		loc = time.Local
	}
	from, to = from.In(loc), to.In(loc)
	y, m, d := from.Date()
	end := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, loc)
	var days []time.Time
	for i := 0; i < maxDataDays; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, loc)
		if day.After(end) {
			break
		}
		next := time.Date(y, m, d+i+1, 0, 0, 0, 0, loc)
		ok, err := s.hasSamples(day.UnixNano(), next.UnixNano())
		if err != nil {
			return nil, err
		}
		if ok {
			days = append(days, day)
		}
	}
	return days, nil
}

func (s *Store) hasSamples(fromNs, toNs int64) (bool, error) {
	var one int
	err := s.db.QueryRow(
		`SELECT 1 WHERE EXISTS (SELECT 1 FROM samples WHERE ts >= ?1 AND ts < ?2)
		             OR EXISTS (SELECT 1 FROM samples_1m WHERE ts >= ?1 AND ts < ?2)`,
		fromNs, toNs).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) HistoryBounds() (oldest, newest time.Time, ok bool, err error) {
	var lo, hi sql.NullInt64
	err = s.db.QueryRow(
		`SELECT MIN(lo), MAX(hi) FROM (
		   SELECT (SELECT MIN(ts) FROM samples) AS lo, (SELECT MAX(ts) FROM samples) AS hi
		   UNION ALL
		   SELECT (SELECT MIN(ts) FROM samples_1m), (SELECT MAX(ts) FROM samples_1m))`).Scan(&lo, &hi)
	if err != nil || !lo.Valid {
		return oldest, newest, false, err
	}
	return time.Unix(0, lo.Int64), time.Unix(0, hi.Int64), true, nil
}
