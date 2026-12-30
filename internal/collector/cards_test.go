package collector

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type fakeCards struct {
	names  map[string]string
	merged [][2]string
	err    error
}

func (f *fakeCards) Insert(metrics.Snapshot) error { return nil }
func (f *fakeCards) GPUCardName(key string) (string, bool, error) {
	n, ok := f.names[key]
	return n, ok, nil
}
func (f *fakeCards) MergeGPUCard(from, to string) error {
	if f.err != nil {
		return f.err
	}
	f.merged = append(f.merged, [2]string{from, to})
	delete(f.names, from)
	return nil
}

func (f *fakeCards) DeleteGPUCard(key string) error { delete(f.names, key); return nil }

func keys(gpus []gpu.GPU) []string {
	var out []string
	for _, g := range gpus {
		out = append(out, g.Key)
	}
	return out
}

func TestIdentifyCards(t *testing.T) {
	w := 10.0
	card := func(place, name, id string) gpu.GPU { return gpu.GPU{Key: place, Name: name, UUID: id, Watts: &w} }
	st := &fakeCards{names: map[string]string{"a#0": "RTX", "b#0": "RTX", "c#0": "Old card"}}
	c := New("/s", "/p", "/", testSettings(t, 1, 1, 10, nil), st, nil)
	now := time.Now()

	cache := []gpu.GPU{card("a#0", "RTX", "GPU-1"), card("a#1", "RTX", "GPU-2"), card("old#0", "RTX", "")}
	require.Equal(t, []string{"GPU-1", "GPU-2", "old#0"}, keys(c.identifyCards(cache, now)))
	require.Equal(t, "a#0", cache[0].Key)
	c.identifyCards(cache, now)
	require.Equal(t, [][2]string{{"a#0", "GPU-1"}}, st.merged)

	require.Equal(t, []string{"GPU-1"}, keys(c.identifyCards([]gpu.GPU{card("b#0", "RTX", "GPU-1")}, now)))
	require.Equal(t, []string{"GPU-3"}, keys(c.identifyCards([]gpu.GPU{card("c#0", "RTX", "GPU-3")}, now)))
	require.Equal(t, [][2]string{{"a#0", "GPU-1"}, {"b#0", "GPU-1"}}, st.merged)

	require.Equal(t, []string{"GPU-1"}, keys(c.identifyCards([]gpu.GPU{{Key: "b#0", Status: gpu.StatusNoTool}}, now)))
	require.Equal(t, []string{"b#0"}, keys(c.identifyCards([]gpu.GPU{card("b#0", "RTX", "")}, now)))
	st.names["b#0"] = "RTX"
	c.identifyCards([]gpu.GPU{card("b#0", "RTX", "GPU-1")}, now)
	require.Len(t, st.merged, 3)

	twice := c.identifyCards([]gpu.GPU{{Key: "x#0", UUID: "GPU-9"}, card("y#0", "RTX", "GPU-9"), card("z#0", "RTX", "GPU-9")}, now)
	require.Equal(t, []string{"GPU-9"}, keys(twice))
	require.NotNil(t, twice[0].Watts)
}

func TestIdentifyCards_RetriesFailedMerge(t *testing.T) {
	w := 10.0
	st := &fakeCards{names: map[string]string{"a#0": "RTX"}, err: errors.New("disk full")}
	c := New("/s", "/p", "/", testSettings(t, 1, 1, 10, nil), st, nil)
	now := time.Now()
	in := []gpu.GPU{{Key: "a#0", Name: "RTX", UUID: "GPU-1", Watts: &w}}
	require.Equal(t, []string{"GPU-1"}, keys(c.identifyCards(in, now)))
	st.err = nil
	c.identifyCards(in, now.Add(time.Second))
	require.Empty(t, st.merged)
	c.identifyCards(in, now.Add(mergeRetry))
	require.Len(t, st.merged, 1)
}

func TestCardMovesBetweenVMs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer st.Close()
	sm := testSettings(t, 1, 1, 10, nil)
	s := sm.Get()
	s.GPUCards = map[string]settings.GPUCard{"vm1:9101#0": {Alias: "Main"}}
	_, err = sm.Update(s)
	require.NoError(t, err)
	c := New("/s", "/p", "/", sm, st, nil)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	w := 60.0
	step := 0
	tick := func(vm, id string) {
		at := base.Add(time.Duration(step) * time.Minute)
		step++
		g := []gpu.GPU{{Key: vm + ":9101#0", Source: vm + ":9101", Name: "RTX", UUID: id, Watts: &w}}
		require.NoError(t, st.Insert(metrics.Snapshot{Time: at, GPUs: c.identifyCards(g, at)}))
		require.NoError(t, st.Rollup(at.Add(time.Minute)))
	}
	tick("vm1", "")
	tick("vm2", "")
	tick("vm1", "GPU-1")
	cards, err := st.GPUCards()
	require.NoError(t, err)
	require.Len(t, cards, 2)
	tick("vm2", "GPU-1")

	cards, err = st.GPUCards()
	require.NoError(t, err)
	require.Len(t, cards, 1)
	require.Equal(t, "GPU-1", cards[0].Key)
	require.Equal(t, "vm2:9101", cards[0].Source)
	require.Equal(t, map[string]settings.GPUCard{"GPU-1": {Alias: "Main"}}, sm.Get().GPUCards)
	hist, err := st.GPUHistory(base, base.Add(time.Hour), 1000)
	require.NoError(t, err)
	require.Len(t, hist, 1)
	require.Len(t, hist[0].Points, 4)
}

func TestMergeAndRemoveGPUCard(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer st.Close()
	sm := testSettings(t, 1, 1, 10, nil)
	s := sm.Get()
	s.GPUCards = map[string]settings.GPUCard{"old#0": {Alias: "Main"}, "sold#0": {Hidden: true}, "ghost#0": {Alias: "x"}}
	s.HealthMuted = []string{"gpu_temp:sold#0", "disk:sda"}
	_, err = sm.Update(s)
	require.NoError(t, err)
	meter := energy.NewMeter(st, sm.Get)
	c := New("/s", "/p", "/", sm, st, meter)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	w := 60.0
	card := func(key, name string) gpu.GPU { return gpu.GPU{Key: key, Name: name, Watts: &w} }
	require.NoError(t, st.Insert(metrics.Snapshot{Time: at, GPUs: []gpu.GPU{
		card("GPU-1", "RTX"), card("old#0", "RTX"), card("sold#0", "GTX"), card("other#0", "GTX")}}))
	require.NoError(t, st.Rollup(at.Add(time.Minute)))
	require.NoError(t, st.AddEnergy(at, []store.EnergyRow{{Component: "gpu:GPU-1", Wh: 10}, {Component: "gpu:old#0", Wh: 5}, {Component: "gpu:sold#0", Wh: 7}}, true))
	c.current = metrics.Snapshot{GPUs: []gpu.GPU{card("GPU-1", "RTX")}}

	require.ErrorIs(t, c.RemoveGPUCard("GPU-1"), store.ErrGPUCardOnline)
	require.ErrorIs(t, c.MergeGPUCard("GPU-1", "old#0"), store.ErrGPUCardOnline)
	require.ErrorIs(t, c.RemoveGPUCard("none"), store.ErrGPUCardNotFound)
	require.ErrorIs(t, c.MergeGPUCard("old#0", "none"), store.ErrGPUCardNotFound)
	require.ErrorIs(t, c.MergeGPUCard("old#0", "old#0"), store.ErrGPUCardNotFound)
	require.ErrorIs(t, c.MergeGPUCard("old#0", "sold#0"), store.ErrGPUCardsDiffer)
	cards, err := st.GPUCards()
	require.NoError(t, err)
	require.Len(t, cards, 4)

	require.NoError(t, c.MergeGPUCard("old#0", "GPU-1"))
	require.NoError(t, c.RemoveGPUCard("sold#0"))
	require.NoError(t, c.RemoveGPUCard("ghost#0"))

	cards, err = st.GPUCards()
	require.NoError(t, err)
	require.Len(t, cards, 2)
	require.Equal(t, map[string]settings.GPUCard{"GPU-1": {Alias: "Main"}}, sm.Get().GPUCards)
	require.Equal(t, []string{"disk:sda"}, sm.Get().HealthMuted)
	hist, err := st.GPUHistory(at, at.Add(time.Hour), 100)
	require.NoError(t, err)
	require.Len(t, hist, 2)

	total, err := meter.Period(at, at.Add(time.Hour))
	require.NoError(t, err)
	require.InDelta(t, 22, total.Wh, 1e-9)
	require.Equal(t, "Main", total.Components[0].Label)
	require.InDelta(t, 15, total.Components[0].Wh, 1e-9)
	require.Equal(t, "Removed GPUs", total.Components[1].Label)
	require.InDelta(t, 7, total.Components[1].Wh, 1e-9)

	require.NoError(t, st.AddEnergy(at, []store.EnergyRow{{Component: "gpu:other#0", Wh: 3}}, true))
	require.NoError(t, c.RemoveGPUCard("other#0"))
	total, err = meter.Period(at, at.Add(time.Hour))
	require.NoError(t, err)
	require.InDelta(t, 10, total.Components[1].Wh, 1e-9)
	counter, err := st.Counter()
	require.NoError(t, err)
	require.Len(t, counter.Rows, 2)
}
