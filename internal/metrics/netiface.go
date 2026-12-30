package metrics

import (
	"os"
	"path/filepath"
)

func IsPhysicalIface(sysRoot, name string) bool {
	_, err := os.Stat(filepath.Join(sysRoot, "class", "net", name, "device"))
	return err == nil
}
