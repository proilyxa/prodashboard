package config

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const DefaultAddr = ":3011"

type Config struct {
	Addr            string
	SysPath         string
	ProcPath        string
	HostRoot        string
	SampleInterval  time.Duration
	ProcessInterval time.Duration
	ProcessCount    int
	Retention       time.Duration
	DBPath          string
	GPUAgents       []string
	EnergyPrice     float64
	Timezone        string
	TrustedProxies  []string
}

func Load() Config {
	return Config{
		Addr:            envOr("ADDR", DefaultAddr),
		SysPath:         envOr("SYS_PATH", "/sys"),
		ProcPath:        envOr("HOST_PROC", "/proc"),
		HostRoot:        envOr("HOST_ROOT", "/"),
		SampleInterval:  envDurOr("SAMPLE_INTERVAL", 2*time.Second),
		ProcessInterval: envDurOr("PROCESS_INTERVAL", 3*time.Second),
		ProcessCount:    envIntOr("PROCESS_COUNT", 20),
		Retention:       envDurOr("RETENTION", 168*time.Hour),
		DBPath:          envOr("DB_PATH", defaultDBPath()),
		GPUAgents:       splitNonEmpty(os.Getenv("GPU_AGENTS")),
		EnergyPrice:     envPriceOr("ENERGY_PRICE", 0),
		Timezone:        os.Getenv("TZ"),
		TrustedProxies:  splitNonEmpty(os.Getenv("TRUSTED_PROXIES")),
	}
}

func defaultDBPath() string {
	if dir := ExeDir(); dir != "" {
		return filepath.Join(dir, "metrics.db")
	}
	return "metrics.db"
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envIntOr(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envPriceOr(name string, def float64) float64 {
	if v := os.Getenv(name); v != "" {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 && !math.IsInf(f, 0) {
			return f
		}
	}
	return def
}

func envDurOr(name string, def time.Duration) time.Duration {
	if v := os.Getenv(name); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func splitNonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
