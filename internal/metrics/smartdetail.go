package metrics

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type DiskDetail struct {
	Device        string   `json:"device"`
	Model         string   `json:"model"`
	Serial        string   `json:"serial"`
	Firmware      string   `json:"firmware"`
	Kind          string   `json:"kind"`
	Bus           string   `json:"bus"`
	CapacityBytes uint64   `json:"capacity_bytes"`
	SmartOK       *bool    `json:"smart_ok"`
	TempCelsius   *float64 `json:"temp_celsius"`

	PowerOnHours *uint64 `json:"power_on_hours"`
	PowerCycles  *uint64 `json:"power_cycles"`

	BytesWritten *uint64 `json:"bytes_written"`
	BytesRead    *uint64 `json:"bytes_read"`
	LifePercent  *int    `json:"life_percent"`

	ReallocatedSectors *int64 `json:"reallocated_sectors"`
	PendingSectors     *int64 `json:"pending_sectors"`
	UncorrectableErr   *int64 `json:"uncorrectable_err"`
	CRCErrors          *int64 `json:"crc_errors"`
	MediaErrors        *int64 `json:"media_errors"`

	DiskInfo
}

type smartJSON struct {
	ModelName       string `json:"model_name"`
	SerialNumber    string `json:"serial_number"`
	FirmwareVersion string `json:"firmware_version"`
	RotationRate    *int   `json:"rotation_rate"`
	Device          struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	UserCapacity struct {
		Bytes uint64 `json:"bytes"`
	} `json:"user_capacity"`
	LogicalBlockSize  uint64 `json:"logical_block_size"`
	NVMeTotalCapacity uint64 `json:"nvme_total_capacity"`
	SmartStatus       struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current *float64 `json:"current"`
	} `json:"temperature"`
	PowerOnTime struct {
		Hours *uint64 `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount *uint64 `json:"power_cycle_count"`
	NVMeLog         struct {
		Temperature      *float64 `json:"temperature"`
		PercentUsed      *int     `json:"percentage_used"`
		DataUnitsWritten *uint64  `json:"data_units_written"`
		DataUnitsRead    *uint64  `json:"data_units_read"`
		PowerOnHours     *uint64  `json:"power_on_hours"`
		PowerCycles      *uint64  `json:"power_cycles"`
		MediaErrors      *int64   `json:"media_errors"`
	} `json:"nvme_smart_health_information_log"`
	ATA struct {
		Table []ataAttr `json:"table"`
	} `json:"ata_smart_attributes"`
	ATAStats struct {
		Pages []struct {
			Table []struct {
				Name  string `json:"name"`
				Value int64  `json:"value"`
				Valid *bool  `json:"valid"`
			} `json:"table"`
		} `json:"pages"`
	} `json:"ata_device_statistics"`
}

type ataAttr struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Value int    `json:"value"`
	Raw   struct {
		Value int64 `json:"value"`
	} `json:"raw"`
}

const nvmeDataUnitBytes = 512000

const defaultLBABytes = 512

func ParseSmartDetail(out []byte) DiskDetail {
	var s smartJSON
	_ = json.Unmarshal(out, &s)

	d := DiskDetail{
		Model:        s.ModelName,
		Serial:       s.SerialNumber,
		Firmware:     s.FirmwareVersion,
		SmartOK:      s.SmartStatus.Passed,
		PowerCycles:  s.PowerCycleCount,
		TempCelsius:  s.Temperature.Current,
		PowerOnHours: s.PowerOnTime.Hours,
	}
	if d.TempCelsius != nil && *d.TempCelsius <= 0 {
		d.TempCelsius = nil
	}

	d.CapacityBytes = s.UserCapacity.Bytes
	if d.CapacityBytes == 0 {
		d.CapacityBytes = s.NVMeTotalCapacity
	}

	switch {
	case s.Device.Protocol == "NVMe":
		d.Kind = "nvme"
	case s.RotationRate != nil && *s.RotationRate == 0:
		d.Kind = "ssd"
	case s.RotationRate != nil && *s.RotationRate > 0:
		d.Kind = "hdd"
	default:
		d.Kind = "disk"
	}

	if d.Kind == "nvme" {
		parseNVMe(&d, s)
	} else {
		parseATA(&d, s)
	}
	return d
}

func parseNVMe(d *DiskDetail, s smartJSON) {
	l := s.NVMeLog
	if d.TempCelsius == nil {
		d.TempCelsius = l.Temperature
	}
	if d.PowerOnHours == nil {
		d.PowerOnHours = l.PowerOnHours
	}
	if d.PowerCycles == nil {
		d.PowerCycles = l.PowerCycles
	}
	if l.DataUnitsWritten != nil {
		v := *l.DataUnitsWritten * nvmeDataUnitBytes
		d.BytesWritten = &v
	}
	if l.DataUnitsRead != nil {
		v := *l.DataUnitsRead * nvmeDataUnitBytes
		d.BytesRead = &v
	}
	if l.PercentUsed != nil {
		life := 100 - *l.PercentUsed
		if life < 0 {
			life = 0
		}
		d.LifePercent = &life
	}
	d.MediaErrors = l.MediaErrors
}

func parseATA(d *DiskDetail, s smartJSON) {
	lba := s.LogicalBlockSize
	if lba == 0 {
		lba = defaultLBABytes
	}

	var statWritten, statRead int64
	for _, p := range s.ATAStats.Pages {
		for _, row := range p.Table {
			if row.Valid != nil && !*row.Valid {
				continue
			}
			switch row.Name {
			case "Logical Sectors Written":
				if row.Value > 0 {
					v := uint64(row.Value) * lba
					d.BytesWritten = &v
					statWritten = row.Value
				}
			case "Logical Sectors Read":
				if row.Value > 0 {
					v := uint64(row.Value) * lba
					d.BytesRead = &v
					statRead = row.Value
				}
			case "Percentage Used Endurance Indicator":
				if row.Value >= 0 && row.Value <= 100 {
					life := 100 - int(row.Value)
					d.LifePercent = &life
				}
			}
		}
	}

	readVerified := false
	for _, a := range s.ATA.Table {
		switch a.ID {
		case 9:
			if d.PowerOnHours == nil && a.Raw.Value >= 0 {
				v := uint64(a.Raw.Value)
				d.PowerOnHours = &v
			}
		case 12:
			if d.PowerCycles == nil && a.Raw.Value >= 0 {
				v := uint64(a.Raw.Value)
				d.PowerCycles = &v
			}
		case 241, 246:
			switch {
			case d.BytesWritten == nil && a.Raw.Value > 0:
				v := uint64(a.Raw.Value) * lba
				d.BytesWritten = &v
			case wrapped32(statWritten, a.Raw.Value):
				// Some firmware (Crucial MX500) keeps this counter in 32 bits and it wraps. Matching low
				// 32 bits prove that the attribute uses the same units.
				v := uint64(a.Raw.Value) * lba
				d.BytesWritten = &v
				if !readVerified {
					// The read counter of the same firmware is most likely truncated too, and nothing can confirm it.
					d.BytesRead = nil
				}
			}
		case 242:
			switch {
			case d.BytesRead == nil && a.Raw.Value > 0 && statRead == 0:
				v := uint64(a.Raw.Value) * lba
				d.BytesRead = &v
			case statRead > 0 && (a.Raw.Value == statRead || wrapped32(statRead, a.Raw.Value)):
				v := uint64(a.Raw.Value) * lba
				d.BytesRead = &v
				readVerified = true
			}
		case 5:
			v := a.Raw.Value
			d.ReallocatedSectors = &v
		case 197:
			v := a.Raw.Value
			d.PendingSectors = &v
		case 198:
			v := a.Raw.Value
			d.UncorrectableErr = &v
		case 199:
			v := a.Raw.Value
			d.CRCErrors = &v
		case 177, 231, 233:
			if d.LifePercent == nil {
				v := a.Value
				d.LifePercent = &v
			}
		}
	}
}

func DetectBus(sysRoot, device string) string {
	name := strings.TrimPrefix(device, "/dev/")
	if strings.HasPrefix(name, "nvme") {
		return "nvme"
	}
	link, err := os.Readlink(filepath.Join(sysRoot, "block", name))
	if err != nil {
		return ""
	}
	switch {
	case strings.Contains(link, "/usb"):
		return "usb"
	case strings.Contains(link, "nvme"):
		return "nvme"
	case strings.Contains(link, "/ata"):
		return "sata"
	default:
		return ""
	}
}

func wrapped32(stat, full int64) bool {
	return stat > 0 && full > stat && full>>32 > 0 && full&0xffffffff == stat
}

func CollectDiskDetail(ctx context.Context, sysRoot, device string) (DiskDetail, bool) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	run := func(extra ...string) (DiskDetail, bool) {
		args := append([]string{"-a", "-l", "devstat", "-j", "-n", "standby"}, extra...)
		out, _ := exec.CommandContext(ctx, "smartctl", append(args, device)...).Output()
		if len(out) == 0 {
			return DiskDetail{}, false
		}
		return ParseSmartDetail(out), true
	}
	d, ok := run()
	if !ok || d.SmartOK == nil || d.TempCelsius == nil {
		if sat, satOK := run("-d", "sat"); satOK && detailScore(sat) > detailScore(d) {
			d, ok = sat, true
		}
	}
	info, known := ReadDiskInfo(sysRoot, device)
	if !ok && !known {
		return DiskDetail{}, false
	}
	d.DiskInfo = info
	d.Device = device
	d.Bus = DetectBus(sysRoot, device)
	return d, true
}

func detailScore(d DiskDetail) int {
	n := 0
	for _, set := range []bool{
		d.Model != "", d.Serial != "", d.SmartOK != nil, d.TempCelsius != nil,
		d.PowerOnHours != nil, d.PowerCycles != nil, d.BytesWritten != nil,
		d.LifePercent != nil, d.ReallocatedSectors != nil, d.CRCErrors != nil,
	} {
		if set {
			n++
		}
	}
	return n
}
