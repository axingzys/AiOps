package model

import "time"

// VolumeBrowserSession stores helper Pod sessions so operators can review and restore sessions after the Pod disappears.
type VolumeBrowserSession struct {
	ID            uint64     `gorm:"primaryKey" json:"id"`
	SessionID     string     `gorm:"type:varchar(64);not null;uniqueIndex;comment:会话ID" json:"sessionId"`
	ClusterID     uint64     `gorm:"not null;index;comment:集群ID" json:"clusterId"`
	Namespace     string     `gorm:"type:varchar(100);not null;index;comment:命名空间" json:"namespace"`
	PVCName       string     `gorm:"type:varchar(160);not null;index;comment:PVC名称" json:"pvcName"`
	PVName        string     `gorm:"type:varchar(160);comment:PV名称" json:"pvName,omitempty"`
	Mode          string     `gorm:"type:varchar(40);not null;index;comment:浏览模式" json:"mode"`
	HelperPodName string     `gorm:"type:varchar(160);not null;index;comment:helper Pod名称" json:"podName"`
	Status        string     `gorm:"type:varchar(40);not null;index;comment:会话状态" json:"status"`
	Phase         string     `gorm:"type:varchar(40);comment:helper Pod Phase" json:"phase,omitempty"`
	CreatedBy     uint64     `gorm:"not null;index;comment:创建人ID" json:"createdBy"`
	CreatedByName string     `gorm:"type:varchar(100);comment:创建人" json:"createdByName,omitempty"`
	ClientIP      string     `gorm:"type:varchar(64);comment:客户端IP" json:"clientIp,omitempty"`
	LastAccessAt  *time.Time `gorm:"index;comment:最近访问时间" json:"lastAccessAt,omitempty"`
	ExpiresAt     *time.Time `gorm:"index;comment:过期时间" json:"expiresAt,omitempty"`
	ClosedAt      *time.Time `gorm:"index;comment:关闭时间" json:"closedAt,omitempty"`
	CloseReason   string     `gorm:"type:varchar(120);comment:关闭原因" json:"closeReason,omitempty"`
	CreatedAt     time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt     time.Time  `gorm:"type:datetime(3);not null" json:"updatedAt"`
	DeletedAt     *time.Time `gorm:"type:datetime(3);index" json:"deletedAt,omitempty"`
}

func (VolumeBrowserSession) TableName() string {
	return "k8s_volume_browser_sessions"
}

// VolumeBrowserAudit records file and session operations for review.
type VolumeBrowserAudit struct {
	ID           uint64    `gorm:"primaryKey" json:"id"`
	ClusterID    uint64    `gorm:"not null;index;comment:集群ID" json:"clusterId"`
	SessionID    string    `gorm:"type:varchar(64);index;comment:会话ID" json:"sessionId,omitempty"`
	Namespace    string    `gorm:"type:varchar(100);index;comment:命名空间" json:"namespace,omitempty"`
	PVCName      string    `gorm:"type:varchar(160);index;comment:PVC名称" json:"pvcName,omitempty"`
	Path         string    `gorm:"type:varchar(1024);comment:路径" json:"path,omitempty"`
	TargetPath   string    `gorm:"type:varchar(1024);comment:目标路径" json:"targetPath,omitempty"`
	Action       string    `gorm:"type:varchar(60);not null;index;comment:操作" json:"action"`
	Mode         string    `gorm:"type:varchar(40);comment:会话模式" json:"mode,omitempty"`
	Result       string    `gorm:"type:varchar(40);not null;index;comment:结果" json:"result"`
	Message      string    `gorm:"type:varchar(1000);comment:消息" json:"message,omitempty"`
	Bytes        int64     `gorm:"comment:字节数" json:"bytes"`
	OperatorID   uint64    `gorm:"not null;index;comment:操作人ID" json:"operatorId"`
	OperatorName string    `gorm:"type:varchar(100);comment:操作人" json:"operatorName,omitempty"`
	ClientIP     string    `gorm:"type:varchar(64);comment:客户端IP" json:"clientIp,omitempty"`
	CreatedAt    time.Time `gorm:"type:datetime(3);not null;index" json:"createdAt"`
}

func (VolumeBrowserAudit) TableName() string {
	return "k8s_volume_browser_audits"
}

// VolumeBrowserUpload tracks chunked uploads so interrupted transfers can continue from the last stored offset.
type VolumeBrowserUpload struct {
	ID            uint64     `gorm:"primaryKey" json:"id"`
	UploadID      string     `gorm:"type:varchar(64);not null;uniqueIndex;comment:上传ID" json:"uploadId"`
	SessionID     string     `gorm:"type:varchar(64);not null;index;comment:会话ID" json:"sessionId"`
	ClusterID     uint64     `gorm:"not null;index;comment:集群ID" json:"clusterId"`
	Namespace     string     `gorm:"type:varchar(100);not null;index;comment:命名空间" json:"namespace"`
	PVCName       string     `gorm:"type:varchar(160);not null;index;comment:PVC名称" json:"pvcName"`
	Path          string     `gorm:"type:varchar(1024);not null;comment:目标路径" json:"path"`
	FileName      string     `gorm:"type:varchar(255);comment:文件名" json:"fileName,omitempty"`
	Size          int64      `gorm:"comment:文件大小" json:"size"`
	UploadedBytes int64      `gorm:"comment:已上传字节" json:"uploadedBytes"`
	Overwrite     bool       `gorm:"not null;default:false;comment:是否覆盖" json:"overwrite"`
	Status        string     `gorm:"type:varchar(40);not null;index;comment:状态" json:"status"`
	OperatorID    uint64     `gorm:"not null;index;comment:操作人ID" json:"operatorId"`
	OperatorName  string     `gorm:"type:varchar(100);comment:操作人" json:"operatorName,omitempty"`
	ClientIP      string     `gorm:"type:varchar(64);comment:客户端IP" json:"clientIp,omitempty"`
	CreatedAt     time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt     time.Time  `gorm:"type:datetime(3);not null" json:"updatedAt"`
	CompletedAt   *time.Time `gorm:"comment:完成时间" json:"completedAt,omitempty"`
	DeletedAt     *time.Time `gorm:"type:datetime(3);index" json:"deletedAt,omitempty"`
}

func (VolumeBrowserUpload) TableName() string {
	return "k8s_volume_browser_uploads"
}
