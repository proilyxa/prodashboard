package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/settings"
)

type memPersister struct {
	data    []byte
	saves   int
	saveErr error
}

func (p *memPersister) LoadSettings() ([]byte, bool, error) {
	if p.data == nil {
		return nil, false, nil
	}
	return p.data, true, nil
}

func (p *memPersister) SaveSettings(data []byte) error {
	if p.saveErr != nil {
		return p.saveErr
	}
	p.data = append([]byte(nil), data...)
	p.saves++
	return nil
}

func envConfig() config.Config {
	return config.Config{
		SampleInterval:  2 * time.Second,
		ProcessInterval: 3 * time.Second,
		ProcessCount:    20,
		Retention:       168 * time.Hour,
		GPUAgents:       []string{"http://10.0.0.5:9101"},
		EnergyPrice:     6.5,
		Timezone:        "Europe/Moscow",
	}
}

func TestDefaults_FromEnv(t *testing.T) {
	d := settings.Defaults(envConfig())
	require.Equal(t, 7, d.RawRetentionDays)
	require.Equal(t, 183, d.RollupRetentionDays)
	require.Equal(t, 2, d.SampleIntervalSec)
	require.Equal(t, 3.0, d.ProcessIntervalSec)
	require.Equal(t, 20, d.ProcessCount)
	require.Equal(t, []string{"http://10.0.0.5:9101"}, d.GPUAgents)
	require.Equal(t, "Europe/Moscow", d.Timezone)
	require.Equal(t, "RUB", d.Energy.Currency)
	require.InDelta(t, 6.5, d.Energy.PriceDay, 1e-9)
	require.Equal(t, "23:00", d.Energy.NightStart)
	require.Equal(t, "07:00", d.Energy.NightEnd)
	require.Equal(t, settings.DiskWatts{Active: 7, Idle: 4.5, Standby: 0.8}, d.Energy.DiskHDD)
	require.Equal(t, settings.DiskWatts{Active: 2.5, Idle: 0.5, Standby: 0.5}, d.Energy.DiskSSD)
	require.Equal(t, settings.DiskWatts{Active: 5, Idle: 1.5, Standby: 1.5}, d.Energy.DiskNVMe)
	require.True(t, d.Energy.CounterEnabled)
	require.Empty(t, d.Validate())
}

func TestDefaults_OutOfRangeEnvIsClampedAndValid(t *testing.T) {
	cfg := envConfig()
	cfg.Retention = 365 * 24 * time.Hour
	cfg.SampleInterval = 500 * time.Millisecond
	cfg.Timezone = "Not/AZone"
	d := settings.Defaults(cfg)
	require.Equal(t, 90, d.RawRetentionDays)
	require.Equal(t, 183, d.RollupRetentionDays)
	require.Equal(t, 1, d.SampleIntervalSec)
	require.NotEqual(t, "Not/AZone", d.Timezone)
	require.Empty(t, d.Validate())
}

func fieldsOf(errs []settings.FieldError) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Field)
	}
	return out
}

func TestValidate_RejectsBadValues(t *testing.T) {
	cases := []struct {
		name  string
		mod   func(s *settings.Settings)
		field string
	}{
		{"zero raw days", func(s *settings.Settings) { s.RawRetentionDays = 0 }, "raw_retention_days"},
		{"raw days too big", func(s *settings.Settings) { s.RawRetentionDays = 91 }, "raw_retention_days"},
		{"rollup shorter than raw", func(s *settings.Settings) { s.RawRetentionDays = 10; s.RollupRetentionDays = 5 }, "rollup_retention_days"},
		{"rollup too long", func(s *settings.Settings) { s.RollupRetentionDays = 4000 }, "rollup_retention_days"},
		{"zero interval", func(s *settings.Settings) { s.SampleIntervalSec = 0 }, "sample_interval_sec"},
		{"process interval", func(s *settings.Settings) { s.ProcessIntervalSec = 61 }, "process_interval_sec"},
		{"process interval too short", func(s *settings.Settings) { s.ProcessIntervalSec = 0.4 }, "process_interval_sec"},
		{"process count", func(s *settings.Settings) { s.ProcessCount = 0 }, "process_count"},
		{"agent without scheme", func(s *settings.Settings) { s.GPUAgents = []string{"10.0.0.5:9101"} }, "gpu_agents"},
		{"agent ftp", func(s *settings.Settings) { s.GPUAgents = []string{"ftp://host:21"} }, "gpu_agents"},
		{"agent with path", func(s *settings.Settings) { s.GPUAgents = []string{"http://host:9101/gpu"} }, "gpu_agents"},
		{"unknown timezone", func(s *settings.Settings) { s.Timezone = "Mars/Olympus" }, "timezone"},
		{"empty timezone", func(s *settings.Settings) { s.Timezone = "" }, "timezone"},
		{"unknown currency", func(s *settings.Settings) { s.Energy.Currency = "GBP" }, "energy.currency"},
		{"negative price", func(s *settings.Settings) { s.Energy.PriceDay = -1 }, "energy.price_day"},
		{"negative night price", func(s *settings.Settings) { s.Energy.PriceNight = -1 }, "energy.price_night"},
		{"bad night start", func(s *settings.Settings) { s.Energy.NightStart = "25:00" }, "energy.night_start"},
		{"bad night end", func(s *settings.Settings) { s.Energy.NightEnd = "7" }, "energy.night_end"},
		{"negative other", func(s *settings.Settings) { s.Energy.OtherWatts = -5 }, "energy.other_watts"},
		{"negative disk", func(s *settings.Settings) { s.Energy.DiskHDD.Idle = -1 }, "energy.disk_hdd.idle"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := settings.Defaults(envConfig())
			tc.mod(&s)
			errs := s.Validate()
			require.Contains(t, fieldsOf(errs), tc.field)
			for _, e := range errs {
				require.NotEmpty(t, e.Message)
			}
		})
	}
}

func TestValidate_AcceptsHTTPSAgentsAndUTC(t *testing.T) {
	s := settings.Defaults(envConfig())
	s.GPUAgents = []string{"https://vm.local", "http://192.168.0.60:9101"}
	s.Timezone = "UTC"
	require.Empty(t, s.Validate())
}

func TestValidate_AcceptsFractionalProcessInterval(t *testing.T) {
	s := settings.Defaults(envConfig())
	s.ProcessIntervalSec = 1.5
	require.Empty(t, s.Validate())
}

func TestLocation(t *testing.T) {
	s := settings.Defaults(envConfig())
	s.Timezone = "Asia/Tokyo"
	require.Equal(t, "Asia/Tokyo", s.Location().String())
	s.Timezone = "Mars/Olympus"
	require.Equal(t, time.Local, s.Location())
}

func TestManager_NoStoredRowUsesDefaults(t *testing.T) {
	d := settings.Defaults(envConfig())
	m, err := settings.NewManager(&memPersister{}, d)
	require.NoError(t, err)
	require.Equal(t, d, m.Get())
}

func TestManager_GetReturnsCopy(t *testing.T) {
	m, err := settings.NewManager(&memPersister{}, settings.Defaults(envConfig()))
	require.NoError(t, err)
	got := m.Get()
	got.GPUAgents[0] = "http://evil:1"
	require.Equal(t, "http://10.0.0.5:9101", m.Get().GPUAgents[0])
}

func TestManager_InvalidUpdateKeepsSaved(t *testing.T) {
	p := &memPersister{}
	d := settings.Defaults(envConfig())
	m, err := settings.NewManager(p, d)
	require.NoError(t, err)

	bad := m.Get()
	bad.SampleIntervalSec = 0
	errs, err := m.Update(bad)
	require.NoError(t, err)
	require.Equal(t, []string{"sample_interval_sec"}, fieldsOf(errs))
	require.Equal(t, 1, p.saves)
	require.Equal(t, d, m.Get())
}

func TestManager_UpdatePersistsAndSurvivesRestart(t *testing.T) {
	p := &memPersister{}
	m, err := settings.NewManager(p, settings.Defaults(envConfig()))
	require.NoError(t, err)

	s := m.Get()
	s.SampleIntervalSec = 5
	s.GPUAgents = []string{"http://192.168.122.50:9101"}
	s.Energy.Currency = "EUR"
	errs, err := m.Update(s)
	require.NoError(t, err)
	require.Empty(t, errs)
	require.Equal(t, 5, m.Get().SampleIntervalSec)

	cfg := envConfig()
	cfg.SampleInterval = 10 * time.Second
	m2, err := settings.NewManager(p, settings.Defaults(cfg))
	require.NoError(t, err)
	got := m2.Get()
	require.Equal(t, 5, got.SampleIntervalSec)
	require.Equal(t, []string{"http://192.168.122.50:9101"}, got.GPUAgents)
	require.Equal(t, "EUR", got.Energy.Currency)
}

func TestManager_SaveErrorKeepsCurrent(t *testing.T) {
	p := &memPersister{saveErr: errors.New("disk full")}
	d := settings.Defaults(envConfig())
	m, err := settings.NewManager(p, d)
	require.NoError(t, err)
	s := m.Get()
	s.ProcessCount = 50
	_, err = m.Update(s)
	require.Error(t, err)
	require.Equal(t, d, m.Get())
}

func TestManager_StoredRowMissingNewFieldsKeepsDefaults(t *testing.T) {
	p := &memPersister{data: []byte(`{"raw_retention_days":14,"rollup_retention_days":200,"sample_interval_sec":3,"process_interval_sec":3,"process_count":20,"gpu_agents":[],"timezone":"UTC"}`)}
	m, err := settings.NewManager(p, settings.Defaults(envConfig()))
	require.NoError(t, err)
	got := m.Get()
	require.Equal(t, 14, got.RawRetentionDays)
	require.Equal(t, "RUB", got.Energy.Currency)
	require.True(t, got.Energy.CounterEnabled)
	require.True(t, got.HostGPU)
	require.False(t, got.VMTab)
}

func TestManager_LoadErrorIsReturned(t *testing.T) {
	_, err := settings.NewManager(failingLoad{}, settings.Defaults(envConfig()))
	require.Error(t, err)
}

type failingLoad struct{}

func (failingLoad) LoadSettings() ([]byte, bool, error) { return nil, false, errors.New("io") }
func (failingLoad) SaveSettings([]byte) error           { return nil }

func hostRootWith(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "etc"), 0o755))
	return root
}

func TestDefaults_TimezoneFromHostLocaltimeLink(t *testing.T) {
	root := hostRootWith(t)
	require.NoError(t, os.Symlink("/usr/share/zoneinfo/Europe/Moscow", filepath.Join(root, "etc", "localtime")))
	cfg := envConfig()
	cfg.Timezone = ""
	cfg.HostRoot = root
	require.Equal(t, "Europe/Moscow", settings.Defaults(cfg).Timezone)
}

func TestDefaults_TimezoneFromHostEtcTimezone(t *testing.T) {
	root := hostRootWith(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "etc", "localtime"), []byte("TZif"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "etc", "timezone"), []byte("America/Argentina/Ushuaia\n"), 0o644))
	cfg := envConfig()
	cfg.Timezone = ""
	cfg.HostRoot = root
	require.Equal(t, "America/Argentina/Ushuaia", settings.Defaults(cfg).Timezone)
}

func TestDefaults_TZEnvBeatsHostLocaltime(t *testing.T) {
	root := hostRootWith(t)
	require.NoError(t, os.Symlink("/usr/share/zoneinfo/Europe/Moscow", filepath.Join(root, "etc", "localtime")))
	cfg := envConfig()
	cfg.Timezone = "Asia/Tokyo"
	cfg.HostRoot = root
	require.Equal(t, "Asia/Tokyo", settings.Defaults(cfg).Timezone)
}

func TestDefaults_NoHostTimezoneFallsBackToProcess(t *testing.T) {
	cfg := envConfig()
	cfg.Timezone = ""
	want := settings.Defaults(cfg).Timezone
	cfg.HostRoot = hostRootWith(t)
	got := settings.Defaults(cfg).Timezone
	require.Equal(t, want, got)
	_, err := time.LoadLocation(got)
	require.NoError(t, err)
}

type tariffPersister struct {
	memPersister
	tariffs []settings.Tariff
	at      []time.Time
}

func (p *tariffPersister) SaveSettingsWithTariff(data []byte, t settings.Tariff, at time.Time) error {
	if err := p.SaveSettings(data); err != nil {
		return err
	}
	p.tariffs = append(p.tariffs, t)
	p.at = append(p.at, at)
	return nil
}

func TestManager_TariffChangeAddsHistoryRecord(t *testing.T) {
	cases := []struct {
		name   string
		change func(e *settings.Energy)
	}{
		{"price", func(e *settings.Energy) { e.PriceDay = 7.1 }},
		{"two_zone", func(e *settings.Energy) { e.TwoZone = true }},
		{"night price", func(e *settings.Energy) { e.PriceNight = 3 }},
		{"night start", func(e *settings.Energy) { e.NightStart = "22:00" }},
		{"night end", func(e *settings.Energy) { e.NightEnd = "06:00" }},
		{"currency", func(e *settings.Energy) { e.Currency = "EUR" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &tariffPersister{}
			m, err := settings.NewManager(p, settings.Defaults(envConfig()))
			require.NoError(t, err)
			s := m.Get()
			c.change(&s.Energy)
			before := time.Now()
			errs, err := m.Update(s)
			require.NoError(t, err)
			require.Empty(t, errs)
			require.Len(t, p.tariffs, 1)
			require.Equal(t, s.Energy.Tariff(), p.tariffs[0])
			require.False(t, p.at[0].Before(before))
			require.Equal(t, s.Energy.Tariff(), m.Get().Energy.Tariff())
		})
	}
}

func TestManager_SaveWithoutTariffChangeAddsNoRecord(t *testing.T) {
	p := &tariffPersister{}
	m, err := settings.NewManager(p, settings.Defaults(envConfig()))
	require.NoError(t, err)
	s := m.Get()
	s.SampleIntervalSec = 7
	s.Energy.OtherWatts = 12
	s.Energy.CounterEnabled = false
	_, err = m.Update(s)
	require.NoError(t, err)
	_, err = m.Update(s)
	require.NoError(t, err)
	require.Empty(t, p.tariffs)
	require.Equal(t, 3, p.saves)
}

func TestManager_ApplyTariffReplacesTariffFieldsOnlyAfterSave(t *testing.T) {
	p := &tariffPersister{}
	m, err := settings.NewManager(p, settings.Defaults(envConfig()))
	require.NoError(t, err)
	before := m.Get()
	prev := settings.Tariff{Currency: "USD", PriceDay: 0.2, TwoZone: true, PriceNight: 0.1, NightStart: "22:00", NightEnd: "06:00"}

	apply := func(save func([]byte) error) error {
		return m.ApplyTariff(func(cur settings.Settings, set settings.TariffSetter) error {
			require.Equal(t, before, cur)
			return set(prev, save)
		})
	}
	require.Error(t, apply(func([]byte) error { return errors.New("tx") }))
	require.Equal(t, before, m.Get())

	var saved []byte
	require.NoError(t, apply(func(data []byte) error { saved = data; return nil }))
	got := m.Get()
	require.Equal(t, prev, got.Energy.Tariff())
	require.Equal(t, before.Energy.OtherWatts, got.Energy.OtherWatts)
	require.Equal(t, before.SampleIntervalSec, got.SampleIntervalSec)
	require.Contains(t, string(saved), `"currency":"USD"`)
	require.Empty(t, p.tariffs)
}

func TestValidate_AcceptsAllCurrencies(t *testing.T) {
	for _, cur := range []string{"RUB", "USD", "EUR", "BYN"} {
		s := settings.Defaults(envConfig())
		s.Energy.Currency = cur
		require.Empty(t, s.Validate(), cur)
	}
}

func TestManager_RenameGPUCard(t *testing.T) {
	p := &memPersister{}
	m, err := settings.NewManager(p, settings.Defaults(config.Config{}))
	require.NoError(t, err)
	s := m.Get()
	s.GPUCards = map[string]settings.GPUCard{"a:1#0": {Alias: "Games"}, "b:1#0": {Alias: "LLM"}, "a:1#01": {Hidden: true}}
	s.HealthMuted = []string{"gpu:a:1#0:no_tool", "gpu_temp:a:1#0", "gpu_temp:a:1#01"}
	errs, err := m.Update(s)
	require.NoError(t, err)
	require.Empty(t, errs)

	saves := p.saves
	require.NoError(t, m.RenameGPUCard("none", "GPU-1"))
	require.Equal(t, saves, p.saves)

	require.NoError(t, m.RenameGPUCard("a:1#0", "GPU-1"))
	require.NoError(t, m.RenameGPUCard("b:1#0", "GPU-1"))
	m, err = settings.NewManager(p, settings.Defaults(config.Config{}))
	require.NoError(t, err)
	require.Equal(t, map[string]settings.GPUCard{"GPU-1": {Alias: "Games"}, "a:1#01": {Hidden: true}}, m.Get().GPUCards)
	require.ElementsMatch(t, []string{"gpu:GPU-1:no_tool", "gpu_temp:GPU-1", "gpu_temp:a:1#01"}, m.Get().HealthMuted)

	p.saveErr = errors.New("disk full")
	require.Error(t, m.RenameGPUCard("GPU-1", "GPU-2"))
	require.Contains(t, m.Get().GPUCards, "GPU-1")
}

func TestEnvironmentCountsOnlyOnTheFirstStart(t *testing.T) {
	p := &memPersister{}
	_, err := settings.NewManager(p, settings.Defaults(config.Config{EnergyPrice: 1, Timezone: "UTC"}))
	require.NoError(t, err)
	m, err := settings.NewManager(p, settings.Defaults(config.Config{EnergyPrice: 2, Timezone: "UTC"}))
	require.NoError(t, err)
	require.InDelta(t, 1, m.Get().Energy.PriceDay, 0)
}
