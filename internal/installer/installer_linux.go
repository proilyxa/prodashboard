package installer

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/proilyxa/prodashboard/internal/atomicfile"
	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/update"
)

const (
	service     = "prodashboard"
	unitPath    = "/etc/systemd/system/" + service + ".service"
	startupWait = 20 * time.Second
)

const unitTemplate = `[Unit]
Description=ProDashboard
After=network-online.target
Wants=network-online.target

[Service]
WorkingDirectory=%[1]s
ExecStart=%[1]s/prodashboard
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`

func Install(self string, o Options) error {
	if err := checkSystem(); err != nil {
		return err
	}
	if o.Addr != "" {
		if err := checkAddr(o.Addr); err != nil {
			return err
		}
	}
	dir, err := prepareDir(o.Dir)
	if err != nil {
		return err
	}
	exe, envFile := filepath.Join(dir, service), filepath.Join(dir, ".env")
	unlock, err := update.Lock(exe)
	if err != nil {
		return err
	}
	defer unlock()

	before, err := configuredAddr(envFile)
	if err != nil {
		return err
	}
	addr, running := cmp.Or(o.Addr, before), active()
	old := previous{addr: before, installed: installedDir() != "", running: running, autostart: enabled()}
	if err := checkFree(addr, before, running); err != nil {
		return err
	}
	old.files, err = saveFiles(exe, exe+".update.json", envFile, unitPath)
	if err != nil {
		return err
	}
	if err := place(self, dir, o); err != nil {
		return old.restore(err)
	}
	suggestTools()
	if o.NoAutostart && !running {
		fmt.Printf("Installed in %s without autostart.\nStart it with: sudo systemctl start %s\n", dir, service)
		return nil
	}
	err = restart()
	if err == nil {
		err = waitHealthy(addr)
	}
	if err != nil {
		return old.restore(err)
	}
	autostart := "enabled"
	if o.NoAutostart {
		autostart = "disabled"
	}
	fmt.Printf("ProDashboard is running: %s\nInstalled in %s, autostart %s\n", pageURL(addr), dir, autostart)
	return nil
}

func prepareDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, " \t\n%\"'\\") {
		return "", fmt.Errorf("folder %q: use an absolute path without spaces", dir)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if old := installedDir(); old != "" && old != dir {
		return "", fmt.Errorf("already installed in %s: run uninstall first or pass --dir %s", old, old)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return dir, checkOwners(dir)
}

// The service runs as root, so nobody else may be able to replace its program.
func checkOwners(dir string) error {
	for p := dir; ; p = filepath.Dir(p) {
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if ok && (st.Uid != 0 || info.Mode().Perm()&0o020 != 0 && st.Gid != 0) || info.Mode().Perm()&0o002 != 0 && info.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("other users can change %s: pick a folder that only root can write to, such as %s", p, DefaultDir)
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}

func checkFree(addr, before string, running bool) error {
	if !running || portOf(addr) != portOf(before) {
		return portFree(addr)
	}
	host, _, _ := net.SplitHostPort(addr)
	return portFree(net.JoinHostPort(host, "0"))
}

func place(self, dir string, o Options) error {
	exe := filepath.Join(dir, service)
	if err := atomicfile.Copy(self, exe, 0o755); err != nil {
		return fmt.Errorf("copy the program: %w", err)
	}
	if err := removeFiles(exe + ".update.json"); err != nil {
		return err
	}
	if err := writeEnv(filepath.Join(dir, ".env"), o.Addr, config.DefaultAddr); err != nil {
		return err
	}
	if err := atomicfile.Write(unitPath, strings.NewReader(fmt.Sprintf(unitTemplate, dir)), 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	return setAutostart(!o.NoAutostart)
}

func setAutostart(on bool) error {
	if on {
		return systemctl("--quiet", "enable", service)
	}
	return systemctl("--quiet", "disable", service)
}

// systemd refuses a start after several quick ones; reset-failed clears that count.
func restart() error {
	_ = exec.Command("systemctl", "reset-failed", service).Run()
	return systemctl("restart", service)
}

type previous struct {
	addr                          string
	files                         []savedFile
	installed, running, autostart bool
}

func (p previous) restore(cause error) error {
	if !p.installed {
		return cause
	}
	err := errors.Join(restoreFiles(p.files), systemctl("daemon-reload"), setAutostart(p.autostart))
	if p.running {
		if err = errors.Join(err, restart()); err == nil {
			err = waitHealthy(p.addr)
		}
	} else {
		err = errors.Join(err, systemctl("stop", service))
	}
	if err != nil {
		return errors.Join(cause, fmt.Errorf("could not bring the previous version back: %w", err))
	}
	return fmt.Errorf("%w\nThe previous version is back", cause)
}

func Uninstall(purge bool) error {
	if err := checkSystem(); err != nil {
		return err
	}
	dir := installedDir()
	if dir == "" {
		return errors.New("the service is not installed")
	}
	unlock, err := update.Lock(filepath.Join(dir, service))
	if err != nil {
		return err
	}
	defer unlock()
	envFile := filepath.Join(dir, ".env")
	env, err := config.ReadDotEnv(envFile)
	if err != nil && purge {
		return err
	}
	if err := systemctl("--quiet", "disable", "--now", service); err != nil {
		return err
	}
	exe := filepath.Join(dir, service)
	files := []string{exe, exe + ".old", exe + ".new", exe + ".update.json"}
	db, inside := databasePath(dir, env["DB_PATH"])
	if purge {
		files = append(files, envFile)
		if inside {
			files = append(files, db, db+"-wal", db+"-shm")
		}
	}
	if err := removeFiles(append(files, unitPath)...); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if purge && !inside {
		fmt.Printf("The database is outside %s, delete it yourself: %s\n", dir, db)
	}
	switch {
	case !purge:
		fmt.Printf("Removed. Your settings and history are still in %s\n", dir)
	case os.Remove(dir) == nil:
		fmt.Println("Removed completely")
	default:
		fmt.Printf("Removed with settings and history. Other files are still in %s\n", dir)
	}
	return nil
}

func Control(action string) error {
	if installedDir() == "" {
		return errors.New("the service is not installed")
	}
	if action == "status" {
		return systemctl("--no-pager", "status", service)
	}
	return systemctl(action, service)
}

func Restart(exe string) (bool, error) {
	installed, err := os.Stat(filepath.Join(installedDir(), service))
	if err != nil {
		return false, nil
	}
	mine, err := os.Stat(exe)
	if err != nil || !os.SameFile(installed, mine) || !active() {
		return false, nil
	}
	return true, restart()
}

func checkSystem() error {
	if os.Geteuid() != 0 {
		return errors.New("run it as root, for example with sudo")
	}
	if fi, err := os.Stat("/run/systemd/system"); err != nil || !fi.IsDir() {
		return errors.New("this system does not use systemd: run ./prodashboard directly or use Docker")
	}
	return nil
}

func installedDir() string {
	data, err := os.ReadFile(unitPath)
	if err != nil {
		return ""
	}
	for l := range strings.Lines(string(data)) {
		if exe, ok := strings.CutPrefix(strings.TrimSpace(l), "ExecStart="); ok && filepath.IsAbs(exe) && filepath.Base(exe) == service {
			return filepath.Dir(exe)
		}
	}
	return ""
}

func enabled() bool { return exec.Command("systemctl", "is-enabled", "--quiet", service).Run() == nil }

func active() bool { return exec.Command("systemctl", "is-active", "--quiet", service).Run() == nil }

func systemctl(args ...string) error {
	c := exec.Command("systemctl", args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func configuredAddr(envFile string) (string, error) {
	v, err := config.ReadDotEnv(envFile)
	if err != nil {
		return "", err
	}
	return cmp.Or(v["ADDR"], config.DefaultAddr), nil
}

func portOf(addr string) string {
	_, port, _ := net.SplitHostPort(addr)
	return port
}

func portFree(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("%w\nPick another port, for example: --addr :3012", err)
	}
	return l.Close()
}

func suggestTools() {
	var missing []string
	for bin, pkg := range map[string]string{"smartctl": "smartmontools", "dmidecode": "dmidecode"} {
		if _, err := exec.LookPath(bin); err != nil {
			missing = append(missing, pkg)
		}
	}
	if len(missing) > 0 {
		fmt.Printf("Optional packages for disk health and memory speed: %s\n", strings.Join(missing, " "))
	}
}

func waitHealthy(addr string) error {
	host, port, _ := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 2 * time.Second}
	for deadline := time.Now().Add(startupWait); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		res, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
		if err != nil {
			continue
		}
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			return nil
		}
	}
	return errors.New("the service did not start, see: journalctl -u " + service + " -n 50")
}

func pageURL(addr string) string {
	host, port, _ := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "localhost"
		if ip := lanIP(); ip != "" {
			host = ip
		}
	}
	return "http://" + net.JoinHostPort(host, port)
}

func lanIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String()
		}
	}
	return ""
}
