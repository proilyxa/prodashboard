package metrics

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadMemTemp_MaxAcrossModules(t *testing.T) {
	sys := t.TempDir()
	hw0 := filepath.Join(sys, "class", "hwmon", "hwmon0")
	writeFile(t, filepath.Join(hw0, "name"), "spd5118\n")
	writeFile(t, filepath.Join(hw0, "temp1_input"), "42000\n")
	hw1 := filepath.Join(sys, "class", "hwmon", "hwmon1")
	writeFile(t, filepath.Join(hw1, "name"), "spd5118\n")
	writeFile(t, filepath.Join(hw1, "temp1_input"), "47500\n")
	hw2 := filepath.Join(sys, "class", "hwmon", "hwmon2")
	writeFile(t, filepath.Join(hw2, "name"), "coretemp\n")
	writeFile(t, filepath.Join(hw2, "temp1_input"), "90000\n")

	v, ok := ReadMemTemp(sys)
	require.True(t, ok)
	require.InDelta(t, 47.5, v, 1e-9)
}

func TestReadMemTemp_None(t *testing.T) {
	_, ok := ReadMemTemp(t.TempDir())
	require.False(t, ok)
}

func TestParseDmidecodeMemSpeed(t *testing.T) {
	out := `# dmidecode 3.5
Memory Device
	Size: 32 GB
	Speed: 6000 MT/s
	Configured Memory Speed: 5600 MT/s

Memory Device
	Size: No Module Installed
	Speed: Unknown

Memory Device
	Size: 32 GB
	Speed: 6000 MT/s
	Configured Memory Speed: 5600 MT/s
`
	v, ok := parseDmidecodeMemSpeed([]byte(out))
	require.True(t, ok)
	require.InDelta(t, 5600.0, v, 1e-9)
}

func TestParseDmidecodeMemSpeed_FallbackToSpeed(t *testing.T) {
	out := `Memory Device
	Size: 16 GB
	Speed: 3200 MT/s
`
	v, ok := parseDmidecodeMemSpeed([]byte(out))
	require.True(t, ok)
	require.InDelta(t, 3200.0, v, 1e-9)
}

func TestParseDmidecodeMemSpeed_NoneInstalled(t *testing.T) {
	out := `Memory Device
	Size: No Module Installed
	Speed: Unknown
`
	_, ok := parseDmidecodeMemSpeed([]byte(out))
	require.False(t, ok)
}

func TestParseDmidecodeMemSpeed_Empty(t *testing.T) {
	_, ok := parseDmidecodeMemSpeed(nil)
	require.False(t, ok)
}
