package collector

import (
	"testing"

	"github.com/shirou/gopsutil/v4/disk"
)

func TestInodeUsagePercent(t *testing.T) {
	if got := inodeUsagePercent(25, 100); got != 25 {
		t.Fatalf("inode usage = %.2f, want 25", got)
	}
	if got := inodeUsagePercent(10, 0); got != 0 {
		t.Fatalf("inode usage with zero total = %.2f, want 0", got)
	}
}

func TestPartitionReadonly(t *testing.T) {
	if !partitionReadonly(disk.PartitionStat{Opts: []string{"rw", "relatime", "ro"}}) {
		t.Fatal("partition with ro option should be readonly")
	}
	if partitionReadonly(disk.PartitionStat{Opts: []string{"rw", "relatime"}}) {
		t.Fatal("partition with rw option should not be readonly")
	}
}
