package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	"go.uber.org/zap"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	clusterStatusSyncInterval    = time.Minute
	clusterStatusSyncTimeout     = 30 * time.Second
	clusterStatusSyncAllTimeout  = 50 * time.Second
	clusterStatusSyncConcurrency = 4
)

// RunStatusSync refreshes existing clusters at startup and periodically until
// the plugin is disabled. A failed cluster is retried on the next pass.
func (s *ClusterService) RunStatusSync(ctx context.Context) {
	if s.db == nil {
		return
	}
	s.runStatusSync(ctx, clusterStatusSyncInterval)
}

func (s *ClusterService) runStatusSync(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.SyncAllClustersStatus(ctx); err != nil && ctx.Err() == nil && appLogger.Log != nil {
			appLogger.Warn("Kubernetes 集群统计同步失败", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// SyncClusterStatus writes a complete snapshot only after both lists succeed.
// The registered credential is read afresh, so editing a cluster also takes
// effect in the long-lived background observer without bypassing TLS checks.
func (s *ClusterService) SyncClusterStatus(ctx context.Context, clusterID uint) error {
	ctx, cancel := context.WithTimeout(ctx, clusterStatusSyncTimeout)
	defer cancel()

	var cluster models.Cluster
	if err := s.db.WithContext(ctx).Where("is_deleted = ?", false).First(&cluster, clusterID).Error; err != nil {
		return fmt.Errorf("读取集群失败: %w", err)
	}
	if cluster.Status == models.ClusterStatusDisabled {
		return fmt.Errorf("集群已停用，未同步统计")
	}
	clientset, _, err := s.clusterBiz.GetRepo().GetClientset(&cluster)
	if err != nil {
		return s.clusterStatusSyncFailure(ctx, clusterID, fmt.Errorf("连接集群失败: %w", err))
	}

	var nodeCount, podCount int
	options := metav1.ListOptions{Limit: 500}
	for {
		nodes, err := clientset.CoreV1().Nodes().List(ctx, options)
		if err != nil {
			return s.clusterStatusSyncFailure(ctx, clusterID, fmt.Errorf("获取节点列表失败: %w", err))
		}
		nodeCount += len(nodes.Items)
		options.Continue = nodes.Continue
		if options.Continue == "" {
			break
		}
	}
	options.Continue = ""
	for {
		pods, err := clientset.CoreV1().Pods("").List(ctx, options)
		if err != nil {
			return s.clusterStatusSyncFailure(ctx, clusterID, fmt.Errorf("获取 Pod 列表失败: %w", err))
		}
		podCount += len(pods.Items)
		options.Continue = pods.Continue
		if options.Continue == "" {
			break
		}
	}

	updates := map[string]interface{}{
		"node_count": nodeCount, "pod_count": podCount,
		"status": models.ClusterStatusNormal, "status_synced_at": time.Now(),
	}
	// Discovery is optional for counts, but must share the caller's deadline.
	versionCtx, cancelVersion := context.WithTimeout(ctx, 5*time.Second)
	if raw, err := clientset.Discovery().RESTClient().Get().AbsPath("/version").Do(versionCtx).Raw(); err == nil {
		var version struct {
			GitVersion string `json:"gitVersion"`
		}
		if json.Unmarshal(raw, &version) == nil && version.GitVersion != "" {
			updates["version"] = version.GitVersion
		}
	}
	cancelVersion()
	result := s.db.WithContext(ctx).Model(&models.Cluster{}).
		Where("id = ? AND is_deleted = ? AND status <> ?", clusterID, false, models.ClusterStatusDisabled).
		Updates(updates)
	if result.Error != nil {
		return fmt.Errorf("更新集群统计失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		// MySQL also reports zero affected rows for an unchanged snapshot
		// sampled twice within the precision of its datetime columns.
		var active int64
		if err := s.db.WithContext(ctx).Model(&models.Cluster{}).
			Where("id = ? AND is_deleted = ? AND status <> ?", clusterID, false, models.ClusterStatusDisabled).
			Count(&active).Error; err != nil {
			return fmt.Errorf("确认集群同步状态失败: %w", err)
		}
		if active == 0 {
			return fmt.Errorf("集群已删除或停用，未更新统计")
		}
	}
	return nil
}

func (s *ClusterService) clusterStatusSyncFailure(ctx context.Context, clusterID uint, cause error) error {
	// Closing the page or disabling the plugin is not a cluster health failure.
	// Keep the previous counts and successful sampling time on any failed read.
	if ctx.Err() != nil {
		return cause
	}
	err := s.db.WithContext(ctx).Model(&models.Cluster{}).
		Where("id = ? AND is_deleted = ? AND status <> ?", clusterID, false, models.ClusterStatusDisabled).
		Update("status", models.ClusterStatusFailed).Error
	if err != nil {
		return errors.Join(cause, fmt.Errorf("保存同步失败状态失败: %w", err))
	}
	return cause
}

// SyncAllClustersStatus bounds concurrency and returns the affected cluster and
// original error, so callers can report partial failures instead of success.
func (s *ClusterService) SyncAllClustersStatus(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, clusterStatusSyncAllTimeout)
	defer cancel()
	var clusters []models.Cluster
	if err := s.db.WithContext(ctx).Where("is_deleted = ? AND status <> ?", false, models.ClusterStatusDisabled).
		Find(&clusters).Error; err != nil {
		return fmt.Errorf("获取集群列表失败: %w", err)
	}

	semaphore := make(chan struct{}, clusterStatusSyncConcurrency)
	failures := make(chan error, len(clusters))
	var wg sync.WaitGroup
	for _, cluster := range clusters {
		wg.Add(1)
		go func(cluster models.Cluster) {
			defer wg.Done()
			select {
			case semaphore <- struct{}{}:
				defer func() { <-semaphore }()
			case <-ctx.Done():
				failures <- ctx.Err()
				return
			}
			if err := s.SyncClusterStatus(ctx, cluster.ID); err != nil {
				failures <- fmt.Errorf("集群 %s（ID %d）: %w", cluster.Name, cluster.ID, err)
			}
		}(cluster)
	}
	wg.Wait()
	close(failures)
	var errs []error
	for err := range failures {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
