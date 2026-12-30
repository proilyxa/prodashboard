package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const RemovedGPUs = "removed"

var (
	ErrGPUCardNotFound = errors.New("gpu card not found")
	ErrGPUCardOnline   = errors.New("gpu card is connected")
	ErrGPUCardsDiffer  = errors.New("gpu cards have different names")
)

func (s *Store) GPUCardName(key string) (name string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT name FROM gpu_cards WHERE card_key = ?`, key).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

var mergeMinutesSQL = func() string {
	const old = "gpu_samples_1m."
	set := []string{"n = " + old + "n + excluded.n"}
	var weights []string
	for i, m := range []string{"watts", "temp", "util"} {
		w := func(row string) string {
			return fmt.Sprintf("COALESCE(json_extract(%sweights, '$[%d]'), %sn)", row, i, row)
		}
		a, b := w(old), w("excluded.")
		avg, top := m+"_avg", m+"_max"
		weights = append(weights, a+" + "+b)
		set = append(set,
			fmt.Sprintf("%[1]s = COALESCE((%[2]s%[1]s * %[3]s + excluded.%[1]s * %[4]s) / (%[3]s + %[4]s), %[2]s%[1]s, excluded.%[1]s)", avg, old, a, b),
			fmt.Sprintf("%[1]s = MAX(COALESCE(%[2]s%[1]s, excluded.%[1]s), COALESCE(excluded.%[1]s, %[2]s%[1]s))", top, old))
	}
	mid := func(row string) string { return "json_extract(" + row + "weights, '$[3]') * " + row + "n" }
	weights = append(weights, "("+mid(old)+" + "+mid("excluded.")+") / ("+old+"n + excluded.n)")
	set = append(set, "weights = CASE WHEN "+old+"weights IS NOT NULL AND excluded.weights IS NOT NULL THEN json_array("+
		strings.Join(weights, ", ")+") END")
	const cols = "n, watts_avg, watts_max, temp_avg, temp_max, util_avg, util_max, weights"
	return `INSERT INTO gpu_samples_1m(ts, card_key, name, source, ` + cols + `)
		SELECT ts, ?2, name, source, ` + cols + ` FROM gpu_samples_1m WHERE card_key = ?1
		ON CONFLICT(ts, card_key) DO UPDATE SET ` + strings.Join(set, ", ")
}()

func (s *Store) MergeGPUCard(from, to string) error {
	if from == to {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	run := func(q string, args ...any) {
		if err == nil {
			_, err = tx.Exec(q, args...)
		}
	}
	run(`UPDATE gpu_samples SET card_key = ?2 WHERE card_key = ?1`, from, to)
	run(`UPDATE OR IGNORE gpu_samples_1m SET card_key = ?2 WHERE card_key = ?1`, from, to)
	run(mergeMinutesSQL, from, to)
	run(`DELETE FROM gpu_samples_1m WHERE card_key = ?`, from)
	moveEnergy(run, from, to)
	run(`INSERT INTO gpu_cards(card_key, name, source, last_seen)
		SELECT ?2, name, source, last_seen FROM gpu_cards WHERE card_key = ?1
		ON CONFLICT(card_key) DO UPDATE SET last_seen = MAX(last_seen, excluded.last_seen)`, from, to)
	run(`DELETE FROM gpu_cards WHERE card_key = ?`, from)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func moveEnergy(run func(q string, args ...any), from, to string) {
	for _, t := range []struct{ table, key, rest string }{
		{"energy_hourly", "hour, ", ""},
		{"energy_monthly", "month, ", ", closed_at, partial"},
		{"energy_counter", "", ""},
	} {
		run(`INSERT INTO `+t.table+`(`+t.key+`component, currency, wh, cost`+t.rest+`)
			SELECT `+t.key+`?2, currency, wh, cost`+t.rest+` FROM `+t.table+` WHERE component = ?1
			ON CONFLICT(`+t.key+`component, currency) DO UPDATE SET wh = wh + excluded.wh, cost = cost + excluded.cost`,
			"gpu:"+from, "gpu:"+to)
		run(`DELETE FROM `+t.table+` WHERE component = ?`, "gpu:"+from)
	}
}

func (s *Store) DeleteGPUCard(key string) error {
	if key == RemovedGPUs {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	run := func(q string, args ...any) {
		if err == nil {
			_, err = tx.Exec(q, args...)
		}
	}
	for _, table := range []string{"gpu_samples", "gpu_samples_1m", "gpu_cards"} {
		run(`DELETE FROM `+table+` WHERE card_key = ?`, key)
	}
	moveEnergy(run, key, RemovedGPUs)
	if err != nil {
		return err
	}
	return tx.Commit()
}
