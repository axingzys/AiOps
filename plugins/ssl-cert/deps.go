package sslcert

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	k8sbiz "github.com/ydcloud-dy/opshub/plugins/kubernetes/biz"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/deployer"
)

// HostGetter 主机信息获取器
type HostGetter struct {
	db *gorm.DB
}

// NewHostGetter 创建主机信息获取器
func NewHostGetter(db *gorm.DB) *HostGetter {
	return &HostGetter{db: db}
}

// Host 主机模型(简化版,与asset.Host对应)
type Host struct {
	ID           uint   `gorm:"primarykey"`
	Name         string `gorm:"type:varchar(100)"`
	IP           string `gorm:"column:ip;type:varchar(50)"`
	Port         int    `gorm:"type:int;default:22"`
	SSHUser      string `gorm:"column:ssh_user;type:varchar(50)"`
	CredentialID uint   `gorm:"column:credential_id"`
}

// TableName 表名
func (Host) TableName() string {
	return "hosts"
}

// GetHost 获取主机信息
func (g *HostGetter) GetHost(ctx context.Context, hostID uint) (*deployer.HostInfo, error) {
	var host Host
	if err := g.db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", hostID).First(&host).Error; err != nil {
		return nil, fmt.Errorf("host not found: %w", err)
	}

	info := &deployer.HostInfo{
		ID:       host.ID,
		Host:     host.IP,
		Port:     host.Port,
		Username: host.SSHUser,
	}

	// 获取凭证信息
	if host.CredentialID > 0 {
		cred, err := assetdata.NewCredentialRepo(g.db).GetByIDDecrypted(ctx, host.CredentialID)
		if err != nil {
			return nil, fmt.Errorf("resolve credential failed: %w", err)
		}
		if cred.Type == "password" {
			info.Password = cred.Password
		} else if cred.Type == "key" || cred.Type == "private_key" {
			info.PrivateKey = []byte(cred.PrivateKey)
			info.Passphrase = cred.Passphrase
		}
		// 如果凭证中有用户名，优先使用凭证的用户名
		if cred.Username != "" {
			info.Username = cred.Username
		}
	}

	return info, nil
}

// ClusterGetter K8s集群信息获取器
type ClusterGetter struct {
	db *gorm.DB
}

// NewClusterGetter 创建K8s集群信息获取器
func NewClusterGetter(db *gorm.DB) *ClusterGetter {
	return &ClusterGetter{db: db}
}

// Cluster K8s集群模型(简化版)
type Cluster struct {
	ID         uint   `gorm:"primarykey"`
	Name       string `gorm:"type:varchar(100)"`
	KubeConfig string `gorm:"type:text"`
}

// TableName 表名
func (Cluster) TableName() string {
	return "k8s_clusters"
}

// decryptKubeConfig 解密 kubeconfig
func decryptKubeConfig(cipherText string) (string, error) {
	return k8sbiz.DecryptKubeConfig(cipherText)
}

// GetClusterClient 获取K8s客户端
func (g *ClusterGetter) GetClusterClient(ctx context.Context, clusterID uint) (deployer.K8sClient, error) {
	if actor := deployer.DeploymentActor(ctx); actor != 0 {
		client, err := k8sservice.NewClusterService(g.db).GetClientsetForUser(ctx, clusterID, actor)
		if err != nil {
			return nil, err
		}
		return &K8sClientWrapper{clientset: client}, nil
	}
	var cluster Cluster
	if err := g.db.WithContext(ctx).Where("id = ? AND is_deleted = 0", clusterID).First(&cluster).Error; err != nil {
		return nil, fmt.Errorf("cluster not found: %w", err)
	}

	// 解密 kubeconfig
	kubeConfig, err := decryptKubeConfig(cluster.KubeConfig)
	if err != nil {
		// 如果解密失败，尝试直接使用（可能未加密）
		kubeConfig = cluster.KubeConfig
	}

	config, err := clientcmd.RESTConfigFromKubeConfig([]byte(kubeConfig))
	if err != nil {
		return nil, fmt.Errorf("parse kubeconfig failed: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create kubernetes client failed: %w", err)
	}

	return &K8sClientWrapper{clientset: clientset}, nil
}

// K8sClientWrapper K8s客户端包装器
type K8sClientWrapper struct {
	clientset *kubernetes.Clientset
}

func mergeExistingSecretFields(existing *corev1.Secret, data map[string][]byte, labels map[string]string) {
	if existing == nil {
		return
	}
	if existing.Data == nil && len(data) > 0 {
		existing.Data = make(map[string][]byte, len(data))
	}
	for k, v := range data {
		existing.Data[k] = v
	}
	if existing.Labels == nil && len(labels) > 0 {
		existing.Labels = make(map[string]string, len(labels))
	}
	for k, v := range labels {
		existing.Labels[k] = v
	}
}

// CreateOrUpdateSecret 创建或更新Secret
func (c *K8sClientWrapper) CreateOrUpdateSecret(ctx context.Context, namespace, name string, data map[string][]byte, labels map[string]string) error {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    labels,
		},
		Type: corev1.SecretTypeTLS,
		Data: data,
	}

	// 尝试获取已存在的Secret
	existing, err := c.clientset.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		// Secret存在，仅增量更新证书相关键和标签，保留其余已有数据项和标签
		mergeExistingSecretFields(existing, data, labels)
		_, err = c.clientset.CoreV1().Secrets(namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return err
	}

	if !apierrors.IsNotFound(err) {
		return err
	}

	// Secret不存在,创建
	_, err = c.clientset.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{})
	return err
}

// GetSecret 获取Secret
func (c *K8sClientWrapper) GetSecret(ctx context.Context, namespace, name string) (map[string][]byte, error) {
	secret, err := c.clientset.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return secret.Data, nil
}

// DeleteSecret 删除Secret
func (c *K8sClientWrapper) DeleteSecret(ctx context.Context, namespace, name string) error {
	return c.clientset.CoreV1().Secrets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// RolloutDeployment 滚动更新Deployment
func (c *K8sClientWrapper) RolloutDeployment(ctx context.Context, namespace, name string) error {
	// 通过更新annotation触发滚动更新
	deployment, err := c.clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	if deployment.Spec.Template.Annotations == nil {
		deployment.Spec.Template.Annotations = make(map[string]string)
	}
	deployment.Spec.Template.Annotations["ssl-cert.opshub.io/restartedAt"] = time.Now().Format(time.RFC3339)

	_, err = c.clientset.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{})
	return err
}
