package metrics

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const diskstatsFixture = `   7       0 loop0 52 0 2088 12 0 0 0 0 0 40 12 0 0 0 0 0 0
   8       0 sda 1182 4 96446 1027 3204 1890 812312 7741 0 6400 9216 0 0 0 0 112 447
   8       1 sda1 1100 4 90000 1000 3200 1890 812300 7740 0 6300 9100 0 0 0 0 0 0
 259       0 nvme0n1 450887 112 31519718 50321 1066540 690207 74382044 1121034 0 744168 1191442 0 0 0 0 0 0
   9       0 md0 10 0 80 0 0 0 0 0 0 0 0 0 0 0 0 0 0
`

func TestReadDiskStats_ParsesSectorsPerDevice(t *testing.T) {
	proc := t.TempDir()
	writeFile(t, filepath.Join(proc, "diskstats"), diskstatsFixture+"garbage line\n")

	got, err := ReadDiskStats(proc)
	require.NoError(t, err)
	require.Equal(t, DiskIO{ReadSectors: 96446, WriteSectors: 812312}, got["sda"])
	require.Equal(t, DiskIO{ReadSectors: 90000, WriteSectors: 812300}, got["sda1"])
	require.Equal(t, DiskIO{ReadSectors: 31519718, WriteSectors: 74382044}, got["nvme0n1"])
	require.Equal(t, DiskIO{ReadSectors: 80}, got["md0"])
	require.Len(t, got, 5)
}

func TestReadDiskStats_MissingFile(t *testing.T) {
	_, err := ReadDiskStats(t.TempDir())
	require.Error(t, err)
}

const smartStandbyFixture = `{
  "json_format_version": [1, 0],
  "smartctl": {
    "version": [7, 4],
    "argv": ["smartctl", "-H", "-A", "-i", "-j", "-n", "standby", "/dev/sdb"],
    "messages": [
      {"string": "Device is in STANDBY mode, exit(2)", "severity": "information"}
    ],
    "exit_status": 2
  },
  "device": {"name": "/dev/sdb", "info_name": "/dev/sdb [SAT]", "type": "sat", "protocol": "ATA"}
}`

const smartActiveFixture = `{
  "smartctl": {"version": [7, 4], "exit_status": 0},
  "model_name": "WDC WD40EFRX-68N32N0",
  "smart_status": {"passed": true},
  "temperature": {"current": 34}
}`

func TestParseDiskSmart_Standby(t *testing.T) {
	info := ParseDiskSmart([]byte(smartStandbyFixture))
	require.True(t, info.Standby)
	require.Nil(t, info.Temp)
	require.Empty(t, info.Model)
	require.Nil(t, info.Health)
}

func TestParseDiskSmart_SleepCountsAsStandby(t *testing.T) {
	out := []byte(`{"smartctl":{"messages":[{"string":"Device is in SLEEP mode, exit(2)","severity":"information"}],"exit_status":2}}`)
	require.True(t, ParseDiskSmart(out).Standby)
}

func TestParseDiskSmart_Active(t *testing.T) {
	info := ParseDiskSmart([]byte(smartActiveFixture))
	require.False(t, info.Standby)
	require.NotNil(t, info.Temp)
	require.InDelta(t, 34.0, *info.Temp, 1e-9)
	require.Equal(t, "WDC WD40EFRX-68N32N0", info.Model)
	require.NotNil(t, info.Health)
	require.True(t, *info.Health)
}

func TestParseDiskSmart_RotationRate(t *testing.T) {
	ssd := ParseDiskSmart([]byte(`{"model_name":"Samsung SSD 870 EVO 4TB","rotation_rate":0}`))
	require.NotNil(t, ssd.Rotation)
	require.Zero(t, *ssd.Rotation, "Solid State Device")
	hdd := ParseDiskSmart([]byte(`{"rotation_rate":7200}`))
	require.Equal(t, 7200, *hdd.Rotation)
	require.Nil(t, ParseDiskSmart([]byte(`{"model_name":"NVMe"}`)).Rotation)
}

func TestParseDiskSmart_ZeroTempIsMissing(t *testing.T) {
	require.Nil(t, ParseDiskSmart([]byte(`{"temperature":{"current":0}}`)).Temp)
	got := ParseDiskSmart([]byte(`{"temperature":{"current":0},"ata_smart_attributes":{"table":[{"id":194,"raw":{"value":43}}]}}`)).Temp
	require.NotNil(t, got)
	require.InDelta(t, 43, *got, 1e-9)
}
