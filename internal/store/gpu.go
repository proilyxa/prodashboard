package store

import (
	"database/sql"
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
)

type GPUSeries struct {
	Key    string     `json:"key"`
	Name   string     `json:"name"`
	Source string     `json:"source"`
	Points []GPUPoint `json:"points"`
}

type GPUPoint struct {
	Time     time.Time `json:"time"`
	Watts    *float64  `json:"watts"`
	WattsMax *float64  `json:"watts_max"`
	Temp     *float64  `json:"temp"`
	TempMax  *float64  `json:"temp_max"`
	Util     *float64  `json:"util"`
	UtilMax  *float64  `json:"util_max"`
}

func gpuKey(g gpu.GPU) string {
	if g.Key != "" {
		return g.Key
	}
	return g.Source + "#" + g.Name
}

const gpuRollupSQL = `INSERT INTO gpu_samples_1m(ts, card_key, name, source, n, weights,
		watts_avg, watts_max, temp_avg, temp_max, util_avg, util_max)
	SELECT (ts / 60000000000) * 60000000000 AS m, card_key, MAX(name), MAX(source), COUNT(*), json_array(COUNT(watts), COUNT(temp), COUNT(util), AVG(ts % 60000000000)),
		AVG(watts), MAX(watts), AVG(temp), MAX(temp), AVG(util), MAX(util)
	  FROM gpu_samples WHERE ts >= ? AND ts < ? GROUP BY m, card_key
	ON CONFLICT(ts, card_key) DO UPDATE SET n = excluded.n, weights = excluded.weights, name = excluded.name, source = excluded.source,
		watts_avg = excluded.watts_avg, watts_max = excluded.watts_max,
		temp_avg = excluded.temp_avg, temp_max = excluded.temp_max,
		util_avg = excluded.util_avg, util_max = excluded.util_max`

func (s *Store) GPUHistory(from, to time.Time, maxPoints int) ([]GPUSeries, error) {
	fromNs, toNs := from.UnixNano(), to.UnixNano()
	maxPoints = max(maxPoints, 1)
	out := []GPUSeries{}

	window, err := s.historyWindow(fromNs, toNs, maxPoints, "gpu_samples", "gpu_samples_1m")
	rollupFrom, rollupTo := window.from, window.to
	if err != nil {
		return nil, err
	}
	var maxN int
	if err := s.db.QueryRow(
		`SELECT COALESCE(MAX(c), 0) FROM (SELECT COUNT(*) AS c FROM (
			SELECT card_key FROM gpu_samples_1m WHERE ts >= ? AND ts < ? AND ts <= ?
			UNION ALL
			SELECT card_key FROM gpu_samples WHERE (ts BETWEEN ?4 AND min(?5, ?6 - 1) OR ts BETWEEN max(?4, ?7) AND ?5)) GROUP BY card_key)`,
		rollupFrom, rollupTo, toNs, fromNs, toNs, rollupFrom, rollupTo).Scan(&maxN); err != nil {
		return nil, err
	}
	if maxN == 0 {
		return out, nil
	}
	width := int64(0)
	if maxN > maxPoints {
		width = max((toNs-fromNs)/int64(maxPoints), 1)
	}

	if window.width > 0 {
		width = window.width
	}
	rows, err := s.db.Query(
		`SELECT card_key, name, source, ts, n, watts_avg, watts_max, temp_avg, temp_max, util_avg, util_max, weights
		   FROM gpu_samples_1m WHERE ts >= ? AND ts < ? AND ts <= ?
		 UNION ALL
		 SELECT card_key, name, source, ts, 1, watts, watts, temp, temp, util, util, NULL
		   FROM gpu_samples WHERE (ts BETWEEN ?4 AND min(?5, ?6 - 1) OR ts BETWEEN max(?4, ?7) AND ?5)
		 ORDER BY card_key, ts`,
		rollupFrom, rollupTo, toNs, fromNs, toNs, rollupFrom, rollupTo,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var (
		cur  *GPUSeries
		b    gpuBucket
		idx  = int64(-1)
		nRow int64
	)
	flush := func() {
		if cur != nil && b.rows > 0 {
			cur.Points = append(cur.Points, b.point())
		}
		b = gpuBucket{}
	}
	for rows.Next() {
		var (
			key, name, source string
			ns, n             int64
			r                 [6]sql.NullFloat64
			weights           sql.NullString
		)
		if err := rows.Scan(&key, &name, &source, &ns, &n, &r[0], &r[1], &r[2], &r[3], &r[4], &r[5], &weights); err != nil {
			return nil, err
		}
		if cur == nil || cur.Key != key {
			flush()
			out = append(out, GPUSeries{Key: key})
			cur = &out[len(out)-1]
			idx, nRow = -1, 0
		}
		cur.Name, cur.Source = name, source
		i := nRow
		if width > 0 {
			i = min((ns-window.origin)/width, int64(maxPoints-1))
		}
		nRow++
		if i != idx && b.rows > 0 {
			flush()
		}
		idx = i
		w := float64(max(n, 1))
		meta := metricWeights(weights, w, 3)
		if window.width > 0 {
			ns += int64(meta[3])
		} else {
			w = 1
		}
		b.addWeighted(ns, w, meta, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	flush()
	return out, nil
}

type gpuBucket struct {
	rows              int64
	base              int64
	tOff, weight      float64
	watts, temp, util nullAgg
}

func (b *gpuBucket) add(ns int64, w float64, r [6]sql.NullFloat64) {
	b.addWeighted(ns, w, [9]float64{w, w, w}, r)
}
func (b *gpuBucket) addWeighted(ns int64, w float64, weights [9]float64, r [6]sql.NullFloat64) {
	if b.rows == 0 {
		b.base = ns
	}
	b.rows++
	b.tOff += float64(ns-b.base) * w
	b.weight += w
	b.watts.add(r[0], r[1], weights[0])
	b.temp.add(r[2], r[3], weights[1])
	b.util.add(r[4], r[5], weights[2])
}

func (b *gpuBucket) point() GPUPoint {
	return GPUPoint{
		Time:     time.Unix(0, b.base+int64(b.tOff/b.weight)).UTC(),
		Watts:    b.watts.avg(),
		WattsMax: b.watts.maxPtr(),
		Temp:     b.temp.avg(),
		TempMax:  b.temp.maxPtr(),
		Util:     b.util.avg(),
		UtilMax:  b.util.maxPtr(),
	}
}
