//go:build windows

package gpu

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	nvmlSuccess         = 0
	nvmlTemperatureGPU  = 0
	nvmlClockGraphics   = 0
	nvmlFIDevMemoryTemp = 82
	nvmlNameBufferSize  = 96
	nvmlUUIDBufferSize  = 96
)

type nvmlUtilization struct {
	GPU    uint32
	Memory uint32
}

type nvmlMemory struct {
	Total uint64
	Free  uint64
	Used  uint64
}

type nvmlFieldValue struct {
	FieldID     uint32
	ScopeID     uint32
	Timestamp   int64
	LatencyUsec int64
	ValueType   uint32
	NvmlReturn  uint32
	Value       [8]byte
}

type nvmlSession struct {
	mu             sync.Mutex
	ready          bool
	lastErrMsg     string
	memTempLogOnce sync.Once

	dll                                                                                                *windows.LazyDLL
	pInit, pCount, pHandle, pName, pUUID, pPower, pTemp, pUtil, pMem, pFan, pFields, pClock, pShutdown *windows.LazyProc

	handles []uintptr
	names   []string
	uuids   []string
}

var session nvmlSession

func loadNVML() (*windows.LazyDLL, error) {
	d := windows.NewLazySystemDLL("nvml.dll")
	if err := d.Load(); err == nil {
		return d, nil
	}
	alt := windows.NewLazyDLL(filepath.Join(`C:\Program Files\NVIDIA Corporation\NVSMI`, "nvml.dll"))
	if err := alt.Load(); err != nil {
		return nil, fmt.Errorf("nvml.dll not found: %w", err)
	}
	return alt, nil
}

func (s *nvmlSession) ensure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	d, err := loadNVML()
	if err != nil {
		return s.failed(err)
	}
	s.dll = d
	s.pInit = d.NewProc("nvmlInit_v2")
	s.pCount = d.NewProc("nvmlDeviceGetCount_v2")
	s.pHandle = d.NewProc("nvmlDeviceGetHandleByIndex_v2")
	s.pName = d.NewProc("nvmlDeviceGetName")
	s.pUUID = d.NewProc("nvmlDeviceGetUUID")
	s.pPower = d.NewProc("nvmlDeviceGetPowerUsage")
	s.pTemp = d.NewProc("nvmlDeviceGetTemperature")
	s.pUtil = d.NewProc("nvmlDeviceGetUtilizationRates")
	s.pMem = d.NewProc("nvmlDeviceGetMemoryInfo")
	s.pFan = d.NewProc("nvmlDeviceGetFanSpeed")
	s.pFields = d.NewProc("nvmlDeviceGetFieldValues")
	s.pClock = d.NewProc("nvmlDeviceGetClockInfo")
	s.pShutdown = d.NewProc("nvmlShutdown")

	for _, p := range []*windows.LazyProc{s.pInit, s.pCount, s.pHandle, s.pName, s.pUUID, s.pPower, s.pTemp, s.pUtil, s.pMem, s.pFan, s.pFields, s.pClock, s.pShutdown} {
		if err := p.Find(); err != nil {
			return s.failed(err)
		}
	}
	if r, _, _ := s.pInit.Call(); r != nvmlSuccess {
		return s.failed(fmt.Errorf("nvmlInit_v2 failed: %d", r))
	}
	var count uint32
	if r, _, _ := s.pCount.Call(uintptr(unsafe.Pointer(&count))); r != nvmlSuccess {
		s.shutdown()
		return s.failed(fmt.Errorf("nvmlDeviceGetCount_v2 failed: %d", r))
	}
	for i := uint32(0); i < count; i++ {
		var h uintptr
		if r, _, _ := s.pHandle.Call(uintptr(i), uintptr(unsafe.Pointer(&h))); r != nvmlSuccess {
			continue
		}
		name := ""
		var buf [nvmlNameBufferSize]byte
		if r, _, _ := s.pName.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r == nvmlSuccess {
			name = nvmlString(buf[:])
		}
		uuid := ""
		var ub [nvmlUUIDBufferSize]byte
		if r, _, _ := s.pUUID.Call(h, uintptr(unsafe.Pointer(&ub[0])), uintptr(len(ub))); r == nvmlSuccess {
			uuid = nvmlString(ub[:])
		}
		s.handles = append(s.handles, h)
		s.names = append(s.names, name)
		s.uuids = append(s.uuids, uuid)
	}
	if len(s.handles) == 0 {
		s.shutdown()
		return s.failed(errors.New("NVML reports no cards"))
	}
	s.ready = true
	return nil
}

func (s *nvmlSession) shutdown() {
	s.pShutdown.Call()
	s.ready, s.handles, s.names, s.uuids = false, nil, nil, nil
}

func (s *nvmlSession) failed(err error) error {
	if msg := err.Error(); msg != s.lastErrMsg {
		s.lastErrMsg = msg
		log.Printf("NVML unavailable, falling back to nvidia-smi: %v", err)
	}
	return err
}

func (s *nvmlSession) read(h uintptr, name, uuid string) GPU {
	g := GPU{Name: name, Vendor: "NVIDIA", UUID: uuid}

	var mw uint32
	if r, _, _ := s.pPower.Call(h, uintptr(unsafe.Pointer(&mw))); r == nvmlSuccess {
		w := float64(mw) / 1000.0
		g.Watts = &w
	}
	var temp uint32
	if r, _, _ := s.pTemp.Call(h, uintptr(nvmlTemperatureGPU), uintptr(unsafe.Pointer(&temp))); r == nvmlSuccess {
		t := float64(temp)
		g.TempCelsius = &t
	}
	var util nvmlUtilization
	if r, _, _ := s.pUtil.Call(h, uintptr(unsafe.Pointer(&util))); r == nvmlSuccess {
		u := float64(util.GPU)
		g.UtilPercent = &u
	}
	var mem nvmlMemory
	if r, _, _ := s.pMem.Call(h, uintptr(unsafe.Pointer(&mem))); r == nvmlSuccess {
		used, total := mem.Used, mem.Total
		g.MemUsedBytes = &used
		g.MemTotalBytes = &total
	}
	var fan uint32
	if r, _, _ := s.pFan.Call(h, uintptr(unsafe.Pointer(&fan))); r == nvmlSuccess {
		f := float64(fan)
		g.FanPercent = &f
	}
	var clock uint32
	if r, _, _ := s.pClock.Call(h, uintptr(nvmlClockGraphics), uintptr(unsafe.Pointer(&clock))); r == nvmlSuccess {
		c := float64(clock)
		g.ClockMHz = &c
	}
	g.MemTempCelsius = s.memTemp(h)
	return g
}

func (s *nvmlSession) memTemp(h uintptr) *float64 {
	fv := nvmlFieldValue{FieldID: nvmlFIDevMemoryTemp}
	r, _, _ := s.pFields.Call(h, 1, uintptr(unsafe.Pointer(&fv)))
	s.memTempLogOnce.Do(func() {
		if r == nvmlSuccess && fv.NvmlReturn == nvmlSuccess {
			log.Printf("NVML memory temp (field 82) reported: valueType=%d raw=%x", fv.ValueType, fv.Value)
		} else {
			log.Printf("NVML memory temp (field 82) unavailable: getFieldValues=%d fieldStatus=%d (card likely not GDDR6X / driver too old)", r, fv.NvmlReturn)
		}
	})
	if r == nvmlSuccess && fv.NvmlReturn == nvmlSuccess {
		return fieldValueTempCelsius(fv.ValueType, fv.Value[:])
	}
	return nil
}

func collectNVIDIANVML(ctx context.Context) ([]GPU, bool) {
	if err := session.ensure(); err != nil {
		return nil, false
	}
	session.mu.Lock()
	handles := append([]uintptr(nil), session.handles...)
	names := append([]string(nil), session.names...)
	uuids := append([]string(nil), session.uuids...)
	session.mu.Unlock()
	if len(handles) == 0 {
		return nil, false
	}
	out := make([]GPU, 0, len(handles))
	for i, h := range handles {
		out = append(out, session.read(h, names[i], uuids[i]))
	}
	if !slices.ContainsFunc(out, GPU.HasMetrics) {
		// No card answered: the driver was updated or crashed and the handles are dead.
		session.mu.Lock()
		session.shutdown()
		session.mu.Unlock()
		log.Printf("NVML stopped answering, reopening it")
		return nil, false
	}
	return out, true
}
