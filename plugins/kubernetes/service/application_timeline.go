package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func applicationParallel(ctx context.Context, count int, fn func(int)) {
	var wg sync.WaitGroup
	jobs := make(chan int)
	workers := 4
	if count < workers {
		workers = count
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range jobs {
				fn(n)
			}
		}()
	}
	defer func() { close(jobs); wg.Wait() }()
	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case jobs <- i:
		}
	}
}
func ValidateEvidenceWindow(window model.EvidenceWindow) error {
	if window.From.IsZero() || window.To.IsZero() || !window.To.After(window.From) || window.To.Sub(window.From) > 24*time.Hour {
		return ErrApplicationInvalid
	}
	return nil
}
func ParseEvidenceWindow(from, to string, now time.Time) (model.EvidenceWindow, error) {
	if from == "" && to == "" {
		return model.EvidenceWindow{From: now.UTC().Add(-time.Hour), To: now.UTC()}, nil
	}
	start, err := time.Parse(time.RFC3339Nano, from)
	if err != nil {
		return model.EvidenceWindow{}, ErrApplicationInvalid
	}
	end, err := time.Parse(time.RFC3339Nano, to)
	if err != nil {
		return model.EvidenceWindow{}, ErrApplicationInvalid
	}
	window := model.EvidenceWindow{From: start.UTC(), To: end.UTC()}
	return window, ValidateEvidenceWindow(window)
}

func applicationSource(source, status string) model.EvidenceSourceResult {
	return model.EvidenceSourceResult{Source: source, Status: status, Items: []model.EvidenceItem{}, CollectedAt: time.Now().UTC()}
}
func applicationUnavailableBinding(view model.ApplicationBindingView) []model.EvidenceSourceResult {
	status, warning := "unavailable", "source_unavailable"
	if view.Status == "forbidden" {
		status = "forbidden"
	}
	if view.Status == "stale" || view.Status == "missing" {
		warning = "target_" + view.Status
	}
	source := applicationSource("binding", status)
	source.BindingID = view.BindingID
	source.WarningCode = warning
	return []model.EvidenceSourceResult{source}
}

// Links are navigation context, never evidence that a downstream query ran.
// The path cannot contain a scheme, query, fragment or another authority.
func applicationEvidenceLink(link *model.EvidenceLink, appID, contextID string, window model.EvidenceWindow) *model.EvidenceLink {
	if link == nil {
		return nil
	}
	parsed, err := url.Parse(link.Path)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(link.Path, "\\%\r\n") {
		return nil
	}
	allowed := false
	for _, base := range []string{"/asset/hosts", "/asset/host-inspections", "/asset/databases", "/kubernetes/logging", "/kubernetes/tracing", "/kubernetes/application-diagnosis", "/kubernetes/explorer", "/kubernetes/resources", "/kubernetes/custom-resources"} {
		if link.Path == base {
			allowed = true
		}
	}
	if strings.HasPrefix(link.Path, "/asset/hosts/") {
		_, err := strconv.ParseUint(strings.TrimPrefix(link.Path, "/asset/hosts/"), 10, 64)
		allowed = err == nil
	}
	if !allowed {
		return nil
	}
	copy := &model.EvidenceLink{Path: link.Path, Query: map[string]string{}}
	// Only known context keys can affect destination views. Neither query URLs
	// nor external redirect parameters are accepted from a provider.
	for _, key := range []string{"clusterId", "clusterIds", "namespace", "kind", "kinds", "name", "q", "uid", "resource", "apiGroup", "version", "resourceVersion", "view", "hostId", "instanceId", "assetId", "operationId", "workload", "pod", "container", "scope", "workloadKind", "workloadName", "mode", "serviceName", "serviceNamespace", "apmView", "tab", "assetIdentity", "recordId"} {
		if value := link.Query[key]; value != "" && len(value) <= 512 && !strings.ContainsAny(value, "\x00\r\n") {
			if key == "tab" || key == "assetIdentity" || key == "recordId" {
				valid := true
				for _, ch := range value {
					if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.' || ch == ':') {
						valid = false
						break
					}
				}
				if !valid {
					continue
				}
			}
			copy.Query[key] = value
		}
	}
	copy.Query["contextId"] = contextID
	copy.Query["evidenceApplicationId"] = appID
	copy.Query["evidenceFrom"] = window.From.Format(time.RFC3339Nano)
	copy.Query["evidenceTo"] = window.To.Format(time.RFC3339Nano)
	copy.Query["from"], copy.Query["to"] = copy.Query["evidenceFrom"], copy.Query["evidenceTo"]
	if link.Path == "/kubernetes/logging" {
		copy.Query["start"], copy.Query["end"], copy.Query["range"] = copy.Query["evidenceFrom"], copy.Query["evidenceTo"], "custom"
	}
	if link.Path == "/kubernetes/tracing" {
		copy.Query["start"], copy.Query["end"] = copy.Query["evidenceFrom"], copy.Query["evidenceTo"]
	}
	return copy
}
func sanitizeApplicationSource(source model.EvidenceSourceResult, bindingID, appID, contextID string, window model.EvidenceWindow) model.EvidenceSourceResult {
	source.BindingID = bindingID
	if source.CollectedAt.IsZero() {
		source.CollectedAt = time.Now().UTC()
	}
	if len(source.Source) > 64 || source.Source == "" {
		source.Source = "unknown"
		source.Status = "unavailable"
	}
	switch source.Status {
	case "available", "empty", "forbidden", "unavailable", "linked":
	default:
		source.Status = "unavailable"
	}
	if source.Status != "available" {
		source.Items = []model.EvidenceItem{}
	}
	if source.Status != "linked" {
		source.Link = nil
	} else {
		source.Link = applicationEvidenceLink(source.Link, appID, contextID, window)
		if source.Link == nil {
			source.Status = "unavailable"
			source.WarningCode = "invalid_source_link"
		}
	}
	if source.Items == nil {
		source.Items = []model.EvidenceItem{}
	}
	if len(source.Items) > 100 {
		source.Items = source.Items[:100]
		source.Truncated = true
	}
	for i := range source.Items {
		item := &source.Items[i]
		item.BindingID = bindingID
		item.Source = source.Source
		item.Link = applicationEvidenceLink(item.Link, appID, contextID, window)
		if item.CollectedAt.IsZero() {
			item.CollectedAt = source.CollectedAt
		}
	}
	if source.Status == "available" && len(source.Items) == 0 {
		source.Status = "empty"
	}
	return source
}

func (s *ApplicationService) Timeline(ctx context.Context, actor uint, id string, window model.EvidenceWindow) (*model.ApplicationTimeline, error) {
	if err := ValidateEvidenceWindow(window); err != nil {
		return nil, err
	}
	bindings, err := s.bindings(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	timeline := &model.ApplicationTimeline{ContextID: uuid.NewString(), Window: window, Bindings: make([]model.ApplicationBindingView, len(bindings)), Sources: []model.EvidenceSourceResult{}, Items: []model.EvidenceItem{}, NotesAreUserStatements: true, CollectedAt: time.Now().UTC()}
	collected := make([][]model.EvidenceSourceResult, len(bindings))
	for i, binding := range bindings {
		timeline.Bindings[i] = model.ApplicationBindingView{BindingID: binding.ID, Kind: binding.Kind, Status: "unavailable"}
		collected[i] = applicationUnavailableBinding(timeline.Bindings[i])
	}
	collectCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	applicationParallel(collectCtx, len(bindings), func(i int) {
		bindingCtx, done := context.WithTimeout(collectCtx, 12*time.Second)
		defer done()
		binding := bindings[i]
		view := s.resolveBinding(bindingCtx, actor, binding)
		timeline.Bindings[i] = view
		if view.Status != "ready" {
			collected[i] = applicationUnavailableBinding(view)
			return
		}
		sources := []model.EvidenceSourceResult{}
		if binding.Kind == "kubernetes" {
			items, err := s.kubernetes.Evidence(bindingCtx, actor, *view.ResourceRef, window)
			if err != nil {
				sources = append(sources, applicationSource("kubernetes", "unavailable"))
			} else {
				sources = append(sources, items...)
			}
			sources = append(sources, s.operationEvidence(bindingCtx, actor, *view.ResourceRef, window), s.customResourceEvidence(bindingCtx, actor, *view.ResourceRef, window))
			sources = append(sources, applicationKubernetesLinks(*view.ResourceRef)...)
		} else {
			items, err := s.external.Evidence(bindingCtx, actor, *view.ExternalRef, window)
			if err != nil {
				sources = append(sources, applicationSource("external", "unavailable"))
			} else {
				sources = append(sources, items...)
			}
		}
		// Resolution after collection prevents persisted bindings from retaining
		// identities or collected details after revocation or recreation.
		view = s.resolveBinding(bindingCtx, actor, binding)
		timeline.Bindings[i] = view
		if view.Status != "ready" {
			collected[i] = applicationUnavailableBinding(view)
			return
		}
		if len(sources) == 0 {
			sources = append(sources, applicationSource("evidence", "unavailable"))
		}
		if len(sources) > 12 {
			sources = sources[:12]
			sources[len(sources)-1].Truncated = true
		}
		for _, source := range sources {
			collected[i] = append(collected[i], sanitizeApplicationSource(source, binding.ID, id, timeline.ContextID, window))
		}
	})
	for _, sources := range collected {
		for _, source := range sources {
			timeline.Sources = append(timeline.Sources, source)
			timeline.Items = append(timeline.Items, source.Items...)
			if source.Truncated || source.Status == "forbidden" || source.Status == "unavailable" || source.WarningCode == "partial_authorization" {
				timeline.Partial = true
			}
		}
	}
	sort.SliceStable(timeline.Items, func(i, j int) bool {
		left, right := timeline.Items[i].EventTime, timeline.Items[j].EventTime
		if left == nil && right != nil {
			return false
		}
		if left != nil && right == nil {
			return true
		}
		if left != nil && right != nil {
			return left.After(*right)
		}
		return timeline.Items[i].CollectedAt.After(timeline.Items[j].CollectedAt)
	})
	timeline.Notes, timeline.NotesTruncated, err = s.Notes(ctx, actor, id, &window)
	if err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, actor, id); err != nil {
		return nil, err
	}
	return timeline, nil
}

func applicationKubernetesLinks(ref model.ResourceRef) []model.EvidenceSourceResult {
	query := map[string]string{"clusterId": strconv.FormatUint(uint64(ref.ClusterID), 10), "namespace": ref.Namespace, "kind": ref.Kind, "name": ref.Name, "uid": ref.UID, "resource": ref.Resource, "apiGroup": ref.APIGroup, "version": ref.Version}
	logs := applicationSource("kubernetes.logs", "unavailable")
	logs.WarningCode = "unsupported_resource_kind"
	if ref.Namespace != "" && ((ref.APIGroup == "" && ref.Kind == "Pod") || (ref.APIGroup == "apps" && (ref.Kind == "Deployment" || ref.Kind == "StatefulSet" || ref.Kind == "DaemonSet")) || (ref.APIGroup == "batch" && (ref.Kind == "Job" || ref.Kind == "CronJob"))) {
		logs.Status, logs.WarningCode = "linked", "linked_not_collected"
		if ref.Kind == "Pod" {
			query["scope"], query["pod"] = "pod", ref.Name
		} else {
			query["scope"], query["workloadKind"], query["workloadName"] = "workload", ref.Kind, ref.Name
		}
		logs.Link = &model.EvidenceLink{Path: "/kubernetes/logging", Query: query}
	}
	detailsQuery := map[string]string{}
	for k, v := range query {
		detailsQuery[k] = v
	}
	detailsQuery["view"], detailsQuery["clusterIds"], detailsQuery["kinds"], detailsQuery["q"] = "search", query["clusterId"], ref.Kind, ref.Name
	details := applicationSource("kubernetes.resource-details", "unavailable")
	details.WarningCode = "unsupported_resource_kind"
	if logs.Status == "linked" || (ref.APIGroup == "" && ref.Kind == "Service") || (ref.APIGroup == "networking.k8s.io" && ref.Kind == "Ingress") {
		details.Status, details.WarningCode = "linked", "linked_not_collected"
		details.Link = &model.EvidenceLink{Path: "/kubernetes/explorer", Query: detailsQuery}
	}
	metrics := applicationSource("kubernetes.metrics", "unavailable")
	metrics.WarningCode = "source_not_configured"
	tracing := applicationSource("kubernetes.tracing", "unavailable")
	tracing.WarningCode = "unsupported_resource_kind"
	if ref.Namespace != "" && ((ref.APIGroup == "" && (ref.Kind == "Pod" || ref.Kind == "Service")) || (ref.APIGroup == "apps" && (ref.Kind == "Deployment" || ref.Kind == "StatefulSet" || ref.Kind == "DaemonSet"))) {
		tracing.Status, tracing.WarningCode = "linked", "linked_not_collected"
		tracing.Link = &model.EvidenceLink{
			Path: "/kubernetes/tracing",
			Query: map[string]string{
				"clusterId":        query["clusterId"],
				"namespace":        ref.Namespace,
				"mode":             "services",
				"serviceName":      ref.Name,
				"serviceNamespace": ref.Namespace,
			},
		}
	}
	result := []model.EvidenceSourceResult{logs, details, metrics, tracing}
	if ref.Namespace != "" && ref.APIGroup == "" && ref.Kind == "Pod" {
		diagnosis := applicationSource("kubernetes.diagnosis", "linked")
		diagnosis.WarningCode = "linked_not_collected"
		diagnosis.Link = &model.EvidenceLink{
			Path: "/kubernetes/application-diagnosis",
			Query: map[string]string{
				"clusterId": query["clusterId"],
				"namespace": ref.Namespace,
				"pod":       ref.Name,
			},
		}
		result = append(result, diagnosis)
	}
	return result
}

func (s *ApplicationService) operationEvidence(ctx context.Context, actor uint, ref model.ResourceRef, window model.EvidenceWindow) model.EvidenceSourceResult {
	source := applicationSource("resource-operations", "unavailable")
	if s.operations == nil {
		source.WarningCode = "source_not_configured"
		return source
	}
	if view := s.resolveBinding(ctx, actor, model.ApplicationBinding{Kind: "kubernetes", ResourceRef: &ref}); view.Status != "ready" {
		if view.Status == "forbidden" {
			source.Status = "forbidden"
		}
		return source
	}
	type row struct {
		OperationID string
		Sequence    uint64
		Type        string
		CreatedAt   time.Time
	}
	rows := []row{}
	err := s.db.WithContext(ctx).Table("k8s_resource_operation_events AS events").Select("events.operation_id, events.sequence, events.type, events.created_at").Joins("JOIN k8s_resource_operations AS operations ON operations.id = events.operation_id").Where("operations.actor_id = ? AND operations.target_key = ? AND JSON_UNQUOTE(JSON_EXTRACT(operations.target, '$.uid')) = ? AND events.created_at >= ? AND events.created_at < ?", actor, operationTargetKey(ref), ref.UID, window.From, window.To).Order("events.created_at DESC, events.sequence DESC").Limit(101).Scan(&rows).Error
	if err != nil {
		return source
	}
	if len(rows) > 100 {
		rows = rows[:100]
		source.Truncated = true
	}
	authorized := map[string]*model.ResourceOperation{}
	denied := false
	for _, row := range rows {
		op, seen := authorized[row.OperationID]
		if !seen {
			var err error
			op, err = s.operations.Get(ctx, actor, row.OperationID)
			if err != nil && !errors.Is(err, ErrClusterAccessDenied) && !apierrors.IsForbidden(err) && !apierrors.IsUnauthorized(err) {
				source.Items = []model.EvidenceItem{}
				source.WarningCode = "source_unavailable"
				return source
			}
			if err != nil || op == nil || op.Target.Key() != ref.Key() {
				op = nil
				denied = true
			}
			authorized[row.OperationID] = op
		}
		if op == nil {
			continue
		}
		timestamp := row.CreatedAt
		status := "recorded"
		switch row.Type {
		case "queued", "started", "finished", "cancel-requested", "interrupted", "resolved":
			status = row.Type
		}
		source.Items = append(source.Items, model.EvidenceItem{ID: fmt.Sprintf("operation:%s:%d", row.OperationID, row.Sequence), Kind: "operation-event", Title: "容器操作事件记录", Status: status, Severity: "info", EventTime: &timestamp, CollectedAt: source.CollectedAt, TimeBasis: "persisted_event_time"})
	}
	source.Status = "available"
	if len(source.Items) == 0 {
		source.Status = "empty"
		if denied {
			source.Status = "forbidden"
		}
	} else if denied {
		source.WarningCode = "partial_authorization"
	}
	return source
}
func (s *ApplicationService) customResourceEvidence(ctx context.Context, actor uint, ref model.ResourceRef, window model.EvidenceWindow) model.EvidenceSourceResult {
	source := applicationSource("custom-resource-audit", "unavailable")
	if view := s.resolveBinding(ctx, actor, model.ApplicationBinding{Kind: "kubernetes", ResourceRef: &ref}); view.Status != "ready" {
		if view.Status == "forbidden" {
			source.Status = "forbidden"
		}
		return source
	}
	rows := []model.CustomResourceAudit{}
	err := s.db.WithContext(ctx).Select("id", "status", "created_at").Where("actor_id = ? AND target_hash = ? AND created_at >= ? AND created_at < ?", actor, operationDigest(ref.Key()), window.From, window.To).Order("created_at DESC, id DESC").Limit(101).Find(&rows).Error
	if err != nil {
		return source
	}
	if len(rows) > 100 {
		rows = rows[:100]
		source.Truncated = true
	}
	for _, row := range rows {
		timestamp := row.CreatedAt
		source.Items = append(source.Items, model.EvidenceItem{ID: "custom-resource:" + row.ID, Kind: "custom-resource-change", Title: "自定义资源变更审计", Status: row.Status, Severity: "info", ReceivedAt: &timestamp, CollectedAt: source.CollectedAt, TimeBasis: "audit_created_at"})
	}
	source.WarningCode = "current_status_of_records_created_in_window"
	source.Status = "available"
	if len(source.Items) == 0 {
		source.Status = "empty"
	}
	return source
}
