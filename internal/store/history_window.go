package store

import (
	"database/sql"
	"encoding/json"
)

type historyWindow struct {
	from, to      int64
	origin, width int64
}

// Only complete interior minutes come from rollups; the edges and the not yet rolled tail are raw.
func (s *Store) historyWindow(from, to int64, points int, raw, rolled string) (historyWindow, error) {
	_, end, err := s.historySplit(from, raw, rolled)
	w := historyWindow{from: from, to: end, origin: from}
	if err != nil || to-from < int64(points)*minuteNs {
		return w, err
	}
	var rawMin sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(ts) FROM ` + raw).Scan(&rawMin); err != nil {
		return w, err
	}
	if !rawMin.Valid || from < rawMin.Int64 {
		return w, nil
	}
	var lo, hi sql.NullInt64
	if err := s.db.QueryRow(`SELECT
  (SELECT MIN(ts) FROM `+rolled+` WHERE weights IS NOT NULL),
  (SELECT MAX(ts) FROM `+rolled+` WHERE weights IS NOT NULL)`).Scan(&lo, &hi); err != nil {
		return w, err
	}
	if !lo.Valid {
		return w, nil
	}
	start := max((from+minuteNs-1)/minuteNs*minuteNs, lo.Int64)
	end = min(to/minuteNs*minuteNs, hi.Int64)
	if start >= end {
		return w, nil
	}
	w.from, w.to = start, end
	w.origin = from / minuteNs * minuteNs
	minutes := (to-w.origin)/minuteNs + 1
	w.width = ((minutes + int64(points) - 1) / int64(points)) * minuteNs
	return w, nil
}

func metricWeights(encoded sql.NullString, fallback float64, count int) [9]float64 {
	var weights [9]float64
	if encoded.Valid && json.Unmarshal([]byte(encoded.String), &weights) == nil {
		return weights
	}
	weights = [9]float64{}
	for i := 0; i < count; i++ {
		weights[i] = fallback
	}
	return weights
}
