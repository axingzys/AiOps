package collector

import "testing"

func TestLocalFilesystemsExcludesNetworkAndDeduplicatesBindMounts(t *testing.T) {
	disks := []DiskInfo{
		{Device: "/dev/dm-0", MountPoint: "/var/lib/kubelet/pods/a/volume-subpaths/config/0", Fstype: "xfs", Total: 196732780544},
		{Device: "/dev/dm-0", MountPoint: "/", Fstype: "xfs", Total: 196732780544},
		{Device: "/dev/dm-0", MountPoint: "/var/lib/kubelet/pods/b/volume-subpaths/config/0", Fstype: "xfs", Total: 196732780544},
		{Device: "/dev/sda1", MountPoint: "/boot", Fstype: "xfs", Total: 1063256064},
		{Device: "192.0.2.23:/rabbitmq-data", MountPoint: "/data", Fstype: "nfs4", Total: 1073472339968},
		{Device: "tmpfs", MountPoint: "/run", Fstype: "tmpfs", Total: 1024},
		{Device: "sunrpc", MountPoint: "/var/lib/nfs/rpc_pipefs", Fstype: "rpc_pipefs"},
	}
	local := LocalFilesystems(disks)
	if len(local) != 2 || local[0].MountPoint != "/" || local[1].MountPoint != "/boot" {
		t.Fatalf("local filesystems = %+v", local)
	}
	if total := local[0].Total + local[1].Total; total != 197796036608 {
		t.Fatalf("local total = %d", total)
	}
	mounts := DiskMounts(disks)
	if len(mounts) != 5 || mounts[0].SummaryMountPoint != "/" || mounts[4].StorageType != "network" {
		t.Fatalf("mount details = %+v", mounts)
	}
	if remoteOnly := LocalFilesystems(disks[4:]); len(remoteOnly) != 0 {
		t.Fatalf("network-only data must not become local capacity: %+v", remoteOnly)
	}
}

func TestLocalFilesystemsKeepsDistinctDevicesWithEqualCapacity(t *testing.T) {
	disks := []DiskInfo{
		{Device: "/dev/sda1", MountPoint: "/", Total: 100},
		{Device: "/dev/sdb1", MountPoint: "/data", Total: 100},
		{Device: "C:", MountPoint: "C:", Fstype: "NTFS", Total: 200},
		{Device: "c:", MountPoint: "C:/alias", Fstype: "NTFS", Total: 200},
	}
	if got := LocalFilesystems(disks); len(got) != 3 {
		t.Fatalf("local filesystems = %+v", got)
	}
	for _, source := range []string{"192.0.2.23:/share", "[2001:db8::1]:/share", "//server/share", `\\server\share`} {
		if got := DiskStorageType(source, ""); got != "network" {
			t.Fatalf("source %q classified as %q", source, got)
		}
	}
}
