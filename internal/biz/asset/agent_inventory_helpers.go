package asset

import "sort"

const defaultTopIOProcessLimit = 10

func ApplyTopIOProcesses(vo *HostInventoryVO) {
	applyTopIOProcesses(vo)
}

func DeriveTopIOProcesses(processes []AgentProcessInfo, limit int) []AgentProcessInfo {
	return deriveTopIOProcesses(processes, limit)
}

func applyTopIOProcesses(vo *HostInventoryVO) {
	if vo == nil {
		return
	}
	vo.TopIOProcesses = deriveTopIOProcesses(vo.TopProcesses, defaultTopIOProcessLimit)
}

func deriveTopIOProcesses(processes []AgentProcessInfo, limit int) []AgentProcessInfo {
	if limit <= 0 || len(processes) == 0 {
		return nil
	}
	items := make([]AgentProcessInfo, 0, len(processes))
	for _, item := range processes {
		if processIOTotalRate(item) <= 0 && processIOOpsRate(item) <= 0 {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		leftBytes := processIOTotalRate(items[i])
		rightBytes := processIOTotalRate(items[j])
		if leftBytes == rightBytes {
			leftOps := processIOOpsRate(items[i])
			rightOps := processIOOpsRate(items[j])
			if leftOps == rightOps {
				return items[i].PID < items[j].PID
			}
			return leftOps > rightOps
		}
		return leftBytes > rightBytes
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func processIOTotalRate(item AgentProcessInfo) float64 {
	return item.ReadBytesRate + item.WriteBytesRate
}

func processIOOpsRate(item AgentProcessInfo) float64 {
	return item.ReadOpsRate + item.WriteOpsRate
}
