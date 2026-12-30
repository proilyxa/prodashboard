package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseSmartDetail_NVMe(t *testing.T) {
	out := `{
		"model_name": "Samsung SSD 990 EVO Plus 4TB",
		"serial_number": "S1234",
		"firmware_version": "1B2QFXO7",
		"device": {"protocol": "NVMe"},
		"nvme_total_capacity": 4000787030016,
		"smart_status": {"passed": true},
		"temperature": {"current": 41},
		"nvme_smart_health_information_log": {
			"temperature": 41,
			"percentage_used": 3,
			"data_units_written": 200000000,
			"data_units_read": 150000000,
			"power_on_hours": 1200,
			"power_cycles": 88,
			"media_errors": 0
		}
	}`
	d := ParseSmartDetail([]byte(out))
	require.Equal(t, "nvme", d.Kind)
	require.Equal(t, "Samsung SSD 990 EVO Plus 4TB", d.Model)
	require.Equal(t, "S1234", d.Serial)
	require.Equal(t, uint64(4000787030016), d.CapacityBytes)
	require.NotNil(t, d.SmartOK)
	require.True(t, *d.SmartOK)
	require.NotNil(t, d.PowerOnHours)
	require.Equal(t, uint64(1200), *d.PowerOnHours)
	require.NotNil(t, d.PowerCycles)
	require.Equal(t, uint64(88), *d.PowerCycles)
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(200000000)*512000, *d.BytesWritten)
	require.NotNil(t, d.BytesRead)
	require.Equal(t, uint64(150000000)*512000, *d.BytesRead)
	require.NotNil(t, d.LifePercent)
	require.Equal(t, 97, *d.LifePercent)
	require.NotNil(t, d.MediaErrors)
	require.Equal(t, int64(0), *d.MediaErrors)
}

func TestParseSmartDetail_SataSSD(t *testing.T) {
	out := `{
		"model_name": "Samsung SSD 870 EVO 4TB",
		"serial_number": "S5678",
		"firmware_version": "SVT01B6Q",
		"rotation_rate": 0,
		"device": {"protocol": "ATA"},
		"user_capacity": {"bytes": 4000787030016},
		"smart_status": {"passed": true},
		"temperature": {"current": 35},
		"ata_smart_attributes": {"table": [
			{"id": 9,   "name": "Power_On_Hours",       "value": 99, "raw": {"value": 4321}},
			{"id": 12,  "name": "Power_Cycle_Count",    "value": 99, "raw": {"value": 53}},
			{"id": 177, "name": "Wear_Leveling_Count",  "value": 94, "raw": {"value": 120}},
			{"id": 241, "name": "Total_LBAs_Written",   "value": 99, "raw": {"value": 1000000000}},
			{"id": 199, "name": "UDMA_CRC_Error_Count", "value": 100, "raw": {"value": 0}},
			{"id": 5,   "name": "Reallocated_Sector_Ct","value": 100, "raw": {"value": 0}}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.Equal(t, "ssd", d.Kind)
	require.Equal(t, uint64(4000787030016), d.CapacityBytes)
	require.NotNil(t, d.PowerOnHours)
	require.Equal(t, uint64(4321), *d.PowerOnHours)
	require.NotNil(t, d.PowerCycles)
	require.Equal(t, uint64(53), *d.PowerCycles)
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(1000000000)*512, *d.BytesWritten)
	require.NotNil(t, d.LifePercent)
	require.Equal(t, 94, *d.LifePercent)
	require.NotNil(t, d.CRCErrors)
	require.Equal(t, int64(0), *d.CRCErrors)
	require.NotNil(t, d.ReallocatedSectors)
	require.Equal(t, int64(0), *d.ReallocatedSectors)
}

func TestParseSmartDetail_CrucialMX500_Write246(t *testing.T) {
	out := `{
		"model_name": "CT2000MX500SSD1",
		"rotation_rate": 0,
		"device": {"protocol": "ATA"},
		"user_capacity": {"bytes": 2000398934016},
		"smart_status": {"passed": true},
		"ata_smart_attributes": {"table": [
			{"id": 246, "name": "Total_Host_Sector_Write", "value": 100, "raw": {"value": 50000000000}},
			{"id": 199, "name": "UDMA_CRC_Error_Count",     "value": 100, "raw": {"value": 23}}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.Equal(t, "ssd", d.Kind)
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(50000000000)*512, *d.BytesWritten)
	require.NotNil(t, d.CRCErrors)
	require.Equal(t, int64(23), *d.CRCErrors)
	require.Nil(t, d.BytesRead)
}

func TestParseSmartDetail_DeviceStatisticsGeneric(t *testing.T) {
	out := `{
		"model_name": "KINGSTON SUV500240G",
		"rotation_rate": 0,
		"device": {"protocol": "ATA"},
		"user_capacity": {"bytes": 240057409536},
		"logical_block_size": 512,
		"smart_status": {"passed": true},
		"ata_smart_attributes": {"table": [
			{"id": 241, "name": "Total_LBAs_Written", "value": 100, "raw": {"value": 9000}}
		]},
		"ata_device_statistics": {"pages": [
			{"table": [
				{"name": "Logical Sectors Written", "value": 40000000000, "valid": true},
				{"name": "Logical Sectors Read",    "value": 70000000000, "valid": true}
			]}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(40000000000)*512, *d.BytesWritten)
	require.NotNil(t, d.BytesRead)
	require.Equal(t, uint64(70000000000)*512, *d.BytesRead)
}

func TestParseSmartDetail_EnduranceIndicatorGeneric(t *testing.T) {
	out := `{
		"model_name": "KINGSTON SUV500240G",
		"rotation_rate": 0,
		"device": {"protocol": "ATA"},
		"logical_block_size": 512,
		"smart_status": {"passed": true},
		"ata_smart_attributes": {"table": [
			{"id": 231, "name": "SSD_Life_Left", "value": 50, "raw": {"value": 50}}
		]},
		"ata_device_statistics": {"pages": [
			{"table": [
				{"name": "Logical Sectors Written", "value": 19661814263, "valid": true},
				{"name": "Logical Sectors Read",    "value": 153529526701, "valid": true},
				{"name": "Percentage Used Endurance Indicator", "value": 12, "valid": true}
			]}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(19661814263)*512, *d.BytesWritten)
	require.NotNil(t, d.BytesRead)
	require.Equal(t, uint64(153529526701)*512, *d.BytesRead)
	require.NotNil(t, d.LifePercent)
	require.Equal(t, 88, *d.LifePercent)
}

func TestParseSmartDetail_DeviceStatisticsRespectsLBASize(t *testing.T) {
	out := `{
		"model_name": "Big Sector HDD",
		"rotation_rate": 7200,
		"device": {"protocol": "ATA"},
		"logical_block_size": 4096,
		"smart_status": {"passed": true},
		"ata_device_statistics": {"pages": [
			{"table": [
				{"name": "Logical Sectors Written", "value": 1000000, "valid": true}
			]}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(1000000)*4096, *d.BytesWritten)
}

func TestParseSmartDetail_HDD(t *testing.T) {
	out := `{
		"model_name": "WDC WD161KRYZ-01CMHB0",
		"rotation_rate": 7200,
		"device": {"protocol": "ATA"},
		"user_capacity": {"bytes": 16000900661248},
		"smart_status": {"passed": true},
		"temperature": {"current": 38},
		"ata_smart_attributes": {"table": [
			{"id": 9,   "name": "Power_On_Hours",        "value": 99, "raw": {"value": 26280}},
			{"id": 5,   "name": "Reallocated_Sector_Ct", "value": 100, "raw": {"value": 0}},
			{"id": 197, "name": "Current_Pending_Sector","value": 100, "raw": {"value": 0}},
			{"id": 198, "name": "Offline_Uncorrectable", "value": 100, "raw": {"value": 0}}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.Equal(t, "hdd", d.Kind)
	require.NotNil(t, d.PowerOnHours)
	require.Equal(t, uint64(26280), *d.PowerOnHours)
	require.NotNil(t, d.PendingSectors)
	require.Equal(t, int64(0), *d.PendingSectors)
	require.NotNil(t, d.UncorrectableErr)
	require.Nil(t, d.BytesWritten)
	require.Nil(t, d.LifePercent)
}

func TestParseSmartDetail_Empty(t *testing.T) {
	d := ParseSmartDetail(nil)
	require.Equal(t, "disk", d.Kind)
	require.Nil(t, d.SmartOK)
	require.Nil(t, d.PowerOnHours)
}

func TestParseSmartDetail_ZeroTempIsMissing(t *testing.T) {
	d := ParseSmartDetail([]byte(`{"model_name":"WDS100T1R0B","temperature":{"current":0}}`))
	require.Nil(t, d.TempCelsius)
}

func TestDetailScore(t *testing.T) {
	ok := true
	full := ParseSmartDetail([]byte(`{"model_name":"X","serial_number":"1","smart_status":{"passed":true},"temperature":{"current":43}}`))
	full.SmartOK = &ok
	require.Greater(t, detailScore(full), detailScore(DiskDetail{Serial: "1"}))
}

func TestParseSmartDetail_MX500WrappedDeviceStatistics(t *testing.T) {
	out := `{
		"model_name": "CT1000MX500SSD1",
		"rotation_rate": 0,
		"device": {"protocol": "ATA"},
		"logical_block_size": 512,
		"ata_smart_attributes": {"table": [
			{"id": 246, "name": "Total_LBAs_Written", "value": 100, "raw": {"value": 54242225596}}
		]},
		"ata_device_statistics": {"pages": [
			{"table": [
				{"name": "Logical Sectors Written", "value": 2702618044, "valid": true},
				{"name": "Logical Sectors Read",    "value": 22567820,   "valid": true},
				{"name": "Percentage Used Endurance Indicator", "value": 10, "valid": true}
			]}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.NotNil(t, d.BytesWritten)
	require.Equal(t, uint64(54242225596)*512, *d.BytesWritten)
	require.Nil(t, d.BytesRead)
	require.Equal(t, 90, *d.LifePercent)
}

func TestParseSmartDetail_WDHostWritesGiBNotConfused(t *testing.T) {
	out := `{
		"model_name": "WDC WDS100T1R0B-68A4Z0",
		"rotation_rate": 0,
		"device": {"protocol": "ATA"},
		"logical_block_size": 512,
		"ata_smart_attributes": {"table": [
			{"id": 241, "name": "Host_Writes_GiB", "value": 253, "raw": {"value": 15515}},
			{"id": 242, "name": "Host_Reads_GiB", "value": 253, "raw": {"value": 3587}}
		]},
		"ata_device_statistics": {"pages": [
			{"table": [
				{"name": "Logical Sectors Written", "value": 32538773307, "valid": true},
				{"name": "Logical Sectors Read",    "value": 7524191659,  "valid": true}
			]}
		]}
	}`
	d := ParseSmartDetail([]byte(out))
	require.Equal(t, uint64(32538773307)*512, *d.BytesWritten)
	require.Equal(t, uint64(7524191659)*512, *d.BytesRead)
}

func TestWrapped32(t *testing.T) {
	require.True(t, wrapped32(2702618044, 54242225596))
	require.False(t, wrapped32(32538773307, 15515))
	require.False(t, wrapped32(100, 100))
	require.False(t, wrapped32(0, 54242225596))
}
