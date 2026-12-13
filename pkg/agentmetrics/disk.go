package agentmetrics

import "strings"

func NormalizeDiskDeviceName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimRight(value, `\/`)
	value = strings.TrimPrefix(value, "/dev/")
	return strings.TrimPrefix(value, `\\.\`)
}

// IgnoreMountedDisk excludes system and container mounts from pressure and
// read-only checks while allowing the host's filesystem totals to be reported.
func IgnoreMountedDisk(device, mountPoint string) bool {
	device = strings.ToLower(strings.TrimSpace(device))
	mountPoint = strings.TrimSpace(mountPoint)
	if mountPoint == "" {
		return false
	}

	switch device {
	case "tmpfs", "overlay", "proc", "sysfs", "cgroup", "cgroup2", "devtmpfs", "devpts", "autofs", "mqueue",
		"tracefs", "nsfs", "ramfs", "fusectl", "pstore", "securityfs", "debugfs", "configfs", "hugetlbfs", "efivarfs":
		return true
	}
	if strings.Contains(device, "loop") || strings.Contains(device, "overlay") {
		return true
	}

	for _, prefix := range []string{"/dev", "/proc", "/run", "/snap", "/sys", "/var/lib/docker", "/var/lib/containerd", "/var/lib/kubelet"} {
		if mountPoint == prefix || strings.HasPrefix(mountPoint, prefix+"/") {
			return true
		}
	}
	return false
}

// IgnoreDiskIODevice excludes pseudo/ram/optical block devices from disk IO metrics.
func IgnoreDiskIODevice(name string) bool {
	name = NormalizeDiskDeviceName(name)
	if name == "" {
		return true
	}
	return strings.HasPrefix(name, "loop") ||
		strings.HasPrefix(name, "ram") ||
		strings.HasPrefix(name, "sr") ||
		strings.HasPrefix(name, "fd") ||
		strings.HasPrefix(name, "zram")
}
