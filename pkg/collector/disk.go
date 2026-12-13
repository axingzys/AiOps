package collector

import (
	"sort"
	"strings"
)

// DiskStorageType classifies both Agent reports and older metrics without a
// filesystem-type label. Network shares are tracked independently of local space.
func DiskStorageType(device, fsType string) string {
	fsType = strings.ToLower(strings.TrimSpace(fsType))
	device = strings.TrimSpace(device)
	switch fsType {
	case "nfs", "nfs4", "cifs", "smbfs", "smb3", "fuse.sshfs", "sshfs", "ceph", "glusterfs", "fuse.glusterfs", "9p", "davfs", "davfs2":
		return "network"
	case "autofs", "binfmt_misc", "bpf", "cgroup", "cgroup2", "configfs", "debugfs", "devpts", "devtmpfs",
		"efivarfs", "fusectl", "hugetlbfs", "mqueue", "nsfs", "overlay", "proc", "pstore", "ramfs",
		"rpc_pipefs", "securityfs", "squashfs", "sysfs", "tmpfs", "tracefs":
		return "virtual"
	}
	if fsType == "" && device != "" {
		switch strings.ToLower(device) {
		case "autofs", "tmpfs", "shm", "devtmpfs", "overlay", "proc", "sysfs", "cgroup", "cgroup2", "devpts",
			"nsfs", "ramfs", "mqueue", "tracefs", "securityfs", "debugfs", "configfs", "hugetlbfs",
			"fusectl", "pstore", "efivarfs", "binfmt_misc", "bpf", "sunrpc":
			return "virtual"
		}
		if strings.HasPrefix(device, "/dev/loop") {
			return "virtual"
		}
	}
	if strings.HasPrefix(device, "//") || strings.HasPrefix(device, `\\`) {
		return "network"
	}
	// A Windows drive prefix such as C:/ is a local volume.
	if strings.Contains(device, ":/") && !(len(device) > 2 && device[1] == ':' && isDriveLetter(device[0])) {
		return "network"
	}
	return "local"
}

func isDriveLetter(letter byte) bool {
	return (letter >= 'A' && letter <= 'Z') || (letter >= 'a' && letter <= 'z')
}

func DiskFilesystemKey(device, mountPoint string) string {
	device = strings.TrimSpace(device)
	if len(device) >= 2 && device[1] == ':' && isDriveLetter(device[0]) {
		return strings.ToUpper(strings.TrimRight(device, `\/`))
	}
	if index := strings.Index(device, "["); index > 0 && strings.HasSuffix(device, "]") {
		device = device[:index]
	}
	if device == "" || device == "none" || device == "-" {
		return "mount:" + strings.TrimSpace(mountPoint)
	}
	return device
}

// DiskMounts preserves useful mount details and annotates shared filesystems.
// The shortest mount path is the representative for a local filesystem.
func DiskMounts(disks []DiskInfo) []DiskInfo {
	mounts := make([]DiskInfo, 0, len(disks))
	seen := make(map[string]bool, len(disks))
	representatives := make(map[string]string)
	for _, disk := range disks {
		if DiskStorageType(disk.Device, disk.Fstype) == "virtual" {
			continue
		}
		key := strings.TrimSpace(disk.Device) + "|" + strings.TrimSpace(disk.MountPoint)
		if seen[key] {
			continue
		}
		seen[key] = true
		disk.StorageType = DiskStorageType(disk.Device, disk.Fstype)
		disk.SummaryMountPoint = ""
		mounts = append(mounts, disk)
		if disk.StorageType == "local" {
			filesystem := DiskFilesystemKey(disk.Device, disk.MountPoint)
			current, exists := representatives[filesystem]
			if !exists || len(disk.MountPoint) < len(current) || (len(disk.MountPoint) == len(current) && disk.MountPoint < current) {
				representatives[filesystem] = disk.MountPoint
			}
		}
	}
	for index := range mounts {
		disk := &mounts[index]
		if disk.StorageType == "local" {
			representative := representatives[DiskFilesystemKey(disk.Device, disk.MountPoint)]
			if representative != disk.MountPoint {
				disk.SummaryMountPoint = representative
			}
		}
	}
	return mounts
}

func LocalFilesystems(disks []DiskInfo) []DiskInfo {
	result := make([]DiskInfo, 0, len(disks))
	for _, disk := range DiskMounts(disks) {
		if disk.Total > 0 && disk.StorageType == "local" && disk.SummaryMountPoint == "" {
			result = append(result, disk)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].MountPoint < result[j].MountPoint })
	return result
}
