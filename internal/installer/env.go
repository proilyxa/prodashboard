package installer

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/proilyxa/prodashboard/internal/atomicfile"
)

const envTemplate = `# ProDashboard. Restart the service after editing: sudo systemctl restart prodashboard
# Everything else is configured on the Settings page.

ADDR=%s
`

func checkAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address %q: expected :PORT or IP:PORT", addr)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return fmt.Errorf("address %q: bad port", addr)
	}
	if host != "" && net.ParseIP(host) == nil {
		return fmt.Errorf("address %q: %q is not an IP address", addr, host)
	}
	return nil
}

func setAddr(env, addr string) string {
	lines, found := strings.Split(env, "\n"), false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(l), "export "), "ADDR=") {
			lines[i], found = "ADDR="+addr, true
		}
	}
	if found {
		return strings.Join(lines, "\n")
	}
	return "ADDR=" + addr + "\n" + env
}

func writeEnv(path, addr, fallback string) error {
	data, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		if addr == "" {
			addr = fallback
		}
		return atomicfile.Write(path, strings.NewReader(fmt.Sprintf(envTemplate, addr)), 0o644)
	case err != nil:
		return err
	case addr == "":
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, strings.NewReader(setAddr(string(data), addr)), info.Mode().Perm())
}
