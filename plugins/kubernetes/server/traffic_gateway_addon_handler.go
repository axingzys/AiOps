package server

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8sdatamodels "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	nginxmodel "github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

const (
	trafficGatewayModeReadonly = "readonly"
	trafficGatewayVersion      = "traffic-gateway-v1"
	trafficRuleVersion         = "1.0.0"
)

type trafficGatewayState struct {
	SchemaVersion           string                                `json:"schemaVersion"`
	ClusterID               uint64                                `json:"clusterId"`
	ScanID                  string                                `json:"scanId"`
	SnapshotTime            string                                `json:"snapshotTime"`
	Status                  string                                `json:"status"`
	Mode                    string                                `json:"mode"`
	GatewayAPIAvailable     bool                                  `json:"gatewayApiAvailable"`
	GatewayAPIDiscovery     trafficGatewayAPIDiscovery            `json:"gatewayApiDiscovery"`
	Metrics                 trafficGatewayMetrics                 `json:"metrics"`
	RiskSummary             map[string]int                        `json:"riskSummary"`
	LastScan                trafficGatewayScan                    `json:"lastScan"`
	Controllers             []trafficGatewayController            `json:"controllers"`
	Ingresses               []trafficGatewayIngress               `json:"ingresses"`
	GatewayAPIResources     []trafficGatewayAPIResource           `json:"gatewayApiResources"`
	Diagnostics             []trafficGatewayDiagnostic            `json:"diagnostics"`
	Observability           trafficGatewayObservability           `json:"observability"`
	APIGatewayPlugins       trafficGatewayAPIGatewayPlugins       `json:"apiGatewayPlugins"`
	AnnotationRiskSummary   map[string]int                        `json:"annotationRiskSummary"`
	CloudLBInferenceSummary trafficGatewayCloudLBInferenceSummary `json:"cloudLBInferenceSummary"`
	ActionSummary           trafficGatewayActionSummary           `json:"actionSummary"`
	ControllerMatrix        []trafficGatewayControllerMatrixRow   `json:"controllerMatrix"`
	GatewayRecommendation   trafficGatewayGatewayRecommendation   `json:"gatewayRecommendation"`
	LogLinksSummary         trafficGatewayLogLinksSummary         `json:"logLinksSummary"`
	Integrations            trafficGatewayIntegrations            `json:"integrations"`
	PermissionWarnings      []trafficGatewayPermissionWarn        `json:"permissionWarnings"`
}

type trafficGatewayScan struct {
	ScanID             string                         `json:"scanId"`
	StartedAt          string                         `json:"startedAt"`
	FinishedAt         string                         `json:"finishedAt"`
	DurationMs         int64                          `json:"durationMs"`
	Status             string                         `json:"status"`
	Partial            bool                           `json:"partial"`
	ResourceCounts     map[string]int                 `json:"resourceCounts"`
	RiskCounts         map[string]int                 `json:"riskCounts"`
	NewIssues          int                            `json:"newIssues"`
	ResolvedIssues     int                            `json:"resolvedIssues"`
	PermissionWarnings []trafficGatewayPermissionWarn `json:"permissionWarnings"`
}

type trafficGatewayPermissionWarn struct {
	Resource string `json:"resource"`
	Message  string `json:"message"`
}

type trafficGatewayAPIDiscovery struct {
	Installed            bool     `json:"installed"`
	PreferredVersion     string   `json:"preferredVersion"`
	AvailableResources   []string `json:"availableResources"`
	UnavailableResources []string `json:"unavailableResources"`
	Message              string   `json:"message,omitempty"`
}

type trafficGatewayMetrics struct {
	IngressCount              int `json:"ingressCount"`
	IngressClassCount         int `json:"ingressClassCount"`
	GatewayClassCount         int `json:"gatewayClassCount"`
	GatewayCount              int `json:"gatewayCount"`
	HTTPRouteCount            int `json:"httpRouteCount"`
	ReferenceGrantCount       int `json:"referenceGrantCount"`
	ControllerCount           int `json:"controllerCount"`
	PublicEntryCount          int `json:"publicEntryCount"`
	TLSRiskCount              int `json:"tlsRiskCount"`
	BackendRiskCount          int `json:"backendRiskCount"`
	IngressNginxRiskCount     int `json:"ingressNginxRiskCount"`
	DiagnosticCount           int `json:"diagnosticCount"`
	P0ShouldDiagnosticCount   int `json:"p0ShouldDiagnosticCount"`
	BestEffortControllerCount int `json:"bestEffortControllerCount"`
	AcknowledgedRiskCount     int `json:"acknowledgedRiskCount"`
	IgnoredRiskCount          int `json:"ignoredRiskCount"`
	ExpiringIgnoredCount      int `json:"expiringIgnoredCount"`
	LogLinkMatchedCount       int `json:"logLinkMatchedCount"`
	LogLinkUnmatchedCount     int `json:"logLinkUnmatchedCount"`
	IntegrationIssueCount     int `json:"integrationIssueCount"`
}

type trafficGatewayController struct {
	ControllerType   string                       `json:"controllerType"`
	ControllerName   string                       `json:"controllerName"`
	Type             string                       `json:"type"`
	Category         string                       `json:"category"`
	Adapter          string                       `json:"adapter"`
	Name             string                       `json:"name"`
	Namespace        string                       `json:"namespace"`
	WorkloadRef      *trafficGatewayResourceRef   `json:"workloadRef,omitempty"`
	ServiceRefs      []trafficGatewayServiceRef   `json:"serviceRefs"`
	WorkloadKind     string                       `json:"workloadKind,omitempty"`
	WorkloadName     string                       `json:"workloadName,omitempty"`
	ServiceName      string                       `json:"serviceName,omitempty"`
	ServiceType      string                       `json:"serviceType,omitempty"`
	Addresses        []string                     `json:"addresses"`
	Exposure         trafficGatewayExposure       `json:"exposure"`
	Version          string                       `json:"version,omitempty"`
	IngressClasses   []string                     `json:"ingressClasses"`
	GatewayClasses   []string                     `json:"gatewayClasses"`
	SupportedAPIs    []string                     `json:"supportedApis"`
	ManagedResources []trafficGatewayManagedCount `json:"managedResources"`
	Capabilities     trafficGatewayCapabilities   `json:"capabilities"`
	IngressCount     int                          `json:"ingressCount"`
	GatewayCount     int                          `json:"gatewayCount"`
	Health           string                       `json:"health"`
	RiskLevel        string                       `json:"riskLevel"`
	RiskReasons      []string                     `json:"riskReasons"`
	Confidence       string                       `json:"confidence"`
	Inference        bool                         `json:"inference"`
	RecognitionMode  string                       `json:"recognitionMode"`
	Evidence         []string                     `json:"evidence"`
	ManagedBy        string                       `json:"managedBy,omitempty"`
	Logs             *trafficGatewayLogRef        `json:"logs,omitempty"`
}

type trafficGatewayResourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

type trafficGatewayServiceRef struct {
	Namespace string                 `json:"namespace"`
	Name      string                 `json:"name"`
	Type      string                 `json:"type"`
	Addresses []string               `json:"addresses"`
	Exposure  trafficGatewayExposure `json:"exposure"`
}

type trafficGatewayManagedCount struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type trafficGatewayCapabilities struct {
	SupportsIngress            bool   `json:"supportsIngress"`
	SupportsGatewayAPI         bool   `json:"supportsGatewayAPI"`
	SupportsGatewayClass       bool   `json:"supportsGatewayClass"`
	SupportsHTTPRoute          bool   `json:"supportsHTTPRoute"`
	SupportsManagedInstall     bool   `json:"supportsManagedInstall"`
	SuitableForExistingIngress string `json:"suitableForExistingIngress"`
	SuitableForNewGatewayAPI   string `json:"suitableForNewGatewayAPI"`
}

type trafficGatewayLogRef struct {
	NginxSourceID uint   `json:"nginxSourceId"`
	Enabled       bool   `json:"enabled"`
	Health        string `json:"health"`
}

type trafficGatewayIngress struct {
	Namespace            string                         `json:"namespace"`
	Name                 string                         `json:"name"`
	Hosts                []string                       `json:"hosts"`
	Paths                []trafficGatewayIngressPath    `json:"paths"`
	DefaultBackend       *trafficGatewayBackend         `json:"defaultBackend,omitempty"`
	IngressClass         string                         `json:"ingressClass"`
	IngressClassStatus   string                         `json:"ingressClassStatus"`
	Controller           trafficGatewayControllerBrief  `json:"controller"`
	EffectiveController  trafficGatewayControllerBrief  `json:"effectiveController"`
	Addresses            []string                       `json:"addresses"`
	Exposure             trafficGatewayExposure         `json:"exposure"`
	TLS                  []trafficGatewayTLS            `json:"tls"`
	TLSStatus            string                         `json:"tlsStatus"`
	DuplicateRouteStatus string                         `json:"duplicateRouteStatus"`
	Health               string                         `json:"health"`
	RiskLevel            string                         `json:"riskLevel"`
	Compatibility        trafficGatewayCompatibility    `json:"compatibility"`
	AnnotationRisks      []trafficGatewayAnnotationRisk `json:"annotationRisks"`
	RiskReasons          []string                       `json:"riskReasons"`
	Age                  string                         `json:"age"`
}

type trafficGatewayIngressPath struct {
	Host          string                 `json:"host"`
	Path          string                 `json:"path"`
	PathType      string                 `json:"pathType"`
	Service       string                 `json:"service,omitempty"`
	Port          trafficGatewayPort     `json:"port"`
	BackendType   string                 `json:"backendType"`
	BackendHealth string                 `json:"backendHealth"`
	EndpointReady int                    `json:"endpointReady"`
	Resource      map[string]interface{} `json:"resource,omitempty"`
}

type trafficGatewayBackend struct {
	Type     string                 `json:"type"`
	Service  string                 `json:"service,omitempty"`
	Port     trafficGatewayPort     `json:"port,omitempty"`
	Health   string                 `json:"health"`
	Resource map[string]interface{} `json:"resource,omitempty"`
}

type trafficGatewayPort struct {
	Type  string      `json:"type"`
	Value interface{} `json:"value"`
}

type trafficGatewayControllerBrief struct {
	Type       string   `json:"type"`
	Name       string   `json:"name"`
	RiskLevel  string   `json:"riskLevel"`
	Confidence string   `json:"confidence"`
	Inference  bool     `json:"inference"`
	Evidence   []string `json:"evidence"`
}

type trafficGatewayExposure struct {
	Level      string   `json:"level"`
	Confidence string   `json:"confidence"`
	Evidence   []string `json:"evidence"`
}

type trafficGatewayTLS struct {
	Hosts          []string `json:"hosts"`
	SecretName     string   `json:"secretName"`
	Status         string   `json:"status"`
	CheckStatus    string   `json:"checkStatus,omitempty"`
	NotBefore      string   `json:"notBefore,omitempty"`
	NotAfter       string   `json:"notAfter,omitempty"`
	Subject        string   `json:"subject,omitempty"`
	Issuer         string   `json:"issuer,omitempty"`
	DNSNames       []string `json:"dnsNames,omitempty"`
	IPAddresses    []string `json:"ipAddresses,omitempty"`
	MatchedHosts   []string `json:"matchedHosts,omitempty"`
	UnmatchedHosts []string `json:"unmatchedHosts,omitempty"`
	SANMatched     string   `json:"sanMatched,omitempty"`
	Permission     string   `json:"permission,omitempty"`
	RemainingDays  int      `json:"remainingDays,omitempty"`
}

type trafficGatewayCompatibility struct {
	Level      string                         `json:"level"`
	Controller string                         `json:"controller,omitempty"`
	Reasons    []string                       `json:"reasons"`
	Risks      []trafficGatewayAnnotationRisk `json:"risks,omitempty"`
}

type trafficGatewayAnnotationRisk struct {
	Type       string   `json:"type"`
	Level      string   `json:"level"`
	Controller string   `json:"controller"`
	Annotation string   `json:"annotation"`
	Message    string   `json:"message"`
	Evidence   []string `json:"evidence"`
}

type trafficGatewayAffectedResource struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

type trafficGatewayDiagnostic struct {
	ID                string                           `json:"id"`
	ScanID            string                           `json:"scanId"`
	RuleID            string                           `json:"ruleId"`
	RuleVersion       string                           `json:"ruleVersion"`
	Fingerprint       string                           `json:"fingerprint"`
	Severity          string                           `json:"severity"`
	Category          string                           `json:"category"`
	Title             string                           `json:"title"`
	Message           string                           `json:"message"`
	Impact            string                           `json:"impact"`
	Recommendation    string                           `json:"recommendation"`
	AffectedResources []trafficGatewayAffectedResource `json:"affectedResources"`
	Evidence          []string                         `json:"evidence"`
	CanAutoFix        bool                             `json:"canAutoFix"`
	Ignored           bool                             `json:"ignored"`
	AcceptedRisk      bool                             `json:"acceptedRisk"`
	Namespace         string                           `json:"namespace,omitempty"`
	ControllerType    string                           `json:"controllerType,omitempty"`
	Exposure          string                           `json:"exposure,omitempty"`
	Health            string                           `json:"health,omitempty"`
	ActionID          uint64                           `json:"actionId,omitempty"`
	ActionState       string                           `json:"actionState"`
	ActionReason      string                           `json:"actionReason,omitempty"`
	ActionOwner       string                           `json:"actionOwner,omitempty"`
	ActionExpiresAt   string                           `json:"actionExpiresAt,omitempty"`
	ConflictGroup     *trafficGatewayConflictGroup     `json:"conflictGroup,omitempty"`
}

type trafficGatewayConflictGroup struct {
	Type       string   `json:"type"`
	Host       string   `json:"host,omitempty"`
	Path       string   `json:"path,omitempty"`
	PathType   string   `json:"pathType,omitempty"`
	Controller string   `json:"controller,omitempty"`
	Resources  []string `json:"resources"`
	Evidence   []string `json:"evidence,omitempty"`
}

type trafficGatewayAPIResource struct {
	Kind         string                      `json:"kind"`
	Namespace    string                      `json:"namespace,omitempty"`
	Name         string                      `json:"name"`
	APIVersion   string                      `json:"apiVersion"`
	Health       string                      `json:"health"`
	RiskLevel    string                      `json:"riskLevel"`
	Controller   string                      `json:"controller,omitempty"`
	Annotations  map[string]string           `json:"annotations,omitempty"`
	Hosts        []string                    `json:"hosts,omitempty"`
	Addresses    []string                    `json:"addresses,omitempty"`
	Exposure     trafficGatewayExposure      `json:"exposure"`
	Parents      []map[string]interface{}    `json:"parents,omitempty"`
	Conditions   []trafficGatewayCondition   `json:"conditions,omitempty"`
	Listeners    []map[string]interface{}    `json:"listeners,omitempty"`
	GatewayClass string                      `json:"gatewayClass,omitempty"`
	ParentRefs   []map[string]interface{}    `json:"parentRefs,omitempty"`
	Rules        []trafficGatewayRouteRule   `json:"rules,omitempty"`
	TLSSecrets   []trafficGatewayResourceRef `json:"tlsSecrets,omitempty"`
}

type trafficGatewayRouteRule struct {
	Hostnames   []string                   `json:"hostnames,omitempty"`
	Matches     []map[string]interface{}   `json:"matches,omitempty"`
	BackendRefs []trafficGatewayBackendRef `json:"backendRefs,omitempty"`
}

type trafficGatewayBackendRef struct {
	Kind      string             `json:"kind,omitempty"`
	Namespace string             `json:"namespace,omitempty"`
	Name      string             `json:"name"`
	Port      trafficGatewayPort `json:"port,omitempty"`
	Weight    int                `json:"weight,omitempty"`
}

type trafficGatewayCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

type trafficGatewayObservability struct {
	NginxSourceID uint   `json:"nginxSourceId,omitempty"`
	LogsEnabled   bool   `json:"logsEnabled"`
	Health        string `json:"health"`
	MatchStatus   string `json:"matchStatus"`
	Confidence    string `json:"confidence"`
	LastCollectAt string `json:"lastCollectAt,omitempty"`
	Route         string `json:"route"`
	Message       string `json:"message,omitempty"`
}

type trafficGatewayAPIGatewayPlugins struct {
	Kong           trafficGatewayPluginControllerSummary `json:"kong"`
	APISIX         trafficGatewayPluginControllerSummary `json:"apisix"`
	TotalResources int                                   `json:"totalResources"`
	Warnings       []string                              `json:"warnings"`
}

type trafficGatewayPluginControllerSummary struct {
	Available      bool                                  `json:"available"`
	Resources      []trafficGatewayPluginResourceSummary `json:"resources"`
	Annotations    []trafficGatewayPluginAnnotationRef   `json:"annotations"`
	TotalResources int                                   `json:"totalResources"`
}

type trafficGatewayPluginResourceSummary struct {
	Kind           string   `json:"kind"`
	Group          string   `json:"group"`
	Version        string   `json:"version"`
	Namespaced     bool     `json:"namespaced"`
	Count          int      `json:"count"`
	Namespaces     []string `json:"namespaces"`
	PluginNames    []string `json:"pluginNames,omitempty"`
	UsesSecretRef  bool     `json:"usesSecretRef"`
	UsesConfigFrom bool     `json:"usesConfigFrom"`
}

type trafficGatewayPluginAnnotationRef struct {
	Kind       string   `json:"kind"`
	Namespace  string   `json:"namespace,omitempty"`
	Name       string   `json:"name"`
	Annotation string   `json:"annotation"`
	Plugins    []string `json:"plugins"`
}

type trafficGatewayCloudLBInferenceSummary struct {
	InternalAnnotationCount int `json:"internalAnnotationCount"`
	UnknownExposureCount    int `json:"unknownExposureCount"`
	PublicInferenceCount    int `json:"publicInferenceCount"`
	PrivateInferenceCount   int `json:"privateInferenceCount"`
	MixedInferenceCount     int `json:"mixedInferenceCount"`
}

type trafficGatewayActionSummary struct {
	ActiveCount       int `json:"activeCount"`
	AcknowledgedCount int `json:"acknowledgedCount"`
	IgnoredCount      int `json:"ignoredCount"`
	ExpiredCount      int `json:"expiredCount"`
	ExpiringSoonCount int `json:"expiringSoonCount"`
}

type trafficGatewayControllerMatrixRow struct {
	Controller                           string   `json:"controller"`
	Type                                 string   `json:"type"`
	RecognitionMode                      string   `json:"recognitionMode"`
	Confidence                           string   `json:"confidence"`
	SupportsIngress                      bool     `json:"supportsIngress"`
	SupportsGatewayAPI                   bool     `json:"supportsGatewayApi"`
	SupportsAPIGatewayPlugins            bool     `json:"supportsApiGatewayPlugins"`
	SupportsMetrics                      bool     `json:"supportsMetrics"`
	SupportsAccessLogs                   bool     `json:"supportsAccessLogs"`
	SuitableForExistingIngressGovernance string   `json:"suitableForExistingIngressGovernance"`
	SuitableForNewGatewayAPIEntry        string   `json:"suitableForNewGatewayApiEntry"`
	ManagedInstallAvailable              bool     `json:"managedInstallAvailable"`
	Risk                                 string   `json:"risk"`
	Evidence                             []string `json:"evidence"`
}

type trafficGatewayGatewayRecommendation struct {
	Status           string   `json:"status"`
	Level            string   `json:"level"`
	Title            string   `json:"title"`
	Message          string   `json:"message"`
	Reasons          []string `json:"reasons"`
	CanUseIngress    bool     `json:"canUseIngress"`
	PreferGatewayAPI bool     `json:"preferGatewayApi"`
}

type trafficGatewayReport struct {
	ClusterName           string                                `json:"clusterName"`
	ClusterID             uint64                                `json:"clusterId"`
	ScanID                string                                `json:"scanId"`
	SnapshotTime          string                                `json:"snapshotTime"`
	Status                string                                `json:"status"`
	Mode                  string                                `json:"mode"`
	Metrics               trafficGatewayMetrics                 `json:"metrics"`
	RiskSummary           map[string]int                        `json:"riskSummary"`
	ActionSummary         trafficGatewayActionSummary           `json:"actionSummary"`
	GatewayRecommendation trafficGatewayGatewayRecommendation   `json:"gatewayRecommendation"`
	ControllerSummary     []trafficGatewayControllerMatrixRow   `json:"controllerSummary"`
	IngressSummary        map[string]int                        `json:"ingressSummary"`
	GatewayAPISummary     map[string]int                        `json:"gatewayApiSummary"`
	ExposureRiskSummary   map[string]int                        `json:"exposureRiskSummary"`
	TLSRiskSummary        map[string]int                        `json:"tlsRiskSummary"`
	RouteConflictSummary  map[string]int                        `json:"routeConflictSummary"`
	AnnotationRiskSummary map[string]int                        `json:"annotationRiskSummary"`
	Diagnostics           []trafficGatewayDiagnostic            `json:"diagnostics"`
	ActionedDiagnostics   []trafficGatewayDiagnostic            `json:"actionedDiagnostics"`
	PermissionWarnings    []trafficGatewayPermissionWarn        `json:"permissionWarnings"`
	Observability         trafficGatewayObservability           `json:"observability"`
	APIGatewayPlugins     trafficGatewayAPIGatewayPlugins       `json:"apiGatewayPlugins"`
	CloudLBInference      trafficGatewayCloudLBInferenceSummary `json:"cloudLBInferenceSummary"`
}

type trafficGatewayTopologyResponse struct {
	SchemaVersion       string                         `json:"schemaVersion"`
	ScanID              string                         `json:"scanId"`
	SnapshotTime        string                         `json:"snapshotTime"`
	Root                trafficGatewayResourceRef      `json:"root"`
	Nodes               []trafficGatewayTopologyNode   `json:"nodes"`
	Edges               []trafficGatewayTopologyEdge   `json:"edges"`
	Diagnostics         []trafficGatewayDiagnostic     `json:"diagnostics"`
	DegradedPermissions []trafficGatewayPermissionWarn `json:"degradedPermissions"`
}

type trafficGatewayTopologyNode struct {
	ID        string                 `json:"id"`
	Kind      string                 `json:"kind"`
	Namespace string                 `json:"namespace,omitempty"`
	Name      string                 `json:"name"`
	Title     string                 `json:"title"`
	Health    string                 `json:"health"`
	RiskLevel string                 `json:"riskLevel"`
	Exposure  trafficGatewayExposure `json:"exposure,omitempty"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
}

type trafficGatewayTopologyEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type"`
	Label  string `json:"label,omitempty"`
}

type trafficGatewayLogLinksSummary struct {
	Status             string `json:"status"`
	Matched            int    `json:"matched"`
	PartialMatched     int    `json:"partialMatched"`
	MultipleCandidates int    `json:"multipleCandidates"`
	NotConfigured      int    `json:"notConfigured"`
	LowConfidence      int    `json:"lowConfidence"`
	Message            string `json:"message,omitempty"`
}

type trafficGatewayLogLinkResponse struct {
	ScanID         string                         `json:"scanId,omitempty"`
	SnapshotTime   string                         `json:"snapshotTime,omitempty"`
	ResourceRef    trafficGatewayAffectedResource `json:"resourceRef,omitempty"`
	Host           string                         `json:"host,omitempty"`
	Status         string                         `json:"status"`
	Confidence     string                         `json:"confidence"`
	MatchedSources []trafficGatewayLogLinkSource  `json:"matchedSources"`
	Candidates     []trafficGatewayLogLinkSource  `json:"candidates"`
	Warnings       []string                       `json:"warnings"`
	Summary        trafficGatewayLogLinksSummary  `json:"summary,omitempty"`
}

type trafficGatewayLogLinkSource struct {
	SourceID       string   `json:"sourceId"`
	SourceType     string   `json:"sourceType"`
	Parser         string   `json:"parser"`
	ControllerType string   `json:"controllerType"`
	Namespace      string   `json:"namespace,omitempty"`
	Workload       string   `json:"workload,omitempty"`
	IngressName    string   `json:"ingressName,omitempty"`
	Evidence       []string `json:"evidence"`
	JumpURL        string   `json:"jumpUrl"`
}

type trafficGatewayIntegrations struct {
	CertManager trafficGatewayCertManagerSummary `json:"certManager"`
	ExternalDNS trafficGatewayExternalDNSSummary `json:"externalDns"`
	Metrics     trafficGatewayMetricsIntegration `json:"metrics"`
	APIGateway  trafficGatewayAPIGatewayPlugins  `json:"apiGateway"`
	Envoy       trafficGatewayEnvoySummary       `json:"envoy"`
}

type trafficGatewayCertManagerSummary struct {
	Available          bool                            `json:"available"`
	Version            string                          `json:"version"`
	Certificates       trafficGatewayCertificateCounts `json:"certificates"`
	Issuers            map[string]int                  `json:"issuers"`
	LinkedTLSSecrets   int                             `json:"linkedTlsSecrets"`
	UnlinkedTLSSecrets int                             `json:"unlinkedTlsSecrets"`
	Links              []trafficGatewayCertificateLink `json:"links,omitempty"`
	Diagnostics        []trafficGatewayDiagnostic      `json:"diagnostics"`
	PermissionWarnings []trafficGatewayPermissionWarn  `json:"permissionWarnings,omitempty"`
}

type trafficGatewayCertificateCounts struct {
	Total        int `json:"total"`
	Ready        int `json:"ready"`
	NotReady     int `json:"notReady"`
	ExpiringSoon int `json:"expiringSoon"`
}

type trafficGatewayCertificateLink struct {
	TLSSecret   trafficGatewayResourceRef `json:"tlsSecret"`
	Certificate trafficGatewayResourceRef `json:"certificate"`
	IssuerRef   trafficGatewayResourceRef `json:"issuerRef"`
	Ready       bool                      `json:"ready"`
	NotAfter    string                    `json:"notAfter,omitempty"`
	RenewalTime string                    `json:"renewalTime,omitempty"`
}

type trafficGatewayExternalDNSSummary struct {
	Available          bool                                `json:"available"`
	Instances          []trafficGatewayExternalDNSInstance `json:"instances"`
	SupportsIngress    bool                                `json:"supportsIngress"`
	SupportsGatewayAPI bool                                `json:"supportsGatewayApi"`
	LinkedHosts        int                                 `json:"linkedHosts"`
	UnmanagedHosts     int                                 `json:"unmanagedHosts"`
	Diagnostics        []trafficGatewayDiagnostic          `json:"diagnostics"`
}

type trafficGatewayExternalDNSInstance struct {
	Namespace  string   `json:"namespace"`
	Name       string   `json:"name"`
	Provider   string   `json:"provider"`
	Sources    []string `json:"sources"`
	Confidence string   `json:"confidence"`
	Evidence   []string `json:"evidence"`
}

type trafficGatewayMetricsIntegration struct {
	Available            bool                                  `json:"available"`
	OperatorDetected     bool                                  `json:"operatorDetected"`
	ServiceMonitors      int                                   `json:"serviceMonitors"`
	PodMonitors          int                                   `json:"podMonitors"`
	MatchedControllers   int                                   `json:"matchedControllers"`
	UnmatchedControllers int                                   `json:"unmatchedControllers"`
	Resources            []trafficGatewayMetricResourceSummary `json:"resources"`
	Diagnostics          []trafficGatewayDiagnostic            `json:"diagnostics"`
}

type trafficGatewayMetricResourceSummary struct {
	ControllerType string `json:"controllerType"`
	Namespace      string `json:"namespace"`
	Name           string `json:"name"`
	MetricsStatus  string `json:"metricsStatus"`
	Confidence     string `json:"confidence"`
	ServiceMonitor string `json:"serviceMonitor,omitempty"`
	PodMonitor     string `json:"podMonitor,omitempty"`
	MetricsPort    string `json:"metricsPort,omitempty"`
	JumpURL        string `json:"jumpUrl,omitempty"`
}

type trafficGatewayEnvoySummary struct {
	Controllers []trafficGatewayEnvoyControllerSummary `json:"controllers"`
	Diagnostics []trafficGatewayDiagnostic             `json:"diagnostics"`
}

type trafficGatewayEnvoyControllerSummary struct {
	ControllerType string                 `json:"controllerType"`
	ControlPlane   map[string]interface{} `json:"controlPlane"`
	DataPlane      map[string]interface{} `json:"dataPlane"`
	Resources      map[string]int         `json:"resources"`
}

type trafficGatewayDiscoveredResource struct {
	Key        string
	Group      string
	Version    string
	Resource   string
	Kind       string
	Namespaced bool
}

type trafficGatewayListQuery struct {
	Page           int
	PageSize       int
	Namespace      string
	Keyword        string
	Health         string
	RiskLevel      string
	ControllerType string
	Exposure       string
	Compatibility  string
	SortBy         string
	SortOrder      string
	ScanID         string
	Severity       string
	Category       string
	RuleID         string
	ActionState    string
}

func (h *AddonHandler) trafficGatewayAddonItem(ctx context.Context, clusterID uint, now time.Time) (addonItem, error) {
	item := addonItem{
		Key:       addonKeyTrafficGateway,
		Name:      addonNameTrafficGateway,
		Category:  "network",
		Route:     "/kubernetes/addons/traffic-gateway",
		Status:    addonStatusNotConfigured,
		Mode:      trafficGatewayModeReadonly,
		Namespace: "",
		Version:   trafficGatewayVersion,
		Summary: addonSummary{
			Provider: "readonly",
		},
		Capabilities: addonCapabilities{
			Targets: true,
			Logging: true,
			Query:   true,
		},
		FeatureFlags: phaseOneFeatureFlags(),
		Actions: map[string]bool{
			"detect":    true,
			"install":   false,
			"uninstall": false,
			"migrate":   false,
		},
	}

	var addon k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyTrafficGateway).
		First(&addon).Error
	if err == nil {
		item.Status = addon.Status
		item.Mode = firstNonEmpty(addon.Mode, trafficGatewayModeReadonly)
		if addon.Namespace != nil {
			item.Namespace = *addon.Namespace
		}
		if addon.Version != nil {
			item.Version = *addon.Version
		}
		if addon.LastDetectedAt != nil {
			item.LastDetectedAt = addon.LastDetectedAt.Format(time.RFC3339)
		}
		var summary map[string]interface{}
		if json.Unmarshal([]byte(addon.SummaryJSON), &summary) == nil {
			item.Summary.LastError = trafficStringFromAny(summary["lastError"])
			item.Summary.Provider = "readonly"
			if v, ok := summary["ingressCount"].(float64); ok {
				item.Summary.MetricsAPI = fmt.Sprintf("Ingress %d", int(v))
			}
			if v, ok := summary["diagnosticCount"].(float64); ok && v > 0 {
				item.Summary.Alerts = fmt.Sprintf("诊断 %d", int(v))
			}
			if v, ok := summary["ingressNginxRiskCount"].(float64); ok && v > 0 {
				item.Summary.Collector = fmt.Sprintf("ingress-nginx 风险 %d", int(v))
			}
		}
		return item, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return item, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	item.LastDetectedAt = now.Format(time.RFC3339)
	return item, nil
}

func (h *AddonHandler) GetTrafficGatewayStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	item, err := h.trafficGatewayAddonItem(c.Request.Context(), clusterID, time.Now())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": http.StatusServiceUnavailable, "message": "读取入口流量治理状态失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": item})
}

func (h *AddonHandler) DetectTrafficGateway(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	if err := h.saveTrafficGatewayAddonState(c.Request.Context(), state); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存入口流量治理状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"scanId":       state.ScanID,
		"status":       state.LastScan.Status,
		"snapshotTime": state.SnapshotTime,
		"lastScan":     state.LastScan,
		"metrics":      state.Metrics,
		"riskSummary":  state.RiskSummary,
	}})
}

func (h *AddonHandler) GetTrafficGatewayLatestScan(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	var addon k8smodel.ClusterAddon
	if err := h.db.WithContext(c.Request.Context()).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyTrafficGateway).First(&addon).Error; err != nil {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": nil})
		return
	}
	var summary map[string]interface{}
	_ = json.Unmarshal([]byte(addon.SummaryJSON), &summary)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": summary["lastScan"]})
}

func (h *AddonHandler) GetTrafficGatewayScan(c *gin.Context) {
	h.GetTrafficGatewayLatestScan(c)
}

func (h *AddonHandler) GetTrafficGatewayOverview(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": state})
}

// GetTrafficGatewayWorkbenchOverview reads an immutable P6 snapshot. A GET must
// never turn into live Kubernetes collection.
func (h *AddonHandler) GetTrafficGatewayWorkbenchOverview(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	state, err := h.loadTrafficGovernanceSnapshot(c.Request.Context(), clusterID, c.Query("scanId"))
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	h.writeTrafficGovernanceSnapshot(c, state)
}

func (h *AddonHandler) GetTrafficGatewayControllers(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	query := parseTrafficGatewayListQuery(c)
	items := filterTrafficControllers(state.Controllers, query)
	total, pageItems := paginateTrafficItems(items, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"scanId":       state.ScanID,
		"snapshotTime": state.SnapshotTime,
		"total":        total,
		"page":         query.Page,
		"pageSize":     query.PageSize,
		"items":        pageItems,
	}})
}

func (h *AddonHandler) GetTrafficGatewayIngresses(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	query := parseTrafficGatewayListQuery(c)
	items := filterTrafficIngresses(state.Ingresses, query)
	total, pageItems := paginateTrafficItems(items, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"scanId":       state.ScanID,
		"snapshotTime": state.SnapshotTime,
		"total":        total,
		"page":         query.Page,
		"pageSize":     query.PageSize,
		"items":        pageItems,
	}})
}

func (h *AddonHandler) GetTrafficGatewayAPIResources(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	query := parseTrafficGatewayListQuery(c)
	items := filterTrafficGatewayAPIResources(state.GatewayAPIResources, query)
	total, pageItems := paginateTrafficItems(items, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"scanId":       state.ScanID,
		"snapshotTime": state.SnapshotTime,
		"total":        total,
		"page":         query.Page,
		"pageSize":     query.PageSize,
		"items":        pageItems,
	}})
}

func (h *AddonHandler) GetTrafficGatewayDiagnostics(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	query := parseTrafficGatewayListQuery(c)
	items := filterTrafficDiagnostics(state.Diagnostics, query)
	total, pageItems := paginateTrafficItems(items, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"scanId":       state.ScanID,
		"snapshotTime": state.SnapshotTime,
		"total":        total,
		"page":         query.Page,
		"pageSize":     query.PageSize,
		"items":        pageItems,
	}})
}

func (h *AddonHandler) GetTrafficGatewayTopology(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	root := trafficGatewayResourceRef{Kind: "Cluster", Name: h.trafficGatewayClusterName(c.Request.Context(), uint(state.ClusterID))}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": buildTrafficGatewayTopology(state, root, "")})
}

func (h *AddonHandler) GetTrafficGatewayWorkbenchTopology(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	root, host, focused, err := parseTrafficGovernanceTopologyFocus(c)
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	state, err := h.loadTrafficGovernanceSnapshot(c.Request.Context(), clusterID, c.Query("scanId"))
	if err != nil {
		writeTrafficGovernanceSnapshotError(c, err)
		return
	}
	if !focused {
		root = trafficGatewayResourceRef{Kind: "Cluster", Name: h.trafficGatewayClusterName(c.Request.Context(), uint(state.ClusterID))}
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": buildTrafficGatewayTopology(state, root, host)})
}

func parseTrafficGovernanceTopologyFocus(c *gin.Context) (trafficGatewayResourceRef, string, bool, error) {
	host := strings.TrimSpace(c.Query("host"))
	if host != "" {
		if len(host) > 253 || strings.ContainsAny(host, "\x00\r\n") {
			return trafficGatewayResourceRef{}, "", false, fmt.Errorf("%w: invalid host", errTrafficGovernanceQueryInvalid)
		}
		return trafficGatewayResourceRef{Kind: "Host", Name: host}, host, true, nil
	}
	rawKind := strings.TrimSpace(c.Query("kind"))
	name := strings.TrimSpace(c.Query("name"))
	namespace := strings.TrimSpace(c.Query("namespace"))
	if rawKind == "" && name == "" && namespace == "" {
		return trafficGatewayResourceRef{}, "", false, nil
	}
	kind := map[string]string{
		"ingress":   "Ingress",
		"gateway":   "Gateway",
		"httproute": "HTTPRoute",
	}[strings.ToLower(rawKind)]
	if kind == "" || name == "" || len(name) > 253 || len(namespace) > 253 ||
		strings.ContainsAny(name+namespace, "\x00\r\n") {
		return trafficGatewayResourceRef{}, "", false, fmt.Errorf("%w: invalid topology focus", errTrafficGovernanceQueryInvalid)
	}
	return trafficGatewayResourceRef{Kind: kind, Namespace: namespace, Name: name}, "", true, nil
}

func (h *AddonHandler) GetTrafficGatewayIngressTopology(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	root := trafficGatewayResourceRef{Kind: "Ingress", Namespace: c.Param("namespace"), Name: c.Param("name")}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": buildTrafficGatewayTopology(state, root, "")})
}

func (h *AddonHandler) GetTrafficGatewayGatewayTopology(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	root := trafficGatewayResourceRef{Kind: "Gateway", Namespace: c.Param("namespace"), Name: c.Param("name")}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": buildTrafficGatewayTopology(state, root, "")})
}

func (h *AddonHandler) GetTrafficGatewayHTTPRouteTopology(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	root := trafficGatewayResourceRef{Kind: "HTTPRoute", Namespace: c.Param("namespace"), Name: c.Param("name")}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": buildTrafficGatewayTopology(state, root, "")})
}

func (h *AddonHandler) GetTrafficGatewayHostTopology(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	host := strings.TrimSpace(c.Query("host"))
	root := trafficGatewayResourceRef{Kind: "Host", Name: host}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": buildTrafficGatewayTopology(state, root, host)})
}

func (h *AddonHandler) GetTrafficGatewayLogLinks(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": trafficGatewayLogLinkResponse{
		ScanID:       state.ScanID,
		SnapshotTime: state.SnapshotTime,
		Status:       state.LogLinksSummary.Status,
		Confidence:   trafficLogSummaryConfidence(state.LogLinksSummary),
		Summary:      state.LogLinksSummary,
	}})
}

func (h *AddonHandler) GetTrafficGatewayLogLinksResource(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	ref := trafficGatewayAffectedResource{
		Kind:      strings.TrimSpace(c.Query("kind")),
		Namespace: strings.TrimSpace(c.Query("namespace")),
		Name:      strings.TrimSpace(c.Query("name")),
	}
	host := strings.TrimSpace(c.Query("host"))
	response := h.trafficGatewayLogLinkForResource(c.Request.Context(), uint(state.ClusterID), state, ref, host)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": response})
}

func (h *AddonHandler) GetTrafficGatewayLogLinksHost(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	host := strings.TrimSpace(c.Query("host"))
	response := h.trafficGatewayLogLinkForResource(c.Request.Context(), uint(state.ClusterID), state, trafficGatewayAffectedResource{Kind: "Host", Name: host}, host)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": response})
}

func (h *AddonHandler) GetTrafficGatewayCertManagerIntegration(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": state.Integrations.CertManager})
}

func (h *AddonHandler) GetTrafficGatewayCertManagerCertificates(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": state.Integrations.CertManager.Links})
}

func (h *AddonHandler) GetTrafficGatewayExternalDNSIntegration(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": state.Integrations.ExternalDNS})
}

func (h *AddonHandler) GetTrafficGatewayMetricsSummary(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": state.Integrations.Metrics})
}

func (h *AddonHandler) GetTrafficGatewayMetricsResource(c *gin.Context) {
	state, ok := h.collectTrafficGatewayStateForRequest(c)
	if !ok {
		return
	}
	kind := strings.TrimSpace(c.Query("kind"))
	namespace := strings.TrimSpace(c.Query("namespace"))
	name := strings.TrimSpace(c.Query("name"))
	items := make([]trafficGatewayMetricResourceSummary, 0)
	for _, item := range state.Integrations.Metrics.Resources {
		if kind != "" && !strings.EqualFold(kind, "Controller") {
			continue
		}
		if namespace != "" && item.Namespace != namespace {
			continue
		}
		if name != "" && item.Name != name {
			continue
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": items})
}

type trafficGatewayDiagnosticActionRequest struct {
	Fingerprint string                           `json:"fingerprint"`
	RuleID      string                           `json:"ruleId"`
	ResourceRef []trafficGatewayAffectedResource `json:"resourceRef"`
	Action      string                           `json:"action"`
	Reason      string                           `json:"reason"`
	ExpiresAt   string                           `json:"expiresAt"`
}

type trafficGatewayDiagnosticActionItem struct {
	ID          uint64                           `json:"id"`
	ClusterID   uint64                           `json:"clusterId"`
	Fingerprint string                           `json:"fingerprint"`
	RuleID      string                           `json:"ruleId"`
	ResourceRef []trafficGatewayAffectedResource `json:"resourceRef"`
	Action      string                           `json:"action"`
	ActionState string                           `json:"actionState"`
	Reason      string                           `json:"reason"`
	Owner       string                           `json:"owner"`
	CreatedAt   string                           `json:"createdAt"`
	ExpiresAt   string                           `json:"expiresAt"`
	UpdatedAt   string                           `json:"updatedAt"`
}

func (h *AddonHandler) ListTrafficGatewayDiagnosticActions(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	if err := h.ensureTrafficGatewayGovernanceTables(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "初始化入口流量治理内部表失败: " + err.Error()})
		return
	}
	query := parseTrafficGatewayListQuery(c)
	dbQuery := h.db.WithContext(c.Request.Context()).Model(&k8smodel.TrafficGatewayDiagnosticAction{}).Where("cluster_id = ?", clusterID)
	if query.RuleID != "" {
		dbQuery = dbQuery.Where("rule_id = ?", query.RuleID)
	}
	if query.Keyword != "" {
		like := "%" + query.Keyword + "%"
		dbQuery = dbQuery.Where("fingerprint LIKE ? OR rule_id LIKE ? OR reason LIKE ? OR owner LIKE ?", like, like, like, like)
	}
	var records []k8smodel.TrafficGatewayDiagnosticAction
	if err := dbQuery.Order("updated_at DESC, id DESC").Find(&records).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取诊断动作失败: " + err.Error()})
		return
	}
	items := make([]trafficGatewayDiagnosticActionItem, 0, len(records))
	now := time.Now()
	for _, record := range records {
		state := trafficDiagnosticActionState(record.Action, record.ExpiresAt, now)
		if query.ActionState != "" && state != query.ActionState {
			continue
		}
		items = append(items, trafficGatewayDiagnosticActionFromModel(record, now))
	}
	total, pageItems := paginateTrafficItems(items, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"total": total, "page": query.Page, "pageSize": query.PageSize, "items": pageItems,
	}})
}

func (h *AddonHandler) CreateTrafficGatewayDiagnosticAction(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req trafficGatewayDiagnosticActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求体无效: " + err.Error()})
		return
	}
	record, err := h.upsertTrafficGatewayDiagnosticAction(c, clusterID, userID, req, 0)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": trafficGatewayDiagnosticActionFromModel(*record, time.Now())})
}

func (h *AddonHandler) UpdateTrafficGatewayDiagnosticAction(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	actionID, err := strconv.ParseUint(c.Param("actionId"), 10, 64)
	if err != nil || actionID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的诊断动作ID"})
		return
	}
	var req trafficGatewayDiagnosticActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求体无效: " + err.Error()})
		return
	}
	record, err := h.upsertTrafficGatewayDiagnosticAction(c, clusterID, userID, req, actionID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": trafficGatewayDiagnosticActionFromModel(*record, time.Now())})
}

func (h *AddonHandler) DeleteTrafficGatewayDiagnosticAction(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	actionID, err := strconv.ParseUint(c.Param("actionId"), 10, 64)
	if err != nil || actionID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的诊断动作ID"})
		return
	}
	if err := h.ensureTrafficGatewayGovernanceTables(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "初始化入口流量治理内部表失败: " + err.Error()})
		return
	}
	var record k8smodel.TrafficGatewayDiagnosticAction
	if err := h.db.WithContext(c.Request.Context()).Where("id = ? AND cluster_id = ?", actionID, clusterID).First(&record).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "诊断动作不存在"})
		return
	}
	if err := h.db.WithContext(c.Request.Context()).Delete(&record).Error; err != nil {
		h.recordTrafficGatewayAudit(c, clusterID, "diagnostic_action_delete", actionID, record.Fingerprint, record.RuleID, "failed", err.Error(), record)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "删除诊断动作失败: " + err.Error()})
		return
	}
	_ = userID
	h.recordTrafficGatewayAudit(c, clusterID, "diagnostic_action_delete", actionID, record.Fingerprint, record.RuleID, "success", "", record)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"id": actionID}})
}

func (h *AddonHandler) ExportTrafficGatewayReport(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "json")))
	if format == "md" {
		format = "markdown"
	}
	if format != "json" && format != "markdown" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "报告格式仅支持 json 或 markdown"})
		return
	}
	state, err := h.collectTrafficGatewayState(c.Request.Context(), clusterID, userID)
	if err != nil {
		if strings.Contains(err.Error(), "尚未申请") || strings.Contains(err.Error(), "凭据") {
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "您尚未申请该集群的访问凭据，请在集群管理页面申请 kubeconfig 后再访问"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "入口流量治理扫描失败: " + err.Error()})
		return
	}
	reportRecord := h.startTrafficGatewayReportExport(c, clusterID, state.ScanID, format, len(state.Diagnostics))
	clusterName := h.trafficGatewayClusterName(c.Request.Context(), clusterID)
	report := buildTrafficGatewayReport(clusterName, state)
	var payload []byte
	var contentType string
	var filename string
	if format == "markdown" {
		payload = []byte(trafficGatewayReportMarkdown(report))
		contentType = "text/markdown; charset=utf-8"
		filename = fmt.Sprintf("traffic-gateway-%s.md", state.ScanID)
	} else {
		payload, err = trafficGatewayReportJSON(report)
		contentType = "application/json; charset=utf-8"
		filename = fmt.Sprintf("traffic-gateway-%s.json", state.ScanID)
	}
	if err != nil {
		h.finishTrafficGatewayReportExport(c.Request.Context(), reportRecord, "failed", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成诊断报告失败: " + err.Error()})
		return
	}
	h.finishTrafficGatewayReportExport(c.Request.Context(), reportRecord, "success", "")
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Data(http.StatusOK, contentType, payload)
}

func (h *AddonHandler) ensureTrafficGatewayGovernanceTables(ctx context.Context) error {
	if h == nil || h.db == nil {
		return nil
	}
	return h.db.WithContext(ctx).AutoMigrate(
		&k8smodel.TrafficGatewayDiagnosticAction{},
		&k8smodel.TrafficGatewayAudit{},
		&k8smodel.TrafficGatewayReportExport{},
	)
}

func trafficDiagnosticActionState(action string, expiresAt time.Time, now time.Time) string {
	if action == "" {
		return "active"
	}
	if !expiresAt.IsZero() && !now.Before(expiresAt) {
		return "expired"
	}
	switch action {
	case "acknowledged", "ignored":
		return action
	default:
		return "active"
	}
}

func trafficGatewayDiagnosticActionFromModel(record k8smodel.TrafficGatewayDiagnosticAction, now time.Time) trafficGatewayDiagnosticActionItem {
	var resourceRef []trafficGatewayAffectedResource
	_ = json.Unmarshal([]byte(record.ResourceRefJSON), &resourceRef)
	return trafficGatewayDiagnosticActionItem{
		ID:          record.ID,
		ClusterID:   record.ClusterID,
		Fingerprint: record.Fingerprint,
		RuleID:      record.RuleID,
		ResourceRef: resourceRef,
		Action:      record.Action,
		ActionState: trafficDiagnosticActionState(record.Action, record.ExpiresAt, now),
		Reason:      record.Reason,
		Owner:       record.Owner,
		CreatedAt:   record.CreatedAt.Format(time.RFC3339),
		ExpiresAt:   record.ExpiresAt.Format(time.RFC3339),
		UpdatedAt:   record.UpdatedAt.Format(time.RFC3339),
	}
}

func (h *AddonHandler) upsertTrafficGatewayDiagnosticAction(c *gin.Context, clusterID uint, userID uint, req trafficGatewayDiagnosticActionRequest, actionID uint64) (*k8smodel.TrafficGatewayDiagnosticAction, error) {
	if err := h.ensureTrafficGatewayGovernanceTables(c.Request.Context()); err != nil {
		return nil, fmt.Errorf("初始化入口流量治理内部表失败: %w", err)
	}
	req.Fingerprint = strings.TrimSpace(req.Fingerprint)
	req.RuleID = strings.TrimSpace(req.RuleID)
	req.Action = strings.TrimSpace(req.Action)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Fingerprint == "" {
		return nil, fmt.Errorf("fingerprint 不能为空")
	}
	if req.RuleID == "" {
		return nil, fmt.Errorf("ruleId 不能为空")
	}
	if req.Action != "acknowledged" && req.Action != "ignored" {
		return nil, fmt.Errorf("action 仅支持 acknowledged 或 ignored")
	}
	if req.Reason == "" {
		return nil, fmt.Errorf("原因不能为空")
	}
	if len(req.ResourceRef) == 0 {
		return nil, fmt.Errorf("resourceRef 不能为空")
	}
	expiresAt, err := parseTrafficGatewayExpiresAt(req.ExpiresAt)
	if err != nil {
		return nil, err
	}
	if !expiresAt.After(time.Now()) {
		return nil, fmt.Errorf("expiresAt 必须晚于当前时间")
	}
	resourceRefJSON, _ := json.Marshal(req.ResourceRef)
	now := time.Now()
	owner := currentKubernetesUsername(c)
	if owner == "" {
		owner = fmt.Sprintf("user-%d", userID)
	}
	record := k8smodel.TrafficGatewayDiagnosticAction{}
	db := h.db.WithContext(c.Request.Context())
	if actionID > 0 {
		if err := db.Where("id = ? AND cluster_id = ?", actionID, clusterID).First(&record).Error; err != nil {
			return nil, fmt.Errorf("诊断动作不存在")
		}
	} else if err := db.Where("cluster_id = ? AND fingerprint = ?", clusterID, req.Fingerprint).First(&record).Error; err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	if record.ID == 0 {
		record.ClusterID = uint64(clusterID)
		record.Fingerprint = req.Fingerprint
		record.CreatedAt = now
	}
	record.RuleID = req.RuleID
	record.ResourceRefJSON = string(resourceRefJSON)
	record.Action = req.Action
	record.Reason = req.Reason
	record.Owner = owner
	record.OperatorID = uint64(userID)
	record.ExpiresAt = expiresAt
	record.UpdatedAt = now
	if err := db.Save(&record).Error; err != nil {
		h.recordTrafficGatewayAudit(c, clusterID, "diagnostic_action_upsert", actionID, req.Fingerprint, req.RuleID, "failed", err.Error(), req)
		return nil, err
	}
	h.recordTrafficGatewayAudit(c, clusterID, "diagnostic_action_upsert", record.ID, record.Fingerprint, record.RuleID, "success", "", req)
	return &record, nil
}

func parseTrafficGatewayExpiresAt(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("expiresAt 不能为空")
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, nil
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return parsed, nil
	}
	if parsed, err := time.Parse("2006-01-02", value); err == nil {
		return parsed.Add(24*time.Hour - time.Second), nil
	}
	return time.Time{}, fmt.Errorf("expiresAt 格式无效")
}

func (h *AddonHandler) recordTrafficGatewayAudit(c *gin.Context, clusterID uint, action string, targetID uint64, fingerprint, ruleID, result, message string, request interface{}) {
	if h == nil || h.db == nil {
		return
	}
	requestJSON, _ := json.Marshal(request)
	userID, _ := GetCurrentUserID(c)
	_ = h.ensureTrafficGatewayGovernanceTables(c.Request.Context())
	audit := k8smodel.TrafficGatewayAudit{
		ClusterID:   uint64(clusterID),
		Action:      action,
		TargetID:    targetID,
		Fingerprint: fingerprint,
		RuleID:      ruleID,
		RequestJSON: string(requestJSON),
		Result:      result,
		Message:     message,
		OperatorID:  uint64(userID),
		Operator:    currentKubernetesUsername(c),
		ClientIP:    c.ClientIP(),
		CreatedAt:   time.Now(),
	}
	_ = h.db.WithContext(c.Request.Context()).Create(&audit).Error
}

func (h *AddonHandler) applyTrafficDiagnosticActions(ctx context.Context, clusterID uint64, diagnostics []trafficGatewayDiagnostic) trafficGatewayActionSummary {
	if h == nil || h.db == nil || len(diagnostics) == 0 {
		return applyTrafficDiagnosticActionRecords(diagnostics, nil, time.Now())
	}
	if err := h.ensureTrafficGatewayGovernanceTables(ctx); err != nil {
		return applyTrafficDiagnosticActionRecords(diagnostics, nil, time.Now())
	}
	fingerprints := make([]string, 0, len(diagnostics))
	seen := make(map[string]bool)
	for _, diag := range diagnostics {
		if diag.Fingerprint == "" || seen[diag.Fingerprint] {
			continue
		}
		seen[diag.Fingerprint] = true
		fingerprints = append(fingerprints, diag.Fingerprint)
	}
	if len(fingerprints) == 0 {
		return applyTrafficDiagnosticActionRecords(diagnostics, nil, time.Now())
	}
	var records []k8smodel.TrafficGatewayDiagnosticAction
	if err := h.db.WithContext(ctx).Where("cluster_id = ? AND fingerprint IN ?", clusterID, fingerprints).Find(&records).Error; err != nil {
		return applyTrafficDiagnosticActionRecords(diagnostics, nil, time.Now())
	}
	return applyTrafficDiagnosticActionRecords(diagnostics, records, time.Now())
}

func applyTrafficDiagnosticActionRecords(diagnostics []trafficGatewayDiagnostic, records []k8smodel.TrafficGatewayDiagnosticAction, now time.Time) trafficGatewayActionSummary {
	recordByFingerprint := make(map[string]k8smodel.TrafficGatewayDiagnosticAction)
	for _, record := range records {
		if record.Fingerprint == "" {
			continue
		}
		recordByFingerprint[record.Fingerprint] = record
	}
	summary := trafficGatewayActionSummary{}
	expiringBefore := now.Add(7 * 24 * time.Hour)
	for i := range diagnostics {
		diagnostics[i].ActionState = "active"
		diagnostics[i].Ignored = false
		diagnostics[i].AcceptedRisk = false
		diagnostics[i].ActionID = 0
		diagnostics[i].ActionReason = ""
		diagnostics[i].ActionOwner = ""
		diagnostics[i].ActionExpiresAt = ""
		record, ok := recordByFingerprint[diagnostics[i].Fingerprint]
		if !ok {
			summary.ActiveCount++
			continue
		}
		state := trafficDiagnosticActionState(record.Action, record.ExpiresAt, now)
		diagnostics[i].ActionID = record.ID
		diagnostics[i].ActionState = state
		diagnostics[i].ActionReason = record.Reason
		diagnostics[i].ActionOwner = record.Owner
		diagnostics[i].ActionExpiresAt = record.ExpiresAt.Format(time.RFC3339)
		switch state {
		case "acknowledged":
			diagnostics[i].AcceptedRisk = true
			summary.AcknowledgedCount++
		case "ignored":
			diagnostics[i].Ignored = true
			summary.IgnoredCount++
			if !record.ExpiresAt.IsZero() && record.ExpiresAt.Before(expiringBefore) {
				summary.ExpiringSoonCount++
			}
		case "expired":
			summary.ExpiredCount++
		default:
			summary.ActiveCount++
		}
	}
	return summary
}

func (h *AddonHandler) startTrafficGatewayReportExport(c *gin.Context, clusterID uint, scanID, format string, diagnosticCount int) *k8smodel.TrafficGatewayReportExport {
	if h == nil || h.db == nil {
		return nil
	}
	if err := h.ensureTrafficGatewayGovernanceTables(c.Request.Context()); err != nil {
		return nil
	}
	userID, _ := GetCurrentUserID(c)
	now := time.Now()
	record := &k8smodel.TrafficGatewayReportExport{
		ClusterID:       uint64(clusterID),
		ScanID:          scanID,
		Format:          format,
		DiagnosticCount: diagnosticCount,
		Status:          "running",
		OperatorID:      uint64(userID),
		Operator:        currentKubernetesUsername(c),
		ClientIP:        c.ClientIP(),
		StartedAt:       now,
		CreatedAt:       now,
	}
	if err := h.db.WithContext(c.Request.Context()).Create(record).Error; err != nil {
		return nil
	}
	return record
}

func (h *AddonHandler) finishTrafficGatewayReportExport(ctx context.Context, record *k8smodel.TrafficGatewayReportExport, status, message string) {
	if h == nil || h.db == nil || record == nil || record.ID == 0 {
		return
	}
	finished := time.Now()
	_ = h.db.WithContext(ctx).Model(record).Updates(map[string]interface{}{
		"status":        status,
		"error_message": message,
		"finished_at":   &finished,
	}).Error
}

func (h *AddonHandler) trafficGatewayClusterName(ctx context.Context, clusterID uint) string {
	name := fmt.Sprintf("cluster-%d", clusterID)
	if h == nil || h.db == nil {
		return name
	}
	var cluster k8sdatamodels.Cluster
	if err := h.db.WithContext(ctx).First(&cluster, clusterID).Error; err != nil {
		return name
	}
	if cluster.Alias != "" {
		return cluster.Alias
	}
	if cluster.Name != "" {
		return cluster.Name
	}
	return name
}

func (h *AddonHandler) GetTrafficGatewayLogSource(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.collectTrafficGatewayObservability(c.Request.Context(), clusterID)})
}

func (h *AddonHandler) collectTrafficGatewayStateForRequest(c *gin.Context) (*trafficGatewayState, bool) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return nil, false
	}
	if !isCapabilityWorkbenchReadContext(c.Request.Context()) && !h.authorizeCapabilityWorkbenchRequest(c, clusterID) {
		return nil, false
	}
	state, err := h.collectTrafficGatewayState(c.Request.Context(), clusterID, 0)
	if err != nil {
		writeTrafficGatewayReadError(c, err)
		return nil, false
	}
	return state, true
}

func (h *AddonHandler) collectTrafficGatewayStateForCapabilityWorkbench(c *gin.Context) (*trafficGatewayState, bool) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return nil, false
	}
	if !isCapabilityWorkbenchReadContext(c.Request.Context()) && !h.authorizeCapabilityWorkbenchRequest(c, clusterID) {
		return nil, false
	}
	state, err := h.collectTrafficGatewayState(c.Request.Context(), clusterID, 0)
	if err != nil {
		writeTrafficGatewayReadError(c, err)
		return nil, false
	}
	return state, true
}

func (h *AddonHandler) collectTrafficGatewayState(ctx context.Context, clusterID uint, _ uint) (*trafficGatewayState, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	if executor.Kubernetes == nil || executor.Dynamic == nil {
		return nil, errors.New("traffic gateway read-only executor clients are unavailable")
	}
	return h.collectTrafficGatewayStateWithClients(ctx, clusterID, executor.Kubernetes, executor.Dynamic)
}

func writeTrafficGatewayReadError(c *gin.Context, err error) {
	status := http.StatusServiceUnavailable
	code := "READONLY_EXECUTOR_UNAVAILABLE"
	message := "只读观察身份不可用，无法确认流量治理状态"
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		status = http.StatusForbidden
		code = "READONLY_EXECUTOR_ACCESS_DENIED"
		message = "只读观察身份权限不足，无法读取流量治理状态"
	}
	c.JSON(status, gin.H{"code": status, "errorCode": code, "message": message})
}

func (h *AddonHandler) collectTrafficGatewayStateWithClients(
	ctx context.Context,
	clusterID uint,
	clientset *kubernetes.Clientset,
	dyn dynamic.Interface,
) (*trafficGatewayState, error) {
	if clientset == nil || dyn == nil {
		return nil, errors.New("traffic gateway readonly clients are unavailable")
	}
	started := time.Now().UTC()
	scanUID, err := capability.NewUID()
	if err != nil {
		return nil, fmt.Errorf("generate traffic governance scan id: %w", err)
	}
	scanID := "tg-" + scanUID

	warnings := make([]trafficGatewayPermissionWarn, 0)
	addWarn := func(resource string, err error) {
		if err == nil {
			return
		}
		warnings = append(warnings, trafficGatewayPermissionWarn{Resource: resource, Message: err.Error()})
	}

	ingressClasses, err := clientset.NetworkingV1().IngressClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("networking.k8s.io/ingressclasses", err)
		ingressClasses = &networkingv1.IngressClassList{}
	}
	ingresses, err := clientset.NetworkingV1().Ingresses(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("networking.k8s.io/ingresses", err)
		ingresses = &networkingv1.IngressList{}
	}
	services, err := clientset.CoreV1().Services(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("core/services", err)
		services = &corev1.ServiceList{}
	}
	endpoints, err := clientset.CoreV1().Endpoints(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("core/endpoints", err)
		endpoints = &corev1.EndpointsList{}
	}
	endpointSlices, err := clientset.DiscoveryV1().EndpointSlices(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("discovery.k8s.io/endpointslices", err)
		endpointSlices = &discoveryv1.EndpointSliceList{}
	}
	// Secret inventory is deliberately excluded from every capability/addon
	// workbench scan. TLS references are reported as unverified rather than
	// widening a shared observer into secret metadata access.
	secretReadable := false
	addWarn("core/secrets", errors.New("Secret metadata observation is disabled for capability workbenches"))
	deployments, err := clientset.AppsV1().Deployments(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("apps/deployments", err)
		deployments = &appsv1.DeploymentList{}
	}
	daemonSets, err := clientset.AppsV1().DaemonSets(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("apps/daemonsets", err)
		daemonSets = &appsv1.DaemonSetList{}
	}
	pods, err := clientset.CoreV1().Pods(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		addWarn("core/pods", err)
		pods = &corev1.PodList{}
	}

	customResources := discoverTrafficGatewayCustomResources(clientset)
	gatewayDiscovery, gatewayItems, gatewayDiagnostics := h.collectTrafficGatewayAPI(ctx, clientset, dyn, scanID, &warnings)
	apiGatewayPlugins, apiGatewayDiagnostics := h.collectAPIGatewayPlugins(ctx, dyn, customResources, scanID, &warnings, ingresses.Items, services.Items, gatewayItems)
	serviceMap := mapServices(services.Items)
	endpointReady := mapEndpointReady(endpoints.Items, endpointSlices.Items)
	secretMap := map[string]corev1.Secret{}
	ingressClassMap := mapIngressClasses(ingressClasses.Items)
	defaultIngressClass := defaultIngressClassName(ingressClasses.Items)
	observability := h.collectTrafficGatewayObservability(ctx, clusterID)

	controllers := identifyTrafficControllers(ingressClasses.Items, gatewayItems, deployments.Items, daemonSets.Items, pods.Items, services.Items, ingresses.Items, observability, customResources)
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	diagnostics = append(diagnostics, gatewayDiagnostics...)
	diagnostics = append(diagnostics, apiGatewayDiagnostics...)
	ingressItems := make([]trafficGatewayIngress, 0, len(ingresses.Items))
	for _, ing := range ingresses.Items {
		item, itemDiagnostics := buildTrafficIngressItem(scanID, ing, ingressClassMap, defaultIngressClass, serviceMap, endpointReady, secretMap, secretReadable, controllers)
		diagnostics = append(diagnostics, itemDiagnostics...)
		ingressItems = append(ingressItems, item)
	}
	routeDiagnostics := detectIngressRouteConflicts(scanID, ingressItems)
	diagnostics = append(diagnostics, routeDiagnostics...)
	gatewayRouteDiagnostics := detectGatewayRouteConflicts(scanID, ingressItems, gatewayItems)
	diagnostics = append(diagnostics, gatewayRouteDiagnostics...)
	for i := range controllers {
		fillTrafficControllerCounts(&controllers[i], ingressItems, gatewayItems)
	}
	diagnostics = append(diagnostics, bestEffortControllerDiagnostics(scanID, controllers)...)
	cloudDiagnostics := cloudLBDiagnosticsFromState(scanID, ingressItems, gatewayItems, controllers)
	diagnostics = append(diagnostics, cloudDiagnostics...)
	logLinksSummary, logDiagnostics := h.collectTrafficGatewayLogLinks(ctx, clusterID, scanID, ingressItems, gatewayItems, controllers)
	diagnostics = append(diagnostics, logDiagnostics...)
	integrations, integrationDiagnostics := h.collectTrafficGatewayIntegrations(ctx, dyn, customResources, scanID, &warnings, deployments.Items, daemonSets.Items, pods.Items, services.Items, ingressItems, gatewayItems, controllers, apiGatewayPlugins)
	diagnostics = append(diagnostics, integrationDiagnostics...)
	actionSummary := h.applyTrafficDiagnosticActions(ctx, uint64(clusterID), diagnostics)

	riskSummary := map[string]int{"critical": 0, "high": 0, "medium": 0, "low": 0, "info": 0}
	for _, diag := range diagnostics {
		riskSummary[strings.ToLower(diag.Severity)]++
	}
	controllerMatrix := buildTrafficControllerMatrix(controllers)
	gatewayRecommendation := buildTrafficGatewayRecommendation(gatewayDiscovery, gatewayItems, controllers)
	metrics := trafficGatewayMetrics{
		IngressCount:              len(ingressItems),
		IngressClassCount:         len(ingressClasses.Items),
		ControllerCount:           len(controllers),
		DiagnosticCount:           len(diagnostics),
		GatewayClassCount:         countGatewayKind(gatewayItems, "GatewayClass"),
		GatewayCount:              countGatewayKind(gatewayItems, "Gateway"),
		HTTPRouteCount:            countGatewayKind(gatewayItems, "HTTPRoute"),
		ReferenceGrantCount:       countGatewayKind(gatewayItems, "ReferenceGrant"),
		PublicEntryCount:          countIngressExposure(ingressItems, "Public"),
		TLSRiskCount:              countDiagnosticsByCategory(diagnostics, "TLS"),
		BackendRiskCount:          countDiagnosticsByCategory(diagnostics, "Backend"),
		IngressNginxRiskCount:     countIngressRiskReason(ingressItems, "ingress-nginx-retired"),
		P0ShouldDiagnosticCount:   countP0ShouldDiagnostics(diagnostics),
		BestEffortControllerCount: countControllersByRecognitionMode(controllers, "BestEffort"),
		AcknowledgedRiskCount:     actionSummary.AcknowledgedCount,
		IgnoredRiskCount:          actionSummary.IgnoredCount,
		ExpiringIgnoredCount:      actionSummary.ExpiringSoonCount,
		LogLinkMatchedCount:       logLinksSummary.Matched + logLinksSummary.PartialMatched,
		LogLinkUnmatchedCount:     logLinksSummary.NotConfigured + logLinksSummary.MultipleCandidates + logLinksSummary.LowConfidence,
		IntegrationIssueCount:     countIntegrationDiagnostics(integrationDiagnostics),
	}
	status := "Ready"
	if riskSummary["critical"] > 0 || riskSummary["high"] > 0 {
		status = "Warning"
	}
	if metrics.BackendRiskCount > 0 || !secretReadable {
		status = "Degraded"
	}
	finished := time.Now()
	lastScan := trafficGatewayScan{
		ScanID:     scanID,
		StartedAt:  started.Format(time.RFC3339),
		FinishedAt: finished.Format(time.RFC3339),
		DurationMs: finished.Sub(started).Milliseconds(),
		Status:     "Completed",
		Partial:    len(warnings) > 0,
		ResourceCounts: map[string]int{
			"ingresses":       metrics.IngressCount,
			"ingressClasses":  metrics.IngressClassCount,
			"gatewayClasses":  metrics.GatewayClassCount,
			"gateways":        metrics.GatewayCount,
			"httpRoutes":      metrics.HTTPRouteCount,
			"referenceGrants": metrics.ReferenceGrantCount,
			"controllers":     metrics.ControllerCount,
			"diagnostics":     metrics.DiagnosticCount,
		},
		RiskCounts:         riskSummary,
		NewIssues:          metrics.DiagnosticCount,
		ResolvedIssues:     0,
		PermissionWarnings: warnings,
	}
	return &trafficGatewayState{
		SchemaVersion:           capability.SchemaVersion,
		ClusterID:               uint64(clusterID),
		ScanID:                  scanID,
		SnapshotTime:            finished.Format(time.RFC3339),
		Status:                  status,
		Mode:                    trafficGatewayModeReadonly,
		GatewayAPIAvailable:     gatewayDiscovery.Installed,
		GatewayAPIDiscovery:     gatewayDiscovery,
		Metrics:                 metrics,
		RiskSummary:             riskSummary,
		LastScan:                lastScan,
		Controllers:             controllers,
		Ingresses:               ingressItems,
		GatewayAPIResources:     gatewayItems,
		Diagnostics:             diagnostics,
		Observability:           observability,
		APIGatewayPlugins:       apiGatewayPlugins,
		AnnotationRiskSummary:   annotationRiskSummary(ingressItems),
		CloudLBInferenceSummary: cloudLBInferenceSummaryFromDiagnostics(diagnostics),
		ActionSummary:           actionSummary,
		ControllerMatrix:        controllerMatrix,
		GatewayRecommendation:   gatewayRecommendation,
		LogLinksSummary:         logLinksSummary,
		Integrations:            integrations,
		PermissionWarnings:      warnings,
	}, nil
}

func (h *AddonHandler) saveTrafficGatewayAddonState(ctx context.Context, state *trafficGatewayState) error {
	configBytes, _ := json.Marshal(map[string]interface{}{
		"provider":            "mixed",
		"mode":                trafficGatewayModeReadonly,
		"gatewayApiAvailable": state.GatewayAPIAvailable,
		"gatewayApiDiscovery": state.GatewayAPIDiscovery,
		"controllers":         controllerTypes(state.Controllers),
		"observability": map[string]interface{}{
			"nginxSourceId": state.Observability.NginxSourceID,
			"logsEnabled":   state.Observability.LogsEnabled,
		},
		"logLinksSummary": state.LogLinksSummary,
		"integrations":    state.Integrations,
	})
	summaryBytes, _ := json.Marshal(map[string]interface{}{
		"ingressCount":              state.Metrics.IngressCount,
		"ingressClassCount":         state.Metrics.IngressClassCount,
		"gatewayClassCount":         state.Metrics.GatewayClassCount,
		"gatewayCount":              state.Metrics.GatewayCount,
		"httpRouteCount":            state.Metrics.HTTPRouteCount,
		"referenceGrantCount":       state.Metrics.ReferenceGrantCount,
		"controllerCount":           state.Metrics.ControllerCount,
		"publicEntryCount":          state.Metrics.PublicEntryCount,
		"tlsRiskCount":              state.Metrics.TLSRiskCount,
		"backendRiskCount":          state.Metrics.BackendRiskCount,
		"ingressNginxRiskCount":     state.Metrics.IngressNginxRiskCount,
		"diagnosticCount":           state.Metrics.DiagnosticCount,
		"p0ShouldDiagnosticCount":   state.Metrics.P0ShouldDiagnosticCount,
		"bestEffortControllerCount": state.Metrics.BestEffortControllerCount,
		"acknowledgedRiskCount":     state.Metrics.AcknowledgedRiskCount,
		"ignoredRiskCount":          state.Metrics.IgnoredRiskCount,
		"expiringIgnoredCount":      state.Metrics.ExpiringIgnoredCount,
		"actionSummary":             state.ActionSummary,
		"gatewayRecommendation":     state.GatewayRecommendation,
		"annotationRiskSummary":     state.AnnotationRiskSummary,
		"cloudLBInferenceSummary":   state.CloudLBInferenceSummary,
		"apiGatewayPluginSummary":   state.APIGatewayPlugins,
		"logLinksSummary":           state.LogLinksSummary,
		"integrations":              state.Integrations,
		"criticalCount":             state.RiskSummary["critical"],
		"highCount":                 state.RiskSummary["high"],
		"lastScan":                  state.LastScan,
		"lastError":                 "",
	})
	now := time.Now()
	version := trafficGatewayVersion
	var addon k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", state.ClusterID, addonKeyTrafficGateway).First(&addon).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	if err == gorm.ErrRecordNotFound {
		addon = k8smodel.ClusterAddon{
			ClusterID:            state.ClusterID,
			AddonKey:             addonKeyTrafficGateway,
			DisplayName:          addonNameTrafficGateway,
			Mode:                 trafficGatewayModeReadonly,
			Status:               state.Status,
			Version:              &version,
			AddonVersion:         &version,
			ConfigJSON:           string(configBytes),
			SummaryJSON:          string(summaryBytes),
			AppliedResourcesJSON: "[]",
			FieldManager:         "opshub-traffic-gateway-readonly",
			LastDetectedAt:       &now,
		}
		return h.db.WithContext(ctx).Create(&addon).Error
	}
	addon.DisplayName = addonNameTrafficGateway
	addon.Mode = trafficGatewayModeReadonly
	addon.Status = state.Status
	addon.Version = &version
	addon.AddonVersion = &version
	addon.ConfigJSON = string(configBytes)
	addon.SummaryJSON = string(summaryBytes)
	addon.AppliedResourcesJSON = "[]"
	addon.LastDetectedAt = &now
	return h.db.WithContext(ctx).Save(&addon).Error
}

func (h *AddonHandler) collectTrafficGatewayAPI(ctx context.Context, clientset *kubernetes.Clientset, dyn dynamic.Interface, scanID string, warnings *[]trafficGatewayPermissionWarn) (trafficGatewayAPIDiscovery, []trafficGatewayAPIResource, []trafficGatewayDiagnostic) {
	discovery := trafficGatewayAPIDiscovery{Installed: false, AvailableResources: []string{}, UnavailableResources: []string{"GatewayClass", "Gateway", "HTTPRoute", "ReferenceGrant"}}
	items := make([]trafficGatewayAPIResource, 0)
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	if dyn == nil {
		discovery.Message = "无法创建 dynamic client"
		return discovery, items, diagnostics
	}
	resourceVersions := discoverGatewayResources(clientset)
	if len(resourceVersions) == 0 {
		discovery.Message = "未检测到 Gateway API CRD"
		return discovery, items, diagnostics
	}
	discovery.Installed = true
	discovery.UnavailableResources = []string{}
	for _, name := range []string{"gatewayclasses", "gateways", "httproutes", "referencegrants"} {
		version := resourceVersions[name]
		if version == "" {
			discovery.UnavailableResources = append(discovery.UnavailableResources, gatewayKindFromResource(name))
			continue
		}
		if discovery.PreferredVersion == "" {
			discovery.PreferredVersion = version
		}
		discovery.AvailableResources = append(discovery.AvailableResources, fmt.Sprintf("%s %s", gatewayKindFromResource(name), version))
		gvr := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: version, Resource: name}
		list, err := dyn.Resource(gvr).Namespace(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
		if name == "gatewayclasses" {
			list, err = dyn.Resource(gvr).List(ctx, metav1.ListOptions{})
		}
		if err != nil {
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: "gateway.networking.k8s.io/" + name, Message: err.Error()})
			continue
		}
		for _, obj := range list.Items {
			item := gatewayAPIItemFromUnstructured(obj, version)
			items = append(items, item)
			diagnostics = append(diagnostics, gatewayDiagnosticsFromItem(scanID, item)...)
		}
	}
	sort.Strings(discovery.AvailableResources)
	sort.Strings(discovery.UnavailableResources)
	return discovery, items, diagnostics
}

func (h *AddonHandler) collectAPIGatewayPlugins(ctx context.Context, dyn dynamic.Interface, resources map[string]trafficGatewayDiscoveredResource, scanID string, warnings *[]trafficGatewayPermissionWarn, ingresses []networkingv1.Ingress, services []corev1.Service, gatewayItems []trafficGatewayAPIResource) (trafficGatewayAPIGatewayPlugins, []trafficGatewayDiagnostic) {
	summary := trafficGatewayAPIGatewayPlugins{
		Kong:     trafficGatewayPluginControllerSummary{Resources: []trafficGatewayPluginResourceSummary{}, Annotations: []trafficGatewayPluginAnnotationRef{}},
		APISIX:   trafficGatewayPluginControllerSummary{Resources: []trafficGatewayPluginResourceSummary{}, Annotations: []trafficGatewayPluginAnnotationRef{}},
		Warnings: []string{},
	}
	diagnostics := make([]trafficGatewayDiagnostic, 0)

	summary.Kong.Annotations = kongPluginAnnotationRefs(ingresses, services, gatewayItems)
	for _, ref := range summary.Kong.Annotations {
		diagnostics = append(diagnostics, pluginAnnotationDiagnostic(scanID, "kong-plugin-detected", "APIGatewayPlugin", "Kong plugin annotation detected", "Kong plugin annotation", "Kong plugin annotation 仅做只读摘要，不展示插件配置明文。", "确认插件对象、Consumer 和 Secret 引用是否符合安全边界。", ref, "kong"))
	}
	summary.APISIX.Annotations = apisixPluginAnnotationRefs(ingresses, services, gatewayItems)
	for _, ref := range summary.APISIX.Annotations {
		diagnostics = append(diagnostics, pluginAnnotationDiagnostic(scanID, "apisix-plugin-detected", "APIGatewayPlugin", "APISIX plugin annotation detected", "APISIX plugin annotation", "APISIX plugin annotation 仅做只读摘要，不展示插件配置明文。", "确认插件对象和 Secret/configFrom 引用是否符合安全边界。", ref, "apisix"))
	}

	for _, spec := range apiGatewayPluginSpecs("kong") {
		res, ok := resources[spec]
		if !ok {
			continue
		}
		summary.Kong.Available = true
		resourceSummary, resourceDiagnostics, err := summarizePluginCRDResources(ctx, dyn, res, scanID, "kong")
		if err != nil {
			msg := "configuration.konghq.com/" + res.Resource + ": " + err.Error()
			summary.Warnings = append(summary.Warnings, msg)
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: "configuration.konghq.com/" + res.Resource, Message: err.Error()})
			continue
		}
		appendPluginResourceSummary(&summary.Kong, resourceSummary)
		diagnostics = append(diagnostics, resourceDiagnostics...)
	}
	for _, spec := range apiGatewayPluginSpecs("apisix") {
		res, ok := resources[spec]
		if !ok {
			continue
		}
		summary.APISIX.Available = true
		resourceSummary, resourceDiagnostics, err := summarizePluginCRDResources(ctx, dyn, res, scanID, "apisix")
		if err != nil {
			msg := "apisix.apache.org/" + res.Resource + ": " + err.Error()
			summary.Warnings = append(summary.Warnings, msg)
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: "apisix.apache.org/" + res.Resource, Message: err.Error()})
			continue
		}
		appendPluginResourceSummary(&summary.APISIX, resourceSummary)
		diagnostics = append(diagnostics, resourceDiagnostics...)
	}
	finalizeAPIGatewayPluginSummary(&summary)
	return summary, diagnostics
}

func apiGatewayPluginSpecs(controller string) []string {
	switch controller {
	case "kong":
		return []string{
			"kong.kongplugins",
			"kong.kongclusterplugins",
			"kong.kongconsumers",
			"kong.kongconsumergroups",
			"kong.tcpingresses",
			"kong.udpingresses",
		}
	case "apisix":
		return []string{
			"apisix.pluginconfigs",
			"apisix.consumers",
			"apisix.gatewayproxies",
			"apisix.httproutepolicies",
			"apisix.backendtrafficpolicies",
			"apisix.apisixroutes",
			"apisix.apisixplugins",
			"apisix.apisixupstreams",
		}
	default:
		return nil
	}
}

func summarizePluginCRDResources(ctx context.Context, dyn dynamic.Interface, res trafficGatewayDiscoveredResource, scanID, controller string) (trafficGatewayPluginResourceSummary, []trafficGatewayDiagnostic, error) {
	summary := trafficGatewayPluginResourceSummary{
		Kind:        res.Kind,
		Group:       res.Group,
		Version:     res.Version,
		Namespaced:  res.Namespaced,
		Namespaces:  []string{},
		PluginNames: []string{},
	}
	if dyn == nil {
		return summary, nil, fmt.Errorf("dynamic client unavailable")
	}
	gvr := schema.GroupVersionResource{Group: res.Group, Version: res.Version, Resource: res.Resource}
	var list *unstructured.UnstructuredList
	var err error
	if res.Namespaced {
		list, err = dyn.Resource(gvr).Namespace(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	} else {
		list, err = dyn.Resource(gvr).List(ctx, metav1.ListOptions{})
	}
	if err != nil {
		return summary, nil, err
	}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	namespaceSet := make(map[string]bool)
	pluginNameSet := make(map[string]bool)
	for _, obj := range list.Items {
		summary.Count++
		if obj.GetNamespace() != "" {
			namespaceSet[obj.GetNamespace()] = true
		}
		for _, pluginName := range pluginNamesFromUnstructured(obj) {
			pluginNameSet[pluginName] = true
		}
		usesSecret := objectContainsKey(obj.Object, "secret") || objectContainsKey(obj.Object, "secretRef") || objectContainsKey(obj.Object, "secretKeyRef")
		usesConfigFrom := objectContainsKey(obj.Object, "configFrom") || objectContainsKey(obj.Object, "configFromSecret")
		if usesSecret {
			summary.UsesSecretRef = true
		}
		if usesConfigFrom {
			summary.UsesConfigFrom = true
		}
		diagnostics = append(diagnostics, pluginResourceDiagnostic(scanID, controller, res, obj, usesSecret, usesConfigFrom)...)
	}
	for ns := range namespaceSet {
		summary.Namespaces = append(summary.Namespaces, ns)
	}
	for name := range pluginNameSet {
		summary.PluginNames = append(summary.PluginNames, name)
	}
	sort.Strings(summary.Namespaces)
	sort.Strings(summary.PluginNames)
	return summary, diagnostics, nil
}

func pluginNamesFromUnstructured(obj unstructured.Unstructured) []string {
	names := make([]string, 0)
	if plugin, ok, _ := unstructured.NestedString(obj.Object, "spec", "plugin"); ok && plugin != "" {
		names = append(names, plugin)
	}
	if raw, ok, _ := unstructured.NestedSlice(obj.Object, "spec", "plugins"); ok {
		for _, item := range raw {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if name := trafficStringFromAny(m["name"]); name != "" {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 && obj.GetName() != "" {
		names = append(names, obj.GetName())
	}
	return uniqueStrings(names)
}

func objectContainsKey(value interface{}, key string) bool {
	target := strings.ToLower(key)
	var walk func(interface{}) bool
	walk = func(v interface{}) bool {
		switch typed := v.(type) {
		case map[string]interface{}:
			for k, child := range typed {
				if strings.EqualFold(k, target) || strings.Contains(strings.ToLower(k), target) {
					return true
				}
				if walk(child) {
					return true
				}
			}
		case []interface{}:
			for _, child := range typed {
				if walk(child) {
					return true
				}
			}
		}
		return false
	}
	return walk(value)
}

func appendPluginResourceSummary(target *trafficGatewayPluginControllerSummary, item trafficGatewayPluginResourceSummary) {
	if item.Kind == "" {
		return
	}
	target.Resources = append(target.Resources, item)
	target.TotalResources += item.Count
}

func finalizeAPIGatewayPluginSummary(summary *trafficGatewayAPIGatewayPlugins) {
	summary.Kong.TotalResources += len(summary.Kong.Annotations)
	summary.APISIX.TotalResources += len(summary.APISIX.Annotations)
	summary.TotalResources = summary.Kong.TotalResources + summary.APISIX.TotalResources
	sort.Slice(summary.Kong.Resources, func(i, j int) bool { return summary.Kong.Resources[i].Kind < summary.Kong.Resources[j].Kind })
	sort.Slice(summary.APISIX.Resources, func(i, j int) bool { return summary.APISIX.Resources[i].Kind < summary.APISIX.Resources[j].Kind })
	summary.Warnings = uniqueStrings(summary.Warnings)
}

func kongPluginAnnotationRefs(ingresses []networkingv1.Ingress, services []corev1.Service, gatewayItems []trafficGatewayAPIResource) []trafficGatewayPluginAnnotationRef {
	refs := make([]trafficGatewayPluginAnnotationRef, 0)
	add := func(kind, namespace, name string, annotations map[string]string) {
		plugins := splitPluginAnnotation(annotations["konghq.com/plugins"])
		if len(plugins) == 0 {
			return
		}
		refs = append(refs, trafficGatewayPluginAnnotationRef{Kind: kind, Namespace: namespace, Name: name, Annotation: "konghq.com/plugins", Plugins: plugins})
	}
	for _, ing := range ingresses {
		add("Ingress", ing.Namespace, ing.Name, ing.Annotations)
	}
	for _, svc := range services {
		add("Service", svc.Namespace, svc.Name, svc.Annotations)
	}
	for _, item := range gatewayItems {
		if item.Kind == "HTTPRoute" {
			add("HTTPRoute", item.Namespace, item.Name, item.Annotations)
		}
	}
	return refs
}

func apisixPluginAnnotationRefs(ingresses []networkingv1.Ingress, services []corev1.Service, gatewayItems []trafficGatewayAPIResource) []trafficGatewayPluginAnnotationRef {
	refs := make([]trafficGatewayPluginAnnotationRef, 0)
	add := func(kind, namespace, name string, annotations map[string]string) {
		for key, value := range annotations {
			if !strings.Contains(strings.ToLower(key), "apisix") || !strings.Contains(strings.ToLower(key), "plugin") {
				continue
			}
			plugins := splitPluginAnnotation(value)
			refs = append(refs, trafficGatewayPluginAnnotationRef{Kind: kind, Namespace: namespace, Name: name, Annotation: key, Plugins: plugins})
		}
	}
	for _, ing := range ingresses {
		add("Ingress", ing.Namespace, ing.Name, ing.Annotations)
	}
	for _, svc := range services {
		add("Service", svc.Namespace, svc.Name, svc.Annotations)
	}
	for _, item := range gatewayItems {
		if item.Kind == "HTTPRoute" {
			add("HTTPRoute", item.Namespace, item.Name, item.Annotations)
		}
	}
	return refs
}

func splitPluginAnnotation(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' })
	return uniqueStrings(parts)
}

func pluginAnnotationDiagnostic(scanID, ruleID, category, title, message, impact, recommendation string, ref trafficGatewayPluginAnnotationRef, controller string) trafficGatewayDiagnostic {
	return newTrafficDiagnostic(scanID, ruleID, "Medium", category, title, message, impact, recommendation, []trafficGatewayAffectedResource{{Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name}}, []string{
		fmt.Sprintf("%s=%s", ref.Annotation, strings.Join(ref.Plugins, ",")),
		"plugin config content not recorded",
	}, controller, "", ref.Namespace, "Warning")
}

func pluginResourceDiagnostic(scanID, controller string, res trafficGatewayDiscoveredResource, obj unstructured.Unstructured, usesSecret, usesConfigFrom bool) []trafficGatewayDiagnostic {
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	kind := firstNonEmpty(res.Kind, obj.GetKind())
	ruleID := "kong-plugin-detected"
	category := "APIGatewayPlugin"
	severity := "Low"
	title := "Kong plugin resource detected"
	impact := "OpsHub 仅统计 Kong API Gateway 资源，不展示插件配置明文。"
	recommendation := "检查插件数量、引用关系和 Secret/configFrom 使用情况。"
	if controller == "apisix" {
		ruleID = "apisix-plugin-detected"
		title = "APISIX plugin resource detected"
		if strings.Contains(strings.ToLower(kind), "policy") || strings.Contains(strings.ToLower(kind), "gatewayproxy") {
			ruleID = "apisix-policy-detected"
			title = "APISIX policy resource detected"
			category = "APIGatewayPlugin"
		}
		impact = "OpsHub 仅统计 APISIX API Gateway 资源，不展示插件或策略配置明文。"
	}
	evidence := []string{
		fmt.Sprintf("resource=%s/%s", res.Group, res.Resource),
		fmt.Sprintf("kind=%s", kind),
		fmt.Sprintf("name=%s", resourceKey(obj.GetNamespace(), obj.GetName())),
		"plugin config content not recorded",
	}
	if usesConfigFrom {
		evidence = append(evidence, "uses configFrom/configFromSecret")
	}
	diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, ruleID, severity, category, title, fmt.Sprintf("%s %s detected.", kind, resourceKey(obj.GetNamespace(), obj.GetName())), impact, recommendation, []trafficGatewayAffectedResource{{Kind: kind, Namespace: obj.GetNamespace(), Name: obj.GetName()}}, evidence, controller, "", obj.GetNamespace(), "Ready"))
	if usesSecret {
		secretRule := "kong-plugin-secret-ref"
		if controller == "apisix" {
			secretRule = "apisix-plugin-detected"
		}
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, secretRule, "Medium", "APIGatewayPlugin", "API Gateway plugin uses Secret reference", fmt.Sprintf("%s %s 使用 Secret 引用。", kind, resourceKey(obj.GetNamespace(), obj.GetName())), "插件可能依赖敏感配置；OpsHub 不读取、不展示、不记录 Secret 内容。", "确认 Secret 引用范围和 RBAC 权限符合预期。", []trafficGatewayAffectedResource{{Kind: kind, Namespace: obj.GetNamespace(), Name: obj.GetName()}}, append(evidence, "secret content not recorded"), controller, "", obj.GetNamespace(), "Warning"))
	}
	return diagnostics
}

func discoverGatewayResources(clientset *kubernetes.Clientset) map[string]string {
	preferred := []string{"v1", "v1beta1", "v1alpha2"}
	result := make(map[string]string)
	_, resourceLists, err := clientset.Discovery().ServerGroupsAndResources()
	if err != nil && len(resourceLists) == 0 {
		return result
	}
	for _, version := range preferred {
		groupVersion := "gateway.networking.k8s.io/" + version
		for _, list := range resourceLists {
			if list.GroupVersion != groupVersion {
				continue
			}
			for _, res := range list.APIResources {
				if !containsString(res.Verbs, "list") {
					continue
				}
				switch res.Name {
				case "gatewayclasses", "gateways", "httproutes", "referencegrants":
					if result[res.Name] == "" {
						result[res.Name] = version
					}
				}
			}
		}
	}
	return result
}

func discoverTrafficGatewayCustomResources(clientset *kubernetes.Clientset) map[string]trafficGatewayDiscoveredResource {
	result := make(map[string]trafficGatewayDiscoveredResource)
	_, resourceLists, err := clientset.Discovery().ServerGroupsAndResources()
	if err != nil && len(resourceLists) == 0 {
		return result
	}
	for _, list := range resourceLists {
		gv, err := schema.ParseGroupVersion(list.GroupVersion)
		if err != nil {
			continue
		}
		for _, res := range list.APIResources {
			if !containsString(res.Verbs, "list") {
				continue
			}
			key := customResourceKey(gv.Group, res.Name)
			if key == "" {
				continue
			}
			if existing, ok := result[key]; ok && preferredCustomResourceVersion(existing.Version, gv.Version) != gv.Version {
				continue
			}
			result[key] = trafficGatewayDiscoveredResource{Key: key, Group: gv.Group, Version: gv.Version, Resource: res.Name, Kind: res.Kind, Namespaced: res.Namespaced}
		}
	}
	return result
}

func preferredCustomResourceVersion(current, candidate string) string {
	score := func(v string) int {
		switch {
		case v == "v1":
			return 100
		case strings.HasPrefix(v, "v2"):
			return 90
		case strings.Contains(v, "beta"):
			return 50
		case strings.Contains(v, "alpha"):
			return 20
		default:
			return 10
		}
	}
	if score(candidate) > score(current) {
		return candidate
	}
	return current
}

func customResourceKey(group, resource string) string {
	switch group + "/" + resource {
	case "configuration.konghq.com/kongplugins":
		return "kong.kongplugins"
	case "configuration.konghq.com/kongclusterplugins":
		return "kong.kongclusterplugins"
	case "configuration.konghq.com/kongconsumers":
		return "kong.kongconsumers"
	case "configuration.konghq.com/kongconsumergroups":
		return "kong.kongconsumergroups"
	case "configuration.konghq.com/tcpingresses":
		return "kong.tcpingresses"
	case "configuration.konghq.com/udpingresses":
		return "kong.udpingresses"
	case "apisix.apache.org/pluginconfigs":
		return "apisix.pluginconfigs"
	case "apisix.apache.org/consumers":
		return "apisix.consumers"
	case "apisix.apache.org/gatewayproxies":
		return "apisix.gatewayproxies"
	case "apisix.apache.org/httproutepolicies":
		return "apisix.httproutepolicies"
	case "apisix.apache.org/backendtrafficpolicies":
		return "apisix.backendtrafficpolicies"
	case "apisix.apache.org/apisixroutes":
		return "apisix.apisixroutes"
	case "apisix.apache.org/apisixplugins":
		return "apisix.apisixplugins"
	case "apisix.apache.org/apisixupstreams":
		return "apisix.apisixupstreams"
	case "cert-manager.io/certificates":
		return "cert-manager.certificates"
	case "cert-manager.io/issuers":
		return "cert-manager.issuers"
	case "cert-manager.io/clusterissuers":
		return "cert-manager.clusterissuers"
	case "cert-manager.io/certificaterequests":
		return "cert-manager.certificaterequests"
	case "acme.cert-manager.io/orders":
		return "cert-manager.orders"
	case "acme.cert-manager.io/challenges":
		return "cert-manager.challenges"
	case "monitoring.coreos.com/servicemonitors":
		return "prometheus.servicemonitors"
	case "monitoring.coreos.com/podmonitors":
		return "prometheus.podmonitors"
	case "monitoring.coreos.com/prometheusrules":
		return "prometheus.prometheusrules"
	case "monitoring.coreos.com/prometheuses":
		return "prometheus.prometheuses"
	case "projectcontour.io/httpproxies":
		return "contour.httpproxies"
	case "gateway.envoyproxy.io/envoyproxies":
		return "envoy.envoyproxies"
	default:
		lowerGroup := strings.ToLower(group)
		if group == "cilium.io" || group == "gateway.envoyproxy.io" || group == "gateway.nginx.org" || group == "nginx.org" ||
			group == "networking.istio.io" || group == "security.istio.io" || group == "telemetry.istio.io" ||
			group == "elbv2.k8s.aws" || group == "networking.gke.io" ||
			strings.Contains(lowerGroup, "azure") || strings.Contains(lowerGroup, "alibaba") || strings.Contains(lowerGroup, "aliyun") ||
			strings.Contains(lowerGroup, "tencent") || strings.Contains(lowerGroup, "qcloud") || strings.Contains(lowerGroup, "huawei") {
			return group + "/" + resource
		}
		return ""
	}
}

func gatewayAPIItemFromUnstructured(obj unstructured.Unstructured, version string) trafficGatewayAPIResource {
	kind := obj.GetKind()
	item := trafficGatewayAPIResource{
		Kind:        kind,
		Namespace:   obj.GetNamespace(),
		Name:        obj.GetName(),
		APIVersion:  "gateway.networking.k8s.io/" + version,
		Health:      "Ready",
		RiskLevel:   "Low",
		Annotations: obj.GetAnnotations(),
		Conditions:  extractGatewayConditions(obj.Object),
	}
	switch kind {
	case "GatewayClass":
		item.Controller, _, _ = unstructured.NestedString(obj.Object, "spec", "controllerName")
	case "Gateway":
		item.GatewayClass, _, _ = unstructured.NestedString(obj.Object, "spec", "gatewayClassName")
		item.Addresses = extractGatewayAddresses(obj.Object)
		item.Listeners = extractGatewayListeners(obj.Object)
		item.TLSSecrets = extractGatewayTLSSecrets(obj.Object, obj.GetNamespace())
		item.Exposure = classifyTrafficExposureFromSignals(trafficGatewayExposureInput{
			Addresses:     item.Addresses,
			AddressSource: "Gateway.status.addresses",
			Annotations:   item.Annotations,
		})
	case "HTTPRoute":
		item.Hosts, _, _ = unstructured.NestedStringSlice(obj.Object, "spec", "hostnames")
		item.ParentRefs = extractHTTPRouteSpecParents(obj.Object, obj.GetNamespace())
		item.Parents = extractHTTPRouteParents(obj.Object)
		item.Rules = extractHTTPRouteRules(obj.Object, obj.GetNamespace(), item.Hosts)
	}
	for _, condition := range item.Conditions {
		if condition.Status == "False" {
			item.Health = "Degraded"
			item.RiskLevel = "High"
			break
		}
	}
	return item
}

func extractGatewayConditions(obj map[string]interface{}) []trafficGatewayCondition {
	conditions := make([]trafficGatewayCondition, 0)
	raw, ok, _ := unstructured.NestedSlice(obj, "status", "conditions")
	if !ok {
		return conditions
	}
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		conditions = append(conditions, trafficGatewayCondition{
			Type:    trafficStringFromAny(m["type"]),
			Status:  trafficStringFromAny(m["status"]),
			Reason:  trafficStringFromAny(m["reason"]),
			Message: trafficStringFromAny(m["message"]),
		})
	}
	return conditions
}

func extractGatewayAddresses(obj map[string]interface{}) []string {
	raw, ok, _ := unstructured.NestedSlice(obj, "status", "addresses")
	if !ok {
		return []string{}
	}
	addresses := make([]string, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		value := trafficStringFromAny(m["value"])
		if value != "" {
			addresses = append(addresses, value)
		}
	}
	return addresses
}

func extractGatewayListeners(obj map[string]interface{}) []map[string]interface{} {
	specRaw, _, _ := unstructured.NestedSlice(obj, "spec", "listeners")
	statusRaw, _, _ := unstructured.NestedSlice(obj, "status", "listeners")
	statusByName := make(map[string]map[string]interface{})
	for _, item := range statusRaw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		statusByName[trafficStringFromAny(m["name"])] = m
	}
	listeners := make([]map[string]interface{}, 0, len(specRaw)+len(statusRaw))
	seen := make(map[string]bool)
	for _, item := range specRaw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		name := trafficStringFromAny(m["name"])
		status := statusByName[name]
		entry := map[string]interface{}{
			"name":     name,
			"hostname": trafficStringFromAny(m["hostname"]),
			"port":     trafficIntFromAny(m["port"]),
			"protocol": trafficStringFromAny(m["protocol"]),
			"tls":      m["tls"],
		}
		if status != nil {
			entry["attachedRoutes"] = trafficIntFromAny(status["attachedRoutes"])
			entry["conditions"] = status["conditions"]
		}
		listeners = append(listeners, entry)
		seen[name] = true
	}
	for _, item := range statusRaw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		name := trafficStringFromAny(m["name"])
		if seen[name] {
			continue
		}
		listeners = append(listeners, map[string]interface{}{
			"name":           name,
			"attachedRoutes": trafficIntFromAny(m["attachedRoutes"]),
			"conditions":     m["conditions"],
		})
	}
	return listeners
}

func extractGatewayTLSSecrets(obj map[string]interface{}, namespace string) []trafficGatewayResourceRef {
	raw, ok, _ := unstructured.NestedSlice(obj, "spec", "listeners")
	if !ok {
		return nil
	}
	refs := make([]trafficGatewayResourceRef, 0)
	for _, item := range raw {
		listener, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		certs, ok, _ := unstructured.NestedSlice(listener, "tls", "certificateRefs")
		if !ok {
			continue
		}
		for _, cert := range certs {
			m, ok := cert.(map[string]interface{})
			if !ok {
				continue
			}
			name := trafficStringFromAny(m["name"])
			if name == "" {
				continue
			}
			ns := firstNonEmpty(trafficStringFromAny(m["namespace"]), namespace)
			kind := firstNonEmpty(trafficStringFromAny(m["kind"]), "Secret")
			refs = append(refs, trafficGatewayResourceRef{Kind: kind, Namespace: ns, Name: name})
		}
	}
	return refs
}

func extractHTTPRouteSpecParents(obj map[string]interface{}, namespace string) []map[string]interface{} {
	raw, ok, _ := unstructured.NestedSlice(obj, "spec", "parentRefs")
	if !ok {
		return []map[string]interface{}{}
	}
	parents := make([]map[string]interface{}, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		parents = append(parents, map[string]interface{}{
			"kind":        firstNonEmpty(trafficStringFromAny(m["kind"]), "Gateway"),
			"namespace":   firstNonEmpty(trafficStringFromAny(m["namespace"]), namespace),
			"name":        trafficStringFromAny(m["name"]),
			"sectionName": trafficStringFromAny(m["sectionName"]),
		})
	}
	return parents
}

func extractHTTPRouteRules(obj map[string]interface{}, namespace string, hosts []string) []trafficGatewayRouteRule {
	raw, ok, _ := unstructured.NestedSlice(obj, "spec", "rules")
	if !ok {
		return nil
	}
	rules := make([]trafficGatewayRouteRule, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		rule := trafficGatewayRouteRule{Hostnames: append([]string{}, hosts...)}
		if matches, ok, _ := unstructured.NestedSlice(m, "matches"); ok {
			for _, match := range matches {
				if mm, ok := match.(map[string]interface{}); ok {
					rule.Matches = append(rule.Matches, mm)
				}
			}
		}
		if backends, ok, _ := unstructured.NestedSlice(m, "backendRefs"); ok {
			for _, backend := range backends {
				bm, ok := backend.(map[string]interface{})
				if !ok {
					continue
				}
				ref := trafficGatewayBackendRef{
					Kind:      firstNonEmpty(trafficStringFromAny(bm["kind"]), "Service"),
					Namespace: firstNonEmpty(trafficStringFromAny(bm["namespace"]), namespace),
					Name:      trafficStringFromAny(bm["name"]),
					Weight:    trafficIntFromAny(bm["weight"]),
				}
				if port := trafficIntFromAny(bm["port"]); port > 0 {
					ref.Port = trafficGatewayPort{Type: "Number", Value: port}
				}
				if ref.Name != "" {
					rule.BackendRefs = append(rule.BackendRefs, ref)
				}
			}
		}
		rules = append(rules, rule)
	}
	return rules
}

func extractHTTPRouteParents(obj map[string]interface{}) []map[string]interface{} {
	raw, ok, _ := unstructured.NestedSlice(obj, "status", "parents")
	if !ok {
		return []map[string]interface{}{}
	}
	parents := make([]map[string]interface{}, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		parent := map[string]interface{}{"conditions": m["conditions"]}
		if ref, ok := m["parentRef"].(map[string]interface{}); ok {
			parent["gateway"] = trafficStringFromAny(ref["name"])
			parent["namespace"] = trafficStringFromAny(ref["namespace"])
			parent["sectionName"] = trafficStringFromAny(ref["sectionName"])
		}
		parents = append(parents, parent)
	}
	return parents
}

func gatewayDiagnosticsFromItem(scanID string, item trafficGatewayAPIResource) []trafficGatewayDiagnostic {
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	for _, condition := range item.Conditions {
		if condition.Status != "False" {
			continue
		}
		ruleID := "gateway-condition-" + strings.ToLower(condition.Type)
		title := fmt.Sprintf("%s %s=False", item.Kind, condition.Type)
		message := condition.Message
		if message == "" {
			message = fmt.Sprintf("%s %s 的 %s 条件为 False", item.Kind, resourceKey(item.Namespace, item.Name), condition.Type)
		}
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, ruleID, "High", "Gateway API", title, message, "Gateway API 对象可能未被 Controller 正常处理。", "检查引用对象、Controller 状态和 Gateway API Conditions。", []trafficGatewayAffectedResource{{Kind: item.Kind, Namespace: item.Namespace, Name: item.Name}}, []string{
			fmt.Sprintf("condition.type=%s", condition.Type),
			fmt.Sprintf("condition.status=%s", condition.Status),
			fmt.Sprintf("condition.reason=%s", condition.Reason),
			condition.Message,
		}, "", "", item.Namespace, item.Health))
	}
	return diagnostics
}

func bestEffortControllerDiagnostics(scanID string, controllers []trafficGatewayController) []trafficGatewayDiagnostic {
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	for _, ctrl := range controllers {
		if ctrl.RecognitionMode != "BestEffort" || ctrl.Confidence != "Low" {
			continue
		}
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "best-effort-controller-low-confidence", "Low", "BestEffortController", "Best-effort Controller 识别可信度低", fmt.Sprintf("Controller %s/%s 仅能通过弱证据推断为 %s。", ctrl.Namespace, ctrl.Name, ctrl.Type), "该识别结果仅供治理视图参考，不应作为自动接管或迁移依据。", "检查 workload label、container image、IngressClass 或 GatewayClass 配置，补充更明确的识别证据。", []trafficGatewayAffectedResource{{Kind: firstNonEmpty(ctrl.WorkloadKind, "Controller"), Namespace: ctrl.Namespace, Name: ctrl.Name}}, ctrl.Evidence, ctrl.Type, ctrl.Exposure.Level, ctrl.Namespace, "Warning"))
	}
	return diagnostics
}

func buildTrafficIngressItem(scanID string, ing networkingv1.Ingress, classMap map[string]networkingv1.IngressClass, defaultIngressClass string, serviceMap map[string]corev1.Service, endpointReady map[string]int, secretMap map[string]corev1.Secret, secretReadable bool, controllers []trafficGatewayController) (trafficGatewayIngress, []trafficGatewayDiagnostic) {
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	hosts := make([]string, 0)
	paths := make([]trafficGatewayIngressPath, 0)
	ingressClass := ""
	if ing.Spec.IngressClassName != nil {
		ingressClass = *ing.Spec.IngressClassName
	}
	ingressClassStatus := "Explicit"
	effectiveIngressClass := ingressClass
	if effectiveIngressClass == "" && defaultIngressClass != "" {
		effectiveIngressClass = defaultIngressClass
		ingressClassStatus = "ImplicitDefault"
	} else if effectiveIngressClass == "" {
		ingressClassStatus = "Missing"
	}
	controllerType, controllerName, evidence, inference := "unknown", "", []string{"No ingressClassName and no default IngressClass"}, true
	if effectiveIngressClass != "" {
		controllerType, controllerName, evidence, inference = inferIngressController(effectiveIngressClass, classMap, controllers)
	}
	controllerRisk := "Low"
	if controllerType == "ingress-nginx" {
		controllerRisk = "High"
	}
	compat := trafficGatewayCompatibility{Level: "Portable", Reasons: []string{}}
	riskReasons := make([]string, 0)
	annotationRisks := classifyIngressAnnotationRisks(ing.Annotations)
	for key := range ing.Annotations {
		if strings.HasPrefix(key, "nginx.ingress.kubernetes.io/") {
			compat.Level = "ControllerSpecific"
			compat.Controller = "ingress-nginx"
			compat.Reasons = append(compat.Reasons, strings.TrimPrefix(key, "nginx.ingress.kubernetes.io/"))
		}
	}
	if len(annotationRisks) > 0 {
		compat.Level = "ControllerSpecific"
		compat.Risks = annotationRisks
		for _, risk := range annotationRisks {
			diagnostics = append(diagnostics, annotationRiskDiagnostic(scanID, ing, risk, controllerType))
		}
	}
	if controllerType == "ingress-nginx" {
		riskReasons = append(riskReasons, "ingress-nginx-retired")
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-nginx-retired", "High", "Controller", "Ingress 由 ingress-nginx 处理", fmt.Sprintf("Ingress %s 当前由 ingress-nginx 处理。", resourceKey(ing.Namespace, ing.Name)), "ingress-nginx 社区版已停止维护，不建议作为新增入口 Controller 使用。", "保持存量治理；新增入口优先考虑 Gateway API 或后续推荐 Controller。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, evidence, controllerType, "", ing.Namespace, "Ready"))
	}
	if ingressClass == "" && defaultIngressClass == "" {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-class-missing", "Medium", "IngressClass", "Ingress 未指定 IngressClass", fmt.Sprintf("Ingress %s 未指定 ingressClassName，且集群没有默认 IngressClass。", resourceKey(ing.Namespace, ing.Name)), "该 Ingress 依赖 Controller 默认行为，多 Controller 环境中可能归属不明确。", "为 Ingress 设置 spec.ingressClassName，或设置明确的默认 IngressClass。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, []string{"spec.ingressClassName empty", "default IngressClass not found"}, controllerType, "", ing.Namespace, "Warning"))
	}
	if ingressClass == "" && defaultIngressClass != "" {
		evidence = append(evidence, "implicit default IngressClass="+defaultIngressClass)
	}
	if effectiveIngressClass != "" {
		class, ok := classMap[effectiveIngressClass]
		if !ok {
			ingressClassStatus = "NotFound"
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-class-not-found", "High", "IngressClass", "IngressClass 不存在", fmt.Sprintf("Ingress %s 使用的 IngressClass %s 不存在。", resourceKey(ing.Namespace, ing.Name), effectiveIngressClass), "Controller 可能不会处理该 Ingress。", "创建对应 IngressClass 或修改 Ingress 的 ingressClassName。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, []string{"effectiveIngressClass=" + effectiveIngressClass}, controllerType, "", ing.Namespace, "Degraded"))
		} else if controllerType == "unknown" || controllerType == "" || (inference && controllerName == effectiveIngressClass) {
			ingressClassStatus = "NoController"
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-class-no-controller", "High", "Controller", "IngressClass 无可识别 Controller", fmt.Sprintf("IngressClass %s 的 controller %s 未匹配到已识别的入口 Controller。", effectiveIngressClass, class.Spec.Controller), "该 Ingress 可能不会被任何已知 Controller 处理。", "检查 IngressClass.spec.controller 与 Controller 启动参数，或补充对应 Controller adapter。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, {Kind: "IngressClass", Name: effectiveIngressClass}}, []string{"IngressClass spec.controller=" + class.Spec.Controller}, controllerType, "", ing.Namespace, "Degraded"))
		}
	}

	hasBackend := ing.Spec.DefaultBackend != nil
	for _, rule := range ing.Spec.Rules {
		host := rule.Host
		if host == "" {
			host = "*"
		}
		hosts = append(hosts, host)
		if rule.HTTP == nil {
			continue
		}
		for _, p := range rule.HTTP.Paths {
			pathType := ""
			if p.PathType != nil {
				pathType = string(*p.PathType)
			}
			if pathType == string(networkingv1.PathTypeImplementationSpecific) {
				compat.Level = "ControllerSpecific"
				compat.Reasons = append(compat.Reasons, "pathType=ImplementationSpecific")
			}
			pathInfo := buildIngressPathInfo(ing.Namespace, host, p, serviceMap, endpointReady)
			paths = append(paths, pathInfo)
			hasBackend = true
			diagnostics = append(diagnostics, backendDiagnostics(scanID, ing, host, p.Path, pathInfo, controllerType)...)
		}
	}
	var defaultBackend *trafficGatewayBackend
	if ing.Spec.DefaultBackend != nil {
		backend := buildIngressBackend(ing.Namespace, *ing.Spec.DefaultBackend, serviceMap, endpointReady)
		defaultBackend = &backend
		if backend.Health != "Ready" && backend.Type == "Service" {
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "default-backend-unready", "High", "Backend", "Ingress defaultBackend 不可用", fmt.Sprintf("Ingress %s 的 defaultBackend 不可用。", resourceKey(ing.Namespace, ing.Name)), "默认后端不可用可能导致未命中规则的请求失败。", "检查 defaultBackend Service、端口和 EndpointSlice。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, []string{"spec.defaultBackend health=" + backend.Health}, controllerType, "", ing.Namespace, "Degraded"))
		}
	}
	if !hasBackend {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-no-backend", "High", "Backend", "Ingress 未配置后端", fmt.Sprintf("Ingress %s 没有 rules 后端，也没有 defaultBackend。", resourceKey(ing.Namespace, ing.Name)), "该 Ingress 不会把流量转发到任何业务后端。", "配置 spec.rules[].http.paths[].backend 或 spec.defaultBackend。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, []string{"spec.rules empty or no HTTP paths", "spec.defaultBackend empty"}, controllerType, "", ing.Namespace, "Degraded"))
	}
	addresses := ingressAddresses(ing)
	exposure := classifyTrafficExposureFromSignals(trafficGatewayExposureInput{Addresses: addresses, AddressSource: "Ingress.status.loadBalancer", Annotations: ing.Annotations})
	tlsInfos := make([]trafficGatewayTLS, 0, len(ing.Spec.TLS))
	for _, tls := range ing.Spec.TLS {
		tlsInfo, tlsDiagnostics := inspectIngressTLS(scanID, ing, tls, secretMap, secretReadable, controllerType, exposure.Level)
		tlsInfos = append(tlsInfos, tlsInfo)
		diagnostics = append(diagnostics, tlsDiagnostics...)
	}
	health := "Ready"
	riskLevel := "Low"
	for _, diag := range diagnostics {
		if diag.Namespace == ing.Namespace && containsAffected(diag.AffectedResources, "Ingress", ing.Namespace, ing.Name) {
			if diag.Severity == "Critical" || diag.Severity == "High" {
				riskLevel = maxRisk(riskLevel, diag.Severity)
			}
			if diag.Health == "Degraded" {
				health = "Degraded"
			} else if health == "Ready" {
				health = "Warning"
			}
		}
	}
	tlsStatus := summarizeTLSStatus(tlsInfos, len(ing.Spec.TLS), secretReadable)
	if controllerType == "ingress-nginx" && riskLevel == "Low" {
		riskLevel = "High"
	}
	brief := trafficGatewayControllerBrief{
		Type:       controllerType,
		Name:       controllerName,
		RiskLevel:  controllerRisk,
		Confidence: confidenceFromEvidence(evidence, inference),
		Inference:  inference,
		Evidence:   uniqueStrings(evidence),
	}
	return trafficGatewayIngress{
		Namespace:            ing.Namespace,
		Name:                 ing.Name,
		Hosts:                uniqueStrings(hosts),
		Paths:                paths,
		DefaultBackend:       defaultBackend,
		IngressClass:         ingressClass,
		IngressClassStatus:   ingressClassStatus,
		Controller:           brief,
		EffectiveController:  brief,
		Addresses:            addresses,
		Exposure:             exposure,
		TLS:                  tlsInfos,
		TLSStatus:            tlsStatus,
		DuplicateRouteStatus: "None",
		Health:               health,
		RiskLevel:            riskLevel,
		Compatibility:        compat,
		AnnotationRisks:      annotationRisks,
		RiskReasons:          uniqueStrings(riskReasons),
		Age:                  ageString(ing.CreationTimestamp.Time),
	}, diagnostics
}

func buildIngressPathInfo(namespace, host string, path networkingv1.HTTPIngressPath, serviceMap map[string]corev1.Service, endpointReady map[string]int) trafficGatewayIngressPath {
	if path.Backend.Service == nil {
		resource := map[string]interface{}{}
		if path.Backend.Resource != nil {
			resource = map[string]interface{}{"apiGroup": path.Backend.Resource.APIGroup, "kind": path.Backend.Resource.Kind, "name": path.Backend.Resource.Name}
		}
		return trafficGatewayIngressPath{Host: host, Path: path.Path, PathType: derefPathType(path.PathType), BackendType: "Resource", BackendHealth: "Unknown", Resource: resource}
	}
	svcName := path.Backend.Service.Name
	port := serviceBackendPort(path.Backend.Service.Port)
	health := serviceBackendHealth(namespace, svcName, path.Backend.Service.Port, serviceMap, endpointReady)
	return trafficGatewayIngressPath{Host: host, Path: path.Path, PathType: derefPathType(path.PathType), Service: svcName, Port: port, BackendType: "Service", BackendHealth: health, EndpointReady: endpointReady[namespacedKey(namespace, svcName)]}
}

func buildIngressBackend(namespace string, backend networkingv1.IngressBackend, serviceMap map[string]corev1.Service, endpointReady map[string]int) trafficGatewayBackend {
	if backend.Service == nil {
		resource := map[string]interface{}{}
		if backend.Resource != nil {
			resource = map[string]interface{}{"apiGroup": backend.Resource.APIGroup, "kind": backend.Resource.Kind, "name": backend.Resource.Name}
		}
		return trafficGatewayBackend{Type: "Resource", Health: "Unknown", Resource: resource}
	}
	return trafficGatewayBackend{
		Type:    "Service",
		Service: backend.Service.Name,
		Port:    serviceBackendPort(backend.Service.Port),
		Health:  serviceBackendHealth(namespace, backend.Service.Name, backend.Service.Port, serviceMap, endpointReady),
	}
}

func backendDiagnostics(scanID string, ing networkingv1.Ingress, host, path string, pathInfo trafficGatewayIngressPath, controllerType string) []trafficGatewayDiagnostic {
	if pathInfo.BackendType != "Service" || pathInfo.BackendHealth == "Ready" {
		return nil
	}
	ruleID := "ingress-backend-unavailable"
	title := "后端 Service 不可用"
	impact := "入口路由可能返回 5xx 或无法转发到业务 Pod。"
	recommendation := "检查 Service 是否存在、端口是否匹配、EndpointSlice 是否有 Ready 地址。"
	evidence := []string{fmt.Sprintf("host=%s", host), fmt.Sprintf("path=%s", path), fmt.Sprintf("service=%s", pathInfo.Service), fmt.Sprintf("backendHealth=%s", pathInfo.BackendHealth)}
	if pathInfo.BackendHealth == "ServiceMissing" {
		ruleID = "ingress-backend-service-missing"
		title = "后端 Service 不存在"
	}
	if pathInfo.BackendHealth == "ServicePortMissing" {
		ruleID = "ingress-backend-service-port-missing"
		title = "后端 Service 端口不存在"
	}
	if pathInfo.BackendHealth == "EndpointEmpty" {
		ruleID = "ingress-backend-endpoints-empty"
		title = "后端 Endpoint 为空"
	}
	return []trafficGatewayDiagnostic{newTrafficDiagnostic(scanID, ruleID, "High", "Backend", title, fmt.Sprintf("Ingress %s 的后端 %s 状态为 %s。", resourceKey(ing.Namespace, ing.Name), pathInfo.Service, pathInfo.BackendHealth), impact, recommendation, []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, {Kind: "Service", Namespace: ing.Namespace, Name: pathInfo.Service}}, evidence, controllerType, "", ing.Namespace, "Degraded")}
}

func classifyIngressAnnotationRisks(annotations map[string]string) []trafficGatewayAnnotationRisk {
	risks := make([]trafficGatewayAnnotationRisk, 0)
	for key, value := range annotations {
		lower := strings.ToLower(key)
		add := func(riskType, level, controller, message string) {
			risks = append(risks, trafficGatewayAnnotationRisk{Type: riskType, Level: level, Controller: controller, Annotation: key, Message: message, Evidence: []string{key + "=" + value}})
		}
		switch {
		case strings.HasPrefix(lower, "nginx.ingress.kubernetes.io/") && strings.Contains(lower, "snippet"):
			add("NginxSnippet", "High", "ingress-nginx", "Ingress 使用 nginx snippet annotation，存在 Controller 特定行为和安全风险。")
		case lower == "nginx.ingress.kubernetes.io/rewrite-target" || lower == "nginx.ingress.kubernetes.io/use-regex":
			add("NginxRewrite", "Medium", "ingress-nginx", "Ingress 使用 nginx rewrite/regex annotation，迁移或切换 Controller 时语义可能变化。")
		case strings.Contains(lower, "auth") && (strings.HasPrefix(lower, "nginx.ingress.kubernetes.io/") || strings.HasPrefix(lower, "traefik.ingress.kubernetes.io/") || strings.HasPrefix(lower, "konghq.com/")):
			add("ExternalAuth", "High", annotationControllerFromKey(lower), "Ingress 使用外部认证相关 annotation。")
		case strings.Contains(lower, "limit") || strings.Contains(lower, "rate"):
			add("RateLimit", "Medium", annotationControllerFromKey(lower), "Ingress 使用限流相关 annotation。")
		case strings.Contains(lower, "canary"):
			add("Canary", "Medium", annotationControllerFromKey(lower), "Ingress 使用灰度/canary 相关 annotation。")
		case strings.Contains(lower, "cors"):
			add("CORS", "Low", annotationControllerFromKey(lower), "Ingress 使用 CORS 相关 annotation。")
		case strings.Contains(lower, "timeout"):
			add("ProxyTimeout", "Low", annotationControllerFromKey(lower), "Ingress 使用代理超时相关 annotation。")
		case strings.Contains(lower, "body-size") || strings.Contains(lower, "proxy-body-size"):
			add("BodySize", "Medium", annotationControllerFromKey(lower), "Ingress 使用请求体大小限制 annotation。")
		case strings.Contains(lower, "whitelist") || strings.Contains(lower, "allowlist") || strings.Contains(lower, "source-range"):
			add("SourceWhitelist", "Medium", annotationControllerFromKey(lower), "Ingress 使用来源白名单相关 annotation。")
		case lower == "traefik.ingress.kubernetes.io/router.middlewares":
			add("TraefikMiddleware", "Medium", "traefik", "Ingress 绑定 Traefik Middleware，属于 Controller 特定能力。")
		case lower == "konghq.com/plugins":
			add("KongPlugin", "Medium", "kong", "Ingress 绑定 Kong plugin。")
		case strings.Contains(lower, "apisix") && strings.Contains(lower, "plugin"):
			add("APISIXPlugin", "Medium", "apisix", "Ingress 绑定 APISIX plugin 或 plugin config。")
		case strings.HasPrefix(lower, "nginx.ingress.kubernetes.io/") || strings.HasPrefix(lower, "traefik.ingress.kubernetes.io/") || strings.HasPrefix(lower, "konghq.com/") || strings.Contains(lower, "apisix"):
			add("ControllerSpecificUnknown", "Low", annotationControllerFromKey(lower), "Ingress 使用 Controller 特定 annotation，OpsHub 仅做归类提示。")
		}
	}
	sort.Slice(risks, func(i, j int) bool {
		if risks[i].Level == risks[j].Level {
			return risks[i].Annotation < risks[j].Annotation
		}
		return compareRisk(risks[i].Level, risks[j].Level, "desc")
	})
	return risks
}

func annotationControllerFromKey(key string) string {
	switch {
	case strings.Contains(key, "nginx"):
		return "ingress-nginx"
	case strings.Contains(key, "traefik"):
		return "traefik"
	case strings.Contains(key, "kong"):
		return "kong"
	case strings.Contains(key, "apisix"):
		return "apisix"
	default:
		return "unknown"
	}
}

func annotationRiskDiagnostic(scanID string, ing networkingv1.Ingress, risk trafficGatewayAnnotationRisk, controllerType string) trafficGatewayDiagnostic {
	ruleID := "annotation-controller-specific"
	switch risk.Type {
	case "NginxSnippet":
		ruleID = "annotation-nginx-snippet-risk"
	case "NginxRewrite":
		ruleID = "annotation-rewrite-risk"
	case "ExternalAuth":
		ruleID = "annotation-external-auth-risk"
	case "RateLimit":
		ruleID = "annotation-rate-limit-risk"
	case "KongPlugin":
		ruleID = "kong-plugin-detected"
	case "APISIXPlugin":
		ruleID = "apisix-plugin-detected"
	}
	return newTrafficDiagnostic(scanID, ruleID, risk.Level, "AnnotationRisk", risk.Type+" annotation 风险", risk.Message, "该入口依赖 Controller 特定 annotation，跨 Controller 兼容性或安全边界可能受影响。", "保留现状只读治理；如后续迁移或切换 Controller，需要逐项确认 annotation 语义。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, risk.Evidence, firstNonEmpty(controllerType, risk.Controller), "", ing.Namespace, "Warning")
}

func inspectIngressTLS(scanID string, ing networkingv1.Ingress, tls networkingv1.IngressTLS, secretMap map[string]corev1.Secret, secretReadable bool, controllerType, exposure string) (trafficGatewayTLS, []trafficGatewayDiagnostic) {
	info := trafficGatewayTLS{Hosts: tls.Hosts, SecretName: tls.SecretName, Status: "Unknown", CheckStatus: "Unknown"}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	if tls.SecretName == "" {
		info.Status = "Missing"
		info.CheckStatus = "Missing"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-secret-missing", "High", "TLS", "TLS Secret 未配置", fmt.Sprintf("Ingress %s 存在 TLS 配置但未指定 secretName。", resourceKey(ing.Namespace, ing.Name)), "HTTPS 入口可能无法正常提供证书。", "配置 spec.tls[].secretName 或移除无效 TLS 配置。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}}, []string{"spec.tls[].secretName empty"}, controllerType, exposure, ing.Namespace, "Warning"))
		return info, diagnostics
	}
	if !secretReadable {
		info.Status = "Unknown"
		info.CheckStatus = "PermissionDenied"
		info.Permission = "SecretReadDenied"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-check-permission-denied", "Medium", "TLS", "TLS 检查权限不足", fmt.Sprintf("当前用户无权读取 Secret %s/%s，无法检查证书有效期和 SAN。", ing.Namespace, tls.SecretName), "TLS 证书风险无法确认，页面仅展示引用关系。", "为 OpsHub 当前用户授予只读 Secret 权限，或接受 TLS 详情降级展示。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, {Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"Secret read permission denied", "tls.key not read"}, controllerType, exposure, ing.Namespace, "Warning"))
		return info, diagnostics
	}
	secret, ok := secretMap[namespacedKey(ing.Namespace, tls.SecretName)]
	if !ok {
		info.Status = "Missing"
		info.CheckStatus = "Missing"
		severity := "High"
		if exposure == "Public" {
			severity = "Critical"
		}
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-secret-missing", severity, "TLS", "TLS Secret 不存在", fmt.Sprintf("Ingress %s 引用了 Secret %s/%s，但该 Secret 不存在。", resourceKey(ing.Namespace, ing.Name), ing.Namespace, tls.SecretName), "HTTPS 入口可能无法正常提供服务。", "创建 kubernetes.io/tls 类型 Secret，或修改 Ingress tls.secretName。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, {Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"spec.tls.secretName=" + tls.SecretName, "Secret not found"}, controllerType, exposure, ing.Namespace, "Degraded"))
		return info, diagnostics
	}
	if secret.Type != corev1.SecretTypeTLS {
		info.Status = "InvalidType"
		info.CheckStatus = "Invalid"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-cert-invalid", "High", "TLS", "TLS Secret 类型错误", fmt.Sprintf("Secret %s/%s 类型为 %s，不是 kubernetes.io/tls。", ing.Namespace, tls.SecretName, secret.Type), "Controller 可能无法读取证书。", "使用 kubernetes.io/tls 类型 Secret。", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"secret.type=" + string(secret.Type)}, controllerType, exposure, ing.Namespace, "Warning"))
		return info, diagnostics
	}
	certPEM := secret.Data[corev1.TLSCertKey]
	cert := parseLeafCertificate(certPEM)
	if cert == nil {
		info.Status = "InvalidCert"
		info.CheckStatus = "Invalid"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-cert-invalid", "High", "TLS", "TLS 证书无法解析", fmt.Sprintf("Secret %s/%s 的 tls.crt 无法解析。", ing.Namespace, tls.SecretName), "Controller 可能无法加载证书。", "重新创建有效的 TLS Secret。", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"tls.crt parse failed", "tls.key not read"}, controllerType, exposure, ing.Namespace, "Warning"))
		return info, diagnostics
	}
	info.Status = "Ready"
	info.CheckStatus = "Ready"
	info.NotBefore = cert.NotBefore.Format(time.RFC3339)
	info.NotAfter = cert.NotAfter.Format(time.RFC3339)
	info.Subject = cert.Subject.String()
	info.Issuer = cert.Issuer.String()
	info.DNSNames = append([]string{}, cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		info.IPAddresses = append(info.IPAddresses, ip.String())
	}
	days := int(time.Until(cert.NotAfter).Hours() / 24)
	info.RemainingDays = days
	matchedHosts, unmatchedHosts := certificateHostMatches(cert, tls.Hosts)
	info.MatchedHosts = matchedHosts
	info.UnmatchedHosts = unmatchedHosts
	if len(unmatchedHosts) == 0 {
		info.SANMatched = "Matched"
	} else {
		info.SANMatched = "Mismatch"
		info.CheckStatus = "SANMismatch"
		severity := "Medium"
		if exposure == "Public" || exposure == "Mixed" {
			severity = "High"
		}
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-cert-san-mismatch", severity, "TLS", "TLS 证书域名不匹配", fmt.Sprintf("Secret %s/%s 的证书 SAN 不匹配 Ingress host。", ing.Namespace, tls.SecretName), "用户访问 HTTPS 时可能收到证书域名错误。", "替换包含正确 SAN 的证书，或调整 Ingress host。", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, {Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"hosts=" + strings.Join(tls.Hosts, ","), "matchedHosts=" + strings.Join(matchedHosts, ","), "unmatchedHosts=" + strings.Join(unmatchedHosts, ","), "tls.key not read"}, controllerType, exposure, ing.Namespace, "Warning"))
	}
	if days < 0 {
		info.Status = "Expired"
		info.CheckStatus = "Expired"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-cert-expired", "Critical", "TLS", "TLS 证书已过期", fmt.Sprintf("Secret %s/%s 的证书已过期。", ing.Namespace, tls.SecretName), "HTTPS 入口将出现证书错误。", "尽快续期并更新 TLS Secret。", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"notAfter=" + info.NotAfter, "tls.key not read"}, controllerType, exposure, ing.Namespace, "Warning"))
	} else if days <= 7 {
		info.Status = "ExpiringSoon"
		info.CheckStatus = "ExpiringSoon"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-cert-expiring-soon", "High", "TLS", "TLS 证书即将过期", fmt.Sprintf("Secret %s/%s 的证书将在 %d 天内过期。", ing.Namespace, tls.SecretName, days), "HTTPS 入口即将出现证书风险。", "续期证书并更新 TLS Secret。", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"notAfter=" + info.NotAfter, "remainingDays=" + strconv.Itoa(days), "tls.key not read"}, controllerType, exposure, ing.Namespace, "Warning"))
	} else if days <= 30 {
		info.Status = "ExpiringSoon"
		info.CheckStatus = "ExpiringSoon"
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "ingress-tls-cert-expiring-soon", "Medium", "TLS", "TLS 证书 30 天内过期", fmt.Sprintf("Secret %s/%s 的证书将在 %d 天内过期。", ing.Namespace, tls.SecretName, days), "HTTPS 入口存在证书续期风险。", "提前续期证书并更新 TLS Secret。", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName}}, []string{"notAfter=" + info.NotAfter, "remainingDays=" + strconv.Itoa(days), "tls.key not read"}, controllerType, exposure, ing.Namespace, "Warning"))
	}
	return info, diagnostics
}

func identifyTrafficControllers(classes []networkingv1.IngressClass, gatewayItems []trafficGatewayAPIResource, deployments []appsv1.Deployment, daemonSets []appsv1.DaemonSet, pods []corev1.Pod, services []corev1.Service, ingresses []networkingv1.Ingress, observability trafficGatewayObservability, customResources map[string]trafficGatewayDiscoveredResource) []trafficGatewayController {
	controllers := make(map[string]*trafficGatewayController)
	for _, dep := range deployments {
		classifyWorkloadController(controllers, "Deployment", dep.Namespace, dep.Name, dep.Labels, dep.Spec.Template.Spec.Containers, dep.Spec.Selector.MatchLabels, deploymentReady(dep), services)
	}
	for _, ds := range daemonSets {
		classifyWorkloadController(controllers, "DaemonSet", ds.Namespace, ds.Name, ds.Labels, ds.Spec.Template.Spec.Containers, ds.Spec.Selector.MatchLabels, daemonSetReady(ds), services)
	}
	for _, svc := range services {
		classifyServiceController(controllers, svc)
	}
	for _, class := range classes {
		t := controllerTypeFromIngressClass(class.Spec.Controller)
		if t == "" {
			continue
		}
		key := t + "/inferred/" + class.Name
		ctrl := findControllerByType(controllers, t)
		if ctrl == nil {
			ctrl = &trafficGatewayController{
				ControllerType: t, ControllerName: class.Name, Type: t, Category: controllerCategory(t), Adapter: t + "-adapter", Name: class.Name, Health: "Unknown", RiskLevel: controllerRiskLevel(t),
				Confidence: "Medium", Inference: true, Evidence: []string{"IngressClass " + class.Name + " spec.controller=" + class.Spec.Controller}, SupportedAPIs: controllerSupportedAPIs(t), Capabilities: controllerCapabilities(t),
				ServiceRefs: []trafficGatewayServiceRef{}, Exposure: trafficGatewayExposure{Level: "Unknown", Confidence: "Low", Evidence: []string{"No controller Service matched"}},
				RecognitionMode: recognitionModeForController(t),
			}
			controllers[key] = ctrl
		}
		ctrl.IngressClasses = append(ctrl.IngressClasses, class.Name)
		ctrl.Evidence = append(ctrl.Evidence, "IngressClass "+class.Name+" spec.controller="+class.Spec.Controller)
	}
	for _, item := range gatewayItems {
		if item.Kind != "GatewayClass" || item.Controller == "" {
			continue
		}
		t := controllerTypeFromGatewayClass(item.Controller)
		if t == "" {
			continue
		}
		ctrl := findControllerByType(controllers, t)
		if ctrl == nil {
			key := t + "/gatewayclass/" + item.Name
			ctrl = &trafficGatewayController{ControllerType: t, ControllerName: item.Name, Type: t, Category: controllerCategory(t), Adapter: t + "-adapter", Name: item.Name, Health: "Unknown", RiskLevel: controllerRiskLevel(t), Confidence: "Medium", Inference: true, RecognitionMode: recognitionModeForController(t), Evidence: []string{"GatewayClass " + item.Name + " spec.controllerName=" + item.Controller}, SupportedAPIs: controllerSupportedAPIs(t), Capabilities: controllerCapabilities(t), ServiceRefs: []trafficGatewayServiceRef{}, Exposure: trafficGatewayExposure{Level: "Unknown", Confidence: "Low", Evidence: []string{"No controller Service matched"}}}
			controllers[key] = ctrl
		}
		ctrl.GatewayClasses = append(ctrl.GatewayClasses, item.Name)
		ctrl.Evidence = append(ctrl.Evidence, "GatewayClass "+item.Name+" spec.controllerName="+item.Controller)
	}
	classifyCRDDiscoveredControllers(controllers, customResources)
	for _, pod := range pods {
		t := controllerTypeFromLabelsImageArgs(pod.Labels, pod.Spec.Containers)
		if t == "" {
			continue
		}
		ctrl := findControllerByType(controllers, t)
		if ctrl != nil {
			ctrl.Evidence = append(ctrl.Evidence, "Pod "+pod.Namespace+"/"+pod.Name+" matched "+t)
		}
	}
	result := make([]trafficGatewayController, 0, len(controllers))
	for _, ctrl := range controllers {
		finalizeTrafficController(ctrl)
		ctrl.IngressClasses = uniqueStrings(ctrl.IngressClasses)
		ctrl.GatewayClasses = uniqueStrings(ctrl.GatewayClasses)
		ctrl.Evidence = uniqueStrings(nonEmptyStrings(ctrl.Evidence))
		ctrl.Addresses = uniqueStrings(ctrl.Addresses)
		ctrl.Confidence = confidenceFromEvidence(ctrl.Evidence, ctrl.Inference)
		ctrl.RecognitionMode = recognitionModeForController(ctrl.Type)
		if ctrl.RecognitionMode == "BestEffort" && ctrl.Confidence == "Low" {
			ctrl.RiskLevel = maxRisk(ctrl.RiskLevel, "Medium")
			ctrl.RiskReasons = append(ctrl.RiskReasons, "best-effort-low-confidence")
		}
		if ctrl.Type == "ingress-nginx" && observability.NginxSourceID > 0 {
			ctrl.Logs = &trafficGatewayLogRef{NginxSourceID: observability.NginxSourceID, Enabled: observability.LogsEnabled, Health: observability.Health}
		}
		result = append(result, *ctrl)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Type == result[j].Type {
			return result[i].Name < result[j].Name
		}
		return result[i].Type < result[j].Type
	})
	return result
}

func classifyWorkloadController(controllers map[string]*trafficGatewayController, kind, namespace, name string, labels map[string]string, containers []corev1.Container, selector map[string]string, ready bool, services []corev1.Service) {
	t, evidence := detectControllerFromWorkload(kind, namespace, name, labels, containers)
	if t == "" {
		return
	}
	key := t + "/" + namespace + "/" + name
	serviceRefs := matchControllerServices(namespace, selector, services)
	serviceName, serviceType, addresses := primaryServiceSummary(serviceRefs)
	version := containerImageVersion(containers)
	health := "Ready"
	if !ready {
		health = "Degraded"
	}
	for _, svc := range serviceRefs {
		evidence = append(evidence, fmt.Sprintf("Service %s/%s type=%s matched workload selector", svc.Namespace, svc.Name, svc.Type))
	}
	controllers[key] = &trafficGatewayController{
		ControllerType: t, ControllerName: name, Type: t, Category: controllerCategory(t), Adapter: t + "-adapter", Name: name, Namespace: namespace,
		WorkloadRef: &trafficGatewayResourceRef{Kind: kind, Namespace: namespace, Name: name}, ServiceRefs: serviceRefs,
		WorkloadKind: kind, WorkloadName: name, ServiceName: serviceName, ServiceType: serviceType, Addresses: addresses, Version: version,
		Exposure:      mergeServiceRefExposure(serviceRefs),
		SupportedAPIs: controllerSupportedAPIs(t), Capabilities: controllerCapabilities(t), ManagedResources: []trafficGatewayManagedCount{}, Health: health,
		RiskLevel: controllerRiskLevel(t), RiskReasons: controllerRiskReasons(t), Confidence: "High", Inference: false, RecognitionMode: recognitionModeForController(t), Evidence: evidence, ManagedBy: managedBy(labels),
	}
}

func classifyServiceController(controllers map[string]*trafficGatewayController, svc corev1.Service) {
	t, evidence := detectControllerFromService(svc)
	if t == "" {
		return
	}
	ctrl := findControllerByTypeNamespace(controllers, t, svc.Namespace)
	ref := trafficGatewayServiceRef{Namespace: svc.Namespace, Name: svc.Name, Type: string(svc.Spec.Type), Addresses: serviceAddresses(svc), Exposure: serviceExposure(svc)}
	if ctrl == nil {
		key := t + "/service/" + svc.Namespace + "/" + svc.Name
		ctrl = &trafficGatewayController{
			ControllerType: t, ControllerName: svc.Name, Type: t, Category: controllerCategory(t), Adapter: t + "-adapter", Name: svc.Name, Namespace: svc.Namespace,
			ServiceName: svc.Name, ServiceType: string(svc.Spec.Type), ServiceRefs: []trafficGatewayServiceRef{ref}, Addresses: ref.Addresses, Exposure: ref.Exposure,
			SupportedAPIs: controllerSupportedAPIs(t), Capabilities: controllerCapabilities(t), ManagedResources: []trafficGatewayManagedCount{}, Health: "Unknown",
			RiskLevel: controllerRiskLevel(t), RiskReasons: controllerRiskReasons(t), Confidence: "Low", Inference: true, RecognitionMode: recognitionModeForController(t), Evidence: evidence,
		}
		controllers[key] = ctrl
		return
	}
	ctrl.ServiceRefs = append(ctrl.ServiceRefs, ref)
	ctrl.Addresses = append(ctrl.Addresses, ref.Addresses...)
	ctrl.Evidence = append(ctrl.Evidence, evidence...)
	ctrl.Exposure = mergeServiceRefExposure(ctrl.ServiceRefs)
}

func classifyCRDDiscoveredControllers(controllers map[string]*trafficGatewayController, resources map[string]trafficGatewayDiscoveredResource) {
	for _, res := range resources {
		t := controllerTypeFromCRDGroup(res.Group)
		if t == "" {
			continue
		}
		if findControllerByType(controllers, t) != nil {
			continue
		}
		key := t + "/crd/" + res.Group
		controllers[key] = &trafficGatewayController{
			ControllerType:  t,
			ControllerName:  t + "-crd-detected",
			Type:            t,
			Category:        controllerCategory(t),
			Adapter:         t + "-adapter",
			Name:            t + "-crd-detected",
			Health:          "Unknown",
			RiskLevel:       controllerRiskLevel(t),
			RiskReasons:     controllerRiskReasons(t),
			Confidence:      "Low",
			Inference:       true,
			RecognitionMode: recognitionModeForController(t),
			Evidence:        []string{fmt.Sprintf("CRD discovery group=%s resource=%s version=%s", res.Group, res.Resource, res.Version)},
			SupportedAPIs:   controllerSupportedAPIs(t),
			Capabilities:    controllerCapabilities(t),
			ServiceRefs:     []trafficGatewayServiceRef{},
			Exposure:        trafficGatewayExposure{Level: "Unknown", Confidence: "Low", Evidence: []string{"Controller inferred from CRD discovery only"}},
		}
	}
}

func controllerTypeFromCRDGroup(group string) string {
	lower := strings.ToLower(group)
	switch group {
	case "cilium.io":
		return "cilium"
	case "networking.istio.io", "security.istio.io", "telemetry.istio.io":
		return "istio"
	case "gateway.envoyproxy.io":
		return "envoy-gateway"
	case "gateway.nginx.org", "nginx.org":
		return "nginx-gateway-fabric"
	case "apisix.apache.org":
		return "apisix"
	case "elbv2.k8s.aws", "networking.gke.io":
		return "cloud-lb"
	default:
		if strings.Contains(lower, "azure") || strings.Contains(lower, "alibaba") || strings.Contains(lower, "aliyun") ||
			strings.Contains(lower, "tencent") || strings.Contains(lower, "qcloud") || strings.Contains(lower, "huawei") {
			return "cloud-lb"
		}
		return ""
	}
}

func detectControllerFromWorkload(kind, namespace, name string, labels map[string]string, containers []corev1.Container) (string, []string) {
	candidates := map[string][]string{}
	add := func(t, evidence string) {
		if t == "" || evidence == "" {
			return
		}
		candidates[t] = append(candidates[t], evidence)
	}
	for key, value := range labels {
		if t := controllerTypeFromText(key + " " + value); t != "" {
			add(t, fmt.Sprintf("%s %s/%s label %s=%s", kind, namespace, name, key, value))
		}
	}
	if t := controllerTypeFromText(name); t != "" {
		add(t, fmt.Sprintf("%s name %s/%s matched %s", kind, namespace, name, t))
	}
	for _, c := range containers {
		if t := controllerTypeFromText(c.Image); t != "" {
			add(t, "container image "+c.Image)
		}
		if t := controllerTypeFromText(c.Name); t != "" {
			add(t, "container name "+c.Name)
		}
		for _, arg := range c.Args {
			if t := controllerTypeFromText(arg); t != "" {
				add(t, "container arg "+arg)
			}
		}
	}
	return bestControllerCandidate(candidates)
}

func detectControllerFromService(svc corev1.Service) (string, []string) {
	candidates := map[string][]string{}
	add := func(t, evidence string) {
		if t == "" || evidence == "" {
			return
		}
		candidates[t] = append(candidates[t], evidence)
	}
	if t := controllerTypeFromText(svc.Name); t != "" {
		add(t, fmt.Sprintf("Service name %s/%s matched %s", svc.Namespace, svc.Name, t))
	}
	for key, value := range svc.Labels {
		if t := controllerTypeFromText(key + " " + value); t != "" {
			add(t, fmt.Sprintf("Service %s/%s label %s=%s", svc.Namespace, svc.Name, key, value))
		}
	}
	for key, value := range svc.Annotations {
		if t := controllerTypeFromText(key + " " + value); t != "" {
			add(t, fmt.Sprintf("Service %s/%s annotation %s=%s", svc.Namespace, svc.Name, key, value))
		}
	}
	if cloudLBAnnotationEvidence(svc.Annotations, svc.Spec.LoadBalancerClass).controllerType == "cloud-lb" {
		for _, evidence := range cloudLBAnnotationEvidence(svc.Annotations, svc.Spec.LoadBalancerClass).evidence {
			add("cloud-lb", fmt.Sprintf("Service %s/%s %s", svc.Namespace, svc.Name, evidence))
		}
	}
	return bestControllerCandidate(candidates)
}

func controllerTypeFromLabelsImageArgs(labels map[string]string, containers []corev1.Container) string {
	t, _ := detectControllerFromWorkload("Workload", "", "", labels, containers)
	return t
}

func controllerTypeFromText(text string) string {
	value := strings.ToLower(text)
	switch {
	case strings.Contains(value, "ingress-nginx") || strings.Contains(value, "k8s.io/ingress-nginx") || strings.Contains(value, "nginx-ingress-controller"):
		return "ingress-nginx"
	case strings.Contains(value, "traefik"):
		return "traefik"
	case strings.Contains(value, "haproxy"):
		return "haproxy"
	case strings.Contains(value, "kong"):
		return "kong"
	case strings.Contains(value, "contour") || strings.Contains(value, "projectcontour"):
		return "contour"
	case strings.Contains(value, "cilium"):
		return "cilium"
	case strings.Contains(value, "istio-ingressgateway") || strings.Contains(value, "istio/proxyv2"):
		return "istio"
	case strings.Contains(value, "envoyproxy/gateway") || strings.Contains(value, "envoy-gateway"):
		return "envoy-gateway"
	case strings.Contains(value, "nginx-gateway-fabric") || strings.Contains(value, "nginx-gateway"):
		return "nginx-gateway-fabric"
	case strings.Contains(value, "apisix"):
		return "apisix"
	case strings.Contains(value, "aws-load-balancer-controller") || strings.Contains(value, "alb-ingress-controller") ||
		strings.Contains(value, "ingress-gce") || strings.Contains(value, "gke") && strings.Contains(value, "gateway") ||
		strings.Contains(value, "azure") && strings.Contains(value, "gateway") ||
		strings.Contains(value, "load-balancer-controller") || strings.Contains(value, "loadbalancer-controller"):
		return "cloud-lb"
	default:
		return ""
	}
}

func bestControllerCandidate(candidates map[string][]string) (string, []string) {
	bestType := ""
	bestEvidence := []string{}
	for t, evidence := range candidates {
		if len(evidence) > len(bestEvidence) || (len(evidence) == len(bestEvidence) && (bestType == "" || t < bestType)) {
			bestType = t
			bestEvidence = evidence
		}
	}
	return bestType, bestEvidence
}

func controllerTypeFromIngressClass(controller string) string {
	value := strings.ToLower(controller)
	switch {
	case strings.Contains(value, "ingress-nginx"):
		return "ingress-nginx"
	case strings.Contains(value, "traefik"):
		return "traefik"
	case strings.Contains(value, "haproxy"):
		return "haproxy"
	case strings.Contains(value, "kong"):
		return "kong"
	case strings.Contains(value, "contour"):
		return "contour"
	case strings.Contains(value, "cilium"):
		return "cilium"
	case strings.Contains(value, "istio"):
		return "istio"
	case strings.Contains(value, "envoy"):
		return "envoy-gateway"
	case strings.Contains(value, "nginx") && strings.Contains(value, "gateway"):
		return "nginx-gateway-fabric"
	case strings.Contains(value, "apisix"):
		return "apisix"
	case strings.Contains(value, "ingress.k8s.aws") || strings.Contains(value, "ingress-gce") || strings.Contains(value, "gce") || strings.Contains(value, "gke") || strings.Contains(value, "azure"):
		return "cloud-lb"
	default:
		return ""
	}
}

func controllerTypeFromGatewayClass(controller string) string {
	value := strings.ToLower(controller)
	switch {
	case strings.Contains(value, "traefik"):
		return "traefik"
	case strings.Contains(value, "haproxy"):
		return "haproxy"
	case strings.Contains(value, "kong"):
		return "kong"
	case strings.Contains(value, "contour"):
		return "contour"
	case strings.Contains(value, "cilium"):
		return "cilium"
	case strings.Contains(value, "istio"):
		return "istio"
	case strings.Contains(value, "envoy"):
		return "envoy-gateway"
	case strings.Contains(value, "nginx"):
		return "nginx-gateway-fabric"
	case strings.Contains(value, "apisix"):
		return "apisix"
	case strings.Contains(value, "gke") || strings.Contains(value, "aws") || strings.Contains(value, "alb") || strings.Contains(value, "azure") || strings.Contains(value, "cloud"):
		return "cloud-lb"
	default:
		return ""
	}
}

func controllerCategory(t string) string {
	switch t {
	case "ingress-nginx":
		return "legacy-ingress"
	case "traefik", "haproxy", "contour":
		return "general-ingress"
	case "kong", "apisix":
		return "api-gateway"
	case "envoy-gateway", "nginx-gateway-fabric":
		return "gateway-api-native"
	case "istio":
		return "service-mesh"
	case "cilium":
		return "cni-gateway"
	case "cloud-lb":
		return "cloud-provider"
	default:
		return "unknown"
	}
}

func controllerSupportedAPIs(t string) []string {
	switch t {
	case "ingress-nginx":
		return []string{"Ingress"}
	case "envoy-gateway", "nginx-gateway-fabric", "cloud-lb":
		return []string{"Gateway API"}
	default:
		return []string{"Ingress", "Gateway API"}
	}
}

func controllerCapabilities(t string) trafficGatewayCapabilities {
	supportsIngress := t != "envoy-gateway" && t != "nginx-gateway-fabric"
	supportsGateway := t != "ingress-nginx"
	return trafficGatewayCapabilities{
		SupportsIngress: supportsIngress, SupportsGatewayAPI: supportsGateway, SupportsGatewayClass: supportsGateway, SupportsHTTPRoute: supportsGateway,
		SupportsManagedInstall:     false,
		SuitableForExistingIngress: mapBoolText(supportsIngress && t != "ingress-nginx"),
		SuitableForNewGatewayAPI:   mapBoolText(supportsGateway),
	}
}

func controllerRiskLevel(t string) string {
	if t == "ingress-nginx" {
		return "High"
	}
	return "Low"
}

func controllerRiskReasons(t string) []string {
	if t == "ingress-nginx" {
		return []string{"ingress-nginx-retired"}
	}
	return []string{}
}

func recognitionModeForController(t string) string {
	switch t {
	case "ingress-nginx", "traefik":
		return "Must"
	case "haproxy", "kong", "contour":
		return "Should"
	case "cilium", "istio", "envoy-gateway", "nginx-gateway-fabric", "apisix", "cloud-lb":
		return "BestEffort"
	default:
		return "BestEffort"
	}
}

func fillTrafficControllerCounts(ctrl *trafficGatewayController, ingresses []trafficGatewayIngress, gateways []trafficGatewayAPIResource) {
	count := 0
	for _, ing := range ingresses {
		if ing.Controller.Type == ctrl.Type {
			count++
		}
	}
	gatewayCount := 0
	for _, item := range gateways {
		if item.Kind == "Gateway" {
			for _, cls := range ctrl.GatewayClasses {
				if strings.Contains(strings.Join(item.ConditionsText(), " "), cls) {
					gatewayCount++
				}
			}
		}
	}
	ctrl.IngressCount = count
	ctrl.GatewayCount = gatewayCount
	ctrl.ManagedResources = []trafficGatewayManagedCount{{Kind: "Ingress", Count: count}, {Kind: "Gateway", Count: gatewayCount}}
}

func (r trafficGatewayAPIResource) ConditionsText() []string {
	parts := []string{r.Name, r.Controller}
	for _, c := range r.Conditions {
		parts = append(parts, c.Type, c.Status, c.Reason, c.Message)
	}
	return parts
}

func inferIngressController(className string, classMap map[string]networkingv1.IngressClass, controllers []trafficGatewayController) (string, string, []string, bool) {
	if className != "" {
		if class, ok := classMap[className]; ok {
			t := controllerTypeFromIngressClass(class.Spec.Controller)
			evidence := []string{"IngressClass " + className + " spec.controller=" + class.Spec.Controller}
			for _, ctrl := range controllers {
				if ctrl.Type == t {
					return t, ctrl.Name, append(evidence, ctrl.Evidence...), ctrl.Inference
				}
			}
			if t != "" {
				return t, className, evidence, true
			}
		}
		return "unknown", className, []string{"IngressClass " + className + " not found or unknown controller"}, true
	}
	for _, ctrl := range controllers {
		for _, cls := range ctrl.IngressClasses {
			if cls != "" {
				return ctrl.Type, ctrl.Name, []string{"No ingressClassName; inferred from available controller " + ctrl.Type}, true
			}
		}
	}
	return "unknown", "", []string{"No ingressClassName and no default controller identified"}, true
}

func (h *AddonHandler) collectTrafficGatewayObservability(ctx context.Context, clusterID uint) trafficGatewayObservability {
	result := trafficGatewayObservability{LogsEnabled: false, Health: "not_configured", MatchStatus: "Unmatched", Confidence: "Low", Route: "/nginx/config", Message: "未发现匹配的 k8s_ingress 日志源"}
	if h.db == nil {
		return result
	}
	var sources []nginxmodel.NginxSource
	if err := h.db.WithContext(ctx).
		Where("type = ? AND cluster_id = ? AND deleted_at IS NULL", nginxmodel.SourceTypeK8sIngress, clusterID).
		Find(&sources).Error; err != nil || len(sources) == 0 {
		return result
	}
	src := sources[0]
	result.NginxSourceID = src.ID
	result.LogsEnabled = src.Status == 1
	result.MatchStatus = "Matched"
	result.Confidence = "Medium"
	result.Health = "healthy"
	if !result.LogsEnabled {
		result.Health = "disabled"
	}
	if src.LastError != "" {
		result.Health = "warning"
		result.Message = src.LastError
	} else {
		result.Message = "已发现 k8s_ingress 日志源"
	}
	if src.LastCollectAt != nil {
		result.LastCollectAt = src.LastCollectAt.Format(time.RFC3339)
	}
	result.Route = "/nginx/config"
	return result
}

func (h *AddonHandler) collectTrafficGatewayLogLinks(ctx context.Context, clusterID uint, scanID string, ingresses []trafficGatewayIngress, gateways []trafficGatewayAPIResource, controllers []trafficGatewayController) (trafficGatewayLogLinksSummary, []trafficGatewayDiagnostic) {
	summary := trafficGatewayLogLinksSummary{Status: "NotConfigured", Message: "未配置 k8s_ingress 日志源"}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	sources := h.trafficGatewayLogSources(ctx, clusterID)
	if len(sources) == 0 {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "log-source-not-configured", "Low", "Observability", "未配置入口访问日志源", "未发现匹配当前集群的 k8s_ingress 日志源。", "入口资源无法直接跳转到访问日志分析。", "如需日志联动，请在 Nginx 统计中配置 k8s_ingress 日志源。", nil, []string{"nginx_sources type=k8s_ingress not found"}, "", "", "", "Unknown"))
		return summary, diagnostics
	}
	summary.Status = "Matched"
	summary.Message = "已检测到 k8s_ingress 日志源"
	count := func(resp trafficGatewayLogLinkResponse) {
		switch resp.Status {
		case "Matched":
			summary.Matched++
		case "PartialMatched":
			summary.PartialMatched++
		case "MultipleCandidates":
			summary.MultipleCandidates++
		case "NotConfigured":
			summary.NotConfigured++
		default:
			if resp.Confidence == "Low" || resp.Confidence == "Unknown" {
				summary.LowConfidence++
			}
		}
		if resp.Confidence == "Low" || resp.Confidence == "Unknown" {
			summary.LowConfidence++
		}
	}
	for _, ing := range ingresses {
		host := ""
		if len(ing.Hosts) > 0 {
			host = ing.Hosts[0]
		}
		resp := matchTrafficGatewayLogSources(sources, trafficGatewayAffectedResource{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, host, ing.EffectiveController.Type, ing.EffectiveController.Name, ing.Namespace)
		count(resp)
		if resp.Status == "MultipleCandidates" {
			diagnostics = append(diagnostics, trafficLogDiagnostic(scanID, "log-source-multiple-candidates", "Low", "多个日志源可能匹配入口资源", "多个 k8s_ingress 日志源都可能匹配该入口资源。", trafficGatewayAffectedResource{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, resp.Candidates))
		}
		if resp.Confidence == "Low" || resp.Confidence == "Unknown" {
			diagnostics = append(diagnostics, trafficLogDiagnostic(scanID, "log-source-low-confidence", "Low", "入口日志源匹配可信度低", "OpsHub 只能通过弱证据推断该入口资源的日志源。", trafficGatewayAffectedResource{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, append(resp.MatchedSources, resp.Candidates...)))
		}
	}
	for _, ctrl := range controllers {
		resp := matchTrafficGatewayLogSources(sources, trafficGatewayAffectedResource{Kind: "Controller", Namespace: ctrl.Namespace, Name: ctrl.Name}, "", ctrl.Type, ctrl.Name, ctrl.Namespace)
		count(resp)
	}
	for _, item := range gateways {
		if item.Kind != "Gateway" && item.Kind != "HTTPRoute" {
			continue
		}
		host := ""
		if len(item.Hosts) > 0 {
			host = item.Hosts[0]
		}
		resp := matchTrafficGatewayLogSources(sources, trafficGatewayAffectedResource{Kind: item.Kind, Namespace: item.Namespace, Name: item.Name}, host, item.Controller, item.Name, item.Namespace)
		count(resp)
	}
	if summary.MultipleCandidates > 0 {
		summary.Status = "MultipleCandidates"
	} else if summary.Matched == 0 && summary.PartialMatched > 0 {
		summary.Status = "PartialMatched"
	} else if summary.Matched == 0 && summary.PartialMatched == 0 {
		summary.Status = "Unknown"
	}
	return summary, diagnostics
}

func (h *AddonHandler) trafficGatewayLogSources(ctx context.Context, clusterID uint) []nginxmodel.NginxSource {
	if h == nil || h.db == nil {
		return nil
	}
	var sources []nginxmodel.NginxSource
	if err := h.db.WithContext(ctx).
		Where("type = ? AND cluster_id = ? AND deleted_at IS NULL", nginxmodel.SourceTypeK8sIngress, clusterID).
		Find(&sources).Error; err != nil {
		return nil
	}
	return sources
}

func (h *AddonHandler) trafficGatewayLogLinkForResource(ctx context.Context, clusterID uint, state *trafficGatewayState, ref trafficGatewayAffectedResource, host string) trafficGatewayLogLinkResponse {
	sources := h.trafficGatewayLogSources(ctx, clusterID)
	controllerType, controllerName, namespace := "", "", ref.Namespace
	switch ref.Kind {
	case "Ingress":
		for _, ing := range state.Ingresses {
			if ing.Namespace == ref.Namespace && ing.Name == ref.Name {
				controllerType = ing.EffectiveController.Type
				controllerName = ing.EffectiveController.Name
				if host == "" && len(ing.Hosts) > 0 {
					host = ing.Hosts[0]
				}
				break
			}
		}
	case "Gateway", "HTTPRoute":
		for _, item := range state.GatewayAPIResources {
			if item.Kind == ref.Kind && item.Namespace == ref.Namespace && item.Name == ref.Name {
				controllerType = item.Controller
				controllerName = item.Name
				if host == "" && len(item.Hosts) > 0 {
					host = item.Hosts[0]
				}
				break
			}
		}
	case "Controller":
		for _, ctrl := range state.Controllers {
			if ctrl.Namespace == ref.Namespace && ctrl.Name == ref.Name {
				controllerType = ctrl.Type
				controllerName = ctrl.Name
				break
			}
		}
	case "Host":
		for _, ing := range state.Ingresses {
			if containsString(ing.Hosts, host) {
				controllerType = ing.EffectiveController.Type
				controllerName = ing.EffectiveController.Name
				namespace = ing.Namespace
				break
			}
		}
	}
	response := matchTrafficGatewayLogSources(sources, ref, host, controllerType, controllerName, namespace)
	response.ScanID = state.ScanID
	response.SnapshotTime = state.SnapshotTime
	response.Summary = state.LogLinksSummary
	return response
}

func matchTrafficGatewayLogSources(sources []nginxmodel.NginxSource, ref trafficGatewayAffectedResource, host, controllerType, controllerName, namespace string) trafficGatewayLogLinkResponse {
	response := trafficGatewayLogLinkResponse{
		ResourceRef:    ref,
		Host:           host,
		Status:         "NotConfigured",
		Confidence:     "Unknown",
		MatchedSources: []trafficGatewayLogLinkSource{},
		Candidates:     []trafficGatewayLogLinkSource{},
		Warnings:       []string{},
	}
	if len(sources) == 0 {
		response.Warnings = append(response.Warnings, "未配置 k8s_ingress 日志源")
		return response
	}
	for _, src := range sources {
		link := trafficGatewayLogLinkSourceFromNginx(src, host)
		score := 0
		if ref.Kind == "Ingress" && src.Namespace == ref.Namespace && src.IngressName == ref.Name {
			score += 5
			link.Evidence = append(link.Evidence, "matched namespace + ingressName")
		}
		if src.Namespace != "" && src.Namespace == namespace {
			score += 2
			link.Evidence = append(link.Evidence, "matched namespace "+namespace)
		}
		if controllerName != "" && (strings.Contains(strings.ToLower(src.K8sPodSelector), strings.ToLower(controllerName)) || strings.Contains(strings.ToLower(src.Name), strings.ToLower(controllerName))) {
			score += 2
			link.Evidence = append(link.Evidence, "matched controller workload/name "+controllerName)
		}
		if controllerType != "" && (strings.Contains(strings.ToLower(src.K8sPodSelector), strings.ToLower(controllerType)) || strings.Contains(strings.ToLower(src.Name), strings.ToLower(controllerType))) {
			score += 1
			link.ControllerType = controllerType
			link.Evidence = append(link.Evidence, "matched controller type "+controllerType)
		}
		if src.LogFormat != "" && !strings.Contains(strings.ToLower(src.LogFormat), "nginx") && !strings.Contains(strings.ToLower(src.LogFormat), "json") && !strings.Contains(strings.ToLower(src.LogFormat), "combined") {
			response.Warnings = append(response.Warnings, fmt.Sprintf("source %d parser may not match nginx access log", src.ID))
		}
		if score >= 5 {
			response.MatchedSources = append(response.MatchedSources, link)
		} else if score > 0 {
			response.Candidates = append(response.Candidates, link)
		}
	}
	switch {
	case len(response.MatchedSources) > 1:
		response.Status = "MultipleCandidates"
		response.Confidence = "Medium"
		response.Candidates = append(response.Candidates, response.MatchedSources...)
	case len(response.MatchedSources) == 1:
		response.Status = "Matched"
		response.Confidence = "High"
	case len(response.Candidates) > 1:
		response.Status = "MultipleCandidates"
		response.Confidence = "Low"
	case len(response.Candidates) == 1:
		response.Status = "PartialMatched"
		response.Confidence = "Medium"
		if len(response.Candidates[0].Evidence) <= 1 {
			response.Confidence = "Low"
		}
	case len(sources) > 0:
		response.Status = "Unknown"
		response.Confidence = "Low"
		response.Warnings = append(response.Warnings, "存在日志源，但无法和该入口资源建立可信匹配")
	}
	return response
}

func trafficGatewayLogLinkSourceFromNginx(src nginxmodel.NginxSource, host string) trafficGatewayLogLinkSource {
	parser := firstNonEmpty(src.LogFormat, "nginx")
	return trafficGatewayLogLinkSource{
		SourceID:       strconv.FormatUint(uint64(src.ID), 10),
		SourceType:     string(src.Type),
		Parser:         parser,
		ControllerType: "ingress-nginx",
		Namespace:      src.Namespace,
		Workload:       src.K8sPodSelector,
		IngressName:    src.IngressName,
		Evidence:       []string{fmt.Sprintf("nginx source %d %s", src.ID, src.Name)},
		JumpURL:        trafficGatewayLogJumpURL(src, host),
	}
}

func trafficGatewayLogJumpURL(src nginxmodel.NginxSource, host string) string {
	values := url.Values{}
	values.Set("sourceId", strconv.FormatUint(uint64(src.ID), 10))
	if host != "" && host != "*" {
		values.Set("host", host)
	}
	return "/nginx/access-logs?" + values.Encode()
}

func trafficLogDiagnostic(scanID, ruleID, severity, title, message string, ref trafficGatewayAffectedResource, sources []trafficGatewayLogLinkSource) trafficGatewayDiagnostic {
	evidence := make([]string, 0, len(sources)+1)
	for _, source := range sources {
		evidence = append(evidence, fmt.Sprintf("sourceId=%s namespace=%s workload=%s evidence=%s", source.SourceID, source.Namespace, source.Workload, strings.Join(source.Evidence, ",")))
	}
	if len(evidence) == 0 {
		evidence = append(evidence, "no matching log source")
	}
	return newTrafficDiagnostic(scanID, ruleID, severity, "Observability", title, message, "入口访问日志跳转或诊断可信度受限。", "检查 Nginx 统计 k8s_ingress 日志源的 namespace、ingressName 和 Pod selector 配置。", []trafficGatewayAffectedResource{ref}, evidence, "", "", ref.Namespace, "Warning")
}

func trafficLogSummaryConfidence(summary trafficGatewayLogLinksSummary) string {
	switch summary.Status {
	case "Matched":
		return "High"
	case "PartialMatched", "MultipleCandidates":
		return "Medium"
	case "NotConfigured":
		return "Unknown"
	default:
		return "Low"
	}
}

func buildTrafficGatewayTopology(state *trafficGatewayState, root trafficGatewayResourceRef, hostFilter string) trafficGatewayTopologyResponse {
	builder := newTrafficGatewayTopologyBuilder(state, root)
	builder.addNode(topologyNodeID(root.Kind, root.Namespace, root.Name), root.Kind, root.Namespace, root.Name, root.Name, "Ready", "Low", trafficGatewayExposure{}, nil)
	includeIngress := func(ing trafficGatewayIngress) bool {
		if root.Kind == "Cluster" {
			return true
		}
		if root.Kind == "Ingress" {
			return ing.Namespace == root.Namespace && ing.Name == root.Name
		}
		if root.Kind == "Host" || hostFilter != "" {
			return hostMatchesAny(hostFilter, ing.Hosts)
		}
		return false
	}
	for _, ing := range state.Ingresses {
		if includeIngress(ing) {
			builder.addIngress(ing)
		}
	}
	includeGateway := func(item trafficGatewayAPIResource) bool {
		if root.Kind == "Cluster" {
			return item.Kind == "Gateway" || item.Kind == "HTTPRoute"
		}
		if root.Kind == item.Kind {
			return item.Namespace == root.Namespace && item.Name == root.Name
		}
		if root.Kind == "Host" || hostFilter != "" {
			return hostMatchesAny(hostFilter, item.Hosts)
		}
		if root.Kind == "Gateway" && item.Kind == "HTTPRoute" {
			for _, parent := range item.ParentRefs {
				if trafficStringFromAny(parent["namespace"]) == root.Namespace && trafficStringFromAny(parent["name"]) == root.Name {
					return true
				}
			}
		}
		return false
	}
	for _, item := range state.GatewayAPIResources {
		if includeGateway(item) && (item.Kind == "Gateway" || item.Kind == "HTTPRoute") {
			builder.addGatewayAPIResource(item)
		}
	}
	builder.addDiagnosticsForRoot()
	return builder.response()
}

type trafficGatewayTopologyBuilder struct {
	state *trafficGatewayState
	root  trafficGatewayResourceRef
	nodes map[string]trafficGatewayTopologyNode
	edges map[string]trafficGatewayTopologyEdge
}

func newTrafficGatewayTopologyBuilder(state *trafficGatewayState, root trafficGatewayResourceRef) *trafficGatewayTopologyBuilder {
	return &trafficGatewayTopologyBuilder{state: state, root: root, nodes: map[string]trafficGatewayTopologyNode{}, edges: map[string]trafficGatewayTopologyEdge{}}
}

func (b *trafficGatewayTopologyBuilder) response() trafficGatewayTopologyResponse {
	nodes := make([]trafficGatewayTopologyNode, 0, len(b.nodes))
	for _, node := range b.nodes {
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Kind == nodes[j].Kind {
			return nodes[i].Title < nodes[j].Title
		}
		return nodes[i].Kind < nodes[j].Kind
	})
	edges := make([]trafficGatewayTopologyEdge, 0, len(b.edges))
	for _, edge := range b.edges {
		edges = append(edges, edge)
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].Source+"|"+edges[i].Target < edges[j].Source+"|"+edges[j].Target })
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	for _, diag := range b.state.Diagnostics {
		if b.diagnosticMatchesRoot(diag) {
			diagnostics = append(diagnostics, diag)
		}
	}
	return trafficGatewayTopologyResponse{SchemaVersion: capability.SchemaVersion, ScanID: b.state.ScanID, SnapshotTime: b.state.SnapshotTime, Root: b.root, Nodes: nodes, Edges: edges, Diagnostics: diagnostics, DegradedPermissions: b.state.PermissionWarnings}
}

func (b *trafficGatewayTopologyBuilder) addNode(id, kind, namespace, name, title, health, riskLevel string, exposure trafficGatewayExposure, metadata map[string]interface{}) {
	if id == "" {
		return
	}
	if title == "" {
		title = resourceKey(namespace, name)
	}
	if health == "" {
		health = "Unknown"
	}
	if riskLevel == "" {
		riskLevel = "Low"
	}
	if existing, ok := b.nodes[id]; ok {
		existing.Health = mergeHealth(existing.Health, health)
		existing.RiskLevel = maxRisk(existing.RiskLevel, riskLevel)
		if len(existing.Exposure.Evidence) == 0 && len(exposure.Evidence) > 0 {
			existing.Exposure = exposure
		}
		if existing.Metadata == nil {
			existing.Metadata = metadata
		}
		b.nodes[id] = existing
		return
	}
	b.nodes[id] = trafficGatewayTopologyNode{ID: id, Kind: kind, Namespace: namespace, Name: name, Title: title, Health: health, RiskLevel: riskLevel, Exposure: exposure, Metadata: metadata}
}

func (b *trafficGatewayTopologyBuilder) addEdge(source, target, typ, label string) {
	if source == "" || target == "" || source == target {
		return
	}
	key := source + "|" + target + "|" + typ + "|" + label
	b.edges[key] = trafficGatewayTopologyEdge{Source: source, Target: target, Type: typ, Label: label}
}

func (b *trafficGatewayTopologyBuilder) addIngress(ing trafficGatewayIngress) {
	ingID := topologyNodeID("Ingress", ing.Namespace, ing.Name)
	b.addNode(ingID, "Ingress", ing.Namespace, ing.Name, resourceKey(ing.Namespace, ing.Name), ing.Health, ing.RiskLevel, ing.Exposure, map[string]interface{}{"ingressClassStatus": ing.IngressClassStatus, "tlsStatus": ing.TLSStatus, "duplicateRouteStatus": ing.DuplicateRouteStatus})
	if b.root.Kind == "Cluster" {
		b.addEdge(topologyNodeID(b.root.Kind, b.root.Namespace, b.root.Name), ingID, "routesTo", "入口资源")
	}
	for _, host := range ing.Hosts {
		hostID := topologyNodeID("Host", "", normalizeRouteHost(host))
		b.addNode(hostID, "Host", "", normalizeRouteHost(host), normalizeRouteHost(host), "Ready", "Low", ing.Exposure, nil)
		b.addEdge(hostID, ingID, "routesTo", "host")
	}
	if ing.IngressClass != "" {
		classID := topologyNodeID("IngressClass", "", ing.IngressClass)
		b.addNode(classID, "IngressClass", "", ing.IngressClass, ing.IngressClass, classHealthFromStatus(ing.IngressClassStatus), ing.RiskLevel, trafficGatewayExposure{}, map[string]interface{}{"status": ing.IngressClassStatus})
		b.addEdge(ingID, classID, "usesClass", ing.IngressClassStatus)
	}
	ctrlID := b.addControllerBrief(ing.EffectiveController)
	if ctrlID != "" {
		b.addEdge(ingID, ctrlID, "handledBy", ing.EffectiveController.Type)
	}
	for _, tls := range ing.TLS {
		if tls.SecretName == "" {
			continue
		}
		secretID := topologyNodeID("TLS Secret", ing.Namespace, tls.SecretName)
		b.addNode(secretID, "TLS Secret", ing.Namespace, tls.SecretName, resourceKey(ing.Namespace, tls.SecretName), tls.CheckStatus, tlsRiskFromStatus(tls.Status), trafficGatewayExposure{}, map[string]interface{}{"notAfter": tls.NotAfter, "remainingDays": tls.RemainingDays, "permission": tls.Permission})
		b.addEdge(ingID, secretID, "terminatesTLSWith", tls.Status)
	}
	for _, path := range ing.Paths {
		pathName := fmt.Sprintf("%s %s", normalizeRouteHost(path.Host), normalizeRoutePath(path.Path))
		pathID := topologyNodeID("Path", ing.Namespace, ing.Name+"/"+pathName)
		b.addNode(pathID, "Path", ing.Namespace, pathName, pathName, path.BackendHealth, riskFromBackendHealth(path.BackendHealth), trafficGatewayExposure{}, map[string]interface{}{"pathType": path.PathType})
		b.addEdge(ingID, pathID, "routesTo", path.PathType)
		b.addBackendPath(pathID, ing.Namespace, path.Service, path.Port, path.BackendHealth, path.EndpointReady)
	}
	if ing.DefaultBackend != nil && ing.DefaultBackend.Service != "" {
		b.addBackendPath(ingID, ing.Namespace, ing.DefaultBackend.Service, ing.DefaultBackend.Port, ing.DefaultBackend.Health, 0)
	}
	b.addLogSourceNode(trafficGatewayAffectedResource{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}, ingID, "")
}

func (b *trafficGatewayTopologyBuilder) addGatewayAPIResource(item trafficGatewayAPIResource) {
	itemID := topologyNodeID(item.Kind, item.Namespace, item.Name)
	b.addNode(itemID, item.Kind, item.Namespace, item.Name, resourceKey(item.Namespace, item.Name), item.Health, item.RiskLevel, item.Exposure, map[string]interface{}{"apiVersion": item.APIVersion})
	if b.root.Kind == "Cluster" {
		b.addEdge(topologyNodeID(b.root.Kind, b.root.Namespace, b.root.Name), itemID, "routesTo", "Gateway API")
	}
	switch item.Kind {
	case "Gateway":
		if item.GatewayClass != "" {
			classID := topologyNodeID("GatewayClass", "", item.GatewayClass)
			b.addNode(classID, "GatewayClass", "", item.GatewayClass, item.GatewayClass, "Ready", "Low", trafficGatewayExposure{}, nil)
			b.addEdge(itemID, classID, "usesClass", "gatewayClass")
		}
		ctrlID := b.addControllerByGatewayClass(item.GatewayClass)
		if ctrlID != "" {
			b.addEdge(itemID, ctrlID, "handledBy", "GatewayClass")
		}
		for _, listener := range item.Listeners {
			name := trafficStringFromAny(listener["name"])
			listenerID := topologyNodeID("Gateway Listener", item.Namespace, item.Name+"/"+name)
			title := fmt.Sprintf("%s:%d/%s", firstNonEmpty(trafficStringFromAny(listener["hostname"]), "*"), trafficIntFromAny(listener["port"]), trafficStringFromAny(listener["protocol"]))
			b.addNode(listenerID, "Gateway Listener", item.Namespace, name, title, item.Health, item.RiskLevel, item.Exposure, listener)
			b.addEdge(itemID, listenerID, "listensOn", name)
		}
		for _, ref := range item.TLSSecrets {
			if !strings.EqualFold(ref.Kind, "Secret") {
				continue
			}
			secretID := topologyNodeID("TLS Secret", ref.Namespace, ref.Name)
			b.addNode(secretID, "TLS Secret", ref.Namespace, ref.Name, resourceKey(ref.Namespace, ref.Name), "Unknown", "Low", trafficGatewayExposure{}, nil)
			b.addEdge(itemID, secretID, "terminatesTLSWith", "certificateRef")
		}
		b.addLogSourceNode(trafficGatewayAffectedResource{Kind: "Gateway", Namespace: item.Namespace, Name: item.Name}, itemID, "")
	case "HTTPRoute":
		for _, host := range item.Hosts {
			hostID := topologyNodeID("Host", "", normalizeRouteHost(host))
			b.addNode(hostID, "Host", "", normalizeRouteHost(host), normalizeRouteHost(host), "Ready", "Low", item.Exposure, nil)
			b.addEdge(hostID, itemID, "routesTo", "host")
		}
		for _, parent := range item.ParentRefs {
			ns := trafficStringFromAny(parent["namespace"])
			name := trafficStringFromAny(parent["name"])
			sectionName := trafficStringFromAny(parent["sectionName"])
			gatewayID := topologyNodeID("Gateway", ns, name)
			b.addNode(gatewayID, "Gateway", ns, name, resourceKey(ns, name), "Unknown", "Low", trafficGatewayExposure{}, nil)
			b.addEdge(itemID, gatewayID, "attachedTo", firstNonEmpty(sectionName, "parentRef"))
			if sectionName != "" {
				listenerID := topologyNodeID("Gateway Listener", ns, name+"/"+sectionName)
				b.addNode(listenerID, "Gateway Listener", ns, sectionName, sectionName, "Unknown", "Low", trafficGatewayExposure{}, nil)
				b.addEdge(itemID, listenerID, "attachedTo", "sectionName")
				b.addEdge(listenerID, gatewayID, "listensOn", sectionName)
			}
		}
		for _, rule := range item.Rules {
			for _, backend := range rule.BackendRefs {
				b.addBackendPath(itemID, backend.Namespace, backend.Name, backend.Port, "Unknown", 0)
			}
		}
		b.addLogSourceNode(trafficGatewayAffectedResource{Kind: "HTTPRoute", Namespace: item.Namespace, Name: item.Name}, itemID, "")
	}
}

func (b *trafficGatewayTopologyBuilder) addBackendPath(sourceID, namespace, serviceName string, port trafficGatewayPort, health string, endpointReady int) {
	if serviceName == "" {
		return
	}
	svcID := topologyNodeID("Service", namespace, serviceName)
	b.addNode(svcID, "Service", namespace, serviceName, resourceKey(namespace, serviceName), health, riskFromBackendHealth(health), trafficGatewayExposure{}, map[string]interface{}{"port": port})
	b.addEdge(sourceID, svcID, "forwardsTo", formatTrafficGatewayPort(port))
	endpointID := topologyNodeID("EndpointSlice", namespace, serviceName)
	endpointHealth := "Ready"
	if health == "EndpointEmpty" || endpointReady == 0 {
		endpointHealth = "Warning"
	}
	b.addNode(endpointID, "EndpointSlice", namespace, serviceName, resourceKey(namespace, serviceName), endpointHealth, riskFromBackendHealth(health), trafficGatewayExposure{}, map[string]interface{}{"readyEndpoints": endpointReady})
	b.addEdge(svcID, endpointID, "selects", "endpoints")
	if endpointReady > 0 {
		podID := topologyNodeID("Pod", namespace, serviceName+"/ready")
		b.addNode(podID, "Pod", namespace, serviceName, fmt.Sprintf("%s ready pods: %d", serviceName, endpointReady), "Ready", "Low", trafficGatewayExposure{}, map[string]interface{}{"readyEndpoints": endpointReady})
		b.addEdge(endpointID, podID, "backs", "ready endpoints")
	}
}

func (b *trafficGatewayTopologyBuilder) addControllerBrief(brief trafficGatewayControllerBrief) string {
	if brief.Type == "" || brief.Type == "unknown" {
		return ""
	}
	for _, ctrl := range b.state.Controllers {
		if ctrl.Type == brief.Type && (brief.Name == "" || ctrl.Name == brief.Name || ctrl.ControllerName == brief.Name) {
			return b.addController(ctrl)
		}
	}
	id := topologyNodeID("Controller", "", brief.Name)
	b.addNode(id, "Controller", "", brief.Name, firstNonEmpty(brief.Name, brief.Type), "Unknown", brief.RiskLevel, trafficGatewayExposure{}, map[string]interface{}{"type": brief.Type, "confidence": brief.Confidence, "inference": brief.Inference, "evidence": brief.Evidence})
	return id
}

func (b *trafficGatewayTopologyBuilder) addControllerByGatewayClass(className string) string {
	for _, ctrl := range b.state.Controllers {
		if containsString(ctrl.GatewayClasses, className) {
			return b.addController(ctrl)
		}
	}
	return ""
}

func (b *trafficGatewayTopologyBuilder) addController(ctrl trafficGatewayController) string {
	id := topologyNodeID("Controller", ctrl.Namespace, ctrl.Name)
	b.addNode(id, "Controller", ctrl.Namespace, ctrl.Name, resourceKey(ctrl.Namespace, ctrl.Name), ctrl.Health, ctrl.RiskLevel, ctrl.Exposure, map[string]interface{}{"type": ctrl.Type, "confidence": ctrl.Confidence, "inference": ctrl.Inference, "recognitionMode": ctrl.RecognitionMode, "evidence": ctrl.Evidence})
	for _, svc := range ctrl.ServiceRefs {
		svcID := topologyNodeID("Controller Service", svc.Namespace, svc.Name)
		b.addNode(svcID, "Controller Service", svc.Namespace, svc.Name, resourceKey(svc.Namespace, svc.Name), ctrl.Health, ctrl.RiskLevel, svc.Exposure, map[string]interface{}{"serviceType": svc.Type})
		b.addEdge(id, svcID, "exposesVia", svc.Type)
		for _, address := range svc.Addresses {
			addrID := topologyNodeID("LoadBalancer Address", "", address)
			b.addNode(addrID, "LoadBalancer Address", "", address, address, "Ready", exposureRisk(svc.Exposure.Level), svc.Exposure, nil)
			b.addEdge(svcID, addrID, "exposesVia", svc.Exposure.Level)
		}
	}
	return id
}

func (b *trafficGatewayTopologyBuilder) addLogSourceNode(ref trafficGatewayAffectedResource, sourceID, host string) {
	resp := matchTrafficGatewayLogSources(nil, ref, host, "", "", ref.Namespace)
	if b.state.LogLinksSummary.Status == "NotConfigured" {
		return
	}
	for _, src := range hlessLogLinksForTopology(b.state, ref, host) {
		id := topologyNodeID("Log Source", "", src.SourceID)
		health := "Ready"
		if src.SourceID == "" {
			health = "Unknown"
		}
		b.addNode(id, "Log Source", "", src.SourceID, "Log Source "+src.SourceID, health, "Low", trafficGatewayExposure{}, map[string]interface{}{"parser": src.Parser, "confidence": resp.Confidence, "jumpUrl": src.JumpURL})
		b.addEdge(sourceID, id, "hasLogSource", resp.Status)
	}
}

func hlessLogLinksForTopology(state *trafficGatewayState, ref trafficGatewayAffectedResource, host string) []trafficGatewayLogLinkSource {
	sources := make([]trafficGatewayLogLinkSource, 0)
	for _, ctrl := range state.Controllers {
		if ctrl.Logs == nil || ctrl.Logs.NginxSourceID == 0 {
			continue
		}
		if ref.Namespace != "" && ctrl.Namespace != "" && ref.Namespace != ctrl.Namespace && ref.Kind != "Ingress" && ref.Kind != "HTTPRoute" {
			continue
		}
		src := nginxmodel.NginxSource{ID: ctrl.Logs.NginxSourceID, Type: nginxmodel.SourceTypeK8sIngress, Namespace: ctrl.Namespace, Name: ctrl.Name}
		sources = append(sources, trafficGatewayLogLinkSourceFromNginx(src, host))
	}
	if len(sources) == 0 && state.Observability.NginxSourceID > 0 {
		src := nginxmodel.NginxSource{ID: state.Observability.NginxSourceID, Type: nginxmodel.SourceTypeK8sIngress, Name: "k8s_ingress"}
		sources = append(sources, trafficGatewayLogLinkSourceFromNginx(src, host))
	}
	return sources
}

func (b *trafficGatewayTopologyBuilder) addDiagnosticsForRoot() {
	for _, diag := range b.state.Diagnostics {
		if !b.diagnosticMatchesRoot(diag) {
			continue
		}
		diagID := topologyNodeID("Diagnostic", "", diag.Fingerprint)
		b.addNode(diagID, "Diagnostic", diag.Namespace, diag.RuleID, diag.RuleID, diag.Health, diag.Severity, trafficGatewayExposure{Level: diag.Exposure, Confidence: "Medium"}, map[string]interface{}{"message": diag.Message, "actionState": diag.ActionState})
		for _, res := range diag.AffectedResources {
			resID := topologyNodeID(res.Kind, res.Namespace, res.Name)
			if _, ok := b.nodes[resID]; ok {
				b.addEdge(resID, diagID, "hasDiagnostic", diag.Severity)
			}
		}
	}
}

func (b *trafficGatewayTopologyBuilder) diagnosticMatchesRoot(diag trafficGatewayDiagnostic) bool {
	if b.root.Kind == "Cluster" {
		return true
	}
	if b.root.Kind == "Host" {
		for _, evidence := range diag.Evidence {
			if strings.Contains(strings.ToLower(evidence), strings.ToLower(b.root.Name)) {
				return true
			}
		}
		return false
	}
	for _, res := range diag.AffectedResources {
		if res.Kind == b.root.Kind && res.Namespace == b.root.Namespace && res.Name == b.root.Name {
			return true
		}
	}
	return false
}

func topologyNodeID(kind, namespace, name string) string {
	kind = strings.ToLower(strings.ReplaceAll(kind, " ", "-"))
	if namespace != "" {
		return kind + ":" + namespace + "/" + name
	}
	return kind + ":" + name
}

func hostMatchesAny(host string, hosts []string) bool {
	host = normalizeRouteHost(host)
	if host == "" || host == "*" {
		return true
	}
	for _, candidate := range hosts {
		if routeHostRelation(host, normalizeRouteHost(candidate)) != "None" {
			return true
		}
	}
	return false
}

func classHealthFromStatus(status string) string {
	switch status {
	case "Explicit", "ImplicitDefault":
		return "Ready"
	case "Missing", "NotFound", "NoController":
		return "Degraded"
	default:
		return "Unknown"
	}
}

func tlsRiskFromStatus(status string) string {
	switch status {
	case "Expired":
		return "Critical"
	case "Missing", "InvalidType", "InvalidCert", "ExpiringSoon":
		return "High"
	default:
		return "Low"
	}
}

func riskFromBackendHealth(health string) string {
	switch health {
	case "Ready":
		return "Low"
	case "Unknown":
		return "Medium"
	default:
		return "High"
	}
}

func exposureRisk(level string) string {
	switch level {
	case "Public", "Mixed":
		return "High"
	case "Unknown":
		return "Medium"
	default:
		return "Low"
	}
}

func mergeHealth(a, b string) string {
	rank := map[string]int{"Ready": 1, "Unknown": 2, "Warning": 3, "Degraded": 4, "Critical": 5}
	if rank[b] > rank[a] {
		return b
	}
	if a == "" {
		return b
	}
	return a
}

func formatTrafficGatewayPort(port trafficGatewayPort) string {
	if port.Type == "" || port.Value == nil {
		return ""
	}
	return fmt.Sprintf("%s:%v", port.Type, port.Value)
}

func (h *AddonHandler) collectTrafficGatewayIntegrations(ctx context.Context, dyn dynamic.Interface, resources map[string]trafficGatewayDiscoveredResource, scanID string, warnings *[]trafficGatewayPermissionWarn, deployments []appsv1.Deployment, daemonSets []appsv1.DaemonSet, pods []corev1.Pod, services []corev1.Service, ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource, controllers []trafficGatewayController, apiGatewayPlugins trafficGatewayAPIGatewayPlugins) (trafficGatewayIntegrations, []trafficGatewayDiagnostic) {
	certManager, certDiagnostics := h.collectCertManagerIntegration(ctx, dyn, resources, scanID, warnings, ingresses, gatewayItems)
	externalDNS, dnsDiagnostics := collectExternalDNSIntegration(scanID, deployments, pods, ingresses, gatewayItems)
	metrics, metricsDiagnostics := h.collectTrafficMetricsIntegration(ctx, dyn, resources, scanID, warnings, services, controllers)
	envoy, envoyDiagnostics := collectEnvoyDataPlaneIntegration(scanID, deployments, daemonSets, services, ingresses, gatewayItems, controllers, resources)
	diagnostics := make([]trafficGatewayDiagnostic, 0, len(certDiagnostics)+len(dnsDiagnostics)+len(metricsDiagnostics)+len(envoyDiagnostics))
	diagnostics = append(diagnostics, certDiagnostics...)
	diagnostics = append(diagnostics, dnsDiagnostics...)
	diagnostics = append(diagnostics, metricsDiagnostics...)
	diagnostics = append(diagnostics, envoyDiagnostics...)
	return trafficGatewayIntegrations{
		CertManager: certManager,
		ExternalDNS: externalDNS,
		Metrics:     metrics,
		APIGateway:  apiGatewayPlugins,
		Envoy:       envoy,
	}, diagnostics
}

func countIntegrationDiagnostics(diagnostics []trafficGatewayDiagnostic) int {
	count := 0
	for _, diag := range diagnostics {
		if diag.Severity != "Info" {
			count++
		}
	}
	return count
}

func (h *AddonHandler) collectCertManagerIntegration(ctx context.Context, dyn dynamic.Interface, resources map[string]trafficGatewayDiscoveredResource, scanID string, warnings *[]trafficGatewayPermissionWarn, ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource) (trafficGatewayCertManagerSummary, []trafficGatewayDiagnostic) {
	summary := trafficGatewayCertManagerSummary{Version: "unknown", Issuers: map[string]int{"issuers": 0, "clusterIssuers": 0}, Links: []trafficGatewayCertificateLink{}, Diagnostics: []trafficGatewayDiagnostic{}}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	certRes, certOK := resources["cert-manager.certificates"]
	issuerRes, issuerOK := resources["cert-manager.issuers"]
	clusterIssuerRes, clusterIssuerOK := resources["cert-manager.clusterissuers"]
	if !certOK && !issuerOK && !clusterIssuerOK {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "cert-manager-not-installed", "Info", "Integration", "未检测到 cert-manager", "当前集群未发现 cert-manager CRD。", "TLS 证书仍可通过 Secret 使用，但无法关联 Certificate 自动化状态。", "如需证书自动化联动，可后续安装并配置 cert-manager；OpsHub 当前仅做只读检测。", nil, []string{"cert-manager.io CRD not found"}, "", "", "", "Unknown"))
		summary.Diagnostics = diagnostics
		return summary, diagnostics
	}
	summary.Available = true
	certificates := []unstructured.Unstructured{}
	if certOK {
		var err error
		certificates, err = listTrafficGatewayCustomResource(ctx, dyn, certRes)
		if err != nil {
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: certRes.Group + "/" + certRes.Resource, Message: err.Error()})
			summary.PermissionWarnings = append(summary.PermissionWarnings, trafficGatewayPermissionWarn{Resource: certRes.Group + "/" + certRes.Resource, Message: err.Error()})
			summary.Diagnostics = diagnostics
			return summary, diagnostics
		}
	}
	issuers := map[string]bool{}
	if issuerOK {
		items, err := listTrafficGatewayCustomResource(ctx, dyn, issuerRes)
		if err != nil {
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: issuerRes.Group + "/" + issuerRes.Resource, Message: err.Error()})
			summary.PermissionWarnings = append(summary.PermissionWarnings, trafficGatewayPermissionWarn{Resource: issuerRes.Group + "/" + issuerRes.Resource, Message: err.Error()})
		}
		summary.Issuers["issuers"] = len(items)
		for _, item := range items {
			issuers["Issuer/"+resourceKey(item.GetNamespace(), item.GetName())] = true
		}
	}
	if clusterIssuerOK {
		items, err := listTrafficGatewayCustomResource(ctx, dyn, clusterIssuerRes)
		if err != nil {
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: clusterIssuerRes.Group + "/" + clusterIssuerRes.Resource, Message: err.Error()})
			summary.PermissionWarnings = append(summary.PermissionWarnings, trafficGatewayPermissionWarn{Resource: clusterIssuerRes.Group + "/" + clusterIssuerRes.Resource, Message: err.Error()})
		}
		summary.Issuers["clusterIssuers"] = len(items)
		for _, item := range items {
			issuers["ClusterIssuer/"+item.GetName()] = true
		}
	}
	certsBySecret := map[string]unstructured.Unstructured{}
	for _, cert := range certificates {
		summary.Certificates.Total++
		secretName, _, _ := unstructured.NestedString(cert.Object, "spec", "secretName")
		if secretName != "" {
			certsBySecret[namespacedKey(cert.GetNamespace(), secretName)] = cert
		}
		ready := certManagerCertificateReady(cert)
		if ready {
			summary.Certificates.Ready++
		} else {
			summary.Certificates.NotReady++
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "certificate-not-ready", "High", "TLS", "Certificate 未 Ready", fmt.Sprintf("Certificate %s 当前未 Ready。", resourceKey(cert.GetNamespace(), cert.GetName())), "关联入口 TLS Secret 的自动化续期可能异常。", "检查 Certificate conditions、Issuer、Order 和 Challenge 状态。", []trafficGatewayAffectedResource{{Kind: "Certificate", Namespace: cert.GetNamespace(), Name: cert.GetName()}}, certManagerCertificateEvidence(cert), "", "", cert.GetNamespace(), "Warning"))
		}
		if notAfter := certManagerCertificateNotAfter(cert); notAfter != "" {
			if expires, err := time.Parse(time.RFC3339, notAfter); err == nil && time.Until(expires) <= 30*24*time.Hour {
				summary.Certificates.ExpiringSoon++
				diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "certificate-expiring-soon", "Medium", "TLS", "Certificate 即将过期", fmt.Sprintf("Certificate %s 将在 30 天内过期。", resourceKey(cert.GetNamespace(), cert.GetName())), "自动续期可能没有按预期推进，入口证书存在过期风险。", "检查 renewalTime、Issuer 和 cert-manager controller 状态。", []trafficGatewayAffectedResource{{Kind: "Certificate", Namespace: cert.GetNamespace(), Name: cert.GetName()}}, []string{"notAfter=" + notAfter}, "", "", cert.GetNamespace(), "Warning"))
			}
		}
		issuerRef := certManagerIssuerRef(cert)
		issuerKey := issuerRef.Kind + "/" + resourceKey(issuerRef.Namespace, issuerRef.Name)
		if issuerRef.Kind == "ClusterIssuer" {
			issuerKey = issuerRef.Kind + "/" + issuerRef.Name
		}
		if issuerRef.Name != "" && !issuers[issuerKey] {
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "certificate-issuer-missing", "High", "TLS", "Certificate Issuer 不存在", fmt.Sprintf("Certificate %s 引用的 %s %s 不存在。", resourceKey(cert.GetNamespace(), cert.GetName()), issuerRef.Kind, resourceKey(issuerRef.Namespace, issuerRef.Name)), "证书签发或续期可能失败。", "创建对应 Issuer / ClusterIssuer，或修正 Certificate.spec.issuerRef。", []trafficGatewayAffectedResource{{Kind: "Certificate", Namespace: cert.GetNamespace(), Name: cert.GetName()}, {Kind: issuerRef.Kind, Namespace: issuerRef.Namespace, Name: issuerRef.Name}}, []string{"issuerRef=" + issuerKey}, "", "", cert.GetNamespace(), "Warning"))
		}
	}
	for _, ref := range trafficGatewayTLSSecretRefs(ingresses, gatewayItems) {
		cert, ok := certsBySecret[namespacedKey(ref.Namespace, ref.Name)]
		if !ok {
			summary.UnlinkedTLSSecrets++
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "certificate-not-found-for-tls-secret", "Low", "TLS", "TLS Secret 未关联 Certificate", fmt.Sprintf("TLS Secret %s 未找到对应 cert-manager Certificate。", resourceKey(ref.Namespace, ref.Name)), "该证书可能由外部流程维护，OpsHub 无法展示自动续期状态。", "确认该 Secret 是否应由 cert-manager 管理。", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: ref.Namespace, Name: ref.Name}}, []string{"Certificate.spec.secretName not found"}, "", "", ref.Namespace, "Unknown"))
			continue
		}
		summary.LinkedTLSSecrets++
		summary.Links = append(summary.Links, trafficGatewayCertificateLink{TLSSecret: ref, Certificate: trafficGatewayResourceRef{Kind: "Certificate", Namespace: cert.GetNamespace(), Name: cert.GetName()}, IssuerRef: certManagerIssuerRef(cert), Ready: certManagerCertificateReady(cert), NotAfter: certManagerCertificateNotAfter(cert), RenewalTime: certManagerCertificateRenewalTime(cert)})
	}
	summary.Diagnostics = diagnostics
	return summary, diagnostics
}

func collectExternalDNSIntegration(scanID string, deployments []appsv1.Deployment, pods []corev1.Pod, ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource) (trafficGatewayExternalDNSSummary, []trafficGatewayDiagnostic) {
	summary := trafficGatewayExternalDNSSummary{Instances: []trafficGatewayExternalDNSInstance{}, Diagnostics: []trafficGatewayDiagnostic{}}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	seen := map[string]bool{}
	addInstance := func(namespace, name string, labels map[string]string, containers []corev1.Container) {
		if !isExternalDNSWorkload(name, labels, containers) {
			return
		}
		key := namespace + "/" + name
		if seen[key] {
			return
		}
		seen[key] = true
		provider, sources, evidence := externalDNSArgs(containers)
		if provider == "" {
			provider = "unknown"
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "external-dns-provider-unknown", "Low", "DNS", "ExternalDNS Provider 未识别", fmt.Sprintf("ExternalDNS %s 未能从启动参数识别 provider。", key), "域名自动化能力无法确认目标 DNS Provider。", "检查 external-dns 启动参数 --provider。", []trafficGatewayAffectedResource{{Kind: "Deployment", Namespace: namespace, Name: name}}, evidence, "", "", namespace, "Unknown"))
		}
		if len(sources) == 0 {
			sources = []string{"unknown"}
		}
		if containsString(sources, "ingress") {
			summary.SupportsIngress = true
		}
		for _, source := range sources {
			if strings.HasPrefix(source, "gateway") {
				summary.SupportsGatewayAPI = true
			}
		}
		summary.Instances = append(summary.Instances, trafficGatewayExternalDNSInstance{Namespace: namespace, Name: name, Provider: provider, Sources: sources, Confidence: confidenceFromEvidence(evidence, false), Evidence: evidence})
	}
	for _, dep := range deployments {
		addInstance(dep.Namespace, dep.Name, dep.Labels, dep.Spec.Template.Spec.Containers)
	}
	for _, pod := range pods {
		addInstance(pod.Namespace, pod.Name, pod.Labels, pod.Spec.Containers)
	}
	summary.Available = len(summary.Instances) > 0
	if !summary.Available {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "external-dns-not-installed", "Info", "DNS", "未检测到 ExternalDNS", "当前集群未发现 ExternalDNS workload。", "入口域名可能由手工或外部系统维护。", "如需 DNS 自动化联动，可后续安装 ExternalDNS；OpsHub 当前仅做只读检测。", nil, []string{"external-dns workload not found"}, "", "", "", "Unknown"))
		summary.Diagnostics = diagnostics
		return summary, diagnostics
	}
	if len(summary.Instances) > 1 {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "external-dns-multiple-instances", "Low", "DNS", "检测到多个 ExternalDNS 实例", "多个 ExternalDNS 实例可能按不同 source/provider 管理域名。", "Host 管理归属可能需要结合 namespace、annotation 和启动参数确认。", "检查各 ExternalDNS 实例的 --source、--domain-filter 和 --provider。", nil, []string{"instances=" + strconv.Itoa(len(summary.Instances))}, "", "", "", "Warning"))
	}
	hosts := uniqueStrings(trafficGatewayAllHosts(ingresses, gatewayItems))
	for _, host := range hosts {
		switch {
		case host == "" || host == "*":
			continue
		case summary.SupportsIngress || summary.SupportsGatewayAPI:
			summary.LinkedHosts++
		default:
			summary.UnmanagedHosts++
		}
	}
	if !summary.SupportsIngress && len(ingresses) > 0 {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "external-dns-source-ingress-missing", "Low", "DNS", "ExternalDNS 未启用 ingress source", "检测到 Ingress，但 ExternalDNS source 未包含 ingress。", "Ingress host 可能不会被 ExternalDNS 自动同步。", "确认 ExternalDNS 是否需要 --source=ingress。", nil, []string{"sources=" + externalDNSSourcesText(summary.Instances)}, "", "", "", "Warning"))
	}
	if !summary.SupportsGatewayAPI && countGatewayKind(gatewayItems, "HTTPRoute") > 0 {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "external-dns-source-gateway-missing", "Low", "DNS", "ExternalDNS 未启用 Gateway API source", "检测到 HTTPRoute，但 ExternalDNS source 未包含 gateway-httproute。", "Gateway API host 可能不会被 ExternalDNS 自动同步。", "确认 ExternalDNS 是否需要 --source=gateway-httproute。", nil, []string{"sources=" + externalDNSSourcesText(summary.Instances)}, "", "", "", "Warning"))
	}
	summary.Diagnostics = diagnostics
	return summary, diagnostics
}

func (h *AddonHandler) collectTrafficMetricsIntegration(ctx context.Context, dyn dynamic.Interface, resources map[string]trafficGatewayDiscoveredResource, scanID string, warnings *[]trafficGatewayPermissionWarn, services []corev1.Service, controllers []trafficGatewayController) (trafficGatewayMetricsIntegration, []trafficGatewayDiagnostic) {
	summary := trafficGatewayMetricsIntegration{Resources: []trafficGatewayMetricResourceSummary{}, Diagnostics: []trafficGatewayDiagnostic{}}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	serviceMonitors := []unstructured.Unstructured{}
	podMonitors := []unstructured.Unstructured{}
	if res, ok := resources["prometheus.servicemonitors"]; ok {
		summary.OperatorDetected = true
		items, err := listTrafficGatewayCustomResource(ctx, dyn, res)
		if err != nil {
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: res.Group + "/" + res.Resource, Message: err.Error()})
		}
		serviceMonitors = items
		summary.ServiceMonitors = len(items)
	}
	if res, ok := resources["prometheus.podmonitors"]; ok {
		summary.OperatorDetected = true
		items, err := listTrafficGatewayCustomResource(ctx, dyn, res)
		if err != nil {
			*warnings = append(*warnings, trafficGatewayPermissionWarn{Resource: res.Group + "/" + res.Resource, Message: err.Error()})
		}
		podMonitors = items
		summary.PodMonitors = len(items)
	}
	summary.Available = summary.OperatorDetected || servicesContainPrometheusAnnotations(services)
	for _, ctrl := range controllers {
		resource := trafficGatewayMetricResourceSummary{ControllerType: ctrl.Type, Namespace: ctrl.Namespace, Name: ctrl.Name, MetricsStatus: "NotConfigured", Confidence: "Unknown"}
		matches := matchingMonitorNames(ctrl, serviceMonitors, podMonitors)
		if len(matches) > 1 {
			resource.MetricsStatus = "MultipleCandidates"
			resource.Confidence = "Medium"
			resource.ServiceMonitor = strings.Join(matches, ",")
			summary.MatchedControllers++
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "metrics-multiple-candidates", "Low", "Metrics", "Controller 指标源存在多个候选", fmt.Sprintf("Controller %s 存在多个 ServiceMonitor/PodMonitor 候选。", resourceKey(ctrl.Namespace, ctrl.Name)), "指标跳转可能不唯一。", "检查 Prometheus Operator 监控对象 selector 和命名。", []trafficGatewayAffectedResource{{Kind: "Controller", Namespace: ctrl.Namespace, Name: ctrl.Name}}, matches, ctrl.Type, ctrl.Exposure.Level, ctrl.Namespace, "Warning"))
		} else if len(matches) == 1 {
			resource.MetricsStatus = "Matched"
			resource.Confidence = "High"
			resource.ServiceMonitor = matches[0]
			resource.MetricsPort = "metrics"
			resource.JumpURL = trafficGatewayMetricsJumpURL(ctrl)
			summary.MatchedControllers++
		} else if controllerHasPrometheusService(ctrl, services) {
			resource.MetricsStatus = "PartialMatched"
			resource.Confidence = "Medium"
			resource.MetricsPort = "prometheus.io/scrape"
			resource.JumpURL = trafficGatewayMetricsJumpURL(ctrl)
			summary.MatchedControllers++
		} else {
			summary.UnmatchedControllers++
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "metrics-not-configured", "Low", "Metrics", "Controller 未匹配指标源", fmt.Sprintf("Controller %s 未匹配到 ServiceMonitor、PodMonitor 或 Prometheus scrape annotation。", resourceKey(ctrl.Namespace, ctrl.Name)), "入口 Controller 指标无法在 OpsHub 中建立可信跳转。", "检查 Controller metrics Service、ServiceMonitor 或 PodMonitor 配置。", []trafficGatewayAffectedResource{{Kind: "Controller", Namespace: ctrl.Namespace, Name: ctrl.Name}}, []string{"controllerType=" + ctrl.Type}, ctrl.Type, ctrl.Exposure.Level, ctrl.Namespace, "Unknown"))
		}
		summary.Resources = append(summary.Resources, resource)
	}
	if !summary.Available {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "service-monitor-missing", "Info", "Metrics", "未检测到 Prometheus Operator 监控资源", "当前集群未发现 ServiceMonitor / PodMonitor CRD 或 prometheus scrape annotation。", "入口指标联动不可用。", "如需指标联动，可配置 Prometheus Operator 或 Controller metrics Service。", nil, []string{"monitoring.coreos.com CRD not found"}, "", "", "", "Unknown"))
	}
	summary.Diagnostics = diagnostics
	return summary, diagnostics
}

func collectEnvoyDataPlaneIntegration(scanID string, deployments []appsv1.Deployment, daemonSets []appsv1.DaemonSet, services []corev1.Service, ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource, controllers []trafficGatewayController, resources map[string]trafficGatewayDiscoveredResource) (trafficGatewayEnvoySummary, []trafficGatewayDiagnostic) {
	summary := trafficGatewayEnvoySummary{Controllers: []trafficGatewayEnvoyControllerSummary{}, Diagnostics: []trafficGatewayDiagnostic{}}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	if _, ok := resources["contour.httpproxies"]; ok {
		diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "httpproxy-crd-detected", "Info", "EnvoyDataPlane", "检测到 Contour HTTPProxy CRD", "集群存在 Contour HTTPProxy CRD，OpsHub 当前仅统计，不做深度解析。", "HTTPProxy 可能参与入口路由，需要在后续版本做专属治理。", "如需排查 HTTPProxy，请结合 Contour 自身状态查看。", nil, []string{"projectcontour.io/httpproxies detected"}, "contour", "", "", "Ready"))
	}
	for _, ctrl := range controllers {
		if ctrl.Type != "contour" && ctrl.Type != "envoy-gateway" {
			continue
		}
		control := map[string]interface{}{"namespace": ctrl.Namespace, "name": ctrl.Name, "health": ctrl.Health}
		if ctrl.WorkloadKind != "" {
			control["kind"] = ctrl.WorkloadKind
		}
		dataPlane, dataReady := envoyDataPlaneSummary(ctrl, deployments, daemonSets, services)
		if !dataReady {
			ruleID := "envoy-dataplane-not-found"
			if ctrl.Type == "envoy-gateway" {
				ruleID = "envoy-gateway-dataplane-not-ready"
			}
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, ruleID, "Medium", "EnvoyDataPlane", "Envoy 数据面未就绪或未识别", fmt.Sprintf("Controller %s 未识别到 Ready 的 Envoy 数据面。", resourceKey(ctrl.Namespace, ctrl.Name)), "入口转发可能无法通过 Envoy 数据面完成，或 OpsHub 权限不足导致无法识别。", "检查 Envoy Deployment/DaemonSet、Service 和 Controller 状态。", []trafficGatewayAffectedResource{{Kind: "Controller", Namespace: ctrl.Namespace, Name: ctrl.Name}}, []string{"controllerType=" + ctrl.Type}, ctrl.Type, ctrl.Exposure.Level, ctrl.Namespace, "Warning"))
		}
		if ctrl.Health != "Ready" {
			ruleID := "contour-controlplane-not-ready"
			if ctrl.Type == "envoy-gateway" {
				ruleID = "envoy-gateway-controlplane-not-ready"
			}
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, ruleID, "High", "EnvoyDataPlane", "Envoy 控制面未 Ready", fmt.Sprintf("Controller %s health=%s。", resourceKey(ctrl.Namespace, ctrl.Name), ctrl.Health), "控制面异常可能导致 Gateway / Route 配置无法下发到数据面。", "检查 Controller Pod、Deployment/DaemonSet 和日志。", []trafficGatewayAffectedResource{{Kind: "Controller", Namespace: ctrl.Namespace, Name: ctrl.Name}}, ctrl.Evidence, ctrl.Type, ctrl.Exposure.Level, ctrl.Namespace, "Degraded"))
		}
		summary.Controllers = append(summary.Controllers, trafficGatewayEnvoyControllerSummary{ControllerType: ctrl.Type, ControlPlane: control, DataPlane: dataPlane, Resources: map[string]int{"ingresses": countIngressesByController(ingresses, ctrl.Type), "gateways": countGatewayKind(gatewayItems, "Gateway"), "httpRoutes": countGatewayKind(gatewayItems, "HTTPRoute")}})
	}
	summary.Diagnostics = diagnostics
	return summary, diagnostics
}

func listTrafficGatewayCustomResource(ctx context.Context, dyn dynamic.Interface, res trafficGatewayDiscoveredResource) ([]unstructured.Unstructured, error) {
	if dyn == nil || res.Resource == "" {
		return nil, fmt.Errorf("dynamic client unavailable")
	}
	gvr := schema.GroupVersionResource{Group: res.Group, Version: res.Version, Resource: res.Resource}
	var list *unstructured.UnstructuredList
	var err error
	if res.Namespaced {
		list, err = dyn.Resource(gvr).Namespace(corev1.NamespaceAll).List(ctx, metav1.ListOptions{})
	} else {
		list, err = dyn.Resource(gvr).List(ctx, metav1.ListOptions{})
	}
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func trafficGatewayTLSSecretRefs(ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource) []trafficGatewayResourceRef {
	refs := make([]trafficGatewayResourceRef, 0)
	for _, ing := range ingresses {
		for _, tls := range ing.TLS {
			if tls.SecretName != "" {
				refs = append(refs, trafficGatewayResourceRef{Kind: "Secret", Namespace: ing.Namespace, Name: tls.SecretName})
			}
		}
	}
	for _, item := range gatewayItems {
		refs = append(refs, item.TLSSecrets...)
	}
	seen := map[string]bool{}
	out := make([]trafficGatewayResourceRef, 0, len(refs))
	for _, ref := range refs {
		key := ref.Kind + "/" + ref.Namespace + "/" + ref.Name
		if ref.Name == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ref)
	}
	return out
}

func certManagerCertificateReady(cert unstructured.Unstructured) bool {
	conditions, ok, _ := unstructured.NestedSlice(cert.Object, "status", "conditions")
	if !ok {
		return false
	}
	for _, item := range conditions {
		condition, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if trafficStringFromAny(condition["type"]) == "Ready" && trafficStringFromAny(condition["status"]) == "True" {
			return true
		}
	}
	return false
}

func certManagerCertificateEvidence(cert unstructured.Unstructured) []string {
	evidence := []string{"certificate=" + resourceKey(cert.GetNamespace(), cert.GetName())}
	conditions, ok, _ := unstructured.NestedSlice(cert.Object, "status", "conditions")
	if ok {
		evidence = append(evidence, fmt.Sprintf("conditions=%v", conditions))
	}
	return evidence
}

func certManagerCertificateNotAfter(cert unstructured.Unstructured) string {
	if value, ok, _ := unstructured.NestedString(cert.Object, "status", "notAfter"); ok {
		return value
	}
	return ""
}

func certManagerCertificateRenewalTime(cert unstructured.Unstructured) string {
	if value, ok, _ := unstructured.NestedString(cert.Object, "status", "renewalTime"); ok {
		return value
	}
	return ""
}

func certManagerIssuerRef(cert unstructured.Unstructured) trafficGatewayResourceRef {
	name, _, _ := unstructured.NestedString(cert.Object, "spec", "issuerRef", "name")
	kind, _, _ := unstructured.NestedString(cert.Object, "spec", "issuerRef", "kind")
	if kind == "" {
		kind = "Issuer"
	}
	namespace := cert.GetNamespace()
	if kind == "ClusterIssuer" {
		namespace = ""
	}
	return trafficGatewayResourceRef{Kind: kind, Namespace: namespace, Name: name}
}

func isExternalDNSWorkload(name string, labels map[string]string, containers []corev1.Container) bool {
	if strings.Contains(strings.ToLower(name), "external-dns") {
		return true
	}
	for key, value := range labels {
		if strings.Contains(strings.ToLower(key+" "+value), "external-dns") {
			return true
		}
	}
	for _, c := range containers {
		if strings.Contains(strings.ToLower(c.Image+" "+c.Name), "external-dns") {
			return true
		}
	}
	return false
}

func externalDNSArgs(containers []corev1.Container) (string, []string, []string) {
	provider := ""
	sources := []string{}
	evidence := []string{}
	for _, c := range containers {
		for _, arg := range c.Args {
			if strings.HasPrefix(arg, "--provider=") {
				provider = strings.TrimPrefix(arg, "--provider=")
				evidence = append(evidence, arg)
			}
			if strings.HasPrefix(arg, "--source=") {
				source := strings.TrimPrefix(arg, "--source=")
				sources = append(sources, source)
				evidence = append(evidence, arg)
			}
		}
		if strings.Contains(strings.ToLower(c.Image), "external-dns") {
			evidence = append(evidence, "container image "+c.Image)
		}
	}
	return provider, uniqueStrings(sources), uniqueStrings(evidence)
}

func trafficGatewayAllHosts(ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource) []string {
	hosts := []string{}
	for _, ing := range ingresses {
		hosts = append(hosts, ing.Hosts...)
	}
	for _, item := range gatewayItems {
		hosts = append(hosts, item.Hosts...)
	}
	return uniqueStrings(hosts)
}

func externalDNSSourcesText(instances []trafficGatewayExternalDNSInstance) string {
	values := []string{}
	for _, item := range instances {
		values = append(values, item.Sources...)
	}
	return strings.Join(uniqueStrings(values), ",")
}

func servicesContainPrometheusAnnotations(services []corev1.Service) bool {
	for _, svc := range services {
		if strings.EqualFold(svc.Annotations["prometheus.io/scrape"], "true") {
			return true
		}
	}
	return false
}

func matchingMonitorNames(ctrl trafficGatewayController, serviceMonitors, podMonitors []unstructured.Unstructured) []string {
	matches := []string{}
	for _, item := range append(serviceMonitors, podMonitors...) {
		text := strings.ToLower(item.GetNamespace() + " " + item.GetName() + " " + fmt.Sprintf("%v", item.GetLabels()) + " " + fmt.Sprintf("%v", item.Object))
		if strings.Contains(text, strings.ToLower(ctrl.Name)) || strings.Contains(text, strings.ToLower(ctrl.Type)) {
			matches = append(matches, item.GetKind()+"/"+resourceKey(item.GetNamespace(), item.GetName()))
		}
	}
	return uniqueStrings(matches)
}

func controllerHasPrometheusService(ctrl trafficGatewayController, services []corev1.Service) bool {
	for _, svc := range services {
		if svc.Namespace != ctrl.Namespace {
			continue
		}
		if !strings.EqualFold(svc.Annotations["prometheus.io/scrape"], "true") {
			continue
		}
		if strings.Contains(strings.ToLower(svc.Name), strings.ToLower(ctrl.Name)) || strings.Contains(strings.ToLower(svc.Name), strings.ToLower(ctrl.Type)) {
			return true
		}
	}
	return false
}

func trafficGatewayMetricsJumpURL(ctrl trafficGatewayController) string {
	values := url.Values{}
	values.Set("controller", ctrl.Name)
	values.Set("namespace", ctrl.Namespace)
	values.Set("type", ctrl.Type)
	return "/monitoring?" + values.Encode()
}

func envoyDataPlaneSummary(ctrl trafficGatewayController, deployments []appsv1.Deployment, daemonSets []appsv1.DaemonSet, services []corev1.Service) (map[string]interface{}, bool) {
	result := map[string]interface{}{"health": "Unknown"}
	ready := false
	match := func(namespace, name string, labels map[string]string) bool {
		text := strings.ToLower(namespace + " " + name + " " + fmt.Sprintf("%v", labels))
		return strings.Contains(text, "envoy") || strings.Contains(text, "proxy")
	}
	for _, dep := range deployments {
		if dep.Namespace != ctrl.Namespace || !match(dep.Namespace, dep.Name, dep.Labels) {
			continue
		}
		result = map[string]interface{}{"kind": "Deployment", "namespace": dep.Namespace, "name": dep.Name, "readyReplicas": dep.Status.AvailableReplicas, "desiredReplicas": trafficDeploymentDesired(dep), "health": deploymentHealth(dep)}
		ready = dep.Status.AvailableReplicas > 0
		break
	}
	if !ready {
		for _, ds := range daemonSets {
			if ds.Namespace != ctrl.Namespace || !match(ds.Namespace, ds.Name, ds.Labels) {
				continue
			}
			result = map[string]interface{}{"kind": "DaemonSet", "namespace": ds.Namespace, "name": ds.Name, "ready": ds.Status.NumberReady, "desired": ds.Status.DesiredNumberScheduled, "health": daemonSetHealth(ds)}
			ready = ds.Status.NumberReady > 0
			break
		}
	}
	for _, svc := range services {
		if svc.Namespace == ctrl.Namespace && strings.Contains(strings.ToLower(svc.Name), "envoy") {
			result["service"] = resourceKey(svc.Namespace, svc.Name)
			break
		}
	}
	return result, ready
}

func trafficDeploymentDesired(dep appsv1.Deployment) int32 {
	if dep.Spec.Replicas == nil {
		return 1
	}
	return *dep.Spec.Replicas
}

func deploymentHealth(dep appsv1.Deployment) string {
	if dep.Status.AvailableReplicas >= trafficDeploymentDesired(dep) {
		return "Ready"
	}
	return "Degraded"
}

func daemonSetHealth(ds appsv1.DaemonSet) string {
	if ds.Status.DesiredNumberScheduled > 0 && ds.Status.NumberReady >= ds.Status.DesiredNumberScheduled {
		return "Ready"
	}
	return "Degraded"
}

func countIngressesByController(ingresses []trafficGatewayIngress, controllerType string) int {
	count := 0
	for _, ing := range ingresses {
		if ing.EffectiveController.Type == controllerType {
			count++
		}
	}
	return count
}

func mapServices(items []corev1.Service) map[string]corev1.Service {
	result := make(map[string]corev1.Service, len(items))
	for _, item := range items {
		result[namespacedKey(item.Namespace, item.Name)] = item
	}
	return result
}

func mapSecrets(items []corev1.Secret) map[string]corev1.Secret {
	result := make(map[string]corev1.Secret, len(items))
	for _, item := range items {
		result[namespacedKey(item.Namespace, item.Name)] = item
	}
	return result
}

func mapIngressClasses(items []networkingv1.IngressClass) map[string]networkingv1.IngressClass {
	result := make(map[string]networkingv1.IngressClass, len(items))
	for _, item := range items {
		result[item.Name] = item
	}
	return result
}

func defaultIngressClassName(items []networkingv1.IngressClass) string {
	for _, item := range items {
		if strings.EqualFold(item.Annotations["ingressclass.kubernetes.io/is-default-class"], "true") {
			return item.Name
		}
	}
	return ""
}

func mapEndpointReady(endpoints []corev1.Endpoints, slices []discoveryv1.EndpointSlice) map[string]int {
	result := make(map[string]int)
	for _, ep := range endpoints {
		count := 0
		for _, subset := range ep.Subsets {
			count += len(subset.Addresses)
		}
		result[namespacedKey(ep.Namespace, ep.Name)] += count
	}
	for _, slice := range slices {
		serviceName := slice.Labels[discoveryv1.LabelServiceName]
		if serviceName == "" {
			continue
		}
		count := 0
		for _, endpoint := range slice.Endpoints {
			if endpoint.Conditions.Ready == nil || *endpoint.Conditions.Ready {
				count++
			}
		}
		result[namespacedKey(slice.Namespace, serviceName)] += count
	}
	return result
}

func serviceBackendHealth(namespace, serviceName string, port networkingv1.ServiceBackendPort, serviceMap map[string]corev1.Service, endpointReady map[string]int) string {
	service, ok := serviceMap[namespacedKey(namespace, serviceName)]
	if !ok {
		return "ServiceMissing"
	}
	if !serviceHasPort(service, port) {
		return "ServicePortMissing"
	}
	if endpointReady[namespacedKey(namespace, serviceName)] <= 0 {
		return "EndpointEmpty"
	}
	return "Ready"
}

func serviceHasPort(service corev1.Service, port networkingv1.ServiceBackendPort) bool {
	for _, p := range service.Spec.Ports {
		if port.Number > 0 && p.Port == port.Number {
			return true
		}
		if port.Name != "" && p.Name == port.Name {
			return true
		}
	}
	return false
}

func serviceBackendPort(port networkingv1.ServiceBackendPort) trafficGatewayPort {
	if port.Name != "" {
		return trafficGatewayPort{Type: "Name", Value: port.Name}
	}
	return trafficGatewayPort{Type: "Number", Value: port.Number}
}

func ingressAddresses(ing networkingv1.Ingress) []string {
	addresses := make([]string, 0, len(ing.Status.LoadBalancer.Ingress))
	for _, addr := range ing.Status.LoadBalancer.Ingress {
		if addr.IP != "" {
			addresses = append(addresses, addr.IP)
		} else if addr.Hostname != "" {
			addresses = append(addresses, addr.Hostname)
		}
	}
	return uniqueStrings(addresses)
}

type trafficGatewayExposureInput struct {
	Addresses         []string
	AddressSource     string
	Annotations       map[string]string
	ServiceType       corev1.ServiceType
	LoadBalancerClass *string
	ExternalIPs       []string
	NodePorts         []int32
	HasClusterIP      bool
}

func classifyTrafficExposureFromSignals(input trafficGatewayExposureInput) trafficGatewayExposure {
	hasPublic, hasPrivate, hasUnknown := false, false, false
	hasAddressEvidence := false
	annotationConfidence := ""
	evidence := make([]string, 0, len(input.Addresses)+4)
	cloudEvidence := cloudLBAnnotationEvidence(input.Annotations, input.LoadBalancerClass)
	if cloudEvidence.controllerType == "cloud-lb" {
		evidence = append(evidence, cloudEvidence.evidence...)
		annotationConfidence = cloudEvidence.confidence
		if cloudEvidence.level == "Private" {
			hasPrivate = true
		}
		if cloudEvidence.level == "Public" {
			hasPublic = true
		}
		if cloudEvidence.level == "Mixed" {
			hasPrivate = true
			hasPublic = true
		}
	}
	if hasInternalLBAnnotation(input.Annotations) && cloudEvidence.controllerType == "" {
		hasPrivate = true
		evidence = append(evidence, "internal load balancer annotation present")
	}
	for _, addr := range input.Addresses {
		lower := strings.ToLower(addr)
		if strings.Contains(lower, "internal") || strings.Contains(lower, "intranet") {
			hasPrivate = true
			hasAddressEvidence = true
			evidence = append(evidence, input.AddressSource+" hostname "+addr+" looks internal")
			continue
		}
		ip := net.ParseIP(addr)
		if ip == nil {
			hasUnknown = true
			evidence = append(evidence, input.AddressSource+" hostname "+addr+" exposure unknown")
			continue
		}
		if isPrivateIP(ip) {
			hasPrivate = true
			hasAddressEvidence = true
			evidence = append(evidence, input.AddressSource+" IP "+addr+" is private")
		} else {
			hasPublic = true
			hasAddressEvidence = true
			evidence = append(evidence, input.AddressSource+" IP "+addr+" is public")
		}
	}
	for _, addr := range input.ExternalIPs {
		ip := net.ParseIP(addr)
		if ip == nil {
			hasUnknown = true
			evidence = append(evidence, "Service.spec.externalIPs "+addr+" exposure unknown")
			continue
		}
		if isPrivateIP(ip) {
			hasPrivate = true
			hasAddressEvidence = true
			evidence = append(evidence, "Service.spec.externalIPs "+addr+" is private")
		} else {
			hasPublic = true
			hasAddressEvidence = true
			evidence = append(evidence, "Service.spec.externalIPs "+addr+" is public")
		}
	}
	if input.ServiceType == corev1.ServiceTypeNodePort || len(input.NodePorts) > 0 {
		hasUnknown = true
		evidence = append(evidence, "Service type NodePort indicates possible external exposure but no external address evidence")
	}
	if input.ServiceType == corev1.ServiceTypeClusterIP && len(input.Addresses) == 0 && len(input.ExternalIPs) == 0 && !hasPrivate && !hasPublic {
		return trafficGatewayExposure{Level: "ClusterOnly", Confidence: "High", Evidence: append(evidence, "Service type ClusterIP without external address")}
	}
	if len(input.Addresses) == 0 && len(input.ExternalIPs) == 0 && input.ServiceType == "" && !hasPrivate && !hasPublic {
		return trafficGatewayExposure{Level: "Unknown", Confidence: "Low", Evidence: append(evidence, input.AddressSource+" empty; exposure cannot be determined")}
	}
	level := "Unknown"
	confidence := "Medium"
	switch {
	case hasPublic && hasPrivate:
		level = "Mixed"
		confidence = "High"
	case hasPublic:
		level = "Public"
		confidence = "High"
		if !hasAddressEvidence && annotationConfidence != "" {
			confidence = annotationConfidence
		}
	case hasPrivate && !hasUnknown:
		level = "Private"
		confidence = "High"
		if !hasAddressEvidence && annotationConfidence != "" {
			confidence = annotationConfidence
		}
	case hasPrivate:
		level = "Private"
		if annotationConfidence != "" {
			confidence = annotationConfidence
		}
	case hasUnknown:
		level = "Unknown"
	default:
		level = "Unknown"
	}
	return trafficGatewayExposure{Level: level, Confidence: confidence, Evidence: evidence}
}

type trafficGatewayCloudAnnotationEvidence struct {
	controllerType string
	level          string
	confidence     string
	evidence       []string
}

func cloudLBAnnotationEvidence(annotations map[string]string, loadBalancerClass *string) trafficGatewayCloudAnnotationEvidence {
	result := trafficGatewayCloudAnnotationEvidence{confidence: "Low"}
	add := func(level, confidence, evidence string) {
		result.controllerType = "cloud-lb"
		if result.level == "" {
			result.level = level
		} else if result.level != level {
			result.level = "Mixed"
		}
		if confidenceRank(confidence) > confidenceRank(result.confidence) {
			result.confidence = confidence
		}
		result.evidence = append(result.evidence, evidence)
	}
	if loadBalancerClass != nil && strings.TrimSpace(*loadBalancerClass) != "" {
		value := strings.ToLower(strings.TrimSpace(*loadBalancerClass))
		switch {
		case strings.Contains(value, "internal") || strings.Contains(value, "private"):
			add("Private", "High", "loadBalancerClass="+*loadBalancerClass+" indicates internal/private LB")
		case strings.Contains(value, "external") || strings.Contains(value, "public"):
			add("Public", "Medium", "loadBalancerClass="+*loadBalancerClass+" indicates external/public LB")
		case strings.Contains(value, "gke"):
			add("Private", "Medium", "GKE loadBalancerClass="+*loadBalancerClass+" indicates cloud LB but exposure is inferred")
		}
	}
	for key, value := range annotations {
		lowerKey := strings.ToLower(key)
		lowerValue := strings.ToLower(value)
		combined := lowerKey + "=" + lowerValue
		switch {
		case lowerKey == "service.beta.kubernetes.io/aws-load-balancer-scheme" || lowerKey == "alb.ingress.kubernetes.io/scheme":
			if lowerValue == "internal" {
				add("Private", "High", "AWS internal LB annotation "+key+"="+value)
			} else if lowerValue == "internet-facing" {
				add("Public", "High", "AWS internet-facing LB annotation "+key+"="+value)
			}
		case lowerKey == "service.beta.kubernetes.io/aws-load-balancer-internal":
			if strings.EqualFold(value, "true") || value == "0.0.0.0/0" {
				add("Private", "High", "AWS internal LB annotation "+key+"="+value)
			}
		case lowerKey == "service.beta.kubernetes.io/azure-load-balancer-internal" || lowerKey == "service.beta.kubernetes.io/azure-load-balancer-internal-subnet":
			if strings.EqualFold(value, "true") || value != "" {
				add("Private", "High", "Azure internal LB annotation "+key+"="+value)
			}
		case lowerKey == "networking.gke.io/load-balancer-type" || lowerKey == "cloud.google.com/load-balancer-type":
			if strings.Contains(lowerValue, "internal") {
				add("Private", "High", "GKE internal LB annotation "+key+"="+value)
			} else if strings.Contains(lowerValue, "external") {
				add("Public", "Medium", "GKE external LB annotation "+key+"="+value)
			}
		case strings.Contains(combined, "alibaba") || strings.Contains(combined, "aliyun") || strings.Contains(combined, "alicloud"):
			if strings.Contains(combined, "intranet") || strings.Contains(combined, "internal") || strings.Contains(combined, "private") {
				add("Private", "Medium", "Alibaba Cloud internal LB annotation pattern "+key+"="+value)
			} else if strings.Contains(combined, "internet") || strings.Contains(combined, "public") {
				add("Public", "Medium", "Alibaba Cloud internet LB annotation pattern "+key+"="+value)
			}
		case strings.Contains(combined, "tencent") || strings.Contains(combined, "qcloud"):
			if strings.Contains(combined, "internal") || strings.Contains(combined, "intranet") || strings.Contains(combined, "private") {
				add("Private", "Low", "Tencent Cloud internal LB annotation pattern "+key+"="+value)
			} else if strings.Contains(combined, "internet") || strings.Contains(combined, "public") {
				add("Public", "Low", "Tencent Cloud internet LB annotation pattern "+key+"="+value)
			}
		case strings.Contains(combined, "huawei") || strings.Contains(combined, "elb"):
			if strings.Contains(combined, "internal") || strings.Contains(combined, "intranet") || strings.Contains(combined, "private") {
				add("Private", "Low", "Huawei Cloud internal LB annotation pattern "+key+"="+value)
			} else if strings.Contains(combined, "internet") || strings.Contains(combined, "public") {
				add("Public", "Low", "Huawei Cloud internet LB annotation pattern "+key+"="+value)
			}
		}
	}
	result.evidence = uniqueStrings(result.evidence)
	return result
}

func hasInternalLBAnnotation(annotations map[string]string) bool {
	for key, value := range annotations {
		combined := strings.ToLower(key + "=" + value)
		if strings.Contains(combined, "internal") || strings.Contains(combined, "intranet") || strings.Contains(combined, "private") {
			if strings.Contains(combined, "load-balancer") || strings.Contains(combined, "loadbalancer") || strings.Contains(combined, "elb") || strings.Contains(combined, "slb") {
				return true
			}
		}
	}
	return false
}

func serviceExposure(svc corev1.Service) trafficGatewayExposure {
	return classifyTrafficExposureFromSignals(trafficGatewayExposureInput{
		Addresses:         serviceAddresses(svc),
		AddressSource:     "Service.status.loadBalancer",
		Annotations:       svc.Annotations,
		ServiceType:       svc.Spec.Type,
		LoadBalancerClass: svc.Spec.LoadBalancerClass,
		ExternalIPs:       svc.Spec.ExternalIPs,
		NodePorts:         serviceNodePorts(svc),
		HasClusterIP:      svc.Spec.ClusterIP != "",
	})
}

func isPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsPrivate() {
		return true
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	return cgnat != nil && cgnat.Contains(ip)
}

func parseLeafCertificate(data []byte) *x509.Certificate {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return cert
}

func certificateHostMatches(cert *x509.Certificate, hosts []string) ([]string, []string) {
	matched := make([]string, 0, len(hosts))
	unmatched := make([]string, 0)
	if len(hosts) == 0 {
		return matched, unmatched
	}
	for _, host := range hosts {
		if host == "" {
			continue
		}
		if err := cert.VerifyHostname(host); err != nil {
			unmatched = append(unmatched, host)
			continue
		}
		matched = append(matched, host)
	}
	return matched, unmatched
}

type ingressRouteEntry struct {
	IngressIndex   int
	Namespace      string
	Name           string
	Host           string
	Path           string
	PathType       string
	ControllerKey  string
	ControllerType string
}

func detectIngressRouteConflicts(scanID string, ingresses []trafficGatewayIngress) []trafficGatewayDiagnostic {
	entries := make([]ingressRouteEntry, 0)
	for i, ing := range ingresses {
		for _, path := range ing.Paths {
			host := normalizeRouteHost(path.Host)
			entries = append(entries, ingressRouteEntry{
				IngressIndex:   i,
				Namespace:      ing.Namespace,
				Name:           ing.Name,
				Host:           host,
				Path:           normalizeRoutePath(path.Path),
				PathType:       firstNonEmpty(path.PathType, string(networkingv1.PathTypeImplementationSpecific)),
				ControllerKey:  effectiveControllerKey(ing),
				ControllerType: ing.EffectiveController.Type,
			})
		}
	}
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	emitted := make(map[string]bool)
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			a, b := entries[i], entries[j]
			if a.Namespace == b.Namespace && a.Name == b.Name {
				continue
			}
			hostRelation := routeHostRelation(a.Host, b.Host)
			if hostRelation == "None" {
				continue
			}
			sameController := a.ControllerKey == b.ControllerKey
			exactPath := a.Path == b.Path && a.PathType == b.PathType
			prefixOverlap := routePathPrefixOverlap(a, b)
			switch {
			case sameController && exactPath && hostRelation == "Exact":
				key := "conflict|" + routePairKey(a, b)
				if emitted[key] {
					continue
				}
				emitted[key] = true
				setRouteStatus(ingresses, []ingressRouteEntry{a, b}, "Conflict")
				diagnostics = append(diagnostics, routeConflictDiagnostic(scanID, "route-exact-conflict", "High", "ExactConflict", "同一 Controller 下存在重复 host/path", "同一 Controller / IngressClass 下的相同 host + path + pathType 会产生确定路由冲突。", "调整其中一个 Ingress 的 host、path、pathType 或 IngressClass。", []ingressRouteEntry{a, b}))
			case sameController && hostRelation == "Wildcard":
				key := "wildcard|" + routePairKey(a, b)
				if emitted[key] {
					continue
				}
				emitted[key] = true
				setRouteStatus(ingresses, []ingressRouteEntry{a, b}, "Overlap")
				diagnostics = append(diagnostics, routeConflictDiagnostic(scanID, "route-wildcard-host-overlap", "Medium", "WildcardHostOverlap", "Wildcard host 存在潜在重叠", "Wildcard host 与具体 host 同时存在，可能由同一 Controller 处理相同流量。", "确认 wildcard 规则是否需要覆盖该具体 host。", []ingressRouteEntry{a, b}))
			case sameController && hostRelation != "None" && prefixOverlap:
				key := "prefix|" + routePairKey(a, b)
				if emitted[key] {
					continue
				}
				emitted[key] = true
				setRouteStatus(ingresses, []ingressRouteEntry{a, b}, "Overlap")
				diagnostics = append(diagnostics, routeConflictDiagnostic(scanID, "route-prefix-overlap", "Medium", "PrefixOverlap", "同一 Controller 下存在 Prefix 路径覆盖", "Prefix 或 ImplementationSpecific path 可能覆盖更具体路径。", "确认 Controller 的 path 匹配优先级，必要时调整 pathType 或拆分入口。", []ingressRouteEntry{a, b}))
			case !sameController && exactPath && hostRelation != "None":
				key := "cross|" + routePairKey(a, b)
				if emitted[key] {
					continue
				}
				emitted[key] = true
				setRouteStatus(ingresses, []ingressRouteEntry{a, b}, "CrossControllerOverlap")
				diagnostics = append(diagnostics, routeConflictDiagnostic(scanID, "route-cross-controller-overlap", "Medium", "CrossControllerOverlap", "不同 Controller 存在相同入口规则", "不同 Controller 处理相同 host/path 不一定冲突，但可能造成 DNS 或 LB 指向混乱。", "确认两个 Controller 的暴露地址、DNS 解析和业务边界。", []ingressRouteEntry{a, b}))
			}
			if (a.PathType == string(networkingv1.PathTypeImplementationSpecific) || b.PathType == string(networkingv1.PathTypeImplementationSpecific)) && hostRelation != "None" {
				key := "implementation-specific|" + routePairKey(a, b)
				if !emitted[key] {
					emitted[key] = true
					diagnostics = append(diagnostics, routeConflictDiagnostic(scanID, "route-implementation-specific-ambiguous", "Low", "ImplementationSpecificAmbiguous", "ImplementationSpecific 路由语义不明确", "ImplementationSpecific pathType 由 Controller 决定，和其他路由重叠时语义不稳定。", "确认 Controller 的 path 匹配实现，必要时改用 Exact 或 Prefix。", []ingressRouteEntry{a, b}))
				}
			}
			if (a.ControllerKey == "unknown///Missing" || b.ControllerKey == "unknown///Missing" || strings.Contains(a.ControllerKey, "/Missing") || strings.Contains(b.ControllerKey, "/Missing")) && hostRelation != "None" {
				key := "classless|" + routePairKey(a, b)
				if !emitted[key] {
					emitted[key] = true
					diagnostics = append(diagnostics, routeConflictDiagnostic(scanID, "route-classless-ingress-overlap", "Medium", "ClasslessIngressOverlap", "未指定 IngressClass 的入口存在重叠", "未指定 IngressClass 且无默认类时，路由归属依赖 Controller 默认行为。", "为相关 Ingress 设置明确的 ingressClassName。", []ingressRouteEntry{a, b}))
				}
			}
		}
	}
	return diagnostics
}

func routeConflictDiagnostic(scanID, ruleID, severity, conflictType, title, impact, recommendation string, entries []ingressRouteEntry) trafficGatewayDiagnostic {
	affected := make([]trafficGatewayAffectedResource, 0, len(entries))
	evidence := make([]string, 0, len(entries))
	resources := make([]string, 0, len(entries))
	namespace := ""
	controllerType := ""
	host, path, pathType, controller := "", "", "", ""
	for _, entry := range entries {
		affected = append(affected, trafficGatewayAffectedResource{Kind: "Ingress", Namespace: entry.Namespace, Name: entry.Name})
		evidence = append(evidence, fmt.Sprintf("Ingress %s host=%s path=%s pathType=%s controller=%s", resourceKey(entry.Namespace, entry.Name), entry.Host, entry.Path, entry.PathType, entry.ControllerKey))
		resources = append(resources, "Ingress/"+resourceKey(entry.Namespace, entry.Name))
		if namespace == "" {
			namespace = entry.Namespace
		}
		if controllerType == "" {
			controllerType = entry.ControllerType
		} else if controllerType != entry.ControllerType {
			controllerType = "mixed"
		}
		if host == "" {
			host = entry.Host
			path = entry.Path
			pathType = entry.PathType
			controller = entry.ControllerKey
		}
	}
	diag := newTrafficDiagnostic(scanID, ruleID, severity, "RouteConflict", title, title, impact, recommendation, uniqueAffectedResources(affected), evidence, controllerType, "", namespace, "Warning")
	diag.ConflictGroup = &trafficGatewayConflictGroup{Type: conflictType, Host: host, Path: path, PathType: pathType, Controller: controller, Resources: uniqueStrings(resources), Evidence: evidence}
	return diag
}

func detectGatewayRouteConflicts(scanID string, ingresses []trafficGatewayIngress, gatewayItems []trafficGatewayAPIResource) []trafficGatewayDiagnostic {
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	gateways := make([]trafficGatewayAPIResource, 0)
	httpRoutes := make([]trafficGatewayAPIResource, 0)
	for _, item := range gatewayItems {
		switch item.Kind {
		case "Gateway":
			gateways = append(gateways, item)
		case "HTTPRoute":
			httpRoutes = append(httpRoutes, item)
		}
	}
	emitted := make(map[string]bool)
	for i := 0; i < len(gateways); i++ {
		for j := i + 1; j < len(gateways); j++ {
			for _, a := range gateways[i].Listeners {
				for _, b := range gateways[j].Listeners {
					aHost := normalizeRouteHost(trafficStringFromAny(a["hostname"]))
					bHost := normalizeRouteHost(trafficStringFromAny(b["hostname"]))
					if routeHostRelation(aHost, bHost) == "None" {
						continue
					}
					if trafficIntFromAny(a["port"]) != trafficIntFromAny(b["port"]) || trafficStringFromAny(a["protocol"]) != trafficStringFromAny(b["protocol"]) {
						continue
					}
					key := "gateway-listener|" + gateways[i].Namespace + "/" + gateways[i].Name + "|" + gateways[j].Namespace + "/" + gateways[j].Name + "|" + aHost
					if emitted[key] {
						continue
					}
					emitted[key] = true
					diagnostics = append(diagnostics, gatewayRouteConflictDiagnostic(scanID, "gateway-listener-hostname-overlap", "Medium", "GatewayListenerHostnameOverlap", "Gateway listener hostname/port 重叠", "多个 Gateway listener 监听相同端口、协议和重叠 hostname，可能造成入口归属不清。", "确认 GatewayClass、监听地址和 hostname 边界。", aHost, "", "", "", []trafficGatewayAffectedResource{
						{Kind: "Gateway", Namespace: gateways[i].Namespace, Name: gateways[i].Name},
						{Kind: "Gateway", Namespace: gateways[j].Namespace, Name: gateways[j].Name},
					}, []string{
						fmt.Sprintf("Gateway %s listener=%s port=%v protocol=%s hostname=%s", resourceKey(gateways[i].Namespace, gateways[i].Name), trafficStringFromAny(a["name"]), a["port"], a["protocol"], aHost),
						fmt.Sprintf("Gateway %s listener=%s port=%v protocol=%s hostname=%s", resourceKey(gateways[j].Namespace, gateways[j].Name), trafficStringFromAny(b["name"]), b["port"], b["protocol"], bHost),
					}))
				}
			}
		}
	}
	for i := 0; i < len(httpRoutes); i++ {
		for j := i + 1; j < len(httpRoutes); j++ {
			if !httpRouteParentOverlap(httpRoutes[i], httpRoutes[j]) {
				continue
			}
			host := overlappingHost(httpRoutes[i].Hosts, httpRoutes[j].Hosts)
			if host == "" {
				continue
			}
			key := "httproute-parent|" + httpRoutes[i].Namespace + "/" + httpRoutes[i].Name + "|" + httpRoutes[j].Namespace + "/" + httpRoutes[j].Name + "|" + host
			if emitted[key] {
				continue
			}
			emitted[key] = true
			diagnostics = append(diagnostics, gatewayRouteConflictDiagnostic(scanID, "httproute-parent-overlap", "Medium", "HTTPRouteParentOverlap", "HTTPRoute parent/host 重叠", "多个 HTTPRoute 挂载到相同 Gateway parent 且 host 重叠，可能需要确认路由优先级。", "检查 parentRefs、hostnames 和规则匹配条件。", host, "", "", "", []trafficGatewayAffectedResource{
				{Kind: "HTTPRoute", Namespace: httpRoutes[i].Namespace, Name: httpRoutes[i].Name},
				{Kind: "HTTPRoute", Namespace: httpRoutes[j].Namespace, Name: httpRoutes[j].Name},
			}, []string{
				fmt.Sprintf("HTTPRoute %s parents=%v hosts=%s", resourceKey(httpRoutes[i].Namespace, httpRoutes[i].Name), httpRoutes[i].ParentRefs, strings.Join(httpRoutes[i].Hosts, ",")),
				fmt.Sprintf("HTTPRoute %s parents=%v hosts=%s", resourceKey(httpRoutes[j].Namespace, httpRoutes[j].Name), httpRoutes[j].ParentRefs, strings.Join(httpRoutes[j].Hosts, ",")),
			}))
		}
	}
	for _, ing := range ingresses {
		for _, route := range httpRoutes {
			host := overlappingHost(ing.Hosts, route.Hosts)
			if host == "" {
				continue
			}
			key := "ingress-gateway|" + ing.Namespace + "/" + ing.Name + "|" + route.Namespace + "/" + route.Name + "|" + host
			if emitted[key] {
				continue
			}
			emitted[key] = true
			diagnostics = append(diagnostics, gatewayRouteConflictDiagnostic(scanID, "ingress-gateway-host-overlap", "Low", "IngressGatewayHostOverlap", "Ingress 与 HTTPRoute host 重叠", "Ingress 和 Gateway API Route 同时声明相同或重叠 host，不一定冲突，但需要确认 DNS/LB 指向。", "确认该 host 的实际入口控制器、DNS 解析和暴露地址。", host, "", "", "mixed", []trafficGatewayAffectedResource{
				{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name},
				{Kind: "HTTPRoute", Namespace: route.Namespace, Name: route.Name},
			}, []string{
				fmt.Sprintf("Ingress %s hosts=%s controller=%s", resourceKey(ing.Namespace, ing.Name), strings.Join(ing.Hosts, ","), ing.EffectiveController.Type),
				fmt.Sprintf("HTTPRoute %s hosts=%s parents=%v", resourceKey(route.Namespace, route.Name), strings.Join(route.Hosts, ","), route.ParentRefs),
			}))
		}
	}
	return diagnostics
}

func gatewayRouteConflictDiagnostic(scanID, ruleID, severity, conflictType, title, impact, recommendation, host, path, pathType, controller string, affected []trafficGatewayAffectedResource, evidence []string) trafficGatewayDiagnostic {
	namespace := ""
	if len(affected) > 0 {
		namespace = affected[0].Namespace
	}
	diag := newTrafficDiagnostic(scanID, ruleID, severity, "RouteConflict", title, title, impact, recommendation, uniqueAffectedResources(affected), evidence, controller, "", namespace, "Warning")
	resources := make([]string, 0, len(affected))
	for _, res := range affected {
		resources = append(resources, res.Kind+"/"+resourceKey(res.Namespace, res.Name))
	}
	diag.ConflictGroup = &trafficGatewayConflictGroup{Type: conflictType, Host: host, Path: path, PathType: pathType, Controller: controller, Resources: uniqueStrings(resources), Evidence: evidence}
	return diag
}

func httpRouteParentOverlap(a, b trafficGatewayAPIResource) bool {
	if len(a.ParentRefs) == 0 || len(b.ParentRefs) == 0 {
		return false
	}
	for _, pa := range a.ParentRefs {
		for _, pb := range b.ParentRefs {
			if trafficStringFromAny(pa["kind"]) == trafficStringFromAny(pb["kind"]) &&
				trafficStringFromAny(pa["namespace"]) == trafficStringFromAny(pb["namespace"]) &&
				trafficStringFromAny(pa["name"]) == trafficStringFromAny(pb["name"]) {
				return true
			}
		}
	}
	return false
}

func overlappingHost(aHosts, bHosts []string) string {
	if len(aHosts) == 0 {
		aHosts = []string{"*"}
	}
	if len(bHosts) == 0 {
		bHosts = []string{"*"}
	}
	for _, a := range aHosts {
		for _, b := range bHosts {
			na, nb := normalizeRouteHost(a), normalizeRouteHost(b)
			if routeHostRelation(na, nb) != "None" {
				if na != "*" {
					return na
				}
				return nb
			}
		}
	}
	return ""
}

func cloudLBDiagnosticsFromState(scanID string, ingresses []trafficGatewayIngress, gateways []trafficGatewayAPIResource, controllers []trafficGatewayController) []trafficGatewayDiagnostic {
	diagnostics := make([]trafficGatewayDiagnostic, 0)
	emit := func(kind, namespace, name string, exposure trafficGatewayExposure, controllerType string) {
		if containsCloudInternalEvidence(exposure.Evidence) {
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "cloud-lb-internal-annotation-detected", "Info", "CloudLBInference", "检测到云厂商内网 LB 注解", fmt.Sprintf("%s %s 通过 Kubernetes annotation/loadBalancerClass 推断为内网 LB。", kind, resourceKey(namespace, name)), "OpsHub 未调用云厂商 API，仅基于 Kubernetes 对象推断暴露面。", "结合云厂商控制台或网络策略确认实际暴露范围。", []trafficGatewayAffectedResource{{Kind: kind, Namespace: namespace, Name: name}}, exposure.Evidence, controllerType, exposure.Level, namespace, "Ready"))
		}
		if exposure.Level == "Unknown" {
			diagnostics = append(diagnostics, newTrafficDiagnostic(scanID, "cloud-lb-exposure-unknown", "Low", "CloudLBInference", "云 LB 暴露级别不确定", fmt.Sprintf("%s %s 的暴露级别无法仅凭 Kubernetes 状态确认。", kind, resourceKey(namespace, name)), "Hostname、NodePort 或缺失地址可能导致公网/内网判断不可靠。", "结合 DNS、LB 控制台和网络边界确认；OpsHub 不调用云厂商 API。", []trafficGatewayAffectedResource{{Kind: kind, Namespace: namespace, Name: name}}, exposure.Evidence, controllerType, exposure.Level, namespace, "Warning"))
		}
	}
	for _, ing := range ingresses {
		emit("Ingress", ing.Namespace, ing.Name, ing.Exposure, ing.EffectiveController.Type)
	}
	for _, gateway := range gateways {
		if gateway.Kind == "Gateway" {
			emit("Gateway", gateway.Namespace, gateway.Name, gateway.Exposure, gateway.Controller)
		}
	}
	for _, ctrl := range controllers {
		emit("Controller", ctrl.Namespace, ctrl.Name, ctrl.Exposure, ctrl.Type)
		for _, svc := range ctrl.ServiceRefs {
			emit("Service", svc.Namespace, svc.Name, svc.Exposure, ctrl.Type)
		}
	}
	return diagnostics
}

func containsCloudInternalEvidence(evidence []string) bool {
	for _, item := range evidence {
		lower := strings.ToLower(item)
		if (strings.Contains(lower, "annotation") || strings.Contains(lower, "loadbalancerclass")) &&
			(strings.Contains(lower, "internal") || strings.Contains(lower, "intranet") || strings.Contains(lower, "private")) {
			return true
		}
	}
	return false
}

func setRouteStatus(ingresses []trafficGatewayIngress, entries []ingressRouteEntry, status string) {
	for _, entry := range entries {
		current := ingresses[entry.IngressIndex].DuplicateRouteStatus
		if routeStatusRank(status) > routeStatusRank(current) {
			ingresses[entry.IngressIndex].DuplicateRouteStatus = status
		}
		if status == "Conflict" {
			ingresses[entry.IngressIndex].RiskLevel = maxRisk(ingresses[entry.IngressIndex].RiskLevel, "High")
			if ingresses[entry.IngressIndex].Health == "Ready" {
				ingresses[entry.IngressIndex].Health = "Warning"
			}
		} else if status != "None" {
			ingresses[entry.IngressIndex].RiskLevel = maxRisk(ingresses[entry.IngressIndex].RiskLevel, "Medium")
			if ingresses[entry.IngressIndex].Health == "Ready" {
				ingresses[entry.IngressIndex].Health = "Warning"
			}
		}
	}
}

func routeStatusRank(status string) int {
	switch status {
	case "Conflict":
		return 4
	case "CrossControllerOverlap":
		return 3
	case "Overlap":
		return 2
	case "None":
		return 1
	default:
		return 0
	}
}

func routePairKey(a, b ingressRouteEntry) string {
	keys := []string{
		resourceKey(a.Namespace, a.Name) + "|" + a.Host + "|" + a.Path + "|" + a.PathType + "|" + a.ControllerKey,
		resourceKey(b.Namespace, b.Name) + "|" + b.Host + "|" + b.Path + "|" + b.PathType + "|" + b.ControllerKey,
	}
	sort.Strings(keys)
	return strings.Join(keys, "||")
}

func normalizeRouteHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" {
		return "*"
	}
	return host
}

func normalizeRoutePath(path string) string {
	if strings.TrimSpace(path) == "" {
		return "/"
	}
	return path
}

func effectiveControllerKey(ing trafficGatewayIngress) string {
	parts := []string{ing.EffectiveController.Type, ing.EffectiveController.Name, ing.IngressClass, ing.IngressClassStatus}
	return strings.Join(parts, "/")
}

func routeHostRelation(a, b string) string {
	if a == b || a == "*" || b == "*" {
		return "Exact"
	}
	if wildcardHostMatches(a, b) || wildcardHostMatches(b, a) {
		return "Wildcard"
	}
	return "None"
}

func wildcardHostMatches(pattern, host string) bool {
	pattern = strings.ToLower(pattern)
	host = strings.ToLower(host)
	if !strings.HasPrefix(pattern, "*.") {
		return false
	}
	suffix := strings.TrimPrefix(pattern, "*.")
	if !strings.HasSuffix(host, "."+suffix) {
		return false
	}
	left := strings.TrimSuffix(host, "."+suffix)
	return left != "" && !strings.Contains(left, ".")
}

func routePathPrefixOverlap(a, b ingressRouteEntry) bool {
	if a.Path == b.Path {
		return true
	}
	if !isPrefixLikePathType(a.PathType) && !isPrefixLikePathType(b.PathType) {
		return false
	}
	return pathPrefixCovers(a.Path, b.Path) || pathPrefixCovers(b.Path, a.Path)
}

func isPrefixLikePathType(pathType string) bool {
	return pathType == string(networkingv1.PathTypePrefix) || pathType == string(networkingv1.PathTypeImplementationSpecific) || pathType == ""
}

func pathPrefixCovers(prefix, path string) bool {
	prefix = normalizeRoutePath(prefix)
	path = normalizeRoutePath(path)
	if prefix == "/" {
		return path != "/"
	}
	return strings.HasPrefix(path, strings.TrimRight(prefix, "/")+"/")
}

func uniqueAffectedResources(items []trafficGatewayAffectedResource) []trafficGatewayAffectedResource {
	seen := make(map[string]bool)
	out := make([]trafficGatewayAffectedResource, 0, len(items))
	for _, item := range items {
		key := item.Kind + "/" + item.Namespace + "/" + item.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	return out
}

func newTrafficDiagnostic(scanID, ruleID, severity, category, title, message, impact, recommendation string, affected []trafficGatewayAffectedResource, evidence []string, controllerType, exposure, namespace, health string) trafficGatewayDiagnostic {
	evidence = nonEmptyStrings(evidence)
	fpInput := ruleID + "|" + category + "|" + strings.Join(evidence, "|")
	for _, res := range affected {
		fpInput += "|" + res.Kind + "/" + res.Namespace + "/" + res.Name
	}
	sum := sha256.Sum256([]byte(fpInput))
	fingerprint := "sha256:" + hex.EncodeToString(sum[:])
	id := "diag-" + scanID + "-" + hex.EncodeToString(sum[:4])
	return trafficGatewayDiagnostic{ID: id, ScanID: scanID, RuleID: ruleID, RuleVersion: trafficRuleVersion, Fingerprint: fingerprint, Severity: severity, Category: category, Title: title, Message: message, Impact: impact, Recommendation: recommendation, AffectedResources: affected, Evidence: evidence, CanAutoFix: false, Ignored: false, AcceptedRisk: false, ControllerType: controllerType, Exposure: exposure, Namespace: namespace, Health: health, ActionState: "active"}
}

func parseTrafficGatewayListQuery(c *gin.Context) trafficGatewayListQuery {
	page := parseTrafficPositiveInt(c.Query("page"), 1)
	pageSize := parseTrafficPositiveInt(c.Query("pageSize"), 20)
	if pageSize > 200 {
		pageSize = 200
	}
	return trafficGatewayListQuery{Page: page, PageSize: pageSize, Namespace: c.Query("namespace"), Keyword: strings.TrimSpace(c.Query("keyword")), Health: c.Query("health"), RiskLevel: c.Query("riskLevel"), ControllerType: c.Query("controllerType"), Exposure: c.Query("exposure"), Compatibility: c.Query("compatibility"), SortBy: c.Query("sortBy"), SortOrder: c.Query("sortOrder"), ScanID: c.Query("scanId"), Severity: c.Query("severity"), Category: c.Query("category"), RuleID: c.Query("ruleId"), ActionState: c.Query("actionState")}
}

func filterTrafficControllers(items []trafficGatewayController, q trafficGatewayListQuery) []trafficGatewayController {
	out := make([]trafficGatewayController, 0, len(items))
	for _, item := range items {
		if q.Namespace != "" && item.Namespace != q.Namespace {
			continue
		}
		if q.Health != "" && item.Health != q.Health {
			continue
		}
		if q.RiskLevel != "" && item.RiskLevel != q.RiskLevel {
			continue
		}
		if q.ControllerType != "" && item.Type != q.ControllerType {
			continue
		}
		if q.Keyword != "" && !strings.Contains(strings.ToLower(item.Type+" "+item.Name+" "+item.Namespace+" "+strings.Join(item.Evidence, " ")), strings.ToLower(q.Keyword)) {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if q.SortBy == "riskLevel" {
			return compareRisk(out[i].RiskLevel, out[j].RiskLevel, q.SortOrder)
		}
		return compareString(out[i].Name, out[j].Name, q.SortOrder)
	})
	return out
}

func filterTrafficIngresses(items []trafficGatewayIngress, q trafficGatewayListQuery) []trafficGatewayIngress {
	out := make([]trafficGatewayIngress, 0, len(items))
	for _, item := range items {
		if q.Namespace != "" && item.Namespace != q.Namespace {
			continue
		}
		if q.Health != "" && item.Health != q.Health {
			continue
		}
		if q.RiskLevel != "" && item.RiskLevel != q.RiskLevel {
			continue
		}
		if q.ControllerType != "" && item.Controller.Type != q.ControllerType {
			continue
		}
		if q.Exposure != "" && item.Exposure.Level != q.Exposure {
			continue
		}
		if q.Compatibility != "" && item.Compatibility.Level != q.Compatibility {
			continue
		}
		if q.Keyword != "" && !strings.Contains(strings.ToLower(item.Namespace+" "+item.Name+" "+strings.Join(item.Hosts, " ")), strings.ToLower(q.Keyword)) {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if q.SortBy == "riskLevel" {
			return compareRisk(out[i].RiskLevel, out[j].RiskLevel, q.SortOrder)
		}
		return compareString(out[i].Name, out[j].Name, q.SortOrder)
	})
	return out
}

func filterTrafficGatewayAPIResources(items []trafficGatewayAPIResource, q trafficGatewayListQuery) []trafficGatewayAPIResource {
	out := make([]trafficGatewayAPIResource, 0, len(items))
	for _, item := range items {
		if q.Namespace != "" && item.Namespace != q.Namespace {
			continue
		}
		if q.Health != "" && item.Health != q.Health {
			continue
		}
		if q.RiskLevel != "" && item.RiskLevel != q.RiskLevel {
			continue
		}
		if q.Keyword != "" && !strings.Contains(strings.ToLower(item.Kind+" "+item.Namespace+" "+item.Name+" "+strings.Join(item.Hosts, " ")), strings.ToLower(q.Keyword)) {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return compareString(out[i].Name, out[j].Name, q.SortOrder) })
	return out
}

func filterTrafficDiagnostics(items []trafficGatewayDiagnostic, q trafficGatewayListQuery) []trafficGatewayDiagnostic {
	out := make([]trafficGatewayDiagnostic, 0, len(items))
	for _, item := range items {
		if q.Namespace != "" && item.Namespace != q.Namespace {
			continue
		}
		if q.Severity != "" && item.Severity != q.Severity {
			continue
		}
		if q.Category != "" && item.Category != q.Category {
			continue
		}
		if q.RuleID != "" && item.RuleID != q.RuleID {
			continue
		}
		if q.ControllerType != "" && item.ControllerType != q.ControllerType {
			continue
		}
		if q.Exposure != "" && item.Exposure != q.Exposure {
			continue
		}
		if q.ActionState != "" && firstNonEmpty(item.ActionState, "active") != q.ActionState {
			continue
		}
		if q.Keyword != "" && !strings.Contains(strings.ToLower(item.Title+" "+item.Message+" "+strings.Join(item.Evidence, " ")), strings.ToLower(q.Keyword)) {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if q.SortBy == "severity" || q.SortBy == "riskLevel" {
			return compareRisk(out[i].Severity, out[j].Severity, q.SortOrder)
		}
		return compareString(out[i].RuleID, out[j].RuleID, q.SortOrder)
	})
	return out
}

func paginateTrafficItems[T any](items []T, q trafficGatewayListQuery) (int, []T) {
	total := len(items)
	start := (q.Page - 1) * q.PageSize
	if start >= total {
		return total, []T{}
	}
	end := start + q.PageSize
	if end > total {
		end = total
	}
	return total, items[start:end]
}

func parseTrafficPositiveInt(value string, fallback int) int {
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func compareString(a, b, order string) bool {
	if strings.EqualFold(order, "desc") {
		return a > b
	}
	return a < b
}

func compareRisk(a, b, order string) bool {
	score := map[string]int{"Critical": 5, "High": 4, "Medium": 3, "Low": 2, "Info": 1, "Ready": 0}
	if strings.EqualFold(order, "asc") {
		return score[a] < score[b]
	}
	return score[a] > score[b]
}

func mapBoolText(value bool) string {
	if value {
		return "Yes"
	}
	return "No"
}

func namespacedKey(namespace, name string) string {
	return namespace + "/" + name
}

func resourceKey(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "/" + name
}

func trafficStringFromAny(value interface{}) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	default:
		return fmt.Sprintf("%v", v)
	}
}

func trafficIntFromAny(value interface{}) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func nonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func gatewayKindFromResource(resource string) string {
	switch resource {
	case "gatewayclasses":
		return "GatewayClass"
	case "gateways":
		return "Gateway"
	case "httproutes":
		return "HTTPRoute"
	case "referencegrants":
		return "ReferenceGrant"
	default:
		return resource
	}
}

func derefPathType(value *networkingv1.PathType) string {
	if value == nil {
		return ""
	}
	return string(*value)
}

func maxRisk(current, next string) string {
	score := map[string]int{"Critical": 5, "High": 4, "Medium": 3, "Low": 2, "Info": 1}
	if score[next] > score[current] {
		return next
	}
	return current
}

func countGatewayKind(items []trafficGatewayAPIResource, kind string) int {
	count := 0
	for _, item := range items {
		if item.Kind == kind {
			count++
		}
	}
	return count
}

func countIngressExposure(items []trafficGatewayIngress, exposure string) int {
	count := 0
	for _, item := range items {
		if item.Exposure.Level == exposure {
			count++
		}
	}
	return count
}

func countDiagnosticsByCategory(items []trafficGatewayDiagnostic, category string) int {
	count := 0
	for _, item := range items {
		if item.Category == category {
			count++
		}
	}
	return count
}

func countIngressRiskReason(items []trafficGatewayIngress, reason string) int {
	count := 0
	for _, item := range items {
		if containsString(item.RiskReasons, reason) {
			count++
		}
	}
	return count
}

func countP0ShouldDiagnostics(items []trafficGatewayDiagnostic) int {
	count := 0
	for _, item := range items {
		if strings.HasPrefix(item.RuleID, "ingress-class-") ||
			strings.HasPrefix(item.RuleID, "ingress-backend-") ||
			strings.HasPrefix(item.RuleID, "ingress-tls-") ||
			strings.HasPrefix(item.RuleID, "ingress-route-") ||
			strings.HasPrefix(item.RuleID, "route-") ||
			strings.HasPrefix(item.RuleID, "gateway-listener-") ||
			strings.HasPrefix(item.RuleID, "httproute-") ||
			strings.HasPrefix(item.RuleID, "ingress-gateway-") ||
			item.RuleID == "ingress-no-backend" {
			count++
		}
	}
	return count
}

func countControllersByRecognitionMode(items []trafficGatewayController, mode string) int {
	count := 0
	for _, item := range items {
		if item.RecognitionMode == mode {
			count++
		}
	}
	return count
}

func annotationRiskSummary(items []trafficGatewayIngress) map[string]int {
	result := make(map[string]int)
	for _, item := range items {
		for _, risk := range item.AnnotationRisks {
			result[risk.Type]++
		}
	}
	return result
}

func cloudLBInferenceSummaryFromDiagnostics(items []trafficGatewayDiagnostic) trafficGatewayCloudLBInferenceSummary {
	summary := trafficGatewayCloudLBInferenceSummary{}
	for _, item := range items {
		if item.Category != "CloudLBInference" {
			continue
		}
		switch item.RuleID {
		case "cloud-lb-internal-annotation-detected":
			summary.InternalAnnotationCount++
		case "cloud-lb-exposure-unknown":
			summary.UnknownExposureCount++
		}
		switch item.Exposure {
		case "Public":
			summary.PublicInferenceCount++
		case "Private":
			summary.PrivateInferenceCount++
		case "Mixed":
			summary.MixedInferenceCount++
		}
	}
	return summary
}

func summarizeTLSStatus(items []trafficGatewayTLS, configured int, secretReadable bool) string {
	if configured == 0 {
		return "NotConfigured"
	}
	if !secretReadable {
		return "Unknown"
	}
	status := "Ready"
	for _, item := range items {
		switch item.Status {
		case "Expired", "InvalidType", "InvalidCert", "Missing":
			return item.Status
		case "ExpiringSoon":
			status = "ExpiringSoon"
		case "Unknown":
			if status == "Ready" {
				status = "Unknown"
			}
		}
	}
	return status
}

func controllerTypes(items []trafficGatewayController) []string {
	values := make([]string, 0, len(items))
	for _, item := range items {
		values = append(values, item.Type)
	}
	return uniqueStrings(values)
}

func buildTrafficControllerMatrix(items []trafficGatewayController) []trafficGatewayControllerMatrixRow {
	rows := make([]trafficGatewayControllerMatrixRow, 0, len(items))
	for _, item := range items {
		risk := item.RiskLevel
		if risk == "" {
			risk = "Low"
		}
		if item.Confidence == "Low" || item.Type == "unknown" {
			risk = maxRisk(risk, "Medium")
		}
		rows = append(rows, trafficGatewayControllerMatrixRow{
			Controller:                           firstNonEmpty(item.ControllerName, item.Name, item.Type),
			Type:                                 item.Type,
			RecognitionMode:                      firstNonEmpty(item.RecognitionMode, recognitionModeForController(item.Type)),
			Confidence:                           firstNonEmpty(item.Confidence, "Low"),
			SupportsIngress:                      item.Capabilities.SupportsIngress,
			SupportsGatewayAPI:                   item.Capabilities.SupportsGatewayAPI,
			SupportsAPIGatewayPlugins:            item.Type == "kong" || item.Type == "apisix",
			SupportsMetrics:                      trafficControllerSupportsMetrics(item.Type),
			SupportsAccessLogs:                   trafficControllerSupportsAccessLogs(item.Type),
			SuitableForExistingIngressGovernance: trafficControllerExistingIngressSuitability(item.Type),
			SuitableForNewGatewayAPIEntry:        trafficControllerNewGatewaySuitability(item.Type),
			ManagedInstallAvailable:              trafficControllerManagedInstallAvailable(item.Type),
			Risk:                                 risk,
			Evidence:                             item.Evidence,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].RecognitionMode != rows[j].RecognitionMode {
			return recognitionModeRank(rows[i].RecognitionMode) > recognitionModeRank(rows[j].RecognitionMode)
		}
		return rows[i].Type < rows[j].Type
	})
	return rows
}

func trafficControllerManagedInstallAvailable(t string) bool {
	switch t {
	case "traefik", "haproxy", "kong":
		return true
	default:
		return false
	}
}

func trafficControllerSupportsMetrics(t string) bool {
	switch t {
	case "ingress-nginx", "traefik", "haproxy", "kong", "contour", "envoy-gateway", "nginx-gateway-fabric", "apisix", "cilium", "istio":
		return true
	default:
		return false
	}
}

func trafficControllerSupportsAccessLogs(t string) bool {
	switch t {
	case "ingress-nginx", "traefik", "haproxy", "kong", "contour", "envoy-gateway", "nginx-gateway-fabric", "apisix", "istio":
		return true
	default:
		return false
	}
}

func trafficControllerExistingIngressSuitability(t string) string {
	switch t {
	case "ingress-nginx":
		return "仅存量治理，不建议新增入口使用"
	case "traefik", "haproxy", "kong", "contour":
		return "适合存量治理"
	case "cilium":
		return "适合已使用 Cilium 的集群"
	case "istio":
		return "适合已有 Service Mesh 场景"
	case "envoy-gateway", "nginx-gateway-fabric":
		return "不优先用于接管存量 Ingress"
	case "apisix":
		return "适合 API Gateway 场景，普通入口偏重"
	case "cloud-lb":
		return "仅发现云厂商入口，不提供接管"
	default:
		return "不确定"
	}
}

func trafficControllerNewGatewaySuitability(t string) string {
	switch t {
	case "ingress-nginx":
		return "不建议"
	case "traefik", "haproxy":
		return "推荐/可选"
	case "kong", "apisix":
		return "API Gateway 场景推荐"
	case "contour":
		return "Envoy 轻量入口可选"
	case "envoy-gateway", "nginx-gateway-fabric":
		return "更适合 Gateway API 新入口"
	case "cilium":
		return "适合 CNI + Gateway 一体化"
	case "istio":
		return "适合 Mesh + Gateway 一体化"
	case "cloud-lb":
		return "依赖云厂商能力"
	default:
		return "不确定"
	}
}

func recognitionModeRank(value string) int {
	switch value {
	case "Must":
		return 3
	case "Should":
		return 2
	case "BestEffort":
		return 1
	default:
		return 0
	}
}

func buildTrafficGatewayRecommendation(discovery trafficGatewayAPIDiscovery, gatewayItems []trafficGatewayAPIResource, controllers []trafficGatewayController) trafficGatewayGatewayRecommendation {
	recommendation := trafficGatewayGatewayRecommendation{
		Status:        "GatewayAPINotInstalled",
		Level:         "warning",
		Title:         "新增入口建议",
		Message:       "Ingress API 仍可使用，但 API 已冻结；当前集群未检测到 Gateway API CRD，可继续使用 Ingress。",
		Reasons:       []string{"Ingress API 仍是 stable，但后续新能力建议使用 Gateway API。"},
		CanUseIngress: true,
	}
	if discovery.Installed {
		recommendation.Status = "GatewayAPIInstalledNoClass"
		recommendation.Message = "已检测到 Gateway API CRD，但尚未发现 GatewayClass；新增入口可继续使用 Ingress，待 GatewayClass 就绪后优先使用 Gateway API。"
		recommendation.Reasons = append(recommendation.Reasons, "Gateway API CRD 已安装。")
		if countGatewayKind(gatewayItems, "GatewayClass") > 0 {
			recommendation.Status = "GatewayAPIReady"
			recommendation.Level = "success"
			recommendation.Message = "已检测到 Gateway API，可优先使用 Gateway / HTTPRoute；OpsHub 当前仅做提示，不会创建任何资源。"
			recommendation.PreferGatewayAPI = true
			recommendation.Reasons = append(recommendation.Reasons, "已发现 GatewayClass，可作为新增入口的控制器入口。")
		}
	}
	for _, ctrl := range controllers {
		if ctrl.Type == "ingress-nginx" {
			recommendation.Level = "warning"
			recommendation.Reasons = append(recommendation.Reasons, "检测到 ingress-nginx；社区版已停止维护，不建议作为新增入口 Controller。")
			break
		}
	}
	recommendation.Reasons = uniqueStrings(recommendation.Reasons)
	return recommendation
}

func buildTrafficGatewayReport(clusterName string, state *trafficGatewayState) trafficGatewayReport {
	if state == nil {
		return trafficGatewayReport{ClusterName: clusterName}
	}
	diagnostics := sanitizeTrafficGatewayDiagnostics(state.Diagnostics)
	actioned := make([]trafficGatewayDiagnostic, 0)
	for _, diag := range diagnostics {
		switch diag.ActionState {
		case "acknowledged", "ignored", "expired":
			actioned = append(actioned, diag)
		}
	}
	return trafficGatewayReport{
		ClusterName:           clusterName,
		ClusterID:             state.ClusterID,
		ScanID:                state.ScanID,
		SnapshotTime:          state.SnapshotTime,
		Status:                state.Status,
		Mode:                  state.Mode,
		Metrics:               state.Metrics,
		RiskSummary:           state.RiskSummary,
		ActionSummary:         state.ActionSummary,
		GatewayRecommendation: state.GatewayRecommendation,
		ControllerSummary:     state.ControllerMatrix,
		IngressSummary:        ingressReportSummary(state.Ingresses),
		GatewayAPISummary:     gatewayAPIReportSummary(state.GatewayAPIResources),
		ExposureRiskSummary:   exposureReportSummary(state.Ingresses, state.GatewayAPIResources, state.Controllers),
		TLSRiskSummary:        diagnosticRuleSummary(state.Diagnostics, "TLS"),
		RouteConflictSummary:  diagnosticRuleSummary(state.Diagnostics, "RouteConflict"),
		AnnotationRiskSummary: state.AnnotationRiskSummary,
		Diagnostics:           diagnostics,
		ActionedDiagnostics:   actioned,
		PermissionWarnings:    state.PermissionWarnings,
		Observability:         state.Observability,
		APIGatewayPlugins:     state.APIGatewayPlugins,
		CloudLBInference:      state.CloudLBInferenceSummary,
	}
}

func trafficGatewayReportJSON(report trafficGatewayReport) ([]byte, error) {
	return json.MarshalIndent(report, "", "  ")
}

func trafficGatewayReportMarkdown(report trafficGatewayReport) string {
	var b strings.Builder
	b.WriteString("# 入口流量治理诊断报告\n\n")
	b.WriteString(fmt.Sprintf("- 集群：%s\n", report.ClusterName))
	b.WriteString(fmt.Sprintf("- Scan ID：%s\n", report.ScanID))
	b.WriteString(fmt.Sprintf("- Snapshot Time：%s\n", report.SnapshotTime))
	b.WriteString(fmt.Sprintf("- 模式：%s\n", report.Mode))
	b.WriteString(fmt.Sprintf("- 状态：%s\n\n", report.Status))

	b.WriteString("## 入口资源总览\n\n")
	b.WriteString(fmt.Sprintf("- Ingress：%d\n", report.Metrics.IngressCount))
	b.WriteString(fmt.Sprintf("- IngressClass：%d\n", report.Metrics.IngressClassCount))
	b.WriteString(fmt.Sprintf("- GatewayClass：%d\n", report.Metrics.GatewayClassCount))
	b.WriteString(fmt.Sprintf("- Gateway：%d\n", report.Metrics.GatewayCount))
	b.WriteString(fmt.Sprintf("- HTTPRoute：%d\n", report.Metrics.HTTPRouteCount))
	b.WriteString(fmt.Sprintf("- Controller：%d\n", report.Metrics.ControllerCount))
	b.WriteString(fmt.Sprintf("- 诊断项：%d\n\n", report.Metrics.DiagnosticCount))

	b.WriteString("## 风险摘要\n\n")
	for _, key := range []string{"critical", "high", "medium", "low", "info"} {
		b.WriteString(fmt.Sprintf("- %s：%d\n", key, report.RiskSummary[key]))
	}
	b.WriteString(fmt.Sprintf("- 已确认：%d\n", report.ActionSummary.AcknowledgedCount))
	b.WriteString(fmt.Sprintf("- 已忽略：%d\n", report.ActionSummary.IgnoredCount))
	b.WriteString(fmt.Sprintf("- 忽略已过期：%d\n\n", report.ActionSummary.ExpiredCount))

	b.WriteString("## 新增入口建议\n\n")
	b.WriteString(fmt.Sprintf("- 状态：%s\n", report.GatewayRecommendation.Status))
	b.WriteString(fmt.Sprintf("- 建议：%s\n", report.GatewayRecommendation.Message))
	for _, reason := range report.GatewayRecommendation.Reasons {
		b.WriteString(fmt.Sprintf("- 依据：%s\n", reason))
	}
	b.WriteString("\n")

	b.WriteString("## Controller 摘要\n\n")
	if len(report.ControllerSummary) == 0 {
		b.WriteString("暂无 Controller。\n\n")
	} else {
		b.WriteString("| Controller | Type | Mode | Confidence | Ingress | Gateway API | Risk |\n")
		b.WriteString("| --- | --- | --- | --- | ---: | ---: | --- |\n")
		for _, row := range report.ControllerSummary {
			b.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s |\n", row.Controller, row.Type, row.RecognitionMode, row.Confidence, mapBoolText(row.SupportsIngress), mapBoolText(row.SupportsGatewayAPI), row.Risk))
		}
		b.WriteString("\n")
	}

	writeReportMap(&b, "## 暴露风险摘要", report.ExposureRiskSummary)
	writeReportMap(&b, "## TLS 风险摘要", report.TLSRiskSummary)
	writeReportMap(&b, "## 路由冲突摘要", report.RouteConflictSummary)
	writeReportMap(&b, "## Annotation 风险摘要", report.AnnotationRiskSummary)

	b.WriteString("## 诊断列表\n\n")
	if len(report.Diagnostics) == 0 {
		b.WriteString("暂无诊断项。\n\n")
	} else {
		for _, diag := range report.Diagnostics {
			b.WriteString(fmt.Sprintf("### %s [%s]\n\n", diag.Title, diag.Severity))
			b.WriteString(fmt.Sprintf("- Rule：%s@%s\n", diag.RuleID, diag.RuleVersion))
			b.WriteString(fmt.Sprintf("- Fingerprint：%s\n", diag.Fingerprint))
			b.WriteString(fmt.Sprintf("- 状态：%s\n", firstNonEmpty(diag.ActionState, "active")))
			b.WriteString(fmt.Sprintf("- 影响：%s\n", diag.Impact))
			b.WriteString(fmt.Sprintf("- 建议：%s\n", diag.Recommendation))
			if len(diag.AffectedResources) > 0 {
				affected := make([]string, 0, len(diag.AffectedResources))
				for _, res := range diag.AffectedResources {
					affected = append(affected, fmt.Sprintf("%s %s", res.Kind, resourceKey(res.Namespace, res.Name)))
				}
				b.WriteString(fmt.Sprintf("- 资源：%s\n", strings.Join(affected, ", ")))
			}
			if len(diag.Evidence) > 0 {
				b.WriteString(fmt.Sprintf("- 证据：%s\n", strings.Join(diag.Evidence, "; ")))
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("## 已确认 / 已忽略风险\n\n")
	if len(report.ActionedDiagnostics) == 0 {
		b.WriteString("暂无已确认或已忽略风险。\n\n")
	} else {
		for _, diag := range report.ActionedDiagnostics {
			b.WriteString(fmt.Sprintf("- %s：%s，owner=%s，expiresAt=%s，reason=%s\n", diag.ActionState, diag.Title, diag.ActionOwner, diag.ActionExpiresAt, diag.ActionReason))
		}
		b.WriteString("\n")
	}

	b.WriteString("## 权限降级说明\n\n")
	if len(report.PermissionWarnings) == 0 {
		b.WriteString("未发现权限降级。\n")
	} else {
		for _, warning := range report.PermissionWarnings {
			b.WriteString(fmt.Sprintf("- %s：%s\n", warning.Resource, sanitizeTrafficReportText(warning.Message)))
		}
	}
	return b.String()
}

func writeReportMap(b *strings.Builder, title string, values map[string]int) {
	b.WriteString(title + "\n\n")
	if len(values) == 0 {
		b.WriteString("暂无。\n\n")
		return
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if values[key] == 0 {
			continue
		}
		b.WriteString(fmt.Sprintf("- %s：%d\n", key, values[key]))
	}
	b.WriteString("\n")
}

func ingressReportSummary(items []trafficGatewayIngress) map[string]int {
	result := map[string]int{"total": len(items)}
	for _, item := range items {
		result["health:"+firstNonEmpty(item.Health, "Unknown")]++
		result["risk:"+firstNonEmpty(item.RiskLevel, "Unknown")]++
		result["tls:"+firstNonEmpty(item.TLSStatus, "Unknown")]++
		result["exposure:"+firstNonEmpty(item.Exposure.Level, "Unknown")]++
	}
	return result
}

func gatewayAPIReportSummary(items []trafficGatewayAPIResource) map[string]int {
	result := make(map[string]int)
	for _, item := range items {
		result[item.Kind]++
		result["health:"+firstNonEmpty(item.Health, "Unknown")]++
	}
	return result
}

func exposureReportSummary(ingresses []trafficGatewayIngress, gateways []trafficGatewayAPIResource, controllers []trafficGatewayController) map[string]int {
	result := make(map[string]int)
	for _, item := range ingresses {
		result["Ingress:"+firstNonEmpty(item.Exposure.Level, "Unknown")]++
	}
	for _, item := range gateways {
		result[item.Kind+":"+firstNonEmpty(item.Exposure.Level, "Unknown")]++
	}
	for _, item := range controllers {
		result["Controller:"+firstNonEmpty(item.Exposure.Level, "Unknown")]++
	}
	return result
}

func diagnosticRuleSummary(items []trafficGatewayDiagnostic, category string) map[string]int {
	result := make(map[string]int)
	for _, item := range items {
		if item.Category == category {
			result[item.RuleID]++
		}
	}
	return result
}

func sanitizeTrafficGatewayDiagnostics(items []trafficGatewayDiagnostic) []trafficGatewayDiagnostic {
	out := make([]trafficGatewayDiagnostic, 0, len(items))
	for _, item := range items {
		item.Evidence = sanitizeTrafficReportEvidence(item.Evidence)
		item.Message = sanitizeTrafficReportText(item.Message)
		item.Impact = sanitizeTrafficReportText(item.Impact)
		item.Recommendation = sanitizeTrafficReportText(item.Recommendation)
		item.ActionReason = sanitizeTrafficReportText(item.ActionReason)
		out = append(out, item)
	}
	return out
}

func sanitizeTrafficReportEvidence(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		clean := sanitizeTrafficReportText(value)
		if clean == "" {
			continue
		}
		out = append(out, clean)
	}
	return out
}

func sanitizeTrafficReportText(value string) string {
	lower := strings.ToLower(value)
	sensitive := []string{"tls.key", "secret.data", "secret data", "private key", "-----begin", "credentials", "credential"}
	for _, token := range sensitive {
		if strings.Contains(lower, token) {
			return "[sensitive detail redacted]"
		}
	}
	return value
}

func confidenceFromEvidence(evidence []string, inference bool) string {
	strong, medium, weak := 0, 0, 0
	for _, item := range evidence {
		lower := strings.ToLower(item)
		switch {
		case strings.Contains(lower, "container image") || strings.Contains(lower, "image ") || strings.Contains(lower, "spec.controller") || strings.Contains(lower, "spec.controllername"):
			strong++
		case strings.Contains(lower, " label ") || strings.Contains(lower, "container arg") || strings.Contains(lower, "service ") || strings.Contains(lower, "pod "):
			medium++
		case strings.Contains(lower, "name "):
			weak++
		default:
			weak++
		}
	}
	switch {
	case strong >= 2 || (strong >= 1 && medium >= 1):
		return "High"
	case strong >= 1 || medium >= 2:
		return "Medium"
	case medium >= 1:
		if inference {
			return "Low"
		}
		return "Medium"
	case weak >= 1:
		return "Low"
	default:
		return "Low"
	}
}

func confidenceRank(value string) int {
	switch value {
	case "High":
		return 3
	case "Medium":
		return 2
	case "Low":
		return 1
	default:
		return 0
	}
}

func containsAffected(items []trafficGatewayAffectedResource, kind, namespace, name string) bool {
	for _, item := range items {
		if item.Kind == kind && item.Namespace == namespace && item.Name == name {
			return true
		}
	}
	return false
}

func matchControllerServices(namespace string, selector map[string]string, services []corev1.Service) []trafficGatewayServiceRef {
	if len(selector) == 0 {
		return nil
	}
	refs := make([]trafficGatewayServiceRef, 0)
	for _, svc := range services {
		if svc.Namespace != namespace {
			continue
		}
		if selectorMatches(svc.Spec.Selector, selector) && exposesHTTP(svc) {
			refs = append(refs, trafficGatewayServiceRef{Namespace: svc.Namespace, Name: svc.Name, Type: string(svc.Spec.Type), Addresses: serviceAddresses(svc), Exposure: serviceExposure(svc)})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	return refs
}

func primaryServiceSummary(refs []trafficGatewayServiceRef) (string, string, []string) {
	if len(refs) == 0 {
		return "", "", nil
	}
	addresses := make([]string, 0)
	for _, ref := range refs {
		addresses = append(addresses, ref.Addresses...)
	}
	return refs[0].Name, refs[0].Type, uniqueStrings(addresses)
}

func mergeServiceRefExposure(refs []trafficGatewayServiceRef) trafficGatewayExposure {
	if len(refs) == 0 {
		return trafficGatewayExposure{Level: "Unknown", Confidence: "Low", Evidence: []string{"No controller Service matched"}}
	}
	hasPublic, hasPrivate, hasCluster, hasUnknown := false, false, false, false
	evidence := make([]string, 0)
	for _, ref := range refs {
		evidence = append(evidence, ref.Exposure.Evidence...)
		switch ref.Exposure.Level {
		case "Public":
			hasPublic = true
		case "Private":
			hasPrivate = true
		case "ClusterOnly":
			hasCluster = true
		case "Mixed":
			hasPublic = true
			hasPrivate = true
		default:
			hasUnknown = true
		}
	}
	level := "Unknown"
	confidence := "Medium"
	switch {
	case hasPublic && (hasPrivate || hasCluster):
		level = "Mixed"
		confidence = "High"
	case hasPublic:
		level = "Public"
		confidence = "High"
	case hasPrivate && hasCluster:
		level = "Mixed"
		confidence = "High"
	case hasPrivate:
		level = "Private"
		confidence = "High"
	case hasCluster && !hasUnknown:
		level = "ClusterOnly"
		confidence = "High"
	case hasCluster:
		level = "Unknown"
	}
	return trafficGatewayExposure{Level: level, Confidence: confidence, Evidence: uniqueStrings(evidence)}
}

func finalizeTrafficController(ctrl *trafficGatewayController) {
	if ctrl.ControllerType == "" {
		ctrl.ControllerType = ctrl.Type
	}
	if ctrl.ControllerName == "" {
		ctrl.ControllerName = ctrl.Name
	}
	if ctrl.Exposure.Level == "" {
		ctrl.Exposure = mergeServiceRefExposure(ctrl.ServiceRefs)
	}
	if ctrl.ServiceRefs == nil {
		ctrl.ServiceRefs = []trafficGatewayServiceRef{}
	}
}

func selectorMatches(serviceSelector, workloadSelector map[string]string) bool {
	if len(serviceSelector) == 0 || len(workloadSelector) == 0 {
		return false
	}
	for k, v := range serviceSelector {
		if workloadSelector[k] != v {
			return false
		}
	}
	return true
}

func exposesHTTP(svc corev1.Service) bool {
	for _, port := range svc.Spec.Ports {
		if port.Port == 80 || port.Port == 443 || strings.Contains(strings.ToLower(port.Name), "http") {
			return true
		}
	}
	return false
}

func serviceAddresses(svc corev1.Service) []string {
	addresses := make([]string, 0)
	for _, ing := range svc.Status.LoadBalancer.Ingress {
		if ing.IP != "" {
			addresses = append(addresses, ing.IP)
		}
		if ing.Hostname != "" {
			addresses = append(addresses, ing.Hostname)
		}
	}
	return uniqueStrings(addresses)
}

func serviceNodePorts(svc corev1.Service) []int32 {
	ports := make([]int32, 0)
	for _, port := range svc.Spec.Ports {
		if port.NodePort > 0 {
			ports = append(ports, port.NodePort)
		}
	}
	return ports
}

func deploymentReady(dep appsv1.Deployment) bool {
	return dep.Status.AvailableReplicas > 0 || (dep.Spec.Replicas != nil && *dep.Spec.Replicas == 0)
}

func daemonSetReady(ds appsv1.DaemonSet) bool {
	return ds.Status.NumberReady > 0 || ds.Status.DesiredNumberScheduled == 0
}

func labelValues(labels map[string]string) []string {
	values := make([]string, 0, len(labels)*2)
	for k, v := range labels {
		values = append(values, k, v)
	}
	return values
}

func containersText(containers []corev1.Container) string {
	parts := make([]string, 0, len(containers)*3)
	for _, c := range containers {
		parts = append(parts, c.Name, c.Image)
		parts = append(parts, c.Args...)
	}
	return strings.Join(parts, " ")
}

func containerImageVersion(containers []corev1.Container) string {
	for _, c := range containers {
		if c.Image == "" {
			continue
		}
		parts := strings.Split(c.Image, ":")
		if len(parts) > 1 {
			return parts[len(parts)-1]
		}
		return c.Image
	}
	return ""
}

func managedBy(labels map[string]string) string {
	if labels["app.kubernetes.io/managed-by"] != "" {
		return labels["app.kubernetes.io/managed-by"]
	}
	return ""
}

func findControllerByType(controllers map[string]*trafficGatewayController, t string) *trafficGatewayController {
	for _, ctrl := range controllers {
		if ctrl.Type == t {
			return ctrl
		}
	}
	return nil
}

func findControllerByTypeNamespace(controllers map[string]*trafficGatewayController, t, namespace string) *trafficGatewayController {
	for _, ctrl := range controllers {
		if ctrl.Type == t && ctrl.Namespace == namespace {
			return ctrl
		}
	}
	return nil
}

func ageString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d.Hours() >= 24 {
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	if d.Hours() >= 1 {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

func isForbiddenOrNotFound(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsNotFound(err)
}
