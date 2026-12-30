package store

import (
	"fmt"
	"slices"
)

// Each entry runs once per database, tracked by PRAGMA user_version: append only.
var repairs = [][]string{{
	`UPDATE samples SET cpu_watts = NULL, gpu_watts = NULL, total_watts = NULL
		WHERE cpu_watts > 20000 OR gpu_watts > 20000 OR total_watts > 20000`,
	`UPDATE gpu_samples SET watts = NULL WHERE watts > 3000`,
	`UPDATE samples_1m SET weights = NULL, cpu_watts_avg = NULL, cpu_watts_max = NULL,
		gpu_watts_avg = NULL, gpu_watts_max = NULL, total_watts_avg = NULL, total_watts_max = NULL
		WHERE cpu_watts_max > 20000 OR gpu_watts_max > 20000 OR total_watts_max > 20000`,
	`UPDATE gpu_samples_1m SET weights = NULL, watts_avg = NULL, watts_max = NULL WHERE watts_max > 3000`,
}}

func (s *Store) repair() error {
	var done int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&done); err != nil {
		return err
	}
	for n := done; n < len(repairs); n++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		for _, q := range append(slices.Clone(repairs[n]), fmt.Sprintf("PRAGMA user_version = %d", n+1)) {
			if _, err := tx.Exec(q); err != nil {
				_ = tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
