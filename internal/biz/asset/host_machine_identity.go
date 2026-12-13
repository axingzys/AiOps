package asset

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

const HostMachineIdentityDetectorVersion = "machine-identity/v1"

// HostMachineIdentityObservation is a normalized claim from one discovery
// channel. The evidence is retained even when the claim cannot replace a
// locked or stronger current classification.
type HostMachineIdentityObservation struct {
	MachineType          string         `json:"machineType"`
	Source               string         `json:"source"`
	Confidence           int            `json:"confidence"`
	VirtualizationVendor string         `json:"virtualizationVendor,omitempty"`
	DetectorVersion      string         `json:"detectorVersion,omitempty"`
	Evidence             map[string]any `json:"evidence,omitempty"`
	ObservedAt           time.Time      `json:"observedAt"`
}

type HostMachineIdentityDecision struct {
	Applied  bool   `json:"applied"`
	Conflict bool   `json:"conflict"`
	Reason   string `json:"reason"`
}

// HostMachineIdentityEvent is an append-only audit record for an identity
// observation and the decision made from it.
type HostMachineIdentityEvent struct {
	gorm.Model
	HostID               uint      `gorm:"column:host_id;not null;index;comment:主机ID" json:"hostId"`
	MachineType          string    `gorm:"column:machine_type;type:varchar(20);not null;comment:观测到的资源形态" json:"machineType"`
	Source               string    `gorm:"type:varchar(20);not null;index;comment:证据来源" json:"source"`
	Confidence           int       `gorm:"not null;default:0;comment:置信度0-100" json:"confidence"`
	VirtualizationVendor string    `gorm:"column:virtualization_vendor;type:varchar(64);comment:虚拟化厂商或技术" json:"virtualizationVendor"`
	DetectorVersion      string    `gorm:"column:detector_version;type:varchar(64);comment:识别器版本" json:"detectorVersion"`
	EvidenceJSON         string    `gorm:"column:evidence_json;type:text;comment:识别证据JSON" json:"-"`
	Applied              bool      `gorm:"not null;default:false;index;comment:是否更新当前判定" json:"applied"`
	Conflict             bool      `gorm:"not null;default:false;index;comment:是否与当前判定冲突" json:"conflict"`
	DecisionReason       string    `gorm:"column:decision_reason;type:varchar(500);comment:判定说明" json:"decisionReason"`
	ObservedAt           time.Time `gorm:"column:observed_at;not null;index;comment:观测时间" json:"observedAt"`
	OperatorID           uint      `gorm:"column:operator_id;comment:操作人ID，0为系统" json:"operatorId"`
}

func (HostMachineIdentityEvent) TableName() string {
	return "host_machine_identity_events"
}

type HostMachineIdentityEventVO struct {
	ID                   uint           `json:"id"`
	HostID               uint           `json:"hostId"`
	MachineType          string         `json:"machineType"`
	MachineTypeText      string         `json:"machineTypeText"`
	Source               string         `json:"source"`
	SourceText           string         `json:"sourceText"`
	Confidence           int            `json:"confidence"`
	VirtualizationVendor string         `json:"virtualizationVendor,omitempty"`
	DetectorVersion      string         `json:"detectorVersion,omitempty"`
	Evidence             map[string]any `json:"evidence,omitempty"`
	Applied              bool           `json:"applied"`
	Conflict             bool           `json:"conflict"`
	DecisionReason       string         `json:"decisionReason"`
	ObservedAt           string         `json:"observedAt"`
}

type HostMachineIdentityVO struct {
	HostID               uint           `json:"hostId"`
	MachineType          string         `json:"machineType"`
	MachineTypeText      string         `json:"machineTypeText"`
	Source               string         `json:"source"`
	SourceText           string         `json:"sourceText"`
	Locked               bool           `json:"locked"`
	Confidence           int            `json:"confidence"`
	DetectedAt           string         `json:"detectedAt,omitempty"`
	Evidence             map[string]any `json:"evidence,omitempty"`
	Conflict             bool           `json:"conflict"`
	ConflictMessage      string         `json:"conflictMessage,omitempty"`
	VirtualizationVendor string         `json:"virtualizationVendor,omitempty"`
	LastDecisionApplied  bool           `json:"lastDecisionApplied"`
	LastDecisionReason   string         `json:"lastDecisionReason,omitempty"`
}

type HostMachineIdentityBatchRequest struct {
	HostIDs []uint `json:"hostIds" binding:"required,min=1"`
}

type HostMachineIdentityBatchResult struct {
	Total     int                      `json:"total"`
	Detected  int                      `json:"detected"`
	Unknown   int                      `json:"unknown"`
	Conflicts int                      `json:"conflicts"`
	Failed    int                      `json:"failed"`
	Results   []*HostMachineIdentityVO `json:"results"`
	Errors    []string                 `json:"errors,omitempty"`
}

type HostMachineIdentityLockRequest struct {
	Locked      bool   `json:"locked"`
	MachineType string `json:"machineType" binding:"omitempty,oneof=physical virtual unknown"`
}

func ClampMachineIdentityConfidence(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func defaultMachineIdentityConfidence(source string) int {
	switch NormalizeHostMachineTypeSource(source) {
	case HostMachineTypeSourceManual:
		return 100
	case HostMachineTypeSourceVirtualization:
		return 98
	case HostMachineTypeSourceAgent:
		return 92
	case HostMachineTypeSourceCloud:
		return 82
	default:
		return 0
	}
}

func machineIdentitySourcePriority(source string) int {
	switch NormalizeHostMachineTypeSource(source) {
	case HostMachineTypeSourceManual:
		return 4
	case HostMachineTypeSourceVirtualization:
		return 3
	case HostMachineTypeSourceAgent:
		return 2
	case HostMachineTypeSourceCloud:
		return 1
	default:
		return 0
	}
}

func normalizeMachineIdentityObservation(observation HostMachineIdentityObservation) HostMachineIdentityObservation {
	observation.MachineType = NormalizeHostMachineType(observation.MachineType)
	observation.Source = NormalizeHostMachineTypeSource(observation.Source)
	if observation.Confidence <= 0 && observation.MachineType != HostMachineTypeUnknown {
		observation.Confidence = defaultMachineIdentityConfidence(observation.Source)
	}
	observation.Confidence = ClampMachineIdentityConfidence(observation.Confidence)
	observation.VirtualizationVendor = strings.TrimSpace(observation.VirtualizationVendor)
	observation.DetectorVersion = strings.TrimSpace(observation.DetectorVersion)
	if observation.DetectorVersion == "" {
		observation.DetectorVersion = HostMachineIdentityDetectorVersion
	}
	if observation.ObservedAt.IsZero() {
		observation.ObservedAt = time.Now()
	}
	if observation.Evidence == nil {
		observation.Evidence = map[string]any{}
	}
	return observation
}

func identityStrength(machineType, source string, confidence int) int {
	if NormalizeHostMachineType(machineType) == HostMachineTypeUnknown {
		return 0
	}
	if confidence <= 0 {
		confidence = defaultMachineIdentityConfidence(source)
	}
	return ClampMachineIdentityConfidence(confidence)*10 + machineIdentitySourcePriority(source)
}

// ApplyHostMachineIdentityObservation mutates only the host's current identity
// state. Callers persist the host and the event together in their own workflow.
func ApplyHostMachineIdentityObservation(host *Host, raw HostMachineIdentityObservation) HostMachineIdentityDecision {
	if host == nil {
		return HostMachineIdentityDecision{Reason: "主机不存在"}
	}
	observation := normalizeMachineIdentityObservation(raw)
	currentType := NormalizeHostMachineType(host.MachineType)
	currentSource := NormalizeHostMachineTypeSource(host.MachineTypeSource)

	if observation.MachineType == HostMachineTypeUnknown {
		return HostMachineIdentityDecision{Reason: "当前证据不足，保留原判定"}
	}

	if host.MachineTypeLocked {
		if currentType != HostMachineTypeUnknown && currentType != observation.MachineType {
			host.MachineTypeConflict = true
			host.MachineTypeConflictMsg = fmt.Sprintf("%s识别为%s，但当前人工锁定为%s", HostMachineTypeSourceText(observation.Source), HostMachineTypeText(observation.MachineType), HostMachineTypeText(currentType))
			return HostMachineIdentityDecision{Conflict: true, Reason: host.MachineTypeConflictMsg}
		}
		return HostMachineIdentityDecision{Reason: "当前判定已人工锁定，证据仅留档"}
	}

	currentStrength := identityStrength(currentType, currentSource, host.MachineTypeConfidence)
	observedStrength := identityStrength(observation.MachineType, observation.Source, observation.Confidence)
	if currentType != HostMachineTypeUnknown && currentType != observation.MachineType && observedStrength <= currentStrength {
		host.MachineTypeConflict = true
		host.MachineTypeConflictMsg = fmt.Sprintf("%s识别为%s（%d%%），低于当前%s判定（%d%%）", HostMachineTypeSourceText(observation.Source), HostMachineTypeText(observation.MachineType), observation.Confidence, HostMachineTypeSourceText(currentSource), ClampMachineIdentityConfidence(host.MachineTypeConfidence))
		return HostMachineIdentityDecision{Conflict: true, Reason: host.MachineTypeConflictMsg}
	}
	if currentType == observation.MachineType && observedStrength < currentStrength {
		return HostMachineIdentityDecision{Reason: "新增证据与当前判定一致，但优先级较低，仅留档"}
	}

	host.MachineType = observation.MachineType
	host.MachineTypeSource = observation.Source
	host.MachineTypeConfidence = observation.Confidence
	host.MachineTypeDetectedAt = &observation.ObservedAt
	host.MachineTypeEvidence = encodeMachineIdentityEvidence(observation)
	host.VirtualizationVendor = observation.VirtualizationVendor
	host.MachineTypeConflict = false
	host.MachineTypeConflictMsg = ""
	return HostMachineIdentityDecision{Applied: true, Reason: "已采用该识别证据"}
}

func encodeMachineIdentityEvidence(observation HostMachineIdentityObservation) string {
	observation = normalizeMachineIdentityObservation(observation)
	payload := map[string]any{
		"machineType":     observation.MachineType,
		"source":          observation.Source,
		"confidence":      observation.Confidence,
		"detectorVersion": observation.DetectorVersion,
		"observedAt":      observation.ObservedAt.Format(time.RFC3339),
		"details":         observation.Evidence,
	}
	if observation.VirtualizationVendor != "" {
		payload["virtualizationVendor"] = observation.VirtualizationVendor
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func decodeMachineIdentityEvidence(raw string) map[string]any {
	result := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return result
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return map[string]any{"raw": raw}
	}
	return result
}

func decodeMachineIdentityEvidenceDetails(raw string) map[string]any {
	evidence := decodeMachineIdentityEvidence(raw)
	if details, ok := evidence["details"].(map[string]any); ok {
		return details
	}
	return evidence
}

func NewHostMachineIdentityEvent(hostID uint, raw HostMachineIdentityObservation, decision HostMachineIdentityDecision, operatorID uint) *HostMachineIdentityEvent {
	observation := normalizeMachineIdentityObservation(raw)
	evidenceJSON, err := json.Marshal(observation.Evidence)
	if err != nil {
		evidenceJSON = []byte("{}")
	}
	return &HostMachineIdentityEvent{
		HostID:               hostID,
		MachineType:          observation.MachineType,
		Source:               observation.Source,
		Confidence:           observation.Confidence,
		VirtualizationVendor: observation.VirtualizationVendor,
		DetectorVersion:      observation.DetectorVersion,
		EvidenceJSON:         string(evidenceJSON),
		Applied:              decision.Applied,
		Conflict:             decision.Conflict,
		DecisionReason:       decision.Reason,
		ObservedAt:           observation.ObservedAt,
		OperatorID:           operatorID,
	}
}

func HostMachineIdentityEventToVO(event *HostMachineIdentityEvent) *HostMachineIdentityEventVO {
	if event == nil {
		return nil
	}
	return &HostMachineIdentityEventVO{
		ID:                   event.ID,
		HostID:               event.HostID,
		MachineType:          NormalizeHostMachineType(event.MachineType),
		MachineTypeText:      HostMachineTypeText(event.MachineType),
		Source:               NormalizeHostMachineTypeSource(event.Source),
		SourceText:           HostMachineTypeSourceText(event.Source),
		Confidence:           ClampMachineIdentityConfidence(event.Confidence),
		VirtualizationVendor: event.VirtualizationVendor,
		DetectorVersion:      event.DetectorVersion,
		Evidence:             decodeMachineIdentityEvidence(event.EvidenceJSON),
		Applied:              event.Applied,
		Conflict:             event.Conflict,
		DecisionReason:       event.DecisionReason,
		ObservedAt:           event.ObservedAt.Format("2006-01-02 15:04:05"),
	}
}

func HostMachineIdentityFromHost(host *Host, decision *HostMachineIdentityDecision) *HostMachineIdentityVO {
	if host == nil {
		return nil
	}
	result := &HostMachineIdentityVO{
		HostID:               host.ID,
		MachineType:          NormalizeHostMachineType(host.MachineType),
		MachineTypeText:      HostMachineTypeText(host.MachineType),
		Source:               NormalizeHostMachineTypeSource(host.MachineTypeSource),
		SourceText:           HostMachineTypeSourceText(host.MachineTypeSource),
		Locked:               host.MachineTypeLocked,
		Confidence:           ClampMachineIdentityConfidence(host.MachineTypeConfidence),
		Evidence:             decodeMachineIdentityEvidence(host.MachineTypeEvidence),
		Conflict:             host.MachineTypeConflict,
		ConflictMessage:      host.MachineTypeConflictMsg,
		VirtualizationVendor: host.VirtualizationVendor,
	}
	if host.MachineTypeDetectedAt != nil {
		result.DetectedAt = host.MachineTypeDetectedAt.Format("2006-01-02 15:04:05")
	}
	if decision != nil {
		result.LastDecisionApplied = decision.Applied
		result.LastDecisionReason = decision.Reason
	}
	return result
}

func MachineIdentityObservationFromEvent(event *HostMachineIdentityEvent) HostMachineIdentityObservation {
	if event == nil {
		return HostMachineIdentityObservation{}
	}
	return normalizeMachineIdentityObservation(HostMachineIdentityObservation{
		MachineType:          event.MachineType,
		Source:               event.Source,
		Confidence:           event.Confidence,
		VirtualizationVendor: event.VirtualizationVendor,
		DetectorVersion:      event.DetectorVersion,
		Evidence:             decodeMachineIdentityEvidence(event.EvidenceJSON),
		ObservedAt:           event.ObservedAt,
	})
}

func SortMachineIdentityObservations(observations []HostMachineIdentityObservation) {
	sort.SliceStable(observations, func(i, j int) bool {
		left := normalizeMachineIdentityObservation(observations[i])
		right := normalizeMachineIdentityObservation(observations[j])
		leftStrength := identityStrength(left.MachineType, left.Source, left.Confidence)
		rightStrength := identityStrength(right.MachineType, right.Source, right.Confidence)
		if leftStrength == rightStrength {
			return left.ObservedAt.After(right.ObservedAt)
		}
		return leftStrength > rightStrength
	})
}
