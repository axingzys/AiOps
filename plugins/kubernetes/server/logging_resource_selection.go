package server

import (
	"fmt"
	"sort"
	"strings"
)

const (
	loggingMaxWorkloadSelections  = 20
	loggingMaxPodSelections       = 50
	loggingMaxContainerSelections = 20
)

type loggingResourceSelection struct {
	Pods, Containers, Workloads []string
}

// Keep legacy scalar requests valid, but never silently prefer a conflicting
// array: doing so could broaden a saved query or invalidate its cursor.
func loggingSelectedNames(single string, multiple []string, limit int, field string) ([]string, error) {
	single = strings.TrimSpace(single)
	if len(multiple) > 1000 {
		return nil, fmt.Errorf("%s 最多选择 %d 个", field, limit)
	}
	seen := map[string]bool{}
	for _, value := range multiple {
		name := strings.TrimSpace(value)
		if !validLoggingResourceName(name) {
			return nil, fmt.Errorf("%s 包含无效资源名称", field)
		}
		seen[name] = true
	}
	if single != "" {
		if !validLoggingResourceName(single) {
			return nil, fmt.Errorf("%s 包含无效资源名称", field)
		}
		if multiple != nil && (len(seen) != 1 || !seen[single]) {
			return nil, fmt.Errorf("%s 的单值与多值参数冲突", field)
		}
		seen[single] = true
	}
	if len(seen) > limit {
		return nil, fmt.Errorf("%s 最多选择 %d 个", field, limit)
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func normalizeLoggingResourceSelection(req loggingContextQueryRequest) (loggingResourceSelection, error) {
	var selection loggingResourceSelection
	var err error
	if selection.Pods, err = loggingSelectedNames(req.Pod, req.Pods, loggingMaxPodSelections, "Pod"); err != nil {
		return selection, err
	}
	if selection.Containers, err = loggingSelectedNames(req.Container, req.Containers, loggingMaxContainerSelections, "容器"); err != nil {
		return selection, err
	}
	if selection.Workloads, err = loggingSelectedNames(req.WorkloadName, req.WorkloadNames, loggingMaxWorkloadSelections, "工作负载"); err != nil {
		return selection, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Scope)) {
	case "pod", "container", "":
		if len(selection.Pods) == 0 {
			return selection, fmt.Errorf("pod 不能为空")
		}
		if strings.EqualFold(strings.TrimSpace(req.Scope), "container") && len(selection.Containers) == 0 {
			return selection, fmt.Errorf("container 不能为空")
		}
		if (strings.EqualFold(strings.TrimSpace(req.Scope), "container") || len(selection.Containers) > 0) && len(selection.Pods) != 1 {
			return selection, fmt.Errorf("容器查询仅支持同一个 Pod，请选择一个 Pod")
		}
	case "workload":
		if strings.TrimSpace(req.WorkloadKind) == "" || len(selection.Workloads) == 0 {
			return selection, fmt.Errorf("workloadKind 和 workloadName 不能为空")
		}
	case "namespace":
	default:
		return selection, fmt.Errorf("不支持的 scope: %s", req.Scope)
	}
	return selection, nil
}

func setLoggingSelectionMatcher(matchers map[string]string, label string, names []string) {
	if len(names) == 1 {
		matchers[label] = names[0]
	} else {
		matchers[label+"~"] = loggingPodRegex(names)
	}
}
