//go:build !linux

package agentsvc

import "fmt"

func Control(action string) error {
	return fmt.Errorf("service install is supported only on Linux; on Windows run the .exe and use the tray app's \"Run at startup\" checkbox")
}
