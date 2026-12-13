package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

type HelmPlanRequest struct {
	Action         string `json:"action"`
	Namespace      string `json:"namespace"`
	ReleaseName    string `json:"releaseName"`
	ChartArchive   string `json:"chartArchive"`
	ValuesYAML     string `json:"valuesYaml"`
	TargetRevision int    `json:"targetRevision"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
}

type HelmPlanChange struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
	Change     string `json:"change"`
	Redacted   bool   `json:"redacted"`
}

type HelmPlanSummary struct {
	Creates int `json:"creates"`
	Updates int `json:"updates"`
	Deletes int `json:"deletes"`
}

type HelmPlanPreview struct {
	ID             string           `json:"id"`
	Digest         string           `json:"digest"`
	ExpiresAt      time.Time        `json:"expiresAt"`
	Action         string           `json:"action"`
	Namespace      string           `json:"namespace"`
	ReleaseName    string           `json:"releaseName"`
	Chart          HelmChartSummary `json:"chart"`
	ChartDigest    string           `json:"chartDigest"`
	BaseRevision   int              `json:"baseRevision"`
	TargetRevision int              `json:"targetRevision"`
	Changes        []HelmPlanChange `json:"changes"`
	Risks          []string         `json:"risks"`
	Summary        HelmPlanSummary  `json:"summary"`
	Redacted       bool             `json:"redacted"`
}

type helmPlanRuntime interface {
	Prepare(context.Context, *rest.Config, HelmPlanRequest, []byte, map[string]interface{}) (helmPlanMaterial, HelmChartSummary, error)
	Authorize(context.Context, *rest.Config, string, helmPlanMaterial) error
	Recheck(context.Context, *rest.Config, *model.HelmReleasePlan, helmPlanMaterial) error
	Execute(context.Context, *rest.Config, *model.HelmReleasePlan, helmPlanMaterial, func(context.Context) error) (json.RawMessage, error)
}

type HelmPlanService struct {
	db            *gorm.DB
	resolveConfig func(context.Context, uint, uint) (*rest.Config, error)
	runtime       helmPlanRuntime
}

func NewHelmPlanService(db *gorm.DB, clusters *ClusterService) *HelmPlanService {
	return &HelmPlanService{db: db, resolveConfig: clusters.GetRESTConfigForUser, runtime: helmSDKPlanRuntime{}}
}

func MigrateHelmReleasePlans(db *gorm.DB) error { return db.AutoMigrate(&model.HelmReleasePlan{}) }

func validateHelmPlanRequest(request *HelmPlanRequest) ([]byte, map[string]interface{}, error) {
	identity := HelmReadonlyQuery{Namespace: request.Namespace, Name: request.ReleaseName}
	if identity.Validate() != nil || request.Namespace == "" || request.ReleaseName == "" {
		return nil, nil, ErrHelmPlanRejected
	}
	if request.TimeoutSeconds == 0 {
		request.TimeoutSeconds = 300
	}
	if request.TimeoutSeconds < 30 || request.TimeoutSeconds > 600 || len(request.ValuesYAML) > 256<<10 {
		return nil, nil, ErrHelmPlanRejected
	}
	if request.Action == "rollback" {
		if request.TargetRevision <= 0 || request.ChartArchive != "" || request.ValuesYAML != "" {
			return nil, nil, ErrHelmPlanRejected
		}
		return nil, nil, nil
	}
	if request.Action != "install" && request.Action != "upgrade" || request.TargetRevision != 0 || len(request.ChartArchive) > base64.StdEncoding.EncodedLen(helmPlanMaxChart) {
		return nil, nil, ErrHelmPlanRejected
	}
	archive, err := base64.StdEncoding.DecodeString(request.ChartArchive)
	if err != nil {
		return nil, nil, ErrHelmChartUnsupported
	}
	if _, err := loadControlledHelmChart(archive); err != nil {
		return nil, nil, err
	}
	values := map[string]interface{}{}
	if request.ValuesYAML != "" {
		if err := yaml.UnmarshalStrict([]byte(request.ValuesYAML), &values); err != nil {
			return nil, nil, errors.New("Values 必须是有效且无重复字段的 YAML 对象")
		}
	}
	return archive, values, nil
}

func (s *HelmPlanService) Create(ctx context.Context, actorID, clusterID uint, request HelmPlanRequest) (*HelmPlanPreview, error) {
	key, err := helmPlanKey()
	if err != nil {
		return nil, err
	}
	if actorID == 0 || clusterID == 0 {
		return nil, ErrClusterAccessDenied
	}
	archive, values, err := validateHelmPlanRequest(&request)
	if err != nil {
		return nil, err
	}
	config, err := s.resolveConfig(ctx, clusterID, actorID)
	if err != nil {
		return nil, err
	}
	material, chart, err := s.runtime.Prepare(ctx, config, request, archive, values)
	if err != nil {
		return nil, err
	}
	plan := model.HelmReleasePlan{ID: uuid.NewString(), ActorID: actorID, ClusterID: clusterID, Namespace: request.Namespace, ReleaseName: request.ReleaseName, Action: request.Action, ExpiresAt: time.Now().UTC().Add(15 * time.Minute).Truncate(time.Second)}
	preview := projectHelmPlan(&plan, material, chart)
	encoded, err := json.Marshal(struct {
		ID        string
		ActorID   uint
		ClusterID uint
		Preview   HelmPlanPreview
		Material  helmPlanMaterial
	}{plan.ID, actorID, clusterID, preview, material})
	if err != nil {
		return nil, ErrHelmPlanRejected
	}
	plan.Digest = helmContentDigest(encoded)
	preview.Digest = plan.Digest
	public, _ := json.Marshal(preview)
	plan.PublicJSON = string(public)
	plan.EncryptedMaterial, err = sealHelmPlanMaterial(key, &plan, material)
	if err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Create(&plan).Error; err != nil {
		return nil, errors.New("保存 Helm 加密计划失败")
	}
	return &preview, nil
}

func projectHelmPlan(plan *model.HelmReleasePlan, material helmPlanMaterial, chart HelmChartSummary) HelmPlanPreview {
	preview := HelmPlanPreview{ID: plan.ID, ExpiresAt: plan.ExpiresAt, Action: plan.Action, Namespace: plan.Namespace, ReleaseName: plan.ReleaseName, Chart: chart, ChartDigest: material.ChartDigest, BaseRevision: material.Baseline.Revision, TargetRevision: material.TargetRevision, Changes: []HelmPlanChange{}, Redacted: true,
		Risks: []string{"仅显示资源级差异；Values、Secret 和 Manifest 正文保持隐藏", "取消只停止后续步骤，不自动回滚已经生效的变更", "失败或执行结果不明时保留任务锁，需要核实目标状态"}}
	if plan.Action == "upgrade" {
		preview.Risks = append(preview.Risks, "升级使用本次提供的完整 Values；未填写时使用新 Chart 默认值")
	}
	if plan.Action == "rollback" {
		preview.Risks = append(preview.Risks, "回滚恢复 Helm 配置，不恢复持久化业务数据")
	}
	for _, object := range material.Objects {
		apiVersion := object.Version
		if object.APIGroup != "" {
			apiVersion = object.APIGroup + "/" + object.Version
		}
		preview.Changes = append(preview.Changes, HelmPlanChange{APIVersion: apiVersion, Kind: object.Kind, Namespace: object.Namespace, Name: object.Name, Change: object.Change, Redacted: true})
		switch object.Change {
		case "create":
			preview.Summary.Creates++
		case "update":
			preview.Summary.Updates++
		case "delete":
			preview.Summary.Deletes++
		}
	}
	return preview
}

func (s *HelmPlanService) load(ctx context.Context, actorID, clusterID uint, id string) (*model.HelmReleasePlan, helmPlanMaterial, error) {
	var plan model.HelmReleasePlan
	if _, err := uuid.Parse(id); err != nil {
		return nil, helmPlanMaterial{}, ErrHelmPlanRejected
	}
	if err := s.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND cluster_id = ?", id, actorID, clusterID).First(&plan).Error; err != nil {
		return nil, helmPlanMaterial{}, ErrHelmPlanRejected
	}
	key, err := helmPlanKey()
	if err != nil {
		return nil, helmPlanMaterial{}, err
	}
	material, err := openHelmPlanMaterial(key, &plan)
	if err != nil {
		return nil, helmPlanMaterial{}, err
	}
	return &plan, material, nil
}

func (s *HelmPlanService) Get(ctx context.Context, actorID, clusterID uint, id string) (*HelmPlanPreview, error) {
	plan, material, err := s.load(ctx, actorID, clusterID, id)
	if err != nil {
		return nil, err
	}
	config, err := s.resolveConfig(ctx, clusterID, actorID)
	if err != nil {
		return nil, err
	}
	if err := s.runtime.Authorize(ctx, config, plan.Namespace, material); err != nil {
		return nil, err
	}
	var preview HelmPlanPreview
	if json.Unmarshal([]byte(plan.PublicJSON), &preview) != nil || preview.Digest != plan.Digest {
		return nil, ErrHelmPlanRejected
	}
	return &preview, nil
}

type HelmPlanSubmission struct {
	PlanID         string `json:"planId"`
	PlanDigest     string `json:"planDigest"`
	IdempotencyKey string `json:"idempotencyKey"`
}

func (s *HelmPlanService) Submission(ctx context.Context, actorID, clusterID uint, input HelmPlanSubmission) (ResourceOperationRequest, error) {
	plan, material, err := s.load(ctx, actorID, clusterID, input.PlanID)
	if err != nil {
		return ResourceOperationRequest{}, err
	}
	if plan.Digest != input.PlanDigest {
		return ResourceOperationRequest{}, ErrHelmPlanRejected
	}
	payload, _ := json.Marshal(helmOperationPlanReference{PlanID: plan.ID, PlanDigest: plan.Digest})
	return ResourceOperationRequest{ActorID: actorID, Kind: "helm." + plan.Action, IdempotencyKey: input.IdempotencyKey, Payload: payload,
		Target: model.ResourceRef{ClusterID: clusterID, APIGroup: "helm.sh", Version: "v3", Resource: "releases", Kind: "HelmRelease", Namespace: plan.Namespace, Name: plan.ReleaseName, UID: material.Baseline.UID, ResourceVersion: material.Baseline.ResourceVersion}}, nil
}
