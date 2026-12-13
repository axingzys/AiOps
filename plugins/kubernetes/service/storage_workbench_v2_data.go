package service

// Data gaps describe limits of the observation, separately from resource findings.
// Count is the number of visible PVCs affected; permission gaps have no count.
type StorageWorkbenchV2DataGap struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
	Count      int    `json:"count,omitempty"`
}

func storageWorkbenchV2UsageEligible(volume StorageWorkbenchV2Volume) bool {
	return volume.Kind == "claim" && volume.Phase == "Bound" && (volume.Usage == nil || volume.Usage.Status != "not_supported")
}

func storageWorkbenchV2UsageMissing(volume StorageWorkbenchV2Volume) bool {
	u := volume.Usage
	return storageWorkbenchV2UsageEligible(volume) && (u == nil || u.Scope != "pvc" || u.SharedBackend || u.UsedBytes == nil || *u.UsedBytes < 0 || (u.Status != "collected" && u.Status != "partial"))
}

func storageWorkbenchV2UsageStale(volume StorageWorkbenchV2Volume) bool {
	u := volume.Usage
	return u != nil && u.Scope == "pvc" && !u.SharedBackend && u.UsedBytes != nil && u.Status == "stale"
}

func storageWorkbenchV2BackendOnly(volume StorageWorkbenchV2Volume) bool {
	u := volume.Usage
	if u != nil && u.Backend != nil {
		u = u.Backend
	}
	return u != nil && (u.Scope == "backend" || u.SharedBackend) && u.UsedBytes != nil && (u.Status == "collected" || u.Status == "partial")
}

func storageWorkbenchV2ResourceGaps(resources storageWorkbenchV2Resources) []StorageWorkbenchV2DataGap {
	gaps := []StorageWorkbenchV2DataGap{}
	for _, resource := range []struct {
		allowed    bool
		code, name string
	}{
		{resources.persistentVolumeClaims, "pvc_read_denied", "PVC"},
		{resources.persistentVolumes, "pv_read_denied", "PV"},
		{resources.storagePolicies, "storage_class_read_denied", "StorageClass"},
		{resources.podConsumers, "pod_read_denied", "Pod"},
	} {
		if !resource.allowed {
			gaps = append(gaps, StorageWorkbenchV2DataGap{
				Code: resource.code, Message: "没有读取 " + resource.name + " 列表的权限",
				Suggestion: "请管理员检查当前账号的集群授权，补齐 " + resource.name + " 列表读取权限后刷新",
			})
		}
	}
	return gaps
}

func annotateStorageWorkbenchV2DataGaps(resources storageWorkbenchV2Resources, volumes []StorageWorkbenchV2Volume) {
	for i := range volumes {
		volume := &volumes[i]
		volume.DataGaps = storageWorkbenchV2ResourceGaps(resources)
		if !storageWorkbenchV2UsageMissing(*volume) {
			continue
		}
		gap := StorageWorkbenchV2DataGap{Code: "usage_metrics_missing", Message: "缺少 PVC 用量指标", Suggestion: "检查 Prometheus 是否采集了此 PVC 的 kubelet_volume_stats 指标", Count: 1}
		if volume.Usage != nil {
			switch volume.Usage.Reason {
			case "prometheus_not_configured":
				gap.Code, gap.Message, gap.Suggestion = "prometheus_not_configured", "未配置 Prometheus 数据源", "打开集群数据源设置，配置并测试 Prometheus 连接"
			case "usage_metrics_error":
				gap.Code, gap.Message, gap.Suggestion = "usage_metrics_error", "用量指标查询失败", "在集群数据源设置中测试连接，并检查 Prometheus 查询权限与服务状态"
			case "partial_metrics":
				gap.Code, gap.Message, gap.Suggestion = "partial_metrics", "指标不足，无法计算用量百分比", "检查该 PVC 的已用空间指标和有效容量是否齐全"
			}
			if storageWorkbenchV2BackendOnly(*volume) {
				gap.Code, gap.Message, gap.Suggestion = "directory_usage_not_collected", "仅有共享存储指标，缺少单卷用量", "在 NFS 服务端采集 PVC 对应目录的占用；共享文件系统用量不能代表此 PVC 的实际用量"
			}
			if volume.Usage.Measurement == "directory_allocated_bytes" && volume.Usage.Status != "collected" {
				gap.Code, gap.Message, gap.Suggestion = volume.Usage.Reason, "单卷目录用量未更新", "检查 NFS 服务端目录采集状态；旧值仅供参考，采集失败不代表用量为 0"
			}
		}
		volume.DataGaps = append(volume.DataGaps, gap)
	}
}

func mergeStorageWorkbenchV2Gap(gaps []StorageWorkbenchV2DataGap, gap StorageWorkbenchV2DataGap) []StorageWorkbenchV2DataGap {
	for i := range gaps {
		if gaps[i].Code == gap.Code {
			gaps[i].Count += gap.Count
			return gaps
		}
	}
	return append(gaps, gap)
}
