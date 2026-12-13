package aiops

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

const (
	ToolFindAssetsAndAlerts    = "find_assets_and_alerts"
	ToolGetHostTelemetry       = "get_host_telemetry_and_snapshot"
	ToolRunHostReadonlySSH     = "run_host_readonly_ssh"
	ToolInspectK8sPodsAndLogs  = "inspect_k8s_pods_and_logs"
	ToolInspectAPMAndTraces    = "inspect_apm_topology_and_traces"
	ToolInspectDatabaseLive    = "inspect_database_live_state"
	ToolGetRecentChangesAudits = "get_recent_changes_and_audits"
)

type LLMToolDefinition struct {
	Type     string              `json:"type"`
	Function LLMToolFunctionSpec `json:"function"`
}

type LLMToolFunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type LLMToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type ChatToolMeta struct {
	ToolCallID     string `json:"toolCallId"`
	ToolName       string `json:"toolName"`
	ToolLabel      string `json:"toolLabel"`
	TargetLabel    string `json:"targetLabel,omitempty"`
	HostID         uint   `json:"hostId,omitempty"`
	HostName       string `json:"hostName,omitempty"`
	HostIP         string `json:"hostIp,omitempty"`
	ViaSiteGateway string `json:"viaSiteGateway,omitempty"`
	Command        string `json:"command,omitempty"`
	Purpose        string `json:"purpose,omitempty"`
	ApprovalStatus string `json:"approvalStatus"` // auto | pending | approved | skipped | blocked | error
	ExitCode       int    `json:"exitCode"`
	DurationMs     int64  `json:"durationMs"`
	Summary        string `json:"summary,omitempty"`
	OutputPreview  string `json:"outputPreview,omitempty"`
}

func ToolDisplayLabel(name string) string {
	switch name {
	case ToolFindAssetsAndAlerts:
		return "检索平台资产与活跃告警"
	case ToolGetHostTelemetry:
		return "读取主机实时指标与进程/端口快照"
	case ToolRunHostReadonlySSH:
		return "上主机执行只读 SSH 排查命令"
	case ToolInspectK8sPodsAndLogs:
		return "穿透核查 K8s 资源与容器日志"
	case ToolInspectAPMAndTraces:
		return "查询 APM 调用拓扑、慢/错链路与外部依赖爆炸半径"
	case ToolInspectDatabaseLive:
		return "读取数据库实时会话、慢 SQL 与锁等待"
	case ToolGetRecentChangesAudits:
		return "检索近期风险操作与任务变更审计"
	default:
		return name
	}
}

func BuildInvestigationToolSpecs() []LLMToolDefinition {
	return []LLMToolDefinition{
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolFindAssetsAndAlerts,
				Description: "按关键词（主机名/IP/系统类型/分组/站点网关）检索平台已纳管的主机、跨网段站点网关、数据库实例、K8s集群以及当前所有活跃未恢复告警。当用户提到某台 IP/主机名或询问当前有哪些异常主机/告警时优先调用。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"keyword": map[string]any{
							"type":        "string",
							"description": "可选过滤关键词（如主机 IP 10.101.167.152、主机名、站点名 zhxf 等），为空则返回全局概览与异常项",
						},
						"onlyAbnormal": map[string]any{
							"type":        "boolean",
							"description": "是否仅过滤离线或有活跃告警的异常资产",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolGetHostTelemetry,
				Description: "读取指定主机（Linux 或 Windows 均支持）的 Prometheus 时序指标（CPU/内存/负载/磁盘IO/网卡丢包均值与峰值）、最新 Agent 采集快照（Top CPU/内存/IO 进程、监听端口、磁盘分区使用率）以及告警触发时的第一现场快照。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{
							"type":        "integer",
							"description": "目标主机 ID（若已知）",
						},
						"hostIp": map[string]any{
							"type":        "string",
							"description": "目标主机 IP（不知道 hostId 时可直接传 IP）",
						},
						"windowMinutes": map[string]any{
							"type":        "integer",
							"description": "查询时序回溯分钟数（默认 60，范围 15~720）",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolRunHostReadonlySSH,
				Description: "直接连接目标 Linux 主机（自动支持中心直连与跨网段站点网关反向隧道）执行单条非交互式只读 Linux 诊断命令（如 du -xh --max-depth=1 /var、ls -lhS /var/log、tail -n 80 /var/log/messages、ss -antp、lsof -i :8080、ps -ef、systemctl status xxx、journalctl -u xxx -n 60 --no-pager、docker ps -a 等）。严禁包含重定向、多命令连接符、阻塞参数(-f)或读取密钥/shadow等敏感路径。",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"command", "purpose"},
					"properties": map[string]any{
						"hostId": map[string]any{
							"type":        "integer",
							"description": "目标 Linux 主机 ID",
						},
						"hostIp": map[string]any{
							"type":        "string",
							"description": "目标 Linux 主机 IP（未传 hostId 时用于定位主机）",
						},
						"command": map[string]any{
							"type":        "string",
							"description": "单行只读 Linux 排查命令（最多 1 级只读管道如 | head -n 30 或 | grep -i error）",
						},
						"purpose": map[string]any{
							"type":        "string",
							"description": "简明中文说明执行该命令的排查目的（展示给运维人员审核）",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolInspectK8sPodsAndLogs,
				Description: "查询 Kubernetes 集群列表、扫描异常/重启过的 Pod 列表，或深潜查看指定 Pod / Deployment / StatefulSet / DaemonSet / Node 的状态、Events 及容器当前或崩溃前(--previous)日志。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"clusterId": map[string]any{
							"type":        "integer",
							"description": "集群 ID（传 0 或不传则先列出已授权的 K8s 集群）",
						},
						"namespace": map[string]any{
							"type":        "string",
							"description": "命名空间（为空且 resourceKind 为 AbnormalPods 时扫描全部已授权命名空间）",
						},
						"resourceKind": map[string]any{
							"type":        "string",
							"description": "AbnormalPods | Pod | Deployment | StatefulSet | DaemonSet | Node",
						},
						"resourceName": map[string]any{
							"type":        "string",
							"description": "资源名称（如 Pod 名或 Deployment 名）",
						},
						"containerName": map[string]any{
							"type":        "string",
							"description": "可选指定容器名称",
						},
						"previousLogs": map[string]any{
							"type":        "boolean",
							"description": "是否优先读取容器上一次崩溃退出前(--previous)的日志",
						},
						"logKeyword": map[string]any{
							"type":        "string",
							"description": "可选日志过滤关键词（不区分大小写）",
						},
						"tailLines": map[string]any{
							"type":        "integer",
							"description": "读取末尾日志行数（默认 100，最大 200）",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolInspectAPMAndTraces,
				Description: "查询 Kubernetes 集群的 APM 应用性能指标（微服务/接口/单实例 RPM、错误率、P95、Apdex）、服务调用拓扑与外部中间件虚拟节点爆炸半径（自动映射关联主机 hostId 与数据库 databaseId）、按耗时/错误条件抽样慢/错 Trace，或对指定 32 位 traceId 执行关键路径独占耗时(Self-Time)瓶颈 Span 解包与同 TraceID 容器日志关联。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"clusterId": map[string]any{
							"type":        "integer",
							"description": "K8s 集群 ID（传 0 或不传则先列出已授权的 K8s 集群）",
						},
						"namespace": map[string]any{
							"type":        "string",
							"description": "业务命名空间（为空时自动探测已接入 APM 的活跃命名空间）",
						},
						"action": map[string]any{
							"type":        "string",
							"description": "service_overview（服务/端点/实例黄金指标排行）| topology_and_blast_radius（上下游拓扑、外部中间件虚拟节点与关联资产映射）| search_traces（抽样慢/错调用链）| trace_critical_path（按 traceId 解包关键路径瓶颈 Span）",
						},
						"serviceName": map[string]any{
							"type":        "string",
							"description": "可选目标微服务名称",
						},
						"callerService": map[string]any{
							"type":        "string",
							"description": "可选上游调用方微服务名（用于过滤特定调用边）",
						},
						"externalPeer": map[string]any{
							"type":        "string",
							"description": "可选外部中间件虚拟节点标识或关键词（如 postgresql@192.168.169.204:54321、redis、192.168.169.204）",
						},
						"traceId": map[string]any{
							"type":        "string",
							"description": "32 位十六进制 Trace ID（action=trace_critical_path 时必填）",
						},
						"spanId": map[string]any{
							"type":        "string",
							"description": "可选聚焦 Span ID（瀑布图中用户选中的片段）",
						},
						"minDurationMs": map[string]any{
							"type":        "number",
							"description": "search_traces 时的最小总耗时毫秒数（例如 1000）",
						},
						"errorOnly": map[string]any{
							"type":        "boolean",
							"description": "search_traces 时是否仅检索包含报错的异常调用链",
						},
						"windowMinutes": map[string]any{
							"type":        "integer",
							"description": "查询回溯分钟数（默认 60，范围 5~1440）",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolInspectDatabaseLive,
				Description: "查询平台已纳管的数据库实例（MySQL / PostgreSQL / MariaDB / Redis）实时引擎指标、当前锁等待会话、结构保留的参数化慢 SQL 以及数据库所在宿主机的磁盘 IO 水位。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"databaseId": map[string]any{
							"type":        "integer",
							"description": "数据库实例 ID（传 0 或不传则列出可诊断的数据库实例清单）",
						},
						"keyword": map[string]any{
							"type":        "string",
							"description": "按实例名或 IP:Port 搜索数据库实例",
						},
					},
				},
			},
		},
		{
			Type: "function",
			Function: LLMToolFunctionSpec{
				Name:        ToolGetRecentChangesAudits,
				Description: "检索目标主机近期的人为变更证据，包括 SSH 终端高危/中危命令审计、任务中心作业/Ansible 执行记录以及数据库 DDL/写操作审计。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{
							"type":        "integer",
							"description": "目标主机 ID",
						},
						"hostIp": map[string]any{
							"type":        "string",
							"description": "目标主机 IP（未传 hostId 时按 IP 查找）",
						},
						"windowMinutes": map[string]any{
							"type":        "integer",
							"description": "回溯分钟数（默认 180 分钟）",
						},
					},
				},
			},
		},
	}
}

func resolveAuthorizedHost(ctx context.Context, db *gorm.DB, actor biz.ActorContext, hostID uint, hostIP string) (*assetbiz.Host, error) {
	var h assetbiz.Host
	q := db.WithContext(ctx)
	if hostID > 0 {
		if err := q.First(&h, hostID).Error; err != nil {
			return nil, fmt.Errorf("未找到 ID=%d 的主机", hostID)
		}
	} else if ip := strings.TrimSpace(hostIP); ip != "" {
		if err := q.Where("ip = ? OR primary_private_ip = ? OR primary_public_ip = ? OR name = ?", ip, ip, ip, ip).First(&h).Error; err != nil {
			return nil, fmt.Errorf("未找到匹配 %q 的主机", ip)
		}
	} else {
		return nil, fmt.Errorf("请提供目标主机的 hostId 或 hostIp")
	}
	if !actor.CanReadHost(h.ID) {
		return nil, fmt.Errorf("当前账号无权访问主机 [%s (%s)]", h.Name, h.IP)
	}
	return &h, nil
}

// ExecuteNonSSHTool executes one of the 5 zero-side-effect platform read-only tools immediately.
func (o *Orchestrator) ExecuteNonSSHTool(
	ctx context.Context,
	actor biz.ActorContext,
	call LLMToolCall,
) (output string, meta ChatToolMeta) {
	t0 := time.Now()
	meta = ChatToolMeta{
		ToolCallID:     call.ID,
		ToolName:       call.Function.Name,
		ToolLabel:      ToolDisplayLabel(call.Function.Name),
		ApprovalStatus: "auto",
	}

	var args map[string]any
	_ = json.Unmarshal([]byte(call.Function.Arguments), &args)
	getStr := func(k string) string {
		if v, ok := args[k]; ok && v != nil {
			return strings.TrimSpace(fmt.Sprint(v))
		}
		return ""
	}
	getUint := func(k string) uint {
		if v, ok := args[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				if n > 0 {
					return uint(n)
				}
			}
		}
		return 0
	}
	getBool := func(k string) bool {
		if v, ok := args[k]; ok && v != nil {
			if b, okB := v.(bool); okB {
				return b
			}
		}
		return false
	}

	switch call.Function.Name {
	case ToolFindAssetsAndAlerts:
		kw := strings.ToLower(getStr("keyword"))
		onlyAbn := getBool("onlyAbnormal")
		meta.TargetLabel = "平台资产与活跃告警"
		if kw != "" {
			meta.TargetLabel = "检索: " + kw
		}
		output = o.runFindAssetsAndAlertsTool(ctx, actor, kw, onlyAbn)

	case ToolGetHostTelemetry:
		h, err := resolveAuthorizedHost(ctx, o.db, actor, getUint("hostId"), getStr("hostIp"))
		if err != nil {
			meta.ApprovalStatus = "error"
			meta.Summary = err.Error()
			output = "错误: " + err.Error()
			break
		}
		meta.HostID = h.ID
		meta.HostName = h.Name
		meta.HostIP = h.IP
		meta.TargetLabel = fmt.Sprintf("%s (%s)", h.Name, h.IP)
		winMin := int(getUint("windowMinutes"))
		if winMin < 15 || winMin > 720 {
			winMin = 60
		}
		bundle, _, cErr := o.CollectContext(ctx, actor, biz.DiagnosisTarget{
			Scenario:      biz.ScenarioHostIncident,
			HostID:        h.ID,
			WindowMinutes: winMin,
		}, nil)
		if cErr != nil {
			meta.ApprovalStatus = "error"
			meta.Summary = cErr.Error()
			output = "采集主机上下文失败: " + cErr.Error()
			break
		}
		raw, _ := SanitizeAndNumberBundle(bundle)
		output = string(raw)
		meta.Summary = fmt.Sprintf("已读取 %s 近 %d 分钟指标、Agent 进程/端口/磁盘快照与关联拓扑", h.Name, winMin)

	case ToolInspectAPMAndTraces:
		k8sProv := biz.GetKubernetesProvider()
		if k8sProv == nil {
			meta.ApprovalStatus = "error"
			output = "Kubernetes 插件未启用"
			break
		}
		var minDur float64
		if v, ok := args["minDurationMs"]; ok && v != nil {
			if f, okF := v.(float64); okF && f > 0 {
				minDur = f
			}
		}
		req := biz.APMChatInspectRequest{
			ClusterID:        getUint("clusterId"),
			Namespace:        getStr("namespace"),
			Action:           getStr("action"),
			ServiceName:      getStr("serviceName"),
			ServiceNamespace: getStr("serviceNamespace"),
			CallerService:    getStr("callerService"),
			ExternalPeer:     getStr("externalPeer"),
			TraceID:          getStr("traceId"),
			SpanID:           getStr("spanId"),
			MinDurationMs:    minDur,
			ErrorOnly:        getBool("errorOnly"),
			WindowMinutes:    int(getUint("windowMinutes")),
			Limit:            int(getUint("limit")),
		}
		meta.TargetLabel = fmt.Sprintf("Cluster#%d APM/%s", req.ClusterID, nonEmptyVal(req.Action, "service_overview"))
		if req.TraceID != "" {
			meta.TargetLabel = "Trace " + biz.SafeTruncateUTF8(req.TraceID, 12)
		} else if req.ExternalPeer != "" {
			meta.TargetLabel = "外部依赖 " + req.ExternalPeer
		} else if req.ServiceName != "" {
			meta.TargetLabel = fmt.Sprintf("%s/%s", nonEmptyVal(req.Namespace, "*"), req.ServiceName)
		}
		res, kErr := k8sProv.InspectAPMForChat(ctx, actor, req)
		if kErr != nil {
			meta.ApprovalStatus = "error"
			meta.Summary = kErr.Error()
			output = "APM/调用链查询失败: " + kErr.Error()
			break
		}
		output = biz.SafeTruncateUTF8(biz.RedactText(res), 6000)
		meta.Summary = "APM 调用拓扑与链路剖析完成"

	case ToolInspectK8sPodsAndLogs:
		k8sProv := biz.GetKubernetesProvider()
		if k8sProv == nil {
			meta.ApprovalStatus = "error"
			output = "Kubernetes 插件未启用"
			break
		}
		req := biz.K8sChatInspectRequest{
			ClusterID:     getUint("clusterId"),
			Namespace:     getStr("namespace"),
			ResourceKind:  getStr("resourceKind"),
			ResourceName:  getStr("resourceName"),
			ContainerName: getStr("containerName"),
			PreviousLogs:  getBool("previousLogs"),
			LogKeyword:    getStr("logKeyword"),
			TailLines:     int(getUint("tailLines")),
		}
		meta.TargetLabel = fmt.Sprintf("Cluster#%d %s %s/%s", req.ClusterID, req.ResourceKind, req.Namespace, req.ResourceName)
		resTxt, kErr := k8sProv.InspectK8sForChat(ctx, actor, req)
		if kErr != nil {
			meta.ApprovalStatus = "error"
			meta.Summary = kErr.Error()
			output = "K8s 查询失败: " + kErr.Error()
			break
		}
		output = resTxt
		meta.Summary = "已完成 Kubernetes 资源状态与日志核查"

	case ToolInspectDatabaseLive:
		if !actor.CanDatabaseDiag && !actor.IsPlatformAdmin {
			meta.ApprovalStatus = "blocked"
			meta.Summary = "当前账号无数据库诊断权限"
			output = "权限受限：当前账号无数据库诊断权限"
			break
		}
		dbID := getUint("databaseId")
		kw := strings.ToLower(getStr("keyword"))
		if dbID == 0 {
			output = o.listCandidateDatabasesForChat(ctx, kw)
			meta.TargetLabel = "数据库实例目录"
			meta.Summary = "已列出可诊断数据库实例"
			break
		}
		meta.TargetLabel = fmt.Sprintf("数据库实例 #%d", dbID)
		bundle, _, dErr := o.CollectContext(ctx, actor, biz.DiagnosisTarget{
			Scenario:   biz.ScenarioDatabaseDiagnosis,
			DatabaseID: dbID,
		}, nil)
		if dErr != nil {
			meta.ApprovalStatus = "error"
			meta.Summary = dErr.Error()
			output = "数据库诊断采集失败: " + dErr.Error()
			break
		}
		raw, _ := SanitizeAndNumberBundle(bundle)
		output = string(raw)
		meta.Summary = fmt.Sprintf("已完成 %s 实时会话、慢 SQL 与宿主机 IO 联合读取", bundle.SubjectTitle)

	case ToolGetRecentChangesAudits:
		h, err := resolveAuthorizedHost(ctx, o.db, actor, getUint("hostId"), getStr("hostIp"))
		if err != nil {
			meta.ApprovalStatus = "error"
			meta.Summary = err.Error()
			output = "错误: " + err.Error()
			break
		}
		meta.HostID = h.ID
		meta.HostName = h.Name
		meta.HostIP = h.IP
		meta.TargetLabel = fmt.Sprintf("%s (%s)", h.Name, h.IP)
		winMin := int(getUint("windowMinutes"))
		if winMin < 15 || winMin > 1440 {
			winMin = 180
		}
		output = o.runRecentChangesAuditTool(ctx, actor, h, winMin)
		meta.Summary = fmt.Sprintf("已检索 %s 近 %d 分钟变更与审计记录", h.Name, winMin)

	default:
		meta.ApprovalStatus = "error"
		output = "未知工具名称: " + call.Function.Name
	}

	meta.DurationMs = time.Since(t0).Milliseconds()
	output = biz.SafeTruncateUTF8(biz.RedactText(output), 14000)
	meta.OutputPreview = biz.SafeTruncateUTF8(output, 1200)
	return output, meta
}

// PrepareReadOnlySSHTool validates RBAC, host existence, and AST + sensitive-path rules BEFORE offering approval or running.
func (o *Orchestrator) PrepareReadOnlySSHTool(
	ctx context.Context,
	actor biz.ActorContext,
	call LLMToolCall,
) (host *assetbiz.Host, viaGateway string, cleanCmd string, purpose string, rejectReason string) {
	var args map[string]any
	_ = json.Unmarshal([]byte(call.Function.Arguments), &args)
	var hostID uint
	if v, ok := args["hostId"].(float64); ok && v > 0 {
		hostID = uint(v)
	}
	hostIP, _ := args["hostIp"].(string)
	rawCmd, _ := args["command"].(string)
	purpose, _ = args["purpose"].(string)
	purpose = biz.SafeTruncateUTF8(strings.TrimSpace(purpose), 200)
	if purpose == "" {
		purpose = "执行只读现场诊断核查"
	}

	h, err := resolveAuthorizedHost(ctx, o.db, actor, hostID, hostIP)
	if err != nil {
		return nil, "", rawCmd, purpose, err.Error()
	}
	if strings.EqualFold(strings.TrimSpace(h.OSType), assetbiz.OSTypeWindows) {
		return h, "", rawCmd, purpose, fmt.Sprintf("主机 [%s] 为 Windows 系统，不支持 Linux SSH 命令，请改用 get_host_telemetry_and_snapshot 查看其实时进程、端口和磁盘快照", h.Name)
	}
	if h.AgentSiteGatewayID > 0 {
		var gw struct {
			Name string
		}
		if o.db.WithContext(ctx).Table("asset_agent_site_gateways").Select("name").Where("id = ?", h.AgentSiteGatewayID).Limit(1).Scan(&gw).Error == nil && gw.Name != "" {
			viaGateway = gw.Name
		} else {
			viaGateway = fmt.Sprintf("站点网关#%d", h.AgentSiteGatewayID)
		}
	}
	cleaned, reason, ok := biz.ValidateReadOnlyHostSSHCommand(rawCmd)
	if !ok {
		return h, viaGateway, rawCmd, purpose, reason
	}
	return h, viaGateway, cleaned, purpose, ""
}

// ExecuteValidatedHostSSH runs the pre-validated read-only SSH command and records a HostCommandAudit entry.
func (o *Orchestrator) ExecuteValidatedHostSSH(
	ctx context.Context,
	sessionID uint64,
	actor biz.ActorContext,
	host *assetbiz.Host,
	viaGateway string,
	cleanCmd string,
	purpose string,
	approvalMode string,
	toolCallID string,
) (toolOutput string, meta ChatToolMeta) {
	meta = ChatToolMeta{
		ToolCallID:     toolCallID,
		ToolName:       ToolRunHostReadonlySSH,
		ToolLabel:      ToolDisplayLabel(ToolRunHostReadonlySSH),
		HostID:         host.ID,
		HostName:       host.Name,
		HostIP:         host.IP,
		ViaSiteGateway: viaGateway,
		TargetLabel:    fmt.Sprintf("%s (%s)", host.Name, host.IP),
		Command:        cleanCmd,
		Purpose:        purpose,
		ApprovalStatus: "approved",
	}
	if approvalMode == "session_auto" {
		meta.ApprovalStatus = "auto"
	}

	prov := biz.GetHostSSHProvider()
	if prov == nil {
		meta.ApprovalStatus = "error"
		meta.Summary = "主机 SSH 服务未初始化"
		return "错误: 主机 SSH 服务未初始化", meta
	}

	res, err := prov.ExecuteReadOnlySSH(ctx, actor.UserID, actor.IsPlatformAdmin, host.ID, cleanCmd, 8*time.Second)
	meta.DurationMs = res.DurationMs
	meta.ExitCode = res.ExitCode
	if res.ViaSiteGateway != "" {
		meta.ViaSiteGateway = res.ViaSiteGateway
	}

	errMsg := ""
	if err != nil {
		errMsg = err.Error()
		meta.ApprovalStatus = "error"
		meta.Summary = biz.SafeTruncateUTF8(errMsg, 180)
	} else {
		meta.Summary = fmt.Sprintf("只读命令执行完成 (exit=%d, %dms)", res.ExitCode, res.DurationMs)
	}

	redactedOut := biz.SafeTruncateUTF8(biz.RedactText(res.Output), 12000)
	if res.Truncated {
		redactedOut += "\n...[输出超过 32KB 已安全截断]"
	}
	meta.OutputPreview = biz.SafeTruncateUTF8(redactedOut, 2000)

	// Record tamper-evident audit trail
	auditRow := biz.HostCommandAudit{
		SessionID:      sessionID,
		UserID:         actor.UserID,
		Username:       actor.Username,
		ClientIP:       actor.ClientIP,
		HostID:         host.ID,
		HostName:       host.Name,
		HostIP:         host.IP,
		ViaSiteGateway: meta.ViaSiteGateway,
		Command:        cleanCmd,
		Purpose:        purpose,
		ApprovalMode:   approvalMode,
		ExitCode:       res.ExitCode,
		DurationMs:     res.DurationMs,
		OutputPreview:  biz.SafeTruncateUTF8(redactedOut, 1500),
		ErrorMessage:   biz.SafeTruncateUTF8(errMsg, 480),
		CreatedAt:      time.Now(),
	}
	_ = o.db.WithContext(ctx).Create(&auditRow).Error

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("目标主机: %s (%s)", host.Name, host.IP))
	if meta.ViaSiteGateway != "" {
		sb.WriteString(fmt.Sprintf(" [经站点网关 %s 穿透]", meta.ViaSiteGateway))
	}
	sb.WriteString(fmt.Sprintf("\n执行命令: %s\n退出码: %d | 耗时: %d ms\n", cleanCmd, res.ExitCode, res.DurationMs))
	if errMsg != "" {
		sb.WriteString("执行错误: " + errMsg + "\n")
	}
	sb.WriteString("--- 标准输出 / 标准错误 ---\n")
	if strings.TrimSpace(redactedOut) == "" {
		sb.WriteString("(无输出)\n")
	} else {
		sb.WriteString(redactedOut + "\n")
	}
	return sb.String(), meta
}

func (o *Orchestrator) runFindAssetsAndAlertsTool(ctx context.Context, actor biz.ActorContext, kw string, onlyAbnormal bool) string {
	var hosts []assetbiz.Host
	_ = o.db.WithContext(ctx).Order("id ASC").Limit(250).Find(&hosts).Error

	var gateways []assetbiz.AgentSiteGateway
	_ = o.db.WithContext(ctx).Order("id ASC").Find(&gateways).Error
	gwNameByID := map[uint]string{}
	for _, g := range gateways {
		gwNameByID[g.ID] = g.Name
	}

	type firingRow struct {
		ID       uint
		HostID   uint
		Metric   string
		Severity string
		Summary  string
	}
	var firing []firingRow
	_ = o.db.WithContext(ctx).Table("alert_incidents").
		Select("id, host_id, metric, severity, summary").
		Where("status = 'firing' AND rule_id IN (SELECT id FROM host_alert_rules WHERE enabled = ?) AND host_id IN (SELECT id FROM hosts WHERE deleted_at IS NULL)", true).
		Order("id DESC").Limit(100).Scan(&firing).Error
	alertsByHost := map[uint][]firingRow{}
	for _, f := range firing {
		if actor.CanReadHost(f.HostID) {
			alertsByHost[f.HostID] = append(alertsByHost[f.HostID], f)
		}
	}

	var sb strings.Builder
	matchedHosts := 0
	sb.WriteString("=== 匹配主机资产清单 ===\n")
	for _, h := range hosts {
		if !actor.CanReadHost(h.ID) {
			continue
		}
		gwName := gwNameByID[h.AgentSiteGatewayID]
		highLoad := h.CPUUsage >= 85 || h.MemoryUsage >= 85 || h.DiskUsage >= 82
		isAbn := h.Status == 0 ||
			strings.EqualFold(h.CollectStatus, "offline") ||
			strings.EqualFold(h.CollectStatus, "unknown") ||
			highLoad ||
			len(alertsByHost[h.ID]) > 0
		if onlyAbnormal && !isAbn {
			continue
		}
		if kw != "" {
			hay := strings.ToLower(fmt.Sprintf("%s %s %s %s %s", h.Name, h.IP, h.PrimaryPrivateIP, h.OSType, gwName))
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		matchedHosts++
		if matchedHosts <= 40 {
			gwTxt := "直连"
			if gwName != "" {
				gwTxt = "站点网关:" + gwName
			}
			extraNote := ""
			if strings.EqualFold(strings.TrimSpace(h.OSType), assetbiz.OSTypeWindows) {
				extraNote += " [Windows主机:排查进程/端口/磁盘请调 get_host_telemetry_and_snapshot]"
			}
			if highLoad && len(alertsByHost[h.ID]) == 0 {
				extraNote += " [亚健康高水位-未触发告警]"
			}
			sb.WriteString(fmt.Sprintf("- hostId=%d | 名称=%s | IP=%s | 系统=%s | 接入=%s | 采集状态=%s | CPU=%.1f%% 内存=%.1f%% 磁盘=%.1f%% | 活跃告警=%d%s\n",
				h.ID, h.Name, h.IP, h.OSType, gwTxt, h.CollectStatus, h.CPUUsage, h.MemoryUsage, h.DiskUsage, len(alertsByHost[h.ID]), extraNote))
		}
	}
	if matchedHosts == 0 {
		sb.WriteString("（未匹配到符合条件的主机）\n")
	} else if matchedHosts > 40 {
		sb.WriteString(fmt.Sprintf("...共匹配 %d 台主机，已展示前 40 台\n", matchedHosts))
	}

	if len(gateways) > 0 {
		sb.WriteString("\n=== 跨网段站点网关状态 ===\n")
		now := time.Now()
		for _, g := range gateways {
			if kw != "" && !strings.Contains(strings.ToLower(g.Name+" "+g.URL), kw) {
				continue
			}
			sb.WriteString(fmt.Sprintf("- siteGatewayId=%d | 名称=%s | URL=%s | 启用=%v | 在线=%v\n",
				g.ID, g.Name, g.URL, g.Enabled, g.Online(now)))
		}
	}

	sb.WriteString("\n=== 当前活跃主机告警 ===\n")
	alertCount := 0
	for _, list := range alertsByHost {
		for _, a := range list {
			alertCount++
			if alertCount <= 25 {
				sb.WriteString(fmt.Sprintf("- incidentId=%d | hostId=%d | 级别=%s | 指标=%s | 摘要=%s\n",
					a.ID, a.HostID, a.Severity, a.Metric, biz.SafeTruncateUTF8(a.Summary, 160)))
			}
		}
	}
	if alertCount == 0 {
		sb.WriteString("（当前无活跃未恢复主机告警）\n")
	}
	return sb.String()
}

func (o *Orchestrator) listCandidateDatabasesForChat(ctx context.Context, kw string) string {
	type dbRow struct {
		ID     uint
		Name   string
		DBType string `gorm:"column:db_type"`
		Host   string
		Port   int
		Status string
	}
	var rows []dbRow
	_ = o.db.WithContext(ctx).Table("database_instances").
		Select("id, name, db_type, host, port, status").
		Where("deleted_at IS NULL").
		Order("id ASC").Limit(50).Scan(&rows).Error
	var sb strings.Builder
	sb.WriteString("平台已纳管数据库实例（传入 databaseId 可深潜查看实时锁等待、慢 SQL 与宿主机 IO）：\n")
	for _, r := range rows {
		if kw != "" && !strings.Contains(strings.ToLower(fmt.Sprintf("%s %s %s:%d", r.Name, r.DBType, r.Host, r.Port)), kw) {
			continue
		}
		sb.WriteString(fmt.Sprintf("- databaseId=%d | 名称=%s | 类型=%s | 地址=%s:%d | 状态=%s\n", r.ID, r.Name, r.DBType, r.Host, r.Port, r.Status))
	}
	return sb.String()
}

func (o *Orchestrator) runRecentChangesAuditTool(ctx context.Context, actor biz.ActorContext, h *assetbiz.Host, winMin int) string {
	since := time.Now().Add(-time.Duration(winMin) * time.Minute)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("=== 主机 %s (%s) 近 %d 分钟操作与变更审计 ===\n", h.Name, h.IP, winMin))

	if actor.CanTerminalAudit || actor.IsPlatformAdmin {
		type cmdEv struct {
			SessionID   uint
			RiskLevel   string
			RuleName    string
			CommandText string
			ExecutedAt  time.Time
		}
		var evs []cmdEv
		_ = o.db.WithContext(ctx).Table("terminal_command_events tce").
			Select("tce.session_id, tce.risk_level, tce.rule_name, tce.command_text, tce.executed_at").
			Joins("INNER JOIN terminal_sessions ts ON ts.id = tce.session_id").
			Where("ts.host_id = ? AND tce.executed_at >= ?", h.ID, since).
			Order("tce.executed_at DESC").Limit(15).Scan(&evs).Error
		sb.WriteString(fmt.Sprintf("\n[SSH 风险命令审计]: %d 条\n", len(evs)))
		for _, e := range evs {
			sb.WriteString(fmt.Sprintf("- %s | 会话#%d | 风险=%s (%s) | 命令=%s\n",
				e.ExecutedAt.Local().Format("15:04:05"), e.SessionID, e.RiskLevel, e.RuleName,
				biz.SafeTruncateUTF8(biz.RedactText(e.CommandText), 160)))
		}
	} else {
		sb.WriteString("\n[SSH 风险命令审计]: 当前账号无终端审计查看权限\n")
	}

	if actor.CanViewTasks || actor.IsPlatformAdmin {
		type jobRow struct {
			ID        uint
			Name      string
			TaskType  string
			Status    string
			CreatedAt time.Time
		}
		var jobs []jobRow
		_ = o.db.WithContext(ctx).Table("execution_histories").
			Select("id, name, task_type, status, created_at").
			Where("created_at >= ? AND (target_hosts LIKE ? OR target_hosts_display LIKE ?)", since, fmt.Sprintf("%%%d%%", h.ID), "%"+h.IP+"%").
			Order("created_at DESC").Limit(10).Scan(&jobs).Error
		sb.WriteString(fmt.Sprintf("\n[任务中心作业/Ansible 执行记录]: %d 条\n", len(jobs)))
		for _, j := range jobs {
			sb.WriteString(fmt.Sprintf("- %s | 任务#%d [%s] %s | 状态=%s\n",
				j.CreatedAt.Local().Format("15:04:05"), j.ID, j.TaskType, j.Name, j.Status))
		}
	}
	return sb.String()
}
