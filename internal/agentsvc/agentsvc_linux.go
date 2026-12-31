package agentsvc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/proilyxa/prodashboard/internal/atomicfile"
	"github.com/proilyxa/prodashboard/internal/update"
)

const (
	service    = "gpu-agent"
	unitPath   = "/etc/systemd/system/" + service + ".service"
	installDir = "/opt/prodashboard-agent"
	program    = installDir + "/prodashboard"
	configName = "gpu-agent.json"
)

const unit = `[Unit]
Description=GPU metrics agent (prodashboard)
After=network.target

[Service]
ExecStart=` + program + ` gpu-agent
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
`

func Control(action string) error {
	switch action {
	case "install":
		return install()
	case "uninstall":
		return uninstall()
	default:
		return systemctl(action, service)
	}
}

func install() error {
	if os.Geteuid() != 0 {
		return errors.New("run it as root, for example with sudo")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}
	unlock, err := update.Lock(program)
	if err != nil {
		return err
	}
	defer unlock()
	if err := atomicfile.Copy(exe, program, 0o755); err != nil {
		return fmt.Errorf("copy the program: %w", err)
	}
	if err := removeFiles(program + ".update.json"); err != nil {
		return err
	}
	config := filepath.Join(installDir, configName)
	if _, err := os.Stat(config); errors.Is(err, fs.ErrNotExist) {
		if err := atomicfile.Copy(filepath.Join(filepath.Dir(exe), configName), config, 0o644); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := atomicfile.Write(unitPath, strings.NewReader(unit), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", service}, {"restart", service}} {
		if err := systemctl(args...); err != nil {
			return err
		}
	}
	fmt.Printf("The GPU agent is installed in %s and started\n", installDir)
	return nil
}

func uninstall() error {
	if os.Geteuid() != 0 {
		return errors.New("run it as root, for example with sudo")
	}
	if _, err := os.Stat(unitPath); err != nil {
		return errors.New("the GPU agent is not installed")
	}
	if err := systemctl("disable", "--now", service); err != nil {
		return err
	}
	if err := removeFiles(unitPath, program, program+".old", program+".new", program+".update.json",
		filepath.Join(installDir, configName)); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	fmt.Println("The GPU agent is removed")
	if err := os.Remove(installDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Printf("Other files are still in %s\n", installDir)
	}
	return nil
}

func removeFiles(paths ...string) error {
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func systemctl(args ...string) error {
	c := exec.Command("systemctl", args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
	}
	return nil
}
