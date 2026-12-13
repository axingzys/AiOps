package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var errLoggingDataScopeUnconfirmed = errors.New("请联系平台管理员在 Loki 连接设置中确认数据范围后，再使用命名空间日志授权")

type loggingDataScope struct {
	Mode         string `json:"mode"`
	ClusterLabel string `json:"clusterLabel,omitempty"`
	ClusterValue string `json:"clusterValue,omitempty"`
}

func validateLoggingDataScope(scope loggingDataScope, mapping map[string]string, allowLegacy bool) error {
	switch scope.Mode {
	case "":
		if allowLegacy && scope.ClusterLabel == "" && scope.ClusterValue == "" {
			return nil
		}
		return errLoggingDataScopeUnconfirmed
	case "dedicated":
		if scope.ClusterLabel != "" || scope.ClusterValue != "" {
			return errors.New("独立数据源无需填写集群标签")
		}
	case "shared":
		if !loggingSafeLabelName.MatchString(scope.ClusterLabel) || scope.ClusterValue == "" || len(scope.ClusterValue) > 256 || strings.TrimSpace(scope.ClusterValue) != scope.ClusterValue || strings.ContainsAny(scope.ClusterValue, "\r\n\x00") {
			return errors.New("共享数据源需要有效的集群标签和当前集群的准确标签值")
		}
		for _, name := range []string{"namespace", "pod", "container", "workload", "workload_kind", "level"} {
			if scope.ClusterLabel == name || scope.ClusterLabel == mapping[name] {
				return errors.New("集群标签不能与业务资源标签相同")
			}
		}
	default:
		return errors.New("请选择独立数据源或共享数据源")
	}
	return nil
}

func checkLoggingDataScope(ctx context.Context, cfg loggingAddonConfig) error {
	scope, ok := loggingScope(ctx)
	return validateLoggingDataScope(cfg.DataScope, cfg.LabelMapping, ok && scope.AllNamespaces)
}

func applyLoggingDataScope(matchers map[string]string, cfg loggingAddonConfig) error {
	if err := validateLoggingDataScope(cfg.DataScope, cfg.LabelMapping, true); err != nil {
		return err
	}
	if cfg.DataScope.Mode == "shared" {
		// Fixed by the administrator's cluster connection, never by the query.
		matchers[cfg.DataScope.ClusterLabel] = cfg.DataScope.ClusterValue
	}
	return nil
}

func validateLoggingScopeLabel(cfg loggingAddonConfig, labels []string) error {
	if err := validateLoggingDataScope(cfg.DataScope, cfg.LabelMapping, true); err != nil {
		return err
	}
	if cfg.DataScope.Mode == "shared" {
		for _, label := range labels {
			if label == cfg.DataScope.ClusterLabel {
				return nil
			}
		}
		return fmt.Errorf("Loki 未找到集群标签 %s，请先检查日志采集配置", cfg.DataScope.ClusterLabel)
	}
	return nil
}

func validateLoggingResultScope(ctx context.Context, cfg loggingAddonConfig, stream map[string]string) error {
	if cfg.DataScope.Mode == "shared" && stream[cfg.DataScope.ClusterLabel] != cfg.DataScope.ClusterValue {
		return errors.New("日志结果与配置的集群数据范围不一致，查询已停止")
	}
	if scope, ok := loggingScope(ctx); ok && !scope.AllNamespaces {
		namespaceLabel := "namespace"
		if actual := cfg.LabelMapping[namespaceLabel]; actual != "" {
			namespaceLabel = actual
		}
		if !scope.allows(stream[namespaceLabel]) {
			return errors.New("日志结果与已授权的命名空间范围不一致，查询已停止")
		}
	}
	return nil
}
