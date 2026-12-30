package store

import "time"

const gpuCardsSchema = `
CREATE TABLE IF NOT EXISTS gpu_cards (
	card_key  TEXT PRIMARY KEY,
	name      TEXT    NOT NULL DEFAULT '',
	source    TEXT    NOT NULL DEFAULT '',
	last_seen INTEGER NOT NULL DEFAULT 0
);
`

type GPUCard struct {
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	Source   string    `json:"source"`
	LastSeen time.Time `json:"last_seen"`
}

const upsertGPUCards = ` ON CONFLICT(card_key) DO UPDATE SET
	name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE name END,
	source = CASE WHEN excluded.source <> '' THEN excluded.source ELSE source END,
	last_seen = MAX(last_seen, excluded.last_seen)`

func (s *Store) seedGPUCards() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM gpu_cards`).Scan(&n); err != nil || n > 0 {
		return err
	}
	for _, q := range []string{
		`INSERT INTO gpu_cards(card_key, name, source, last_seen)
			SELECT card_key, name, source, MAX(ts) / 1000000000 FROM gpu_samples_1m WHERE true GROUP BY card_key` + upsertGPUCards,
		`INSERT INTO gpu_cards(card_key, name, source, last_seen)
			SELECT card_key, name, source, MAX(ts) / 1000000000 FROM gpu_samples WHERE true GROUP BY card_key` + upsertGPUCards,
		`INSERT INTO gpu_cards(card_key, source, last_seen)
			SELECT substr(component, 5), substr(component, 5, instr(component, '#') - 5), MAX(hour) FROM energy_hourly
			WHERE component LIKE 'gpu:%#%' GROUP BY component` + upsertGPUCards,
		`INSERT INTO gpu_cards(card_key, source, last_seen)
			SELECT substr(component, 5), substr(component, 5, instr(component, '#') - 5), MAX(closed_at) FROM energy_monthly
			WHERE component LIKE 'gpu:%#%' GROUP BY component` + upsertGPUCards,
	} {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

const touchWindow = 10 * time.Minute

func (s *Store) touchGPUCards(now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO gpu_cards(card_key, name, source, last_seen)
		SELECT card_key, name, source, MAX(ts) / 1000000000 FROM gpu_samples WHERE ts >= ? GROUP BY card_key`+upsertGPUCards,
		now.Add(-touchWindow).UnixNano())
	return err
}

func (s *Store) GPUCards() ([]GPUCard, error) {
	rows, err := s.db.Query(`SELECT card_key, name, source, last_seen FROM gpu_cards ORDER BY last_seen DESC, card_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GPUCard{}
	for rows.Next() {
		var c GPUCard
		var seen int64
		if err := rows.Scan(&c.Key, &c.Name, &c.Source, &seen); err != nil {
			return nil, err
		}
		c.LastSeen = time.Unix(seen, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}
