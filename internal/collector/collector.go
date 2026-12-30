package collector

import (
	"context"
	"log"
	"net"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/health"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
)

type Store interface {
	Insert(s metrics.Snapshot) error
}

type Collector struct {
	sysPath  string
	procPath string
	hostRoot string
	settings *settings.Manager
	store    Store
	meter    *energy.Meter

	mu      sync.RWMutex
	current metrics.Snapshot

	subsMu sync.Mutex
	subs   map[chan metrics.Snapshot]struct{}

	coreMu       sync.Mutex
	coreSubs     map[chan []metrics.Core]struct{}
	coreTopoOnce sync.Once
	coreTopo     *metrics.CoreTopology

	procMu        sync.Mutex
	procSubs      map[chan []metrics.Process]struct{}
	procLast      []metrics.Process
	procLastAt    time.Time
	coreWake      chan struct{}
	procWake      chan struct{}
	prevProcCPU   map[int32]metrics.ProcCPU
	prevProcAt    time.Time
	procTypesOnce sync.Once
	procCoreTypes []string

	memSpeedOnce sync.Once
	memSpeed     *float64

	prevNet    []metrics.NetCounter
	prevNetAt  time.Time
	prevRAPL   *raplSample
	prevDiskIO map[string]metrics.DiskIO

	blockMu    sync.RWMutex
	blockCache []metrics.PhysDisk
	poolUsage  []metrics.Disk
	hiddenDevs map[string]bool
	volNames   metrics.VolumeNames

	hostInfo *metrics.Host

	gpuMu      sync.RWMutex
	gpuCache   []gpu.GPU
	agentCache []gpu.AgentStatus

	cards cardIdentity

	hostGPU    *metrics.HostGPUSampler
	hasHostGPU atomic.Bool
	drmMu      sync.RWMutex
	drmMem     map[string]uint64
	drmMemUnk  bool
	hasNVIDIA  atomic.Bool
	nvMu       sync.RWMutex
	nvCards    map[string]gpu.GPU
	nvPolled   bool
}

type raplSample struct {
	reading metrics.RAPLReading
	at      time.Time
}

func New(sysPath, procPath, hostRoot string, sm *settings.Manager, store Store, meter *energy.Meter) *Collector {
	return &Collector{
		sysPath:  sysPath,
		procPath: procPath,
		hostRoot: hostRoot,
		settings: sm,
		store:    store,
		meter:    meter,
		subs:     make(map[chan metrics.Snapshot]struct{}),
		coreSubs: make(map[chan []metrics.Core]struct{}),
		procSubs: make(map[chan []metrics.Process]struct{}),
		procWake: make(chan struct{}, 1),
		coreWake: make(chan struct{}, 1),
		hostGPU:  metrics.NewHostGPUSampler(sysPath, hostRoot),
	}
}

func (c *Collector) interval() time.Duration {
	return time.Duration(c.settings.Get().SampleIntervalSec) * time.Second
}

func (c *Collector) processInterval() time.Duration {
	return secondsDur(c.settings.Get().ProcessIntervalSec)
}

func secondsDur(sec float64) time.Duration { return time.Duration(sec * float64(time.Second)) }

func resetIfChanged(t *time.Ticker, cur *time.Duration, next time.Duration) {
	if next > 0 && next != *cur {
		*cur = next
		t.Reset(next)
	}
}

func (c *Collector) Run(ctx context.Context) {
	var pollers sync.WaitGroup
	defer pollers.Wait()
	for _, poll := range []func(context.Context){
		c.runGPUPoller, c.runBlockPoller, c.runCorePoller, c.runProcessPoller, c.runDRMMemPoller, c.runNVIDIAPoller,
	} {
		pollers.Go(func() { poll(ctx) })
	}

	every := c.interval()
	t := time.NewTicker(every)
	defer t.Stop()
	c.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.tick(ctx)
			resetIfChanged(t, &every, c.interval())
		}
	}
}

func (c *Collector) SubscribeCores() (<-chan []metrics.Core, func()) {
	ch := make(chan []metrics.Core, 1)
	c.coreMu.Lock()
	c.coreSubs[ch] = struct{}{}
	c.coreMu.Unlock()
	select {
	case c.coreWake <- struct{}{}:
	default:
	}
	return ch, func() {
		c.coreMu.Lock()
		delete(c.coreSubs, ch)
		c.coreMu.Unlock()
		close(ch)
	}
}

func (c *Collector) coreSubscriberCount() int {
	c.coreMu.Lock()
	defer c.coreMu.Unlock()
	return len(c.coreSubs)
}

func (c *Collector) runCorePoller(ctx context.Context) {
	every := c.interval()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			resetIfChanged(t, &every, c.interval())
		case <-c.coreWake:
		}
		if c.coreSubscriberCount() == 0 {
			continue
		}
		if cores := c.collectCores(); cores != nil {
			c.broadcastCores(cores)
		}
	}
}

// Reuses the per-core load of the last tick: gopsutil measures "since the previous call"
// globally, so a second caller would skew the main tick.
func (c *Collector) collectCores() []metrics.Core {
	snap := c.Current()
	if snap.CPU == nil || len(snap.CPU.PerCore) == 0 {
		return nil
	}
	perCore := snap.CPU.PerCore
	return metrics.CollectCores(c.sysPath, c.procPath, *c.topology(len(perCore)), perCore)
}

func (c *Collector) topology(n int) *metrics.CoreTopology {
	c.coreTopoOnce.Do(func() {
		topo := metrics.BuildCoreTopology(c.sysPath, n)
		c.coreTopo = &topo
	})
	return c.coreTopo
}

func (c *Collector) CoreTypes() []string {
	snap := c.Current()
	if snap.CPU == nil || len(snap.CPU.PerCore) == 0 {
		return nil
	}
	return c.topology(len(snap.CPU.PerCore)).Types
}

const (
	threadsWindow = time.Second
	threadsTop    = 8
)

func (c *Collector) ProcessThreads(ctx context.Context, pid int32, start int64) (metrics.ProcessThreads, error) {
	return metrics.SampleThreads(ctx, c.procPath, pid, start, threadsWindow, threadsTop, c.CoreTypes())
}

func (c *Collector) VMs(ctx context.Context) (metrics.VMReport, error) {
	cores := metrics.HostCores(c.sysPath)
	for id := 0; len(cores) < c.hostCoreCount(); id++ {
		cores = append(cores, metrics.HostCore{ID: id})
	}
	return metrics.SampleVMs(ctx, c.procPath, threadsWindow, cores)
}

func (c *Collector) broadcastCores(cores []metrics.Core) {
	c.coreMu.Lock()
	defer c.coreMu.Unlock()
	for ch := range c.coreSubs {
		select {
		case ch <- cores:
		default:
		}
	}
}

func (c *Collector) SubscribeProcesses() (<-chan []metrics.Process, func()) {
	ch := make(chan []metrics.Process, 1)
	c.procMu.Lock()
	c.procSubs[ch] = struct{}{}
	fresh := c.procLast != nil && time.Since(c.procLastAt) < 2*c.processInterval()
	if fresh {
		ch <- c.procLast
	}
	c.procMu.Unlock()
	if !fresh {
		select {
		case c.procWake <- struct{}{}:
		default:
		}
	}
	return ch, func() {
		c.procMu.Lock()
		delete(c.procSubs, ch)
		c.procMu.Unlock()
		close(ch)
	}
}

func (c *Collector) procSubscriberCount() int {
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return len(c.procSubs)
}

// The host's core count must not depend on this process's affinity mask: a container
// pinned to a few cores would otherwise report them as the whole CPU.
func (c *Collector) hostCoreCount() int {
	if n := metrics.HostCoreCount(c.sysPath); n > 0 {
		return n
	}
	if snap := c.Current(); snap.CPU != nil && len(snap.CPU.PerCore) > 0 {
		return len(snap.CPU.PerCore)
	}
	return runtime.NumCPU()
}

const procPrimeDelay = time.Second

func (c *Collector) runProcessPoller(ctx context.Context) {
	t := time.NewTicker(c.processInterval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.procWake:
			if c.prevProcCPU != nil {
				continue
			}
		}
		if c.procSubscriberCount() == 0 {
			c.prevProcCPU = nil
			c.prevProcAt = time.Time{}
			c.procMu.Lock()
			c.procLast = nil
			c.procMu.Unlock()
			continue
		}
		if c.prevProcCPU == nil && !c.primeProcesses(ctx) {
			return
		}
		c.collectProcesses(ctx)
		// A tick right after the baseline sample would give a noisy delta.
		t.Reset(c.processInterval())
	}
}

func (c *Collector) primeProcesses(ctx context.Context) bool {
	c.procTypesOnce.Do(func() {
		c.procCoreTypes = metrics.BuildCoreTopology(c.sysPath, c.hostCoreCount()).Types
	})
	at := time.Now()
	if _, base, err := metrics.CollectProcessesDelta(ctx, nil, 0, 0, c.procPath, c.procCoreTypes); err == nil {
		c.prevProcCPU = base
		c.prevProcAt = at
	}
	timer := time.NewTimer(procPrimeDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *Collector) collectProcesses(ctx context.Context) {
	now := time.Now()
	cur := c.settings.Get()
	elapsed := secondsDur(cur.ProcessIntervalSec)
	if !c.prevProcAt.IsZero() {
		elapsed = now.Sub(c.prevProcAt)
	}
	procs, next, err := metrics.CollectProcessesDelta(ctx, c.prevProcCPU, elapsed, cur.ProcessCount, c.procPath, c.procCoreTypes)
	if err != nil {
		log.Printf("collect processes: %v", err)
		return
	}
	c.prevProcCPU = next
	c.prevProcAt = now
	c.broadcastProcs(procs)
}

func (c *Collector) broadcastProcs(procs []metrics.Process) {
	c.procMu.Lock()
	defer c.procMu.Unlock()
	c.procLast = procs
	c.procLastAt = time.Now()
	for ch := range c.procSubs {
		select {
		case ch <- procs:
		default:
		}
	}
}

func (c *Collector) memSpeedMTps(ctx context.Context) *float64 {
	c.memSpeedOnce.Do(func() {
		if v, ok := metrics.ReadMemSpeed(ctx); ok {
			c.memSpeed = &v
		}
	})
	return c.memSpeed
}

func (c *Collector) runGPUPoller(ctx context.Context) {
	links := agentLinks{}
	poll := func() {
		var gpus []gpu.GPU
		results := gpu.PollAgents(ctx, c.settings.Get().GPUAgents, 3*time.Second)
		for _, r := range results {
			gpus = append(gpus, r.GPUs...)
		}
		gpus = dropSocketWatts(gpus)
		status := links.update(results, time.Now())
		c.gpuMu.Lock()
		c.gpuCache, c.agentCache = gpus, status
		c.gpuMu.Unlock()
	}
	poll()
	every := c.interval()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			poll()
			resetIfChanged(t, &every, c.interval())
		}
	}
}

func dropSocketWatts(gpus []gpu.GPU) []gpu.GPU {
	for i := range gpus {
		if gpus[i].SocketPower {
			gpus[i].Watts = nil
		}
	}
	return gpus
}

func (c *Collector) collectGPUs(memTotal uint64) []gpu.GPU {
	if !c.settings.Get().HostGPU {
		c.hostGPU.Close()
		c.hasHostGPU.Store(false)
		c.hasNVIDIA.Store(false)
		return c.currentGPUs()
	}
	agents := c.currentGPUs()
	host := c.hostGPU.Sample(time.Now())
	if slices.ContainsFunc(agents, isLocalAgentNVIDIA) {
		host = slices.DeleteFunc(host, isHostNVIDIA)
	}
	c.hasHostGPU.Store(slices.ContainsFunc(host, readFromDRM))
	c.hasNVIDIA.Store(slices.ContainsFunc(host, isHostNVIDIA))
	c.fillNVIDIA(host)
	if len(host) == 0 {
		return agents
	}
	c.drmMu.RLock()
	for i := range host {
		if host[i].MemUsedBytes != nil || !readFromDRM(host[i]) {
			continue
		}
		if b, ok := c.drmMem[strings.TrimPrefix(host[i].Key, metrics.HostGPUSource+"#")]; ok {
			host[i].MemUsedBytes = &b
		} else if c.drmMem != nil && !c.drmMemUnk {
			zero := uint64(0)
			host[i].MemUsedBytes = &zero
		}
		if host[i].Integrated && memTotal > 0 {
			t := memTotal
			host[i].MemTotalBytes = &t
		}
	}
	c.drmMu.RUnlock()
	return append(host, agents...)
}

func readFromDRM(g gpu.GPU) bool { return g.Status == "" && !isHostNVIDIA(g) }

func isHostNVIDIA(g gpu.GPU) bool { return g.Driver == metrics.NVIDIADriver }

func isLocalAgentNVIDIA(g gpu.GPU) bool {
	host, _, err := net.SplitHostPort(g.Source)
	if err != nil {
		host = g.Source
	}
	ip := net.ParseIP(host)
	return g.Vendor == "NVIDIA" && (host == "localhost" || ip != nil && ip.IsLoopback())
}

func (c *Collector) fillNVIDIA(host []gpu.GPU) {
	c.nvMu.RLock()
	defer c.nvMu.RUnlock()
	if !c.nvPolled {
		return
	}
	for i := range host {
		if !isHostNVIDIA(host[i]) {
			continue
		}
		g, ok := c.nvCards[strings.TrimPrefix(host[i].Key, metrics.HostGPUSource+"#")]
		if !ok {
			host[i].Status = gpu.StatusNoTool
			continue
		}
		g.Source, g.Key, g.Driver = host[i].Source, host[i].Key, host[i].Driver
		host[i] = g
	}
}

// Polling nvidia-smi more often keeps the card from sleeping.
const nvidiaInterval = 10 * time.Second

func (c *Collector) runNVIDIAPoller(ctx context.Context) {
	wait := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = nvidiaInterval
		var cards map[string]gpu.GPU
		polled := c.hasNVIDIA.Load()
		if polled {
			cards, _ = metrics.ReadHostNVIDIA(ctx)
		}
		c.nvMu.Lock()
		c.nvCards, c.nvPolled = cards, polled
		c.nvMu.Unlock()
	}
}

// Intel integrated graphics is already part of the RAPL package counter.
func excludeInPackageGPU(p *metrics.Power, gpus []gpu.GPU) {
	if p == nil {
		return
	}
	for _, g := range gpus {
		if g.InCPUPackage && g.Watts != nil {
			p.CPUWatts -= *g.Watts
		}
	}
	if p.CPUWatts < 0 {
		p.CPUWatts = 0
	}
}

// Without debugfs, finding GPU clients means walking the fds of every process (~30 ms of CPU).
const (
	drmMemInterval  = 10 * time.Second
	drmScanInterval = time.Minute
)

func (c *Collector) runDRMMemPoller(ctx context.Context) {
	var clients []string
	var fullScanAt time.Time
	wait := 3 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = drmMemInterval
		var mem map[string]uint64
		var unknown bool
		if c.hasHostGPU.Load() {
			if fullScanAt.IsZero() || time.Since(fullScanAt) >= drmScanInterval {
				var cheap bool
				clients, cheap = metrics.FindDRMClients(c.procPath, c.sysPath)
				fullScanAt = time.Time{}
				if !cheap {
					fullScanAt = time.Now()
				}
			}
			mem, unknown = metrics.SumDRMClientMemory(clients)
		} else {
			clients, fullScanAt = nil, time.Time{}
		}
		c.drmMu.Lock()
		c.drmMem, c.drmMemUnk = mem, unknown
		c.drmMu.Unlock()
	}
}

func (c *Collector) currentGPUs() []gpu.GPU {
	c.gpuMu.RLock()
	defer c.gpuMu.RUnlock()
	return c.gpuCache
}

func (c *Collector) Current() metrics.Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.current
}

func (c *Collector) Subscribe() (<-chan metrics.Snapshot, func()) {
	ch := make(chan metrics.Snapshot, 1)
	c.subsMu.Lock()
	c.subs[ch] = struct{}{}
	c.subsMu.Unlock()
	return ch, func() {
		c.subsMu.Lock()
		delete(c.subs, ch)
		c.subsMu.Unlock()
		close(ch)
	}
}

func (c *Collector) tick(ctx context.Context) {
	now := time.Now()
	snap := metrics.Snapshot{Time: now}

	snap.Host = c.collectHost()
	if cpu, err := metrics.CollectCPU(ctx); err == nil {
		snap.CPU = cpu
	} else {
		log.Printf("collect cpu: %v", err)
	}
	if mem, err := metrics.CollectMem(ctx); err == nil {
		mem.SpeedMTps = c.memSpeedMTps(ctx)
		if t, ok := metrics.ReadMemTemp(c.sysPath); ok {
			mem.TempCelsius = &t
		}
		snap.Mem = mem
	} else {
		log.Printf("collect mem: %v", err)
	}
	if temp, ok := metrics.ReadCPUTemp(c.sysPath); ok {
		snap.Temps = &metrics.Temps{CPUCelsius: temp}
	}
	c.fillPower(&snap)
	snap.Net = c.collectNet(ctx)
	snap.BlockDevices = c.currentBlockDevices()
	snap.Disks = c.collectDisks()
	var memTotal uint64
	if snap.Mem != nil {
		memTotal = snap.Mem.TotalBytes
	}
	snap.GPUs = applyCardSettings(c.identifyCards(c.collectGPUs(memTotal), time.Now()), c.settings.Get().GPUCards)
	snap.GPUAgents = c.currentAgents()
	excludeInPackageGPU(snap.Power, snap.GPUs)
	c.fillPowerBreakdown(&snap)
	c.fillEnergy(&snap)
	snap.Health = health.Evaluate(snap, c.settings.Get().HealthMuted)

	c.mu.Lock()
	c.current = snap
	c.mu.Unlock()

	if c.store != nil {
		if err := c.store.Insert(snap); err != nil {
			log.Printf("store insert: %v", err)
		}
	}
	c.broadcast(snap)
}

func (c *Collector) collectHost() *metrics.Host {
	if c.hostInfo == nil {
		c.hostInfo = metrics.CollectHost(c.procPath, c.hostRoot)
	}
	if c.hostInfo == nil {
		return nil
	}
	h := *c.hostInfo
	h.UptimeSecs = metrics.ReadUptime(c.procPath)
	return &h
}

func (c *Collector) fillPower(snap *metrics.Snapshot) {
	reading, ok := metrics.ReadRAPL(c.sysPath)
	readAt := time.Now()
	if !ok {
		c.prevRAPL = nil
		return
	}
	if c.prevRAPL != nil {
		if w, ok := metrics.WattsFromDelta(c.prevRAPL.reading.EnergyUj, reading.EnergyUj, reading.MaxRangeUj, readAt.Sub(c.prevRAPL.at)); ok {
			snap.Power = &metrics.Power{CPUWatts: w}
		}
	}
	c.prevRAPL = &raplSample{reading: reading, at: readAt}
}

func (c *Collector) collectDisks() []metrics.Disk {
	disks, err := metrics.CollectDiskUsage(c.procPath, c.hostRoot)
	if err != nil {
		log.Printf("collect disk usage: %v", err)
	}
	c.blockMu.RLock()
	hidden := c.hiddenDevs
	volNames := c.volNames
	c.blockMu.RUnlock()
	out := disks[:0]
	for _, d := range disks {
		if hidden[strings.TrimPrefix(d.Device, "/dev/")] {
			continue
		}
		d.Backing = metrics.BackingDevice(c.sysPath, d.Device)
		d.Volume = volNames.Name(devDir, d)
		out = append(out, d)
	}
	return append(out, c.currentPoolUsage()...)
}

const devDir = "/dev"

const blockScanInterval = 30 * time.Second

func (c *Collector) runBlockPoller(ctx context.Context) {
	poll := func() {
		devs, pools := c.scanBlockDevices(ctx)
		c.blockMu.Lock()
		c.blockCache = devs
		c.poolUsage = pools
		c.blockMu.Unlock()
	}
	poll()
	t := time.NewTicker(blockScanInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			poll()
		}
	}
}

func (c *Collector) currentBlockDevices() []metrics.PhysDisk {
	c.blockMu.RLock()
	defer c.blockMu.RUnlock()
	return c.blockCache
}

func (c *Collector) currentPoolUsage() []metrics.Disk {
	c.blockMu.RLock()
	defer c.blockMu.RUnlock()
	return c.poolUsage
}

func (c *Collector) scanBlockDevices(ctx context.Context) ([]metrics.PhysDisk, []metrics.Disk) {
	hidden := metrics.HiddenBlockDevices(c.procPath, c.hostRoot)
	volNames := metrics.ReadVolumeNames(devDir, c.hostRoot)
	c.blockMu.Lock()
	c.hiddenDevs = hidden
	c.volNames = volNames
	c.blockMu.Unlock()
	devs := metrics.CollectBlockDevices(c.sysPath, hidden)
	pools, poolUsage := metrics.CollectZpools(ctx)

	diskByName := map[string]metrics.PhysDisk{}
	for _, d := range devs {
		if d.Kind != "raid" {
			diskByName[d.Name] = d
		}
	}
	zfsMember := map[string]bool{}
	for pi := range pools {
		var members []metrics.PhysDisk
		for _, m := range pools[pi].Members {
			zfsMember[m.Name] = true
			if full, ok := diskByName[m.Name]; ok {
				members = append(members, full)
			} else {
				members = append(members, m)
			}
		}
		pools[pi].Members = members
	}

	out := make([]metrics.PhysDisk, 0, len(devs)+len(pools))
	for _, d := range devs {
		if d.Kind == "raid" {
			out = append(out, d)
		}
	}
	out = append(out, pools...)
	for _, d := range devs {
		if d.Kind != "raid" && !zfsMember[d.Name] {
			out = append(out, d)
		}
	}

	for i := range out {
		if out[i].Kind == "raid" || out[i].Kind == "zpool" {
			for j := range out[i].Members {
				c.enrichDisk(ctx, &out[i].Members[j])
			}
			continue
		}
		c.enrichDisk(ctx, &out[i])
	}

	return out, append(poolUsage, metrics.CollectLVMThinPools(ctx, c.hostRoot)...)
}

func (c *Collector) enrichDisk(ctx context.Context, d *metrics.PhysDisk) {
	info := metrics.DiskSmart(ctx, d.Device)
	if info.Temp != nil {
		d.TempCelsius = info.Temp
	}
	if info.Model != "" {
		d.Model = info.Model
	}
	if info.Health != nil {
		d.SmartOK = info.Health
	}
	if info.Rotation != nil {
		if *info.Rotation == 0 {
			d.Kind = "ssd"
		} else {
			d.Kind = "hdd"
		}
	}
	d.Standby = info.Standby
}

func (c *Collector) collectNet(ctx context.Context) []metrics.NetIface {
	cur, err := metrics.CollectNetCounters(ctx)
	readAt := time.Now()
	if err != nil {
		log.Printf("collect net: %v", err)
		return nil
	}
	rates := netRatesAt(c.prevNet, cur, c.prevNetAt, readAt, c.interval())
	for i := range rates {
		rates[i].Physical = metrics.IsPhysicalIface(c.sysPath, rates[i].Name)
	}
	c.prevNet = cur
	c.prevNetAt = readAt
	return rates
}

func (c *Collector) broadcast(s metrics.Snapshot) {
	c.subsMu.Lock()
	defer c.subsMu.Unlock()
	for ch := range c.subs {
		select {
		case ch <- s:
		default:
		}
	}
}

func netRatesAt(prev, cur []metrics.NetCounter, prevAt, now time.Time, nominal time.Duration) []metrics.NetIface {
	elapsed := nominal
	if !prevAt.IsZero() {
		elapsed = now.Sub(prevAt)
	}
	return netRates(prev, cur, elapsed)
}

func netRates(prev, cur []metrics.NetCounter, interval time.Duration) []metrics.NetIface {
	prevByName := make(map[string]metrics.NetCounter, len(prev))
	for _, p := range prev {
		prevByName[p.Name] = p
	}
	secs := interval.Seconds()
	if secs <= 0 {
		secs = 1
	}
	out := make([]metrics.NetIface, 0, len(cur))
	for _, c := range cur {
		p, ok := prevByName[c.Name]
		if !ok {
			continue
		}
		out = append(out, metrics.NetIface{
			Name:          c.Name,
			RxBytesPerSec: rate(p.RxBytes, c.RxBytes, secs),
			TxBytesPerSec: rate(p.TxBytes, c.TxBytes, secs),
		})
	}
	return out
}

func rate(prev, cur uint64, secs float64) float64 {
	if cur < prev {
		return 0
	}
	return float64(cur-prev) / secs
}
