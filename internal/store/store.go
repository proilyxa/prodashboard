package store

import (
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/proilyxa/prodashboard/internal/metrics"
)

type Point struct {
	Time       time.Time `json:"time"`
	CPUPercent float64   `json:"cpu_percent"`
	CPUWatts   *float64  `json:"cpu_watts"`
	CPUTemp    float64   `json:"cpu_temp"`
	MemPercent float64   `json:"mem_percent"`
	NetRx      *float64  `json:"net_rx"`
	NetTx      *float64  `json:"net_tx"`

	CPUPercentMax float64  `json:"cpu_percent_max"`
	CPUWattsMax   *float64 `json:"cpu_watts_max"`
	CPUTempMax    float64  `json:"cpu_temp_max"`
	MemPercentMax float64  `json:"mem_percent_max"`
	NetRxMax      *float64 `json:"net_rx_max"`
	NetTxMax      *float64 `json:"net_tx_max"`

	GPUWatts      *float64 `json:"gpu_watts"`
	GPUWattsMax   *float64 `json:"gpu_watts_max"`
	DiskWatts     *float64 `json:"disk_watts"`
	DiskWattsMax  *float64 `json:"disk_watts_max"`
	OtherWatts    *float64 `json:"other_watts"`
	OtherWattsMax *float64 `json:"other_watts_max"`
	TotalWatts    *float64 `json:"total_watts"`
	TotalWattsMax *float64 `json:"total_watts_max"`
}

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS samples (
	ts          INTEGER NOT NULL,  -- unix nanoseconds
	cpu_percent REAL,
	cpu_watts   REAL,
	cpu_temp    REAL,
	mem_percent REAL
);
CREATE INDEX IF NOT EXISTS idx_samples_ts ON samples(ts);
CREATE TABLE IF NOT EXISTS samples_1m (
	ts              INTEGER PRIMARY KEY,
	n               INTEGER NOT NULL,
	cpu_percent_avg REAL, cpu_percent_max REAL,
	cpu_watts_avg   REAL, cpu_watts_max   REAL,
	cpu_temp_avg    REAL, cpu_temp_max    REAL,
	mem_percent_avg REAL, mem_percent_max REAL,
	net_rx_avg      REAL, net_rx_max      REAL,
	net_tx_avg      REAL, net_tx_max      REAL,
	gpu_watts_avg   REAL, gpu_watts_max   REAL,
	disk_watts_avg  REAL, disk_watts_max  REAL,
	other_watts_avg REAL, other_watts_max REAL,
	total_watts_avg REAL, total_watts_max REAL
);
CREATE TABLE IF NOT EXISTS gpu_samples (
	ts       INTEGER NOT NULL,  -- unix nanoseconds
	card_key TEXT    NOT NULL,
	name     TEXT    NOT NULL DEFAULT '',
	source   TEXT    NOT NULL DEFAULT '',
	watts    REAL,
	temp     REAL,
	util     REAL
);
CREATE INDEX IF NOT EXISTS idx_gpu_samples_ts ON gpu_samples(ts);
CREATE TABLE IF NOT EXISTS gpu_samples_1m (
	ts        INTEGER NOT NULL,
	card_key  TEXT    NOT NULL,
	name      TEXT    NOT NULL DEFAULT '',
	source    TEXT    NOT NULL DEFAULT '',
	n         INTEGER NOT NULL,
	watts_avg REAL, watts_max REAL,
	temp_avg  REAL, temp_max  REAL,
	util_avg  REAL, util_max  REAL,
	PRIMARY KEY (ts, card_key)
);
CREATE TABLE IF NOT EXISTS settings (
	id   INTEGER PRIMARY KEY CHECK (id = 1),
	data TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS energy_hourly (
	hour      INTEGER NOT NULL,
	component TEXT    NOT NULL,
	currency  TEXT    NOT NULL,
	wh        REAL    NOT NULL DEFAULT 0,
	cost      REAL    NOT NULL DEFAULT 0,
	PRIMARY KEY (hour, component, currency)
);
`

var migrations = []string{
	`ALTER TABLE samples_1m ADD COLUMN weights TEXT`,
	`ALTER TABLE gpu_samples_1m ADD COLUMN weights TEXT`,
	`CREATE INDEX IF NOT EXISTS idx_samples_1m_ready ON samples_1m(ts) WHERE weights IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_samples_1m_legacy ON samples_1m(ts) WHERE weights IS NULL`,
	`CREATE INDEX IF NOT EXISTS idx_gpu_samples_1m_ready ON gpu_samples_1m(ts) WHERE weights IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_gpu_samples_1m_legacy ON gpu_samples_1m(ts) WHERE weights IS NULL`,
	`ALTER TABLE samples ADD COLUMN net_rx REAL`,
	`ALTER TABLE samples ADD COLUMN net_tx REAL`,
	`ALTER TABLE samples ADD COLUMN gpu_watts REAL`,
	`ALTER TABLE samples ADD COLUMN disk_watts REAL`,
	`ALTER TABLE samples ADD COLUMN other_watts REAL`,
	`ALTER TABLE samples ADD COLUMN total_watts REAL`,
}

// The default rollback journal rewrites pages twice and syncs twice on every tick.
const sqlitePragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"

// SQLite would create the file readable by everyone, and it holds the password hash.
func createPrivate(path string) {
	if strings.ContainsAny(path, ":?") {
		return
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
}

func Open(path string) (*Store, error) {
	createPrivate(path)
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	db, err := sql.Open("sqlite", path+sep+sqlitePragmas)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema + energySchema + tariffSchema + gpuCardsSchema + authSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	for _, m := range slices.Concat(migrations, energyMigrations) {
		// A duplicate column is expected on an already migrated database.
		if _, err := db.Exec(m); err != nil && !isDuplicateColumnErr(err) {
			_ = db.Close()
			return nil, err
		}
	}
	s := &Store{db: db}
	if err := s.repair(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.seedGPUCards(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func isDuplicateColumnErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "duplicate column name")
}

func (s *Store) Close() error { return s.db.Close() }

func netSum(ifaces []metrics.NetIface) (rx, tx float64, ok bool) {
	anyPhysical := false
	for _, n := range ifaces {
		anyPhysical = anyPhysical || n.Physical
	}
	for _, n := range ifaces {
		if !anyPhysical || n.Physical {
			rx += n.RxBytesPerSec
			tx += n.TxBytesPerSec
		}
	}
	return rx, tx, len(ifaces) > 0
}

func (s *Store) Insert(snap metrics.Snapshot) error {
	var cpuPct, temp, memPct float64
	if snap.CPU != nil {
		cpuPct = snap.CPU.UsagePercent
	}
	if snap.Temps != nil {
		temp = snap.Temps.CPUCelsius
	}
	if snap.Mem != nil {
		memPct = snap.Mem.UsedPercent
	}
	var watts sql.NullFloat64
	if snap.Power != nil {
		watts = sql.NullFloat64{Float64: snap.Power.CPUWatts, Valid: true}
	}
	netRxV, netTxV, hasNet := netSum(snap.Net)
	netRx := sql.NullFloat64{Float64: netRxV, Valid: hasNet}
	netTx := sql.NullFloat64{Float64: netTxV, Valid: hasNet}
	pw := splitPower(snap.PowerBreakdown)

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ts := snap.Time.UnixNano()
	if _, err := tx.Exec(
		`INSERT INTO samples(ts, cpu_percent, cpu_watts, cpu_temp, mem_percent, net_rx, net_tx,
		                     gpu_watts, disk_watts, other_watts, total_watts)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		ts, cpuPct, watts, temp, memPct, netRx, netTx, pw.gpu, pw.disk, pw.other, pw.total,
	); err != nil {
		return err
	}
	for _, g := range snap.GPUs {
		if !g.HasMetrics() {
			continue
		}
		if _, err := tx.Exec(
			`INSERT INTO gpu_samples(ts, card_key, name, source, watts, temp, util) VALUES(?,?,?,?,?,?,?)`,
			ts, gpuKey(g), g.Name, g.Source, nullF(g.Watts), nullF(g.TempCelsius), nullF(g.UtilPercent),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type powerCols struct{ gpu, disk, other, total sql.NullFloat64 }

func splitPower(pb *metrics.PowerBreakdown) powerCols {
	var c powerCols
	if pb == nil {
		return c
	}
	c.total = sql.NullFloat64{Float64: pb.TotalWatts, Valid: true}
	for _, p := range pb.Components {
		switch {
		case strings.HasPrefix(p.Key, "gpu:"):
			c.gpu.Float64 += p.Watts
			c.gpu.Valid = true
		case p.Key == "disks":
			c.disk = sql.NullFloat64{Float64: p.Watts, Valid: true}
		case p.Key == "other":
			c.other = sql.NullFloat64{Float64: p.Watts, Valid: true}
		}
	}
	return c
}

func nullF(p *float64) sql.NullFloat64 {
	if p == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *p, Valid: true}
}

func (s *Store) History(from, to time.Time, maxPoints int) ([]Point, error) {
	fromNs, toNs := from.UnixNano(), to.UnixNano()
	maxPoints = max(maxPoints, 1)

	window, err := s.historyWindow(fromNs, toNs, maxPoints, "samples", "samples_1m")
	rollupFrom, rollupTo := window.from, window.to
	if err != nil {
		return nil, err
	}
	var n, nRollup int
	if rollupTo > fromNs {
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM samples_1m WHERE ts >= ? AND ts < ? AND ts <= ?`,
			rollupFrom, rollupTo, toNs).Scan(&nRollup); err != nil {
			return nil, err
		}
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM samples WHERE (ts BETWEEN ? AND min(?, ? - 1) OR ts BETWEEN max(?1, ?) AND ?2)`, fromNs, toNs, rollupFrom, rollupTo).Scan(&n); err != nil {
		return nil, err
	}
	n += nRollup
	width := int64(0)
	if n > maxPoints {
		width = max((toNs-fromNs)/int64(maxPoints), 1)
	}

	if window.width > 0 {
		width = window.width
	}
	rows, err := s.db.Query(
		`SELECT ts, n, COALESCE(cpu_percent_avg, 0), COALESCE(cpu_percent_max, 0),
		        cpu_temp_avg, cpu_temp_max,
		        COALESCE(mem_percent_avg, 0), COALESCE(mem_percent_max, 0),
		        cpu_watts_avg, cpu_watts_max, net_rx_avg, net_rx_max, net_tx_avg, net_tx_max,
		        gpu_watts_avg, gpu_watts_max, disk_watts_avg, disk_watts_max,
		        other_watts_avg, other_watts_max, total_watts_avg, total_watts_max, weights
		   FROM samples_1m WHERE ts >= ? AND ts < ? AND ts <= ?
		 UNION ALL
		 SELECT ts, 1, COALESCE(cpu_percent, 0), COALESCE(cpu_percent, 0),
		        NULLIF(cpu_temp, 0), NULLIF(cpu_temp, 0),
		        COALESCE(mem_percent, 0), COALESCE(mem_percent, 0),
		        cpu_watts, cpu_watts, net_rx, net_rx, net_tx, net_tx,
		        gpu_watts, gpu_watts, disk_watts, disk_watts,
		        other_watts, other_watts, total_watts, total_watts, NULL
		   FROM samples WHERE (ts BETWEEN ?4 AND min(?5, ?6 - 1) OR ts BETWEEN max(?4, ?7) AND ?5)
		 ORDER BY ts ASC`,
		rollupFrom, rollupTo, toNs, fromNs, toNs, rollupFrom, rollupTo,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	points := make([]Point, 0, min(n, maxPoints))
	var b bucket
	cur := int64(-1)
	for row := int64(0); rows.Next(); row++ {
		var r histRow
		r.accurateTime = window.width > 0
		if err := rows.Scan(&r.ns, &r.n, &r.cpu, &r.cpuMax, &r.temp, &r.tempMax, &r.mem, &r.memMax,
			&r.watts, &r.wattsMax, &r.rx, &r.rxMax, &r.tx, &r.txMax,
			&r.gpu, &r.gpuMax, &r.disk, &r.diskMax, &r.other, &r.otherMax, &r.total, &r.totalMax, &r.weights); err != nil {
			return nil, err
		}
		idx := row
		if width > 0 {
			idx = min((r.ns-window.origin)/width, int64(maxPoints-1))
		}
		if idx != cur && b.rows > 0 {
			points = append(points, b.point())
			b = bucket{}
		}
		cur = idx
		b.add(r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if b.rows > 0 {
		points = append(points, b.point())
	}
	return points, nil
}

func (s *Store) historySplit(fromNs int64, rawTable, rollupTable string) (rawFrom, rollupTo int64, err error) {
	var rawMin, rollupMin, rollupMax sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(ts) FROM ` + rawTable).Scan(&rawMin); err != nil {
		return 0, 0, err
	}
	if err := s.db.QueryRow(`SELECT (SELECT MIN(ts) FROM `+rollupTable+`), (SELECT MAX(ts) FROM `+rollupTable+`)`).Scan(&rollupMin, &rollupMax); err != nil {
		return 0, 0, err
	}
	periodBeforeRaw := !rawMin.Valid || fromNs < rawMin.Int64
	rollupOlder := rollupMin.Valid && (!rawMin.Valid || rollupMin.Int64 < rawMin.Int64-minuteNs)
	if !periodBeforeRaw || !rollupOlder {
		return fromNs, fromNs, nil
	}
	rollupTo = rollupMax.Int64 + minuteNs
	return max(fromNs, rollupTo), rollupTo, nil
}

const minuteNs = int64(time.Minute)

type histRow struct {
	accurateTime             bool
	weights                  sql.NullString
	ns, n                    int64
	cpu, cpuMax, mem, memMax float64
	temp, tempMax            sql.NullFloat64
	watts, wattsMax          sql.NullFloat64
	rx, rxMax, tx, txMax     sql.NullFloat64
	gpu, gpuMax              sql.NullFloat64
	disk, diskMax            sql.NullFloat64
	other, otherMax          sql.NullFloat64
	total, totalMax          sql.NullFloat64
}

// Time is summed as an offset from the first row: a sum of UnixNano values overflows int64.
type bucket struct {
	rows           int64
	weight         float64
	base           int64
	tOff           float64
	timeWeight     float64
	cpuSum, cpuMax float64
	memSum, memMax float64
	temp, watts    nullAgg
	netRx, netTx   nullAgg
	gpu, disk      nullAgg
	other, total   nullAgg
}

func (b *bucket) add(r histRow) {
	weights := metricWeights(r.weights, float64(max(r.n, 1)), 8)
	timeWeight := float64(1)
	if r.accurateTime {
		r.ns += int64(weights[8])
		timeWeight = float64(max(r.n, 1))
	}
	if b.rows == 0 {
		b.base, b.cpuMax, b.memMax = r.ns, r.cpuMax, r.memMax
	}
	w := float64(max(r.n, 1))
	b.rows++
	b.weight += w
	b.tOff += float64(r.ns-b.base) * timeWeight
	b.timeWeight += timeWeight
	b.cpuSum += r.cpu * w
	b.cpuMax = max(b.cpuMax, r.cpuMax)
	b.memSum += r.mem * w
	b.memMax = max(b.memMax, r.memMax)
	b.temp.add(r.temp, r.tempMax, weights[1])
	b.watts.add(r.watts, r.wattsMax, weights[0])
	b.netRx.add(r.rx, r.rxMax, weights[2])
	b.netTx.add(r.tx, r.txMax, weights[3])
	b.gpu.add(r.gpu, r.gpuMax, weights[4])
	b.disk.add(r.disk, r.diskMax, weights[5])
	b.other.add(r.other, r.otherMax, weights[6])
	b.total.add(r.total, r.totalMax, weights[7])
}

func (b *bucket) point() Point {
	return Point{
		Time:          time.Unix(0, b.base+int64(b.tOff/b.timeWeight)).UTC(),
		CPUPercent:    b.cpuSum / b.weight,
		CPUTemp:       b.temp.avgOrZero(),
		MemPercent:    b.memSum / b.weight,
		CPUWatts:      b.watts.avg(),
		NetRx:         b.netRx.avg(),
		NetTx:         b.netTx.avg(),
		CPUPercentMax: b.cpuMax,
		CPUWattsMax:   b.watts.maxPtr(),
		CPUTempMax:    b.temp.maxOrZero(),
		MemPercentMax: b.memMax,
		NetRxMax:      b.netRx.maxPtr(),
		NetTxMax:      b.netTx.maxPtr(),
		GPUWatts:      b.gpu.avg(),
		GPUWattsMax:   b.gpu.maxPtr(),
		DiskWatts:     b.disk.avg(),
		DiskWattsMax:  b.disk.maxPtr(),
		OtherWatts:    b.other.avg(),
		OtherWattsMax: b.other.maxPtr(),
		TotalWatts:    b.total.avg(),
		TotalWattsMax: b.total.maxPtr(),
	}
}

type nullAgg struct {
	sum, w, max float64
	hasMax      bool
}

func (a *nullAgg) add(avg, maxV sql.NullFloat64, w float64) {
	if avg.Valid {
		a.sum += avg.Float64 * w
		a.w += w
	}
	if maxV.Valid && (!a.hasMax || maxV.Float64 > a.max) {
		a.max, a.hasMax = maxV.Float64, true
	}
}

func (a *nullAgg) avg() *float64 {
	if a.w == 0 {
		return nil
	}
	v := a.sum / a.w
	return &v
}

func (a *nullAgg) maxPtr() *float64 {
	if !a.hasMax {
		return nil
	}
	v := a.max
	return &v
}

func (a *nullAgg) avgOrZero() float64 {
	if p := a.avg(); p != nil {
		return *p
	}
	return 0
}

func (a *nullAgg) maxOrZero() float64 {
	if p := a.maxPtr(); p != nil {
		return *p
	}
	return 0
}

var rollupMetrics = []struct{ col, expr string }{
	{"cpu_percent", "COALESCE(cpu_percent, 0)"},
	{"cpu_watts", "cpu_watts"},
	{"cpu_temp", "NULLIF(cpu_temp, 0)"},
	{"mem_percent", "COALESCE(mem_percent, 0)"},
	{"net_rx", "net_rx"},
	{"net_tx", "net_tx"},
	{"gpu_watts", "gpu_watts"},
	{"disk_watts", "disk_watts"},
	{"other_watts", "other_watts"},
	{"total_watts", "total_watts"},
}

var rollupSQL = func() string {
	var cols, sel, upd []string
	for _, m := range rollupMetrics {
		cols = append(cols, m.col+"_avg", m.col+"_max")
		sel = append(sel, "AVG("+m.expr+")", "MAX("+m.expr+")")
		upd = append(upd, m.col+"_avg = excluded."+m.col+"_avg", m.col+"_max = excluded."+m.col+"_max")
	}
	return `INSERT INTO samples_1m(ts, n, weights, ` + strings.Join(cols, ", ") + `)
		SELECT (ts / 60000000000) * 60000000000 AS m, COUNT(*), json_array(COUNT(cpu_watts), COUNT(NULLIF(cpu_temp, 0)), COUNT(net_rx), COUNT(net_tx), COUNT(gpu_watts), COUNT(disk_watts), COUNT(other_watts), COUNT(total_watts), AVG(ts % 60000000000)), ` + strings.Join(sel, ", ") + `
		  FROM samples WHERE ts >= ? AND ts < ? GROUP BY m
		ON CONFLICT(ts) DO UPDATE SET n = excluded.n, weights = excluded.weights, ` + strings.Join(upd, ", ")
}()

func (s *Store) Rollup(now time.Time) error {
	to := now.Truncate(time.Minute).UnixNano()
	if err := s.rollupTable("samples_1m", rollupSQL, to); err != nil {
		return err
	}
	if err := s.rollupTable("gpu_samples_1m", gpuRollupSQL, to); err != nil {
		return err
	}
	return s.touchGPUCards(now)
}

func (s *Store) rollupTable(table, query string, to int64) error {
	var last sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(ts) FROM ` + table).Scan(&last); err != nil {
		return err
	}
	from := int64(0)
	if last.Valid {
		from = last.Int64
	}
	rawTable := "samples"
	if table == "gpu_samples_1m" {
		rawTable = "gpu_samples"
	}
	var legacy sql.NullInt64
	err := s.db.QueryRow(`SELECT MIN(ts) FROM ` + table + ` WHERE weights IS NULL AND ts >=
  ((SELECT MIN(ts) FROM ` + rawTable + `) / 60000000000 + 1) * 60000000000`).Scan(&legacy)
	if err != nil {
		return err
	}
	if legacy.Valid {
		from = min(from, legacy.Int64)
	}
	if to <= from {
		return nil
	}
	_, err = s.db.Exec(query, from, to)
	return err
}

func (s *Store) PruneTiers(rawBefore, rollupBefore, hourlyBefore time.Time) error {
	if !rawBefore.IsZero() {
		for _, q := range []string{`DELETE FROM samples WHERE ts < ?`, `DELETE FROM gpu_samples WHERE ts < ?`} {
			if _, err := s.db.Exec(q, rawBefore.UnixNano()); err != nil {
				return err
			}
		}
	}
	if !rollupBefore.IsZero() {
		for _, q := range []string{`DELETE FROM samples_1m WHERE ts < ?`, `DELETE FROM gpu_samples_1m WHERE ts < ?`} {
			if _, err := s.db.Exec(q, rollupBefore.UnixNano()); err != nil {
				return err
			}
		}
	}
	if !hourlyBefore.IsZero() {
		if _, err := s.db.Exec(`DELETE FROM energy_hourly WHERE hour < ?`, hourlyBefore.Unix()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) LoadSettings() ([]byte, bool, error) {
	var data string
	err := s.db.QueryRow(`SELECT data FROM settings WHERE id = 1`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(data), true, nil
}

func (s *Store) SaveSettings(data []byte) error {
	_, err := s.db.Exec(`INSERT INTO settings(id, data) VALUES(1, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data`, string(data))
	return err
}

func (s *Store) Prune(cutoff time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM samples WHERE ts < ?`, cutoff.UnixNano())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
