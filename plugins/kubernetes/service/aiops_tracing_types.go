package service

import (
	"context"
	"time"
)

type AIOpsAPMRow struct {
	Name             string
	ServiceNamespace string
	Requests         float64
	FailedRequests   float64
	RPM              float64
	ErrorRate        float64
	SuccessRate      float64
	AvgMs            *float64
	P95Ms            *float64
	Apdex            *float64
}

type AIOpsAPMLinkedHost struct {
	ID          uint
	Name        string
	IP          string
	Online      bool
	CPUUsage    float64
	MemoryUsage float64
	DiskUsage   float64
	CanView     bool
}

type AIOpsAPMLinkedDB struct {
	ID      uint
	Name    string
	DBType  string
	Host    string
	Port    int
	Status  string
	CanView bool
}

type AIOpsAPMLinkedMonitor struct {
	ID           uint
	Name         string
	Type         string
	Status       string
	ResponseTime float64
}

type AIOpsAPMNode struct {
	Name              string
	ServiceNamespace  string
	DisplayName       string
	Alias             string
	Remark            string
	BrowserEntry      bool
	External          bool
	MiddlewareType    string
	Category          string
	Host              string
	Port              int
	Endpoint          string
	ResolvedIP        string
	KubernetesService string
	Requests          float64
	FailedRequests    float64
	RPM               float64
	ErrorRate         float64
	AvgMs             *float64
	P95Ms             *float64
	Apdex             *float64
	LinkedHost        *AIOpsAPMLinkedHost
	LinkedDatabases   []AIOpsAPMLinkedDB
	LinkedMonitors    []AIOpsAPMLinkedMonitor
}

type AIOpsAPMEdge struct {
	SourceName       string
	SourceNamespace  string
	TargetName       string
	TargetNamespace  string
	ConnectionType   string
	Requests         float64
	FailedRequests   float64
	RPM              float64
	ErrorRate        float64
	AvgMs            *float64
	P95Ms            *float64
}

type AIOpsAPMSnapshot struct {
	Coverage      string // observed | stale | empty
	Warning       string
	Services      []AIOpsAPMRow
	Endpoints     []AIOpsAPMRow
	Instances     []AIOpsAPMRow
	Nodes         []AIOpsAPMNode
	Edges         []AIOpsAPMEdge
	TraceReady    bool
}

type AIOpsTraceSampleRequest struct {
	Namespace        string
	ServiceName      string
	ServiceNamespace string
	CallerService    string
	Endpoint         string
	ExternalPeer     string
	MinDurationMs    float64
	ErrorOnly        bool
	Start            time.Time
	End              time.Time
	Limit            int
}

type AIOpsExternalOpInsight struct {
	ServiceName   string
	Operation     string
	TargetName    string
	SampleCount   int
	ErrorCount    int
	AvgMs         float64
	MaxMs         float64
	SampleTraceID string
	SampleSpanID  string
}

type AIOpsExternalTargetInsight struct {
	Name       string
	Kind       string
	CallCount  int
	ErrorCount int
	MaxMs      float64
	Services   []string
}

type AIOpsExternalInsights struct {
	Canonical     string
	SampledTraces int
	MatchedSpans  int
	Targets       []AIOpsExternalTargetInsight
	Operations    []AIOpsExternalOpInsight
}

// AIOpsTracingBridge provides RBAC-enforced, read-only access to APM Prometheus
// service-graph/spanmetrics and Tempo distributed traces for AIOps collectors and chat tools.
type AIOpsTracingBridge interface {
	AllowedTracingNamespaces(ctx context.Context, clusterID, userID uint) (all bool, namespaces []string, err error)
	CollectNamespaceAPMSnapshot(ctx context.Context, clusterID, userID uint, namespace, focusService, focusGroup string, start, end time.Time) (AIOpsAPMSnapshot, error)
	FetchTraceCriticalPath(ctx context.Context, clusterID, userID uint, namespace, traceID, focusSpanID string, start, end time.Time) (CompressedTraceDigest, error)
	SampleRepresentativeTraces(ctx context.Context, clusterID, userID uint, req AIOpsTraceSampleRequest) ([]CompressedTraceDigest, error)
	SampleExternalPeerInsights(ctx context.Context, clusterID, userID uint, namespace, canonicalPeer string, callers []string, start, end time.Time) (AIOpsExternalInsights, error)
}
