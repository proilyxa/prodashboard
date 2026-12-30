package metrics

import (
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
)

type Snapshot struct {
	Time           time.Time         `json:"time"`
	Host           *Host             `json:"host"`
	CPU            *CPU              `json:"cpu"`
	Mem            *Mem              `json:"mem"`
	Power          *Power            `json:"power"`
	Temps          *Temps            `json:"temps"`
	Disks          []Disk            `json:"disks"`
	BlockDevices   []PhysDisk        `json:"block_devices"`
	Net            []NetIface        `json:"net"`
	GPUs           []gpu.GPU         `json:"gpus"`
	GPUAgents      []gpu.AgentStatus `json:"gpu_agents"`
	PowerBreakdown *PowerBreakdown   `json:"power_breakdown"`
	EnergyCounter  *CounterView      `json:"energy_counter"`
	Health         *Health           `json:"health"`
}

type EnergyComponent struct {
	Key   string             `json:"key"`
	Label string             `json:"label"`
	Wh    float64            `json:"wh"`
	Cost  map[string]float64 `json:"cost"`
}

type CounterView struct {
	Since      time.Time          `json:"since"`
	Wh         float64            `json:"wh"`
	Cost       map[string]float64 `json:"cost"`
	Components []EnergyComponent  `json:"components"`
}

type PowerComponent struct {
	Key       string  `json:"key"`
	Label     string  `json:"label"`
	Watts     float64 `json:"watts"`
	Estimated bool    `json:"estimated"`
}

func GPULabel(key, name, source string) string {
	if source == "" || key != "" && !gpu.IsPlaceKey(key) {
		return name
	}
	return name + " · " + source
}

type PowerBreakdown struct {
	Components []PowerComponent `json:"components"`
	TotalWatts float64          `json:"total_watts"`
}

type Host struct {
	OS         string `json:"os"`
	Kernel     string `json:"kernel"`
	UptimeSecs uint64 `json:"uptime_secs"`
	CPUModel   string `json:"cpu_model"`
	CPULogical int    `json:"cpu_logical"`
}

type CPU struct {
	UsagePercent float64   `json:"usage_percent"`
	PerCore      []float64 `json:"per_core,omitempty"`
}

type Mem struct {
	TotalBytes     uint64   `json:"total_bytes"`
	UsedBytes      uint64   `json:"used_bytes"`
	UsedPercent    float64  `json:"used_percent"`
	SwapTotalBytes uint64   `json:"swap_total_bytes"`
	SwapUsedBytes  uint64   `json:"swap_used_bytes"`
	SpeedMTps      *float64 `json:"speed_mtps"`
	TempCelsius    *float64 `json:"temp_celsius"`
}

type Power struct {
	CPUWatts float64 `json:"cpu_watts"`
}

type Temps struct {
	CPUCelsius float64 `json:"cpu_celsius"`
}

type Disk struct {
	Mount       string   `json:"mount"`
	Device      string   `json:"device"`
	TotalBytes  uint64   `json:"total_bytes"`
	UsedBytes   uint64   `json:"used_bytes"`
	UsedPercent float64  `json:"used_percent"`
	TempCelsius *float64 `json:"temp_celsius"`
	Backing     string   `json:"backing,omitempty"`
	Volume      string   `json:"volume,omitempty"`
	Kind        string   `json:"kind,omitempty"`
}

type NetIface struct {
	Name          string  `json:"name"`
	RxBytesPerSec float64 `json:"rx_bytes_per_sec"`
	TxBytesPerSec float64 `json:"tx_bytes_per_sec"`
	Physical      bool    `json:"physical"`
}
