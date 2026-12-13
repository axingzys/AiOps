package model

import "time"

// ContainerFileAudit records file operations executed inside Pod containers.
type ContainerFileAudit struct {
	ID            uint64    `gorm:"primaryKey" json:"id"`
	ClusterID     uint64    `gorm:"not null;index;comment:集群ID" json:"clusterId"`
	Namespace     string    `gorm:"type:varchar(100);not null;index;comment:命名空间" json:"namespace"`
	PodName       string    `gorm:"type:varchar(160);not null;index;comment:Pod名称" json:"podName"`
	PodUID        string    `gorm:"type:varchar(100);index;comment:Pod UID" json:"podUid,omitempty"`
	ContainerName string    `gorm:"type:varchar(160);not null;index;comment:容器名称" json:"containerName"`
	Path          string    `gorm:"type:varchar(1024);comment:路径" json:"path,omitempty"`
	TargetPath    string    `gorm:"type:varchar(1024);comment:目标路径" json:"targetPath,omitempty"`
	Action        string    `gorm:"type:varchar(60);not null;index;comment:操作" json:"action"`
	Result        string    `gorm:"type:varchar(40);not null;index;comment:结果" json:"result"`
	ErrorCode     string    `gorm:"type:varchar(80);index;comment:错误码" json:"errorCode,omitempty"`
	Message       string    `gorm:"type:varchar(1000);comment:消息" json:"message,omitempty"`
	Bytes         int64     `gorm:"comment:字节数" json:"bytes"`
	OperatorID    uint64    `gorm:"not null;index;comment:操作人ID" json:"operatorId"`
	OperatorName  string    `gorm:"type:varchar(100);comment:操作人" json:"operatorName,omitempty"`
	ClientIP      string    `gorm:"type:varchar(64);comment:客户端IP" json:"clientIp,omitempty"`
	CreatedAt     time.Time `gorm:"type:datetime(3);not null;index" json:"createdAt"`
}

func (ContainerFileAudit) TableName() string {
	return "k8s_container_file_audits"
}
