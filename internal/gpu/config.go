package gpu

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type AgentConfig struct {
	Addr                string `json:"addr"`
	PollIntervalSeconds int    `json:"poll_interval_seconds"`
}

func ConfigPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "gpu-agent.json"
	}
	return filepath.Join(filepath.Dir(exe), "gpu-agent.json")
}

func LoadAgentConfig() (AgentConfig, error) {
	cfg := AgentConfig{
		Addr:                envOr("GPU_AGENT_ADDR", ":9101"),
		PollIntervalSeconds: 10,
	}
	path := ConfigPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		writeAgentConfig(path, cfg)
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	var f AgentConfig
	if err := json.Unmarshal(data, &f); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if f.Addr != "" {
		cfg.Addr = f.Addr
	}
	if f.PollIntervalSeconds > 0 {
		cfg.PollIntervalSeconds = f.PollIntervalSeconds
	}
	return cfg, nil
}

func writeAgentConfig(path string, cfg AgentConfig) {
	if data, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
