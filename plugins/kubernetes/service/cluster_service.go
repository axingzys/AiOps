// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/biz"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	// OpsHubAuthNamespace OpsHub 认证专用命名空间
	OpsHubAuthNamespace = "opshub-auth"
)

// ClusterService 集群服务层
type ClusterService struct {
	clusterBiz *biz.ClusterBiz
	db         *gorm.DB

	// Only internal cluster observers use this cache; user clients are never reused.
	clientsetCache map[string]*kubernetes.Clientset
	metricsCache   map[uint]*metricsv.Clientset
	cacheMutex     sync.RWMutex
}

// NewClusterService 创建集群服务
func NewClusterService(db *gorm.DB) *ClusterService {
	return &ClusterService{
		clusterBiz:     biz.NewClusterBiz(db),
		db:             db,
		clientsetCache: make(map[string]*kubernetes.Clientset),
		metricsCache:   make(map[uint]*metricsv.Clientset),
	}
}

// CreateClusterRequest 创建集群请求
type CreateClusterRequest struct {
	Name        string `json:"name" binding:"required"`
	Alias       string `json:"alias"`
	APIEndpoint string `json:"apiEndpoint"` // 移除 required，因为 KubeConfig 中已经包含
	KubeConfig  string `json:"kubeConfig" binding:"required"`
	Region      string `json:"region"`
	Provider    string `json:"provider"`
	Description string `json:"description"`
	UserID      uint   `json:"userId"`
}

// UpdateClusterRequest 更新集群请求
type UpdateClusterRequest struct {
	Name        string `json:"name"`
	Alias       string `json:"alias"`
	APIEndpoint string `json:"apiEndpoint"`
	KubeConfig  string `json:"kubeConfig"`
	Region      string `json:"region"`
	Provider    string `json:"provider"`
	Description string `json:"description"`
}

// ClusterDetailResponse 集群详情响应
type ClusterDetailResponse struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`
	Alias          string     `json:"alias"`
	APIEndpoint    string     `json:"apiEndpoint"`
	Version        string     `json:"version"`
	Status         int        `json:"status"`
	NodeCount      int        `json:"nodeCount"` // 节点数量
	PodCount       int        `json:"podCount"`
	StatusSyncedAt *time.Time `json:"statusSyncedAt"`
	Region         string     `json:"region"`
	Provider       string     `json:"provider"`
	Description    string     `json:"description"`
	CreatedAt      string     `json:"createdAt"`
	UpdatedAt      string     `json:"updatedAt"`
}

// CreateCluster 创建集群
func (s *ClusterService) CreateCluster(ctx context.Context, req *CreateClusterRequest) (*ClusterDetailResponse, error) {
	bizReq := &biz.CreateClusterRequest{
		Name:        req.Name,
		Alias:       req.Alias,
		APIEndpoint: req.APIEndpoint,
		KubeConfig:  req.KubeConfig,
		Region:      req.Region,
		Provider:    req.Provider,
		Description: req.Description,
		CreatedBy:   req.UserID,
	}

	cluster, err := s.clusterBiz.CreateCluster(ctx, bizReq)
	if err != nil {
		return nil, err
	}

	return s.toClusterResponse(cluster), nil
}

// UpdateCluster 更新集群
func (s *ClusterService) UpdateCluster(ctx context.Context, id uint, req *UpdateClusterRequest) (*ClusterDetailResponse, error) {
	bizReq := &biz.UpdateClusterRequest{
		Name:        req.Name,
		Alias:       req.Alias,
		APIEndpoint: req.APIEndpoint,
		KubeConfig:  req.KubeConfig,
		Region:      req.Region,
		Provider:    req.Provider,
		Description: req.Description,
	}

	cluster, err := s.clusterBiz.UpdateCluster(ctx, id, bizReq)
	if err != nil {
		return nil, err
	}

	// 清除缓存
	s.clearClientsetCache(id)

	return s.toClusterResponse(cluster), nil
}

// DeleteCluster 删除集群（并行优化版本）
func (s *ClusterService) DeleteCluster(ctx context.Context, id uint) error {
	// 1. 获取该集群的所有用户凭据记录
	var kubeConfigs []model.UserKubeConfig
	err := s.db.Where("cluster_id = ?", id).Find(&kubeConfigs).Error
	if err != nil {
		return fmt.Errorf("查询集群凭据失败: %w", err)
	}

	var wg sync.WaitGroup
	errChan := make(chan error, 10) // 缓冲channel用于收集错误

	// 2. 并行清理每个用户的 K8s 资源和数据库记录
	for _, kc := range kubeConfigs {
		wg.Add(1)
		go func(kc model.UserKubeConfig) {
			defer wg.Done()
			// 获取用户名（从 ServiceAccount 提取，格式为 opshub-{username}）
			username := strings.TrimPrefix(kc.ServiceAccount, "opshub-")

			// 清理 K8s 中的 ServiceAccount 和 RoleBinding
			if err := s.cleanupClusterK8sResources(ctx, id, kc.ServiceAccount, username); err != nil {
				// 记录错误但继续清理其他资源
				errChan <- fmt.Errorf("清理用户 %s 的 K8s 资源失败: %w", username, err)
			}

			// 删除数据库记录 - k8s_user_kube_configs
			s.db.Where("cluster_id = ? AND id = ?", id, kc.ID).Delete(&model.UserKubeConfig{})
		}(kc)
	}

	// 3. 并行清理默认角色（ClusterRole）
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.cleanupDefaultRoles(ctx, id); err != nil {
			errChan <- fmt.Errorf("清理默认角色失败: %w", err)
		}
	}()

	// 4. 并行清理所有角色绑定（ClusterRoleBinding 和 RoleBinding）
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.cleanupAllRoleBindings(ctx, id); err != nil {
			errChan <- fmt.Errorf("清理角色绑定失败: %w", err)
		}
	}()

	// 5. 等待所有清理任务完成
	wg.Wait()
	close(errChan)

	// Remove the cluster and its grant records together under the grant lock.
	if err := withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, _ *memberBindingChanges) error {
		if err := tx.Where("cluster_id = ?", id).Delete(&model.K8sPlatformRoleTemplate{}).Error; err != nil {
			return err
		}
		if err := tx.Where("cluster_id = ?", id).Delete(&model.K8sUserRoleBinding{}).Error; err != nil {
			return err
		}
		return biz.NewClusterBiz(tx).DeleteCluster(ctx, id)
	}); err != nil {
		return err
	}
	s.clearClientsetCache(id)

	// 9. 收集所有错误
	var errors []error
	for e := range errChan {
		errors = append(errors, e)
	}

	if len(errors) > 0 {
		return fmt.Errorf("删除集群完成，但有 %d 个清理错误: %v", len(errors), errors[0])
	}

	return nil
}

// cleanupClusterK8sResources 清理集群的 K8s 资源（SA 和 RoleBinding）
func (s *ClusterService) cleanupClusterK8sResources(ctx context.Context, clusterID uint, serviceAccount string, username string) error {
	// 获取 clientset
	clientset, err := s.GetCachedClientset(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("获取集群 clientset 失败: %w", err)
	}

	// 1. 删除 RoleBinding
	// 尝试删除命名空间级别的 RoleBinding
	if err := clientset.RbacV1().RoleBindings(OpsHubAuthNamespace).Delete(ctx, serviceAccount, metav1.DeleteOptions{}); err != nil {
		// 忽略不存在的错误
		_ = err
	}

	// 尝试删除集群级别的 ClusterRoleBinding
	if err := clientset.RbacV1().ClusterRoleBindings().Delete(ctx, serviceAccount, metav1.DeleteOptions{}); err != nil {
		// 忽略不存在的错误
		_ = err
	}

	// 2. 删除 ServiceAccount
	if err := clientset.CoreV1().ServiceAccounts(OpsHubAuthNamespace).Delete(ctx, serviceAccount, metav1.DeleteOptions{}); err != nil {
		if !k8serrors.IsNotFound(err) {
			return fmt.Errorf("删除 ServiceAccount 失败: %w", err)
		}
	}

	return nil
}

// cleanupDefaultRoles 清理集群的默认角色（使用 DeleteCollection 批量删除）
func (s *ClusterService) cleanupDefaultRoles(ctx context.Context, clusterID uint) error {
	clientset, err := s.GetCachedClientset(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("获取集群 clientset 失败: %w", err)
	}

	// 使用 DeleteCollection 批量删除（一次 API 调用）
	labelSelector := "opshub.ydcloud-dy.com/managed-by=opshub"
	err = clientset.RbacV1().ClusterRoles().DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{
		LabelSelector: labelSelector,
	})
	if err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("批量删除 ClusterRole 失败: %w", err)
	}

	return nil
}

// cleanupAllRoleBindings 清理集群的所有角色绑定（使用 DeleteCollection 批量删除）
func (s *ClusterService) cleanupAllRoleBindings(ctx context.Context, clusterID uint) error {
	clientset, err := s.GetCachedClientset(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("获取集群 clientset 失败: %w", err)
	}

	labelSelector := "opshub.ydcloud-dy.com/managed-by=opshub"
	var wg sync.WaitGroup
	errChan := make(chan error, 10)

	// 1. 并行：批量删除 ClusterRoleBinding（通过标签）
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := clientset.RbacV1().ClusterRoleBindings().DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{
			LabelSelector: labelSelector,
		})
		if err != nil && !k8serrors.IsNotFound(err) {
			errChan <- err
		}
	}()

	// 2. 并行：批量删除所有命名空间中的 RoleBinding（通过标签）
	wg.Add(1)
	go func() {
		defer wg.Done()
		namespaces, err := clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
		if err != nil {
			errChan <- err
			return
		}

		// 使用 worker pool 限制并发数
		sem := make(chan struct{}, 10) // 最多 10 个并发
		var nsWg sync.WaitGroup

		for _, ns := range namespaces.Items {
			nsWg.Add(1)
			go func(namespace string) {
				defer nsWg.Done()
				sem <- struct{}{}        // 获取信号量
				defer func() { <-sem }() // 释放信号量

				err := clientset.RbacV1().RoleBindings(namespace).DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{
					LabelSelector: labelSelector,
				})
				if err != nil && !k8serrors.IsNotFound(err) {
					errChan <- err
				}
			}(ns.Name)
		}
		nsWg.Wait()
	}()

	// 3. 并行：删除旧的没有标签的 ClusterRoleBinding（通过前缀）
	// 注意：前缀匹配无法使用 DeleteCollection，只能先 List 再逐个 Delete
	wg.Add(1)
	go func() {
		defer wg.Done()
		allCRBs, err := clientset.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{})
		if err != nil {
			return
		}

		var deleteWg sync.WaitGroup
		for _, crb := range allCRBs.Items {
			if strings.HasPrefix(crb.Name, "opshub-") {
				deleteWg.Add(1)
				go func(name string) {
					defer deleteWg.Done()
					_ = clientset.RbacV1().ClusterRoleBindings().Delete(ctx, name, metav1.DeleteOptions{})
				}(crb.Name)
			}
		}
		deleteWg.Wait()
	}()

	// 4. 并行：删除旧的没有标签的 RoleBinding（通过前缀）
	wg.Add(1)
	go func() {
		defer wg.Done()
		namespaces, err := clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
		if err != nil {
			return
		}

		var nsWg sync.WaitGroup
		sem := make(chan struct{}, 10)

		for _, ns := range namespaces.Items {
			nsWg.Add(1)
			go func(namespace string) {
				defer nsWg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				allRBs, err := clientset.RbacV1().RoleBindings(namespace).List(ctx, metav1.ListOptions{})
				if err != nil {
					return
				}

				var deleteWg sync.WaitGroup
				for _, rb := range allRBs.Items {
					if strings.HasPrefix(rb.Name, "opshub-") {
						deleteWg.Add(1)
						go func(ns, name string) {
							defer deleteWg.Done()
							_ = clientset.RbacV1().RoleBindings(ns).Delete(ctx, name, metav1.DeleteOptions{})
						}(namespace, rb.Name)
					}
				}
				deleteWg.Wait()
			}(ns.Name)
		}
		nsWg.Wait()
	}()

	wg.Wait()
	close(errChan)

	// 收集错误
	var errors []error
	for e := range errChan {
		errors = append(errors, e)
	}

	if len(errors) > 0 {
		return fmt.Errorf("清理角色绑定完成，但有 %d 个错误", len(errors))
	}

	return nil
}

// GetCluster 获取集群详情
func (s *ClusterService) GetCluster(ctx context.Context, id uint) (*ClusterDetailResponse, error) {
	cluster, err := s.clusterBiz.GetCluster(ctx, id)
	if err != nil {
		return nil, err
	}

	return s.toClusterResponse(cluster), nil
}

// ListClusters 获取集群列表
func (s *ClusterService) ListClusters(ctx context.Context) ([]ClusterDetailResponse, error) {
	clusters, err := s.clusterBiz.ListClusters(ctx)
	if err != nil {
		return nil, err
	}

	responses := make([]ClusterDetailResponse, 0, len(clusters))
	for _, cluster := range clusters {
		responses = append(responses, *s.toClusterResponse(&cluster))
	}

	return responses, nil
}

// TestClusterConnection 测试集群连接
func (s *ClusterService) TestClusterConnection(ctx context.Context, id uint) (string, error) {
	// 清除缓存，强制重新连接
	s.clearClientsetCache(id)

	return s.clusterBiz.TestClusterConnection(ctx, id)
}

// GetCachedClientset 获取缓存的 clientset（使用管理员权限）
// 注意：此方法使用集群管理员权限，建议使用 GetClientsetForUser 实现用户级权限控制
func (s *ClusterService) GetCachedClientset(ctx context.Context, id uint) (*kubernetes.Clientset, error) {
	cacheKey := fmt.Sprintf("%d-admin", id)

	s.cacheMutex.RLock()
	clientset, exists := s.clientsetCache[cacheKey]
	s.cacheMutex.RUnlock()

	if exists {
		return clientset, nil
	}

	// 缓存不存在，创建新的
	clientset, err := s.clusterBiz.GetClusterClientset(ctx, id)
	if err != nil {
		return nil, err
	}

	// 存入缓存
	s.cacheMutex.Lock()
	s.clientsetCache[cacheKey] = clientset
	s.cacheMutex.Unlock()

	return clientset, nil
}

// GetClientsetForUser 获取基于用户权限的 clientset
// 这个方法会使用用户在 K8s 集群中的 ServiceAccount 凭据创建连接
// 这样可以实现真正的用户级权限隔离
// 平台管理员（role code == "admin"）会直接使用集群注册的 kubeconfig
func (s *ClusterService) GetClientsetForUser(ctx context.Context, clusterID uint, userID uint) (*kubernetes.Clientset, error) {
	// Do not reuse user-scoped clientsets: cached administrator credentials can
	// outlive demotion, revocation, or changes handled by another server instance.
	config, err := s.GetRESTConfigForUser(ctx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(config)
}

func (s *ClusterService) isPlatformAdmin(ctx context.Context, userID uint) (bool, error) {
	return resolveActivePlatformAdmin(ctx, s.db, userID)
}

func (s *ClusterService) hasK8sClusterAdminRole(ctx context.Context, clusterID, userID uint) (bool, error) {
	var bindings []model.K8sUserRoleBinding
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ?", clusterID, userID).Find(&bindings).Error; err != nil {
		return false, fmt.Errorf("查询用户K8s角色失败: %w", err)
	}
	for _, binding := range bindings {
		if clusterGrantAllows(binding, ClusterGovernanceManage) {
			return true, nil
		}
	}
	return false, nil
}

// GetClusterKubeConfig 获取集群的 KubeConfig（解密后的）
func (s *ClusterService) GetClusterKubeConfig(ctx context.Context, id uint) (string, error) {
	cluster, err := s.clusterBiz.GetCluster(ctx, id)
	if err != nil {
		return "", err
	}

	// 调用 biz 层的解密方法
	kubeConfig, err := biz.DecryptKubeConfig(cluster.KubeConfig)
	if err != nil {
		return "", err
	}

	return kubeConfig, nil
}

// ClearClientsetCache 清除指定集群的 clientset 缓存
func (s *ClusterService) ClearClientsetCache(id uint) {
	s.clearClientsetCache(id)
}

// clearClientsetCache 内部方法：清除缓存
// 清除所有与该集群相关的 clientset 缓存（包括所有用户的）
func (s *ClusterService) clearClientsetCache(id uint) {
	s.cacheMutex.Lock()
	defer s.cacheMutex.Unlock()

	// 由于缓存 key 格式为 "clusterID-userID" 或 "clusterID-admin"
	// 需要遍历并删除所有以该 clusterID 开头的缓存
	delete(s.metricsCache, id)
	clusterPrefix := fmt.Sprintf("%d-", id)
	for key := range s.clientsetCache {
		if strings.HasPrefix(key, clusterPrefix) {
			delete(s.clientsetCache, key)
		}
	}
}

// toClusterResponse 转换为响应对象
func (s *ClusterService) toClusterResponse(cluster *models.Cluster) *ClusterDetailResponse {
	if cluster == nil {
		return nil
	}

	// 使用数据库中缓存的节点数和 Pod 数
	return &ClusterDetailResponse{
		ID:             cluster.ID,
		Name:           cluster.Name,
		Alias:          cluster.Alias,
		APIEndpoint:    cluster.APIEndpoint,
		Version:        cluster.Version,
		Status:         cluster.Status,
		NodeCount:      cluster.NodeCount,
		PodCount:       cluster.PodCount,
		StatusSyncedAt: cluster.StatusSyncedAt,
		Region:         cluster.Region,
		Provider:       cluster.Provider,
		Description:    cluster.Description,
		CreatedAt:      cluster.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:      cluster.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

// GetCachedMetricsClientset 获取缓存的 metrics clientset
func (s *ClusterService) GetCachedMetricsClientset(ctx context.Context, id uint) (*metricsv.Clientset, error) {
	s.cacheMutex.RLock()
	metricsClientset, exists := s.metricsCache[id]
	s.cacheMutex.RUnlock()

	if exists {
		return metricsClientset, nil
	}

	// 缓存不存在，创建新的
	// 先获取集群信息
	cluster, err := s.clusterBiz.GetCluster(ctx, id)
	if err != nil {
		return nil, err
	}

	// 使用 repository 的方法获取 config 和 clientset
	_, config, err := s.clusterBiz.GetRepo().GetClientset(cluster)
	if err != nil {
		return nil, err
	}

	// 创建 metrics clientset
	metricsClientset, err = metricsv.NewForConfig(config)
	if err != nil {
		return nil, err
	}

	// 存入缓存
	s.cacheMutex.Lock()
	s.metricsCache[id] = metricsClientset
	s.cacheMutex.Unlock()

	return metricsClientset, nil
}

// GetClusterAPIEndpoint 获取集群的 API Endpoint
func (s *ClusterService) GetClusterAPIEndpoint(ctx context.Context, id uint) (string, error) {
	cluster, err := s.clusterBiz.GetCluster(ctx, id)
	if err != nil {
		return "", err
	}

	// 如果数据库中已存储 API Endpoint，直接返回
	if cluster.APIEndpoint != "" {
		return cluster.APIEndpoint, nil
	}

	// 否则从 KubeConfig 中解析
	kubeConfig, err := biz.DecryptKubeConfig(cluster.KubeConfig)
	if err != nil {
		return "", err
	}

	// 从 KubeConfig 中提取 server 地址
	lines := strings.Split(kubeConfig, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "server:") {
			server := strings.TrimPrefix(line, "server:")
			server = strings.TrimSpace(server)
			// 去除引号
			server = strings.Trim(server, "\"")
			server = strings.Trim(server, "'")
			return server, nil
		}
	}

	return "", nil
}

// GetClusterConfig 获取集群的 KubeConfig（解密后的）
func (s *ClusterService) GetClusterConfig(ctx context.Context, id uint) (string, error) {
	cluster, err := s.clusterBiz.GetCluster(ctx, id)
	if err != nil {
		return "", err
	}

	// 调用 biz 层的解密方法
	kubeConfig, err := biz.DecryptKubeConfig(cluster.KubeConfig)
	if err != nil {
		return "", err
	}
	return kubeConfig, nil
}

// GenerateKubeConfigRequest 生成 KubeConfig 请求
type GenerateKubeConfigRequest struct {
	ClusterID uint   `json:"clusterId" binding:"required"`
	Username  string `json:"username" binding:"required"`
}

// GenerateUserKubeConfig 为指定用户生成 KubeConfig
// CanIssueUserKubeConfig checks a current grant before a user obtains their own
// credential. A first-time member has no credential record to check yet.
func (s *ClusterService) CanIssueUserKubeConfig(ctx context.Context, clusterID, userID uint) error {
	admin, err := s.isPlatformAdmin(ctx, userID)
	if err != nil {
		return err
	}
	var approved int64
	query := s.db.WithContext(ctx).Table("k8s_clusters").
		Where("id = ? AND is_deleted = 0", clusterID)
	if !admin {
		query = query.Where("EXISTS (SELECT 1 FROM k8s_user_role_bindings b WHERE b.cluster_id = k8s_clusters.id AND b.user_id = ?)", userID)
	}
	if err := query.Count(&approved).Error; err != nil {
		return err
	}
	if approved != 1 {
		return ErrClusterAccessDenied
	}
	return nil
}

func (s *ClusterService) GenerateUserKubeConfig(ctx context.Context, clusterID uint, username string, userID uint) (string, string, error) {
	var existing model.UserKubeConfig
	lookupErr := s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ?", clusterID, userID).Order("created_at DESC").First(&existing).Error
	if lookupErr != nil && lookupErr != gorm.ErrRecordNotFound {
		return "", "", fmt.Errorf("读取现有凭据失败: %w", lookupErr)
	}
	if lookupErr == nil && (!existing.IsActive || existing.RevokedAt != nil || existing.ServiceAccount == "") {
		return "", "", fmt.Errorf("集群访问凭据已停用或吊销，不能通过重新申请自动恢复")
	}
	if err := s.CanIssueUserKubeConfig(ctx, clusterID, userID); err != nil {
		return "", "", err
	}
	cluster, err := s.clusterBiz.GetCluster(ctx, clusterID)
	if err != nil {
		return "", "", err
	}
	clientset, err := s.clusterBiz.GetClusterClientset(ctx, clusterID)
	if err != nil {
		return "", "", err
	}
	if lookupErr == nil {
		content, err := s.generateKubeConfigForServiceAccount(ctx, clientset, cluster, existing.Namespace, existing.ServiceAccount)
		return content, existing.ServiceAccount, err
	}
	content, serviceAccount, err := s.createKubeConfigForUser(ctx, clientset, cluster, username)
	if err != nil {
		return "", "", err
	}
	record := &model.UserKubeConfig{ClusterID: uint64(clusterID), UserID: uint64(userID), ServiceAccount: serviceAccount, Namespace: OpsHubAuthNamespace, IsActive: true, CreatedBy: uint64(userID)}
	// Never use Assign: a concurrent revocation or member-created identity must
	// not be overwritten by the legacy credential request flow.
	err = s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ?", clusterID, userID).FirstOrCreate(record).Error
	if err != nil {
		return "", "", fmt.Errorf("保存凭据记录失败: %w", err)
	}
	if !record.IsActive || record.RevokedAt != nil || record.ServiceAccount != serviceAccount || record.Namespace != OpsHubAuthNamespace {
		return "", "", fmt.Errorf("用户凭据在申请期间发生变化，请重新加载；未覆盖原身份")
	}
	return content, serviceAccount, nil
}

// GetUserExistingKubeConfig 获取用户现有的KubeConfig（如果存在）
func (s *ClusterService) GetUserExistingKubeConfig(ctx context.Context, clusterID uint, username string, userID uint) (string, string, error) {
	// 从数据库查询用户在该集群的激活凭据
	var config model.UserKubeConfig
	err := s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ? AND is_active = 1 AND revoked_at IS NULL", clusterID, userID).
		Order("created_at DESC").
		First(&config).Error

	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return "", "", fmt.Errorf("用户尚未申请凭据")
		}
		return "", "", fmt.Errorf("查询凭据失败: %w", err)
	}

	// 获取集群信息
	if err := s.CanIssueUserKubeConfig(ctx, clusterID, userID); err != nil {
		return "", "", err
	}
	cluster, err := s.clusterBiz.GetCluster(ctx, clusterID)
	if err != nil {
		return "", "", err
	}

	// 获取集群的 clientset
	clientset, err := s.clusterBiz.GetClusterClientset(ctx, clusterID)
	if err != nil {
		return "", "", err
	}

	// 为现有的ServiceAccount生成kubeconfig
	kubeConfig, err := s.generateKubeConfigForServiceAccount(ctx, clientset, cluster, config.Namespace, config.ServiceAccount)
	if err != nil {
		return "", "", fmt.Errorf("生成KubeConfig失败: %w", err)
	}

	return kubeConfig, config.ServiceAccount, nil
}

// GenerateKubeConfigForServiceAccount resolves only a recorded active identity.
// An arbitrary same-named SA in another namespace must never be substituted.
func (s *ClusterService) GenerateKubeConfigForServiceAccount(ctx context.Context, clientset *kubernetes.Clientset, cluster *models.Cluster, saName string) (string, error) {
	namespaces := []string{}
	if err := s.db.WithContext(ctx).Model(&model.UserKubeConfig{}).
		Where("cluster_id = ? AND service_account = ? AND is_active = 1 AND revoked_at IS NULL", cluster.ID, saName).
		Distinct("namespace").Pluck("namespace", &namespaces).Error; err != nil {
		return "", err
	}
	if len(namespaces) != 1 {
		return "", fmt.Errorf("ServiceAccount 的有效凭据作用域不存在或不唯一")
	}
	registered, err := s.clusterBiz.GetCluster(ctx, cluster.ID)
	if err != nil {
		return "", err
	}
	return s.generateKubeConfigForServiceAccount(ctx, clientset, registered, namespaces[0], saName)
}

func (s *ClusterService) GenerateKubeConfigForSA(ctx context.Context, clientset *kubernetes.Clientset, cluster *models.Cluster, saName string) (string, error) {
	return s.GenerateKubeConfigForServiceAccount(ctx, clientset, cluster, saName)
}

func credentialServiceAccountNamespace(namespace string) (string, error) {
	// Empty namespace is the original credential model's default namespace,
	// not permission to search for the same name in another namespace.
	if namespace == "" {
		namespace = "default"
	}
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return "", fmt.Errorf("凭据命名空间无效")
	}
	return namespace, nil
}

const externalUserKubeConfigTokenSeconds int64 = 86400

func (s *ClusterService) generateKubeConfigForServiceAccount(ctx context.Context, clientset kubernetes.Interface, cluster *models.Cluster, namespace, saName string) (string, error) {
	return s.issueServiceAccountKubeConfig(ctx, clientset, cluster, namespace, saName, externalUserKubeConfigTokenSeconds, true)
}

const internalServiceAccountTokenSeconds int64 = 3600

func (s *ClusterService) issueServiceAccountKubeConfig(ctx context.Context, clientset kubernetes.Interface, cluster *models.Cluster, namespace, saName string, expiration int64, allowLegacy bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	namespace, err := credentialServiceAccountNamespace(namespace)
	if err != nil {
		return "", err
	}
	if len(validation.IsDNS1123Subdomain(saName)) != 0 {
		return "", fmt.Errorf("凭据 ServiceAccount 名称无效")
	}
	account, err := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, saName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("读取凭据绑定的 ServiceAccount 失败: %w", err)
	}
	token, err := clientset.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, saName, &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &expiration},
	}, metav1.CreateOptions{})
	if err == nil {
		if token == nil || token.Status.Token == "" {
			return "", fmt.Errorf("TokenRequest 未返回有效凭据")
		}
		return s.generateKubeConfigContent(ctx, clientset, cluster, saName, token.Status.Token)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	// Legacy Secret tokens are supported only when TokenRequest itself is not
	// supported. Forbidden or failed requests must not trigger a credential fallback.
	if !allowLegacy || (!k8serrors.IsNotFound(err) && !k8serrors.IsMethodNotSupported(err)) {
		return "", fmt.Errorf("为指定 ServiceAccount 生成 Token 失败: %w", err)
	}
	if account.UID == "" {
		return "", fmt.Errorf("ServiceAccount 身份无效")
	}
	secrets, err := clientset.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("查询旧版 ServiceAccount Token 失败: %w", err)
	}
	for _, secret := range secrets.Items {
		if secret.Type != v1.SecretTypeServiceAccountToken || secret.Annotations[v1.ServiceAccountNameKey] != saName || secret.Annotations[v1.ServiceAccountUIDKey] != string(account.UID) || len(secret.Data[v1.ServiceAccountTokenKey]) == 0 {
			continue
		}
		return s.generateKubeConfigContent(ctx, clientset, cluster, saName, string(secret.Data[v1.ServiceAccountTokenKey]))
	}
	return "", fmt.Errorf("未找到与指定 ServiceAccount UID 匹配的旧版 Token")
}

// RevokeUserKubeConfig 吊销用户的 KubeConfig 凭据
func (s *ClusterService) RevokeUserKubeConfig(ctx context.Context, clusterID uint, serviceAccount string) error {
	records := []model.UserKubeConfig{}
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND service_account = ? AND is_active = 1 AND revoked_at IS NULL", clusterID, serviceAccount).Find(&records).Error; err != nil {
		return err
	}
	if len(records) != 1 {
		return fmt.Errorf("凭据不存在或身份记录不唯一，拒绝猜测 ServiceAccount 作用域")
	}
	return s.revokeExactUserCredential(ctx, &records[0])
}

func deleteCredentialServiceAccount(ctx context.Context, client kubernetes.Interface, namespace, name string) error {
	namespace, err := credentialServiceAccountNamespace(namespace)
	if err != nil {
		return err
	}
	account, err := client.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if account.UID == "" {
		return fmt.Errorf("ServiceAccount 身份无效，拒绝删除")
	}
	uid := account.UID
	err = client.CoreV1().ServiceAccounts(namespace).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
	if k8serrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *ClusterService) revokeExactUserCredential(ctx context.Context, record *model.UserKubeConfig) error {
	client, err := s.clusterBiz.GetClusterClientset(ctx, uint(record.ClusterID))
	if err != nil {
		return err
	}
	if err := deleteCredentialServiceAccount(ctx, client, record.Namespace, record.ServiceAccount); err != nil {
		return fmt.Errorf("撤销指定 ServiceAccount 失败: %w", err)
	}
	result := s.db.WithContext(ctx).Model(&model.UserKubeConfig{}).Where("id = ? AND cluster_id = ? AND user_id = ? AND service_account = ?", record.ID, record.ClusterID, record.UserID, record.ServiceAccount).
		Updates(map[string]interface{}{"is_active": false, "revoked_at": time.Now()})
	if result.Error != nil {
		return fmt.Errorf("ServiceAccount 已撤销，凭据状态保存失败，请重试: %w", result.Error)
	}
	s.clearClientsetCache(uint(record.ClusterID))
	return nil
}

// createKubeConfigForUser 创建用户专用的 KubeConfig
func (s *ClusterService) createKubeConfigForUser(ctx context.Context, clientset *kubernetes.Clientset, cluster *models.Cluster, username string) (string, string, error) {

	// 确保 OpsHub 认证命名空间存在
	if err := s.ensureOpsHubAuthNamespace(ctx, clientset); err != nil {
		return "", "", fmt.Errorf("确保命名空间存在失败: %w", err)
	}

	// ServiceAccount名称直接使用 opshub-{username}
	saName := fmt.Sprintf("opshub-%s", username)

	if err := ensureMemberServiceAccount(ctx, clientset, saName, OpsHubAuthNamespace, false); err != nil {
		return "", "", err
	}

	kubeConfig, err := s.generateKubeConfigForServiceAccount(ctx, clientset, cluster, OpsHubAuthNamespace, saName)
	if err != nil {
		return "", "", err
	}
	return kubeConfig, saName, nil
}

// generateKubeConfigContent copies cluster transport settings, never the
// registered administrator's auth-info, into a new single-user kubeconfig.
func (s *ClusterService) generateKubeConfigContent(ctx context.Context, clientset kubernetes.Interface, cluster *models.Cluster, username, token string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	target := &clientcmdapi.Cluster{Server: cluster.APIEndpoint}
	if cluster.KubeConfig != "" {
		source := cluster.KubeConfig
		if decrypted, err := biz.DecryptKubeConfig(source); err == nil {
			source = decrypted
		}
		registered, err := clientcmd.Load([]byte(source))
		if err != nil {
			return "", fmt.Errorf("集群注册的连接配置无效")
		}
		active := registered.Contexts[registered.CurrentContext]
		if active == nil || registered.Clusters[active.Cluster] == nil {
			return "", fmt.Errorf("集群注册的当前上下文无效")
		}
		target = registered.Clusters[active.Cluster].DeepCopy()
		if cluster.APIEndpoint != "" {
			target.Server = cluster.APIEndpoint
		}
	} else {
		// Legacy callers without registered transport data may use public CA
		// metadata. This does not enumerate Secret contents with an admin client.
		certificate, err := s.getClusterCACert(ctx, clientset)
		if err != nil {
			return "", err
		}
		target.CertificateAuthorityData = certificate
	}
	if target.Server == "" {
		return "", fmt.Errorf("无法确定集群 API Server 地址")
	}
	result := clientcmdapi.NewConfig()
	result.Clusters["opshub-cluster"] = target
	result.AuthInfos[username] = &clientcmdapi.AuthInfo{Token: token}
	result.Contexts["opshub-context"] = &clientcmdapi.Context{Cluster: "opshub-cluster", AuthInfo: username}
	result.CurrentContext = "opshub-context"
	if err := clientcmdapi.FlattenConfig(result); err != nil {
		return "", fmt.Errorf("读取集群 CA 证书失败")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	content, err := clientcmd.Write(*result)
	if err != nil {
		return "", fmt.Errorf("生成用户连接配置失败")
	}
	return string(content), nil
}

// extractCAFromKubeconfig 从 kubeconfig 内容中提取 CA 证书
func extractCAFromKubeconfig(kubeconfig string) string {
	lines := strings.Split(kubeconfig, "\n")

	for i, line := range lines {
		trimmedLine := strings.TrimSpace(line)

		// 查找 certificate-authority-data 字段
		if strings.HasPrefix(trimmedLine, "certificate-authority-data:") {
			// 尝试获取同一行的值
			parts := strings.SplitN(trimmedLine, ":", 2)
			if len(parts) == 2 {
				data := strings.TrimSpace(parts[1])
				// 如果同一行有数据且不是其他字段
				if data != "" && !strings.HasPrefix(data, "server:") && !strings.HasPrefix(data, "client-") {
					return data
				}
			}

			// 尝试获取下一行的值（多行格式）
			if i+1 < len(lines) {
				nextLine := strings.TrimSpace(lines[i+1])
				// 下一行应该是纯数据，不包含冒号（不是新的字段）
				if nextLine != "" && !strings.Contains(nextLine, ":") {
					return nextLine
				}
			}
		}
	}

	// 如果都找不到，返回空字符串
	return ""
}

// getClusterCACert reads only the public cluster-info ConfigMap. Normal user
// clients obtain transport data directly from the registered kubeconfig.
func (s *ClusterService) getClusterCACert(ctx context.Context, clientset kubernetes.Interface) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cm, err := clientset.CoreV1().ConfigMaps("kube-public").Get(ctx, "cluster-info", metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("读取集群公开 CA 配置失败: %w", err)
	}
	config, err := clientcmd.Load([]byte(cm.Data["kubeconfig"]))
	if err != nil {
		return nil, fmt.Errorf("公开集群 CA 配置无效")
	}
	// cluster-info commonly has one cluster and no current-context.
	if len(config.Clusters) != 1 {
		return nil, fmt.Errorf("公开集群 CA 配置不唯一")
	}
	for _, cluster := range config.Clusters {
		if len(cluster.CertificateAuthorityData) > 0 {
			return append([]byte(nil), cluster.CertificateAuthorityData...), nil
		}
	}
	return nil, fmt.Errorf("公开集群配置缺少 CA 证书")
}

// RevokeCredentialFully 完全吊销用户凭据（删除 SA、RoleBinding 和数据库记录）
func (s *ClusterService) RevokeCredentialFully(ctx context.Context, clusterID uint, serviceAccount, username string) error {
	var user struct{ ID uint64 }
	if err := s.db.WithContext(ctx).Table("sys_user").Select("id").Where("username = ?", username).Take(&user).Error; err != nil {
		return fmt.Errorf("无法确定凭据所属用户: %w", err)
	}
	records := []model.UserKubeConfig{}
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ? AND service_account = ?", clusterID, user.ID, serviceAccount).Find(&records).Error; err != nil {
		return err
	}
	if len(records) != 1 {
		return fmt.Errorf("凭据所属用户或作用域不唯一，拒绝删除")
	}
	// Revoke the exact SA first, so rejected cleanup cannot leave usable tokens.
	if err := s.revokeExactUserCredential(ctx, &records[0]); err != nil {
		return err
	}
	return withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, changes *memberBindingChanges) error {
		var bindings []model.K8sUserRoleBinding
		if err := tx.Where("cluster_id = ? AND user_id = ?", clusterID, user.ID).Order("id").Find(&bindings).Error; err != nil {
			return fmt.Errorf("凭据已停用，读取待清理授权失败: %w", err)
		}
		namespace, err := credentialServiceAccountNamespace(records[0].Namespace)
		if err != nil {
			return fmt.Errorf("凭据已停用，但作用域无效，无法认定完全撤销: %w", err)
		}
		manager := NewRoleBindingService(tx)
		for i := range bindings {
			binding := &bindings[i]
			if binding.SubjectName == "" && namespace != OpsHubAuthNamespace {
				return fmt.Errorf("凭据已停用，但历史授权 %d 无法确认 ServiceAccount 所属命名空间，未清理；请管理员核对", binding.ID)
			}
			if binding.SubjectName != "" && (binding.SubjectName != serviceAccount || binding.SubjectNamespace != namespace) {
				return fmt.Errorf("凭据已停用，但授权 %d 的身份不一致，未清理该绑定；请管理员核对", binding.ID)
			}
			if err := manager.deleteRoleReference(ctx, binding, changes); err != nil {
				return fmt.Errorf("凭据已停用，但授权 %d 未能安全清理，不能认定完全撤销: %w", binding.ID, err)
			}
		}
		return nil
	})
}

// ensureOpsHubAuthNamespace 确保 OpsHub 认证命名空间存在
func (s *ClusterService) ensureOpsHubAuthNamespace(ctx context.Context, clientset *kubernetes.Clientset) error {
	nsClient := clientset.CoreV1().Namespaces()

	// 检查命名空间是否已存在
	_, err := nsClient.Get(ctx, OpsHubAuthNamespace, metav1.GetOptions{})
	if err == nil {
		// 已存在，直接返回
		return nil
	}

	if !k8serrors.IsNotFound(err) {
		return fmt.Errorf("检查命名空间失败: %w", err)
	}

	// 创建新的命名空间
	ns := &v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: OpsHubAuthNamespace,
			Labels: map[string]string{
				"name":                                 "opshub-auth",
				"opshub.ydcloud-dy.com/purpose":        "authentication",
				"opshub.ydcloud-dy.com/managed-by":     "opshub",
				"opshub.ydcloud-dy.com/namespace-type": "system",
			},
			Annotations: map[string]string{
				"description": "OpsHub user authentication namespace - managed by OpsHub, do not modify manually",
			},
		},
	}

	_, err = nsClient.Create(ctx, ns, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("创建命名空间失败: %w", err)
	}

	return nil
}

// GetRESTConfig 获取用户的 REST Config（用于 WebSocket shell 等）
func (s *ClusterService) GetRESTConfig(clusterID uint, userID uint) (*rest.Config, error) {
	return s.GetRESTConfigForUser(context.Background(), clusterID, userID)
}

// GetRESTConfigForUser returns a REST config with the same privilege selection as GetClientsetForUser.
func (s *ClusterService) GetRESTConfigForUser(ctx context.Context, clusterID uint, userID uint) (*rest.Config, error) {
	isPlatformAdmin, err := s.isPlatformAdmin(ctx, userID)
	if err != nil {
		return nil, err
	}
	if isPlatformAdmin {
		return s.clusterBiz.GetClusterRESTConfig(ctx, clusterID)
	}

	// Even a delegated cluster owner needs a current credential. A stale role
	// row must not revive a revoked principal through the registered kubeconfig.
	var config model.UserKubeConfig
	err = s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ? AND is_active = 1 AND revoked_at IS NULL", clusterID, userID).
		Order("created_at DESC").First(&config).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrClusterAccessDenied
		}
		return nil, fmt.Errorf("查询用户凭据失败: %w", err)
	}
	if strings.TrimSpace(config.ServiceAccount) == "" {
		return nil, ErrClusterAccessDenied
	}
	// Delegated administrators use their own SA too. A database role name must
	// not bypass Kubernetes RBAC or hide the identity from the cluster audit log.

	// 获取集群信息
	cluster, err := s.clusterBiz.GetCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	// 获取管理员 clientset 用于生成用户的 kubeconfig
	adminClientset, err := s.clusterBiz.GetClusterClientset(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	// 为用户的 ServiceAccount 生成 kubeconfig
	kubeConfigContent, err := s.issueServiceAccountKubeConfig(ctx, adminClientset, cluster, config.Namespace, config.ServiceAccount, internalServiceAccountTokenSeconds, false)
	if err != nil {
		return nil, fmt.Errorf("生成用户 kubeconfig 失败: %w", err)
	}

	// 从 kubeconfig 创建 REST config
	restConfig, err := biz.CreateRESTConfigFromKubeConfig(kubeConfigContent)
	if err != nil {
		return nil, fmt.Errorf("创建 REST config 失败: %w", err)
	}
	previousWrap := restConfig.WrapTransport
	restConfig.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		if previousWrap != nil {
			base = previousWrap(base)
		}
		return &userNamespaceTransport{
			base: base,
			check: func(requestCtx context.Context) error {
				return s.CheckUserResourceMembership(requestCtx, clusterID, userID)
			},
			namespaces: func(requestCtx context.Context) ([]string, error) {
				grants, err := s.userAccessGrants(requestCtx, clusterID, userID)
				if err != nil {
					return nil, err
				}
				return namespaceGrantCandidates(grants), nil
			},
		}
	}

	return restConfig, nil
}
