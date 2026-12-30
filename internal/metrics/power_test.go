package metrics

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseEnergyUj(t *testing.T) {
	v, err := ParseEnergyUj("123456789\n")
	require.NoError(t, err)
	require.Equal(t, uint64(123456789), v)

	_, err = ParseEnergyUj("not-a-number")
	require.Error(t, err)
}

func TestWattsFromDelta(t *testing.T) {
	const rng = 262143328850
	for name, c := range map[string]struct {
		prev, cur, max uint64
		dt             time.Duration
		watts          float64
		ok             bool
	}{
		"2 J in a second":            {1_000_000, 3_000_000, rng, time.Second, 2, true},
		"wraparound":                 {rng - 60_000_000, 40_000_000, rng, 2 * time.Second, 50, true},
		"one unit back":              {5_000_061, 5_000_000, rng, 7690 * time.Millisecond, 0, false},
		"back after a long interval": {5_000_061, 5_000_000, rng, 10 * time.Minute, 0, false},
		"reset to zero mid-range":    {rng / 10 * 7, 0, rng, 2 * time.Second, 0, false},
		"jump forward":               {0, 100_000_000_000, rng, 2 * time.Second, 0, false},
		"reset, range unknown":       {900, 100, 0, time.Second, 0, false},
		"no time elapsed":            {0, 100, rng, 0, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, ok := WattsFromDelta(c.prev, c.cur, c.max, c.dt)
			require.Equal(t, c.ok, ok)
			if ok {
				require.InDelta(t, c.watts, w, 1e-6)
			}
		})
	}
}

func TestReadRAPL(t *testing.T) {
	sys := t.TempDir()
	dir := filepath.Join(sys, "class", "powercap", "intel-rapl:0")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "name"), []byte("package-0\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "energy_uj"), []byte("500000\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "max_energy_range_uj"), []byte("1000000000\n"), 0o644))

	r, ok := ReadRAPL(sys)
	require.True(t, ok)
	require.Equal(t, uint64(500000), r.EnergyUj)
	require.Equal(t, uint64(1000000000), r.MaxRangeUj)
}

func withMSRDevice(t *testing.T, path string) {
	t.Helper()
	old := msrDevice
	msrDevice = path
	t.Cleanup(func() { msrDevice = old })
}

func TestReadRAPL_Missing(t *testing.T) {
	withMSRDevice(t, filepath.Join(t.TempDir(), "no-msr"))
	_, ok := ReadRAPL(t.TempDir())
	require.False(t, ok)
}

func TestReadRAPL_FallsBackToMSR(t *testing.T) {
	path := filepath.Join(t.TempDir(), "msr")
	f, err := os.Create(path)
	require.NoError(t, err)
	writeMSR(t, f, 0x606, 0xA0E03)
	writeMSR(t, f, 0x611, 0x8000)
	require.NoError(t, f.Close())
	withMSRDevice(t, path)

	r, ok := ReadRAPL(t.TempDir())
	require.True(t, ok)
	require.Equal(t, uint64(2_000_000), r.EnergyUj)
}

func writeMSR(t *testing.T, f *os.File, addr int64, v uint64) {
	t.Helper()
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], v)
	_, err := f.WriteAt(buf[:], addr)
	require.NoError(t, err)
}

func TestReadRAPLMSR_Intel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "msr")
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	writeMSR(t, f, 0x606, 0xA0E03)
	writeMSR(t, f, 0x611, 0xFFFF_0000_0000_4000)

	r, ok := readRAPLMSR(path)
	require.True(t, ok)
	require.Equal(t, uint64(1_000_000), r.EnergyUj)
	require.Equal(t, uint64(math.Exp2(32)*1e6/16384), r.MaxRangeUj)
}

func TestReadRAPLMSR_Unavailable(t *testing.T) {
	_, ok := readRAPLMSR(filepath.Join(t.TempDir(), "nope"))
	require.False(t, ok)

	path := filepath.Join(t.TempDir(), "msr")
	require.NoError(t, os.WriteFile(path, nil, 0o644))
	_, ok = readRAPLMSR(path)
	require.False(t, ok)
}
