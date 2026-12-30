package metrics

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHostCoreCount(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "devices", "system", "cpu", "online"), "0-23\n")
	require.Equal(t, 24, HostCoreCount(sys))
}

func TestHostCoreCount_Sparse(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "devices", "system", "cpu", "online"), "0-3,8,12-13\n")
	require.Equal(t, 7, HostCoreCount(sys))
}

func TestHostCoreCount_Missing(t *testing.T) {
	require.Equal(t, 0, HostCoreCount(t.TempDir()))
}

func TestParseCPUList(t *testing.T) {
	require.ElementsMatch(t, []int{0, 1, 2, 3, 4, 5, 6, 7}, parseCPUList("0-7"))
	require.ElementsMatch(t, []int{0, 1, 2, 8, 9}, parseCPUList("0-2,8-9"))
	require.ElementsMatch(t, []int{3}, parseCPUList("3"))
	require.ElementsMatch(t, []int{0, 2, 4}, parseCPUList("0,2,4"))
	require.Empty(t, parseCPUList(""))
	require.Empty(t, parseCPUList("\n"))
}

func TestCoreTypes_HybridFromCpuCoreAtom(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "devices", "cpu_core", "cpus"), "0-7\n")
	writeFile(t, filepath.Join(sys, "devices", "cpu_atom", "cpus"), "8-23\n")

	types := coreTypes(sys, 24)
	require.Equal(t, "P", types[0])
	require.Equal(t, "P", types[7])
	require.Equal(t, "E", types[8])
	require.Equal(t, "E", types[23])
}

func TestCoreTypes_NonHybrid(t *testing.T) {
	sys := t.TempDir()
	types := coreTypes(sys, 4)
	for i := 0; i < 4; i++ {
		require.Equal(t, "", types[i])
	}
}

func TestCoreTypes_FallbackByMaxFreq(t *testing.T) {
	sys := t.TempDir()
	mk := func(cpu, maxKHz string) {
		writeFile(t, filepath.Join(sys, "devices", "system", "cpu", cpu, "cpufreq", "cpuinfo_max_freq"), maxKHz+"\n")
	}
	mk("cpu0", "5400000")
	mk("cpu1", "5400000")
	mk("cpu2", "4000000")
	mk("cpu3", "4000000")
	types := coreTypes(sys, 4)
	require.Equal(t, "P", types[0])
	require.Equal(t, "P", types[1])
	require.Equal(t, "E", types[2])
	require.Equal(t, "E", types[3])
}

func TestCoreTemps_PerCoreAndApprox(t *testing.T) {
	sys := t.TempDir()
	hw := filepath.Join(sys, "class", "hwmon", "hwmon3")
	writeFile(t, filepath.Join(hw, "name"), "coretemp\n")
	writeFile(t, filepath.Join(hw, "temp1_label"), "Package id 0\n")
	writeFile(t, filepath.Join(hw, "temp1_input"), "62000\n")
	writeFile(t, filepath.Join(hw, "temp2_label"), "Core 0\n")
	writeFile(t, filepath.Join(hw, "temp2_input"), "58000\n")
	writeFile(t, filepath.Join(hw, "temp3_label"), "Core 1\n")
	writeFile(t, filepath.Join(hw, "temp3_input"), "51000\n")

	coreToPhys := map[int]int{0: 0, 1: 1, 2: 99}
	temps, approx := coreTemps(sys, 3, coreToPhys)

	require.NotNil(t, temps[0])
	require.InDelta(t, 58.0, *temps[0], 1e-9)
	require.False(t, approx[0])

	require.NotNil(t, temps[1])
	require.InDelta(t, 51.0, *temps[1], 1e-9)
	require.False(t, approx[1])

	require.NotNil(t, temps[2])
	require.InDelta(t, 62.0, *temps[2], 1e-9)
	require.True(t, approx[2])
}

func TestCoreTemps_NoCoretemp(t *testing.T) {
	sys := t.TempDir()
	temps, approx := coreTemps(sys, 2, map[int]int{0: 0, 1: 1})
	require.Nil(t, temps[0])
	require.Nil(t, temps[1])
	require.False(t, approx[0])
}

func TestBuildCoreTopologyAndCollect(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "devices", "cpu_core", "cpus"), "0-1\n")
	writeFile(t, filepath.Join(sys, "devices", "cpu_atom", "cpus"), "2\n")
	mkfreq := func(cpu, curKHz string) {
		writeFile(t, filepath.Join(sys, "devices", "system", "cpu", cpu, "cpufreq", "scaling_cur_freq"), curKHz+"\n")
	}
	mkfreq("cpu0", "4800000")
	mkfreq("cpu1", "3100000")
	mkfreq("cpu2", "2400000")
	hw := filepath.Join(sys, "class", "hwmon", "hwmon0")
	writeFile(t, filepath.Join(hw, "name"), "coretemp\n")
	writeFile(t, filepath.Join(hw, "temp1_label"), "Package id 0\n")
	writeFile(t, filepath.Join(hw, "temp1_input"), "60000\n")
	writeFile(t, filepath.Join(hw, "temp2_label"), "Core 0\n")
	writeFile(t, filepath.Join(hw, "temp2_input"), "58000\n")
	writeFile(t, filepath.Join(hw, "temp3_label"), "Core 1\n")
	writeFile(t, filepath.Join(hw, "temp3_input"), "51000\n")

	topo := BuildCoreTopology(sys, 3)
	cores := CollectCores(sys, t.TempDir(), topo, []float64{42, 8, 2})

	require.Len(t, cores, 3)
	require.Equal(t, "P", cores[0].Type)
	require.Equal(t, "E", cores[2].Type)
	require.InDelta(t, 42.0, cores[0].LoadPercent, 1e-9)
	require.InDelta(t, 4800.0, cores[0].FreqMHz, 1e-9)
	require.NotNil(t, cores[0].TempCelsius)
	require.InDelta(t, 58.0, *cores[0].TempCelsius, 1e-9)
	require.False(t, cores[0].TempApprox)
	require.NotNil(t, cores[2].TempCelsius)
	require.InDelta(t, 60.0, *cores[2].TempCelsius, 1e-9)
	require.True(t, cores[2].TempApprox)
}

func TestCollectCores_FreqFromCpuinfo(t *testing.T) {
	sys, proc := t.TempDir(), t.TempDir()
	info := func(flags string) string {
		return "processor\t: 0\ncpu MHz\t\t: 4500.000\nflags\t\t: " + flags + "\nvmx flags\t: vnmi\n\n" +
			"processor\t: 1\ncpu MHz\t\t: 3808.126\nflags\t\t: " + flags + "\n"
	}
	topo := CoreTopology{N: 2, Types: []string{"", ""}}

	writeFile(t, filepath.Join(proc, "cpuinfo"), info("fpu aperfmperf pni"))
	cores := CollectCores(sys, proc, topo, nil)
	require.InDelta(t, 4500, cores[0].FreqMHz, 1e-9)
	require.InDelta(t, 3808.126, cores[1].FreqMHz, 1e-9)

	writeFile(t, filepath.Join(proc, "cpuinfo"), info("fpu pni hypervisor"))
	require.Zero(t, CollectCores(sys, proc, topo, nil)[0].FreqMHz)

	writeFile(t, filepath.Join(proc, "cpuinfo"), info("aperfmperf"))
	writeFile(t, filepath.Join(sys, "devices", "system", "cpu", "cpu0", "cpufreq", "scaling_cur_freq"), "800000\n")
	require.InDelta(t, 800, CollectCores(sys, proc, topo, nil)[0].FreqMHz, 1e-9)
}
