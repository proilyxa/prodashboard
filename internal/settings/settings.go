package settings

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/proilyxa/prodashboard/internal/config"
)

type DiskWatts struct {
	Active  float64 `json:"active"`
	Idle    float64 `json:"idle"`
	Standby float64 `json:"standby"`
}

type Energy struct {
	Currency       string    `json:"currency"`
	PriceDay       float64   `json:"price_day"`
	TwoZone        bool      `json:"two_zone"`
	PriceNight     float64   `json:"price_night"`
	NightStart     string    `json:"night_start"`
	NightEnd       string    `json:"night_end"`
	OtherWatts     float64   `json:"other_watts"`
	DiskHDD        DiskWatts `json:"disk_hdd"`
	DiskSSD        DiskWatts `json:"disk_ssd"`
	DiskNVMe       DiskWatts `json:"disk_nvme"`
	CounterEnabled bool      `json:"counter_enabled"`
	OverviewCard   bool      `json:"overview_card"`
}

type Tariff struct {
	Currency   string  `json:"currency"`
	PriceDay   float64 `json:"price_day"`
	TwoZone    bool    `json:"two_zone"`
	PriceNight float64 `json:"price_night"`
	NightStart string  `json:"night_start"`
	NightEnd   string  `json:"night_end"`
}

func (e Energy) Tariff() Tariff {
	return Tariff{Currency: e.Currency, PriceDay: e.PriceDay, TwoZone: e.TwoZone,
		PriceNight: e.PriceNight, NightStart: e.NightStart, NightEnd: e.NightEnd}
}

func (e Energy) WithTariff(t Tariff) Energy {
	e.Currency, e.PriceDay, e.TwoZone = t.Currency, t.PriceDay, t.TwoZone
	e.PriceNight, e.NightStart, e.NightEnd = t.PriceNight, t.NightStart, t.NightEnd
	return e
}

type Settings struct {
	RawRetentionDays    int                `json:"raw_retention_days"`
	RollupRetentionDays int                `json:"rollup_retention_days"`
	SampleIntervalSec   int                `json:"sample_interval_sec"`
	ProcessIntervalSec  float64            `json:"process_interval_sec"`
	ProcessCount        int                `json:"process_count"`
	GPUAgents           []string           `json:"gpu_agents"`
	HostGPU             bool               `json:"host_gpu"`
	VMTab               bool               `json:"vm_tab"`
	Timezone            string             `json:"timezone"`
	Energy              Energy             `json:"energy"`
	GPUCards            map[string]GPUCard `json:"gpu_cards"`
	HealthMuted         []string           `json:"health_muted"`
	SessionDays         int                `json:"session_days"`
	UpdateCheck         bool               `json:"update_check"`
}

type GPUCard struct {
	Alias  string `json:"alias,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

const (
	minRawDays, maxRawDays           = 1, 90
	defaultRollupDays                = 183
	maxRollupDays                    = 3650
	minIntervalSec, maxIntervalSec   = 1, 60
	minProcIntervalSec               = 0.5
	minProcessCount, maxProcessCount = 1, 200
	maxWatts                         = 100000
	maxAliasLen                      = 60
)

var SessionDays = []int{0, 1, 7, 30, 90, 365}

var Currencies = []string{"RUB", "USD", "EUR", "BYN"}

func Defaults(cfg config.Config) Settings {
	raw := int(math.Ceil(cfg.Retention.Hours() / 24))
	raw = clamp(raw, minRawDays, maxRawDays)
	tz := cfg.Timezone
	if _, err := time.LoadLocation(tz); tz == "" || err != nil {
		tz = systemTimezone(cfg.HostRoot)
	}
	return Settings{
		RawRetentionDays:    raw,
		RollupRetentionDays: max(defaultRollupDays, raw),
		SampleIntervalSec:   clamp(durSec(cfg.SampleInterval), minIntervalSec, maxIntervalSec),
		ProcessIntervalSec:  min(max(math.Round(cfg.ProcessInterval.Seconds()*10)/10, minProcIntervalSec), maxIntervalSec),
		ProcessCount:        clamp(cfg.ProcessCount, minProcessCount, maxProcessCount),
		GPUAgents:           append([]string{}, cfg.GPUAgents...),
		HostGPU:             true,
		Timezone:            tz,
		GPUCards:            map[string]GPUCard{},
		HealthMuted:         []string{},
		SessionDays:         30,
		UpdateCheck:         true,
		Energy: Energy{
			Currency:       "RUB",
			PriceDay:       max(cfg.EnergyPrice, 0),
			NightStart:     "23:00",
			NightEnd:       "07:00",
			DiskHDD:        DiskWatts{Active: 7, Idle: 4.5, Standby: 0.8},
			DiskSSD:        DiskWatts{Active: 2.5, Idle: 0.5, Standby: 0.5},
			DiskNVMe:       DiskWatts{Active: 5, Idle: 1.5, Standby: 1.5},
			CounterEnabled: true,
			OverviewCard:   true,
		},
	}
}

func durSec(d time.Duration) int { return int(math.Round(d.Seconds())) }

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

func systemTimezone(hostRoot string) string {
	if hostRoot != "" {
		if name := zoneFromLink(filepath.Join(hostRoot, "etc", "localtime")); name != "" {
			return name
		}
		if data, err := os.ReadFile(filepath.Join(hostRoot, "etc", "timezone")); err == nil {
			if name := strings.TrimSpace(string(data)); validZone(name) {
				return name
			}
		}
	}
	if name := zoneFromLink("/etc/localtime"); name != "" {
		return name
	}
	return time.Local.String()
}

func zoneFromLink(path string) string {
	target, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	i := strings.Index(target, "zoneinfo/")
	if i < 0 {
		return ""
	}
	if name := target[i+len("zoneinfo/"):]; validZone(name) {
		return name
	}
	return ""
}

func validZone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func (s Settings) Validate() []FieldError {
	var errs []FieldError
	add := func(field, format string, args ...any) {
		errs = append(errs, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
	}
	intRange := func(field string, v, lo, hi int) {
		if v < lo || v > hi {
			add(field, "Allowed range: %d to %d", lo, hi)
		}
	}
	intRange("raw_retention_days", s.RawRetentionDays, minRawDays, maxRawDays)
	switch {
	case s.RollupRetentionDays > maxRollupDays:
		add("rollup_retention_days", "At most %d days", maxRollupDays)
	case s.RollupRetentionDays < max(s.RawRetentionDays, minRawDays):
		add("rollup_retention_days", "At least the detailed history retention (%d days)", max(s.RawRetentionDays, minRawDays))
	}
	intRange("sample_interval_sec", s.SampleIntervalSec, minIntervalSec, maxIntervalSec)
	if v := s.ProcessIntervalSec; math.IsNaN(v) || v < minProcIntervalSec || v > maxIntervalSec {
		add("process_interval_sec", "Allowed range: %g to %d", minProcIntervalSec, maxIntervalSec)
	}
	intRange("process_count", s.ProcessCount, minProcessCount, maxProcessCount)
	for _, a := range s.GPUAgents {
		if msg := checkAgentURL(a); msg != "" {
			add("gpu_agents", "%s: %s", a, msg)
		}
	}
	for key, c := range s.GPUCards {
		if utf8.RuneCountInString(c.Alias) > maxAliasLen {
			add("gpu_cards", "%s: name is longer than %d characters", key, maxAliasLen)
		}
	}
	if !slices.Contains(SessionDays, s.SessionDays) {
		add("session_days", "Choose one of the listed values")
	}
	if s.Timezone == "" {
		add("timezone", "Specify a time zone, e.g. Europe/Moscow")
	} else if _, err := time.LoadLocation(s.Timezone); err != nil {
		add("timezone", "Unknown time zone %q", s.Timezone)
	}

	e := s.Energy
	if !slices.Contains(Currencies, e.Currency) {
		add("energy.currency", "Currency must be one of: %s", strings.Join(Currencies, ", "))
	}
	watts := func(field string, v float64) {
		if math.IsNaN(v) || v < 0 || v > maxWatts {
			add(field, "Number from 0 to %d", maxWatts)
		}
	}
	price := func(field string, v float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			add(field, "Price cannot be negative")
		}
	}
	price("energy.price_day", e.PriceDay)
	price("energy.price_night", e.PriceNight)
	if !validHHMM(e.NightStart) {
		add("energy.night_start", "Time in HH:MM format, e.g. 23:00")
	}
	if !validHHMM(e.NightEnd) {
		add("energy.night_end", "Time in HH:MM format, e.g. 07:00")
	}
	watts("energy.other_watts", e.OtherWatts)
	for name, d := range map[string]DiskWatts{"disk_hdd": e.DiskHDD, "disk_ssd": e.DiskSSD, "disk_nvme": e.DiskNVMe} {
		watts("energy."+name+".active", d.Active)
		watts("energy."+name+".idle", d.Idle)
		watts("energy."+name+".standby", d.Standby)
	}
	return errs
}

func checkAgentURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "expected an address like http://host:9101"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "address must start with http:// or https://"
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
		return "scheme, host and port only, no path"
	}
	return ""
}

func validHHMM(v string) bool {
	_, err := time.Parse("15:04", v)
	return err == nil && len(v) == 5
}

func (s Settings) SessionLifetime() time.Duration {
	return time.Duration(s.SessionDays) * 24 * time.Hour
}

func (s Settings) Location() *time.Location {
	if s.Timezone == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.Local
	}
	return loc
}

func (s Settings) normalize() Settings {
	agents := make([]string, 0, len(s.GPUAgents))
	for _, a := range s.GPUAgents {
		if a = strings.TrimRight(strings.TrimSpace(a), "/"); a != "" {
			agents = append(agents, a)
		}
	}
	s.GPUAgents = agents
	s.Timezone = strings.TrimSpace(s.Timezone)
	s.Energy.Currency = strings.ToUpper(strings.TrimSpace(s.Energy.Currency))
	cards := make(map[string]GPUCard, len(s.GPUCards))
	for key, c := range s.GPUCards {
		c.Alias = strings.TrimSpace(c.Alias)
		if c != (GPUCard{}) {
			cards[key] = c
		}
	}
	s.GPUCards = cards
	muted := append([]string{}, s.HealthMuted...)
	slices.Sort(muted)
	s.HealthMuted = slices.Compact(muted)
	return s
}

func (s Settings) clone() Settings {
	s.GPUAgents = slices.Clone(s.GPUAgents)
	s.GPUCards = maps.Clone(s.GPUCards)
	s.HealthMuted = slices.Clone(s.HealthMuted)
	return s
}

type Persister interface {
	LoadSettings() (data []byte, ok bool, err error)
	SaveSettings(data []byte) error
}

type TariffPersister interface {
	SaveSettingsWithTariff(data []byte, t Tariff, at time.Time) error
}

type Manager struct {
	p  Persister
	mu sync.RWMutex
	s  Settings
}

func NewManager(p Persister, defaults Settings) (*Manager, error) {
	m := &Manager{p: p, s: defaults.clone()}
	data, ok, err := p.LoadSettings()
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	if !ok {
		if err := m.saveDefaults(); err != nil {
			log.Printf("settings: save the initial values: %v", err)
		}
		return m, nil
	}
	s := defaults.clone()
	if err := json.Unmarshal(data, &s); err != nil {
		log.Printf("settings: stored row is unreadable, using defaults: %v", err)
		return m, nil
	}
	s = s.normalize()
	if errs := s.Validate(); len(errs) > 0 {
		log.Printf("settings: stored row is invalid (%s: %s), using defaults", errs[0].Field, errs[0].Message)
		return m, nil
	}
	m.s = s
	return m, nil
}

func (m *Manager) saveDefaults() error {
	if len(m.s.Validate()) > 0 {
		return nil
	}
	data, err := json.Marshal(m.s)
	if err != nil {
		return err
	}
	return m.p.SaveSettings(data)
}

func (m *Manager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.s.clone()
}

func (m *Manager) Update(s Settings) ([]FieldError, error) {
	s = s.clone().normalize()
	if errs := s.Validate(); len(errs) > 0 {
		return errs, nil
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tp, history := m.p.(TariffPersister)
	if history && s.Energy.Tariff() != m.s.Energy.Tariff() {
		err = tp.SaveSettingsWithTariff(data, s.Energy.Tariff(), time.Now())
	} else {
		err = m.p.SaveSettings(data)
	}
	if err != nil {
		return nil, fmt.Errorf("save settings: %w", err)
	}
	m.s = s
	return nil, nil
}

func (m *Manager) RenameGPUCard(from, to string) error { return m.moveGPUCard(from, to) }

func (m *Manager) ForgetGPUCard(key string) error { return m.moveGPUCard(key, "") }

func (m *Manager) moveGPUCard(from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.s.clone()
	card, changed := next.GPUCards[from]
	if changed {
		delete(next.GPUCards, from)
		if _, ok := next.GPUCards[to]; !ok && to != "" {
			next.GPUCards[to] = card
		}
	}
	muted := make([]string, 0, len(next.HealthMuted))
	for _, id := range next.HealthMuted {
		rest, ok := strings.CutPrefix(id, "gpu:"+from+":")
		moved := "gpu:" + to + ":" + rest
		if id == "gpu_temp:"+from {
			ok, moved = true, "gpu_temp:"+to
		}
		switch {
		case !ok:
			muted = append(muted, id)
		case to != "":
			muted = append(muted, moved)
		}
		changed = changed || ok
	}
	next.HealthMuted = muted
	if !changed {
		return nil
	}
	next = next.normalize()
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := m.p.SaveSettings(data); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	m.s = next
	return nil
}

type TariffSetter func(t Tariff, save func(data []byte) error) error

// fn runs under the settings mutex: calling Get or Update from it deadlocks.
func (m *Manager) ApplyTariff(fn func(cur Settings, set TariffSetter) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := func(t Tariff, save func(data []byte) error) error {
		next := m.s.clone()
		next.Energy = next.Energy.WithTariff(t)
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := save(data); err != nil {
			return err
		}
		m.s = next
		return nil
	}
	return fn(m.s.clone(), set)
}
