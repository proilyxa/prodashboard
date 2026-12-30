//go:build windows

package metrics

func CollectDiskUsage(procRoot, hostRoot string) ([]Disk, error) {
	return nil, nil
}
