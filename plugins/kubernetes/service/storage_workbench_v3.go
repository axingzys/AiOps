package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var ErrStorageSnapshotExpired = errors.New("存储列表快照已过期、权限已变化或查询范围已改变，请刷新")
var storageCollectionSlots = make(chan struct{}, 8)

type StorageV3Volume struct {
	StorageWorkbenchV2Volume
	RequestedBytes *string         `json:"requestedBytes,omitempty"`
	CapacityBytes  *string         `json:"capacityBytes,omitempty"`
	Usage          *StorageV3Usage `json:"usage,omitempty"`
}
type StorageV3Usage struct {
	StorageWorkbenchV2Usage
	Backend        *StorageV3Usage `json:"backend,omitempty"`
	UsedBytes      *string         `json:"usedBytes,omitempty"`
	CapacityBytes  *string         `json:"capacityBytes,omitempty"`
	AvailableBytes *string         `json:"availableBytes,omitempty"`
}
type StorageV3VolumeQuery struct {
	StorageWorkbenchV2VolumeQuery
	VolumeType string
	SnapshotID string
}
type StorageV3VolumePage struct {
	SnapshotID    string                       `json:"snapshotId"`
	SnapshotAt    string                       `json:"snapshotAt"`
	ExpiresAt     string                       `json:"expiresAt"`
	VolumeType    string                       `json:"volumeType"`
	Summary       StorageWorkbenchV2Summary    `json:"summary"`
	DataStatus    StorageWorkbenchV2DataStatus `json:"dataStatus"`
	Sources       []StorageSourceCoverage      `json:"sources"`
	Facets        StorageWorkbenchV2Facets     `json:"facets"`
	Items         []StorageV3Volume            `json:"items"`
	Page          int                          `json:"page"`
	PageSize      int                          `json:"pageSize"`
	Total         int                          `json:"total"`
	TotalComplete bool                         `json:"totalComplete"`
}
type storageListSnapshot struct {
	id        string
	actor     uint
	cluster   uint
	signature string
	created   time.Time
	items     []StorageWorkbenchV2Volume
	sources   []StorageSourceCoverage
	status    StorageWorkbenchV2DataStatus
	complete  bool
	bytes     int
}
type StorageV3Service struct {
	mu        sync.Mutex
	snapshots map[string]*storageListSnapshot
}

func NewStorageV3Service() *StorageV3Service {
	return &StorageV3Service{snapshots: map[string]*storageListSnapshot{}}
}
func storageDecimal(v *int64) *string {
	if v == nil {
		return nil
	}
	s := strconv.FormatInt(*v, 10)
	return &s
}
func storageV3Volume(v StorageWorkbenchV2Volume) StorageV3Volume {
	r := StorageV3Volume{StorageWorkbenchV2Volume: v, RequestedBytes: storageDecimal(v.RequestedBytes), CapacityBytes: storageDecimal(v.CapacityBytes)}
	if v.Usage != nil {
		r.Usage = storageV3Usage(v.Usage)
	}
	for i := range r.Findings {
		r.Findings[i].Message = storageEvidenceText(r.Findings[i].Message)
		r.Findings[i].Suggestion = storageEvidenceText(r.Findings[i].Suggestion)
	}
	return r
}

func storageV3Usage(u *StorageWorkbenchV2Usage) *StorageV3Usage {
	if u == nil {
		return nil
	}
	return &StorageV3Usage{StorageWorkbenchV2Usage: *u, UsedBytes: storageDecimal(u.UsedBytes), CapacityBytes: storageDecimal(u.CapacityBytes), AvailableBytes: storageDecimal(u.AvailableBytes), Backend: storageV3Usage(u.Backend)}
}
func storageSnapshotSignature(q StorageV3VolumeQuery) string {
	b, _ := json.Marshal([]interface{}{q.ClusterID, q.VolumeType, q.Namespace, q.Q, q.StorageClass})
	return string(b)
}
func (s *StorageV3Service) ListVolumes(ctx context.Context, k kubernetes.Interface, actor uint, q StorageV3VolumeQuery, loader StorageWorkbenchV2UsageLoader) (*StorageV3VolumePage, error) {
	if q.VolumeType == "" {
		q.VolumeType = "pvc"
	}
	if q.VolumeType != "pvc" && q.VolumeType != "pv" && q.VolumeType != "unpaired-pv" {
		return nil, fmt.Errorf("不支持的存储卷范围")
	}
	q.StorageWorkbenchV2VolumeQuery = normalizeStorageWorkbenchV2VolumeQuery(q.StorageWorkbenchV2VolumeQuery)
	var snap *storageListSnapshot
	if q.SnapshotID != "" {
		s.mu.Lock()
		snap = s.snapshots[q.SnapshotID]
		s.mu.Unlock()
		if snap == nil || snap.actor != actor || snap.cluster != q.ClusterID || snap.signature != storageSnapshotSignature(q) || time.Since(snap.created) > 2*time.Minute {
			return nil, ErrStorageSnapshotExpired
		}
		// Cached evidence never substitutes for the caller's current Kubernetes rights.
		if err := storageSnapshotAuthorize(ctx, k, q, snap.sources); err != nil {
			return nil, err
		}
	} else {
		select {
		case storageCollectionSlots <- struct{}{}:
			defer func() { <-storageCollectionSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		var err error
		snap, err = s.collect(ctx, k, actor, q, loader)
		if err != nil {
			return nil, err
		}
		if err = s.store(snap); err != nil {
			return nil, err
		}
	}
	base := filterStorageWorkbenchV2Volumes(snap.items, StorageWorkbenchV2VolumeQuery{Q: q.Q, Namespace: q.Namespace, StorageClass: q.StorageClass})
	filtered := filterStorageWorkbenchV2Volumes(base, q.StorageWorkbenchV2VolumeQuery)
	sortStorageWorkbenchV2Volumes(filtered)
	total := len(filtered)
	q.Page = clampStorageWorkbenchV2Page(q.Page, q.PageSize, total)
	items := []StorageV3Volume{}
	for _, v := range paginateStorageWorkbenchV2Volumes(filtered, q.Page, q.PageSize) {
		items = append(items, storageV3Volume(v))
	}
	return &StorageV3VolumePage{SnapshotID: snap.id, SnapshotAt: snap.created.UTC().Format(time.RFC3339), ExpiresAt: snap.created.Add(2 * time.Minute).UTC().Format(time.RFC3339), VolumeType: q.VolumeType, Summary: summarizeStorageWorkbenchV2Volumes(base), DataStatus: snap.status, Sources: snap.sources, Facets: buildStorageWorkbenchV2Facets(base), Items: items, Page: q.Page, PageSize: q.PageSize, Total: total, TotalComplete: snap.complete}, nil
}
func (s *StorageV3Service) store(snap *storageListSnapshot) error {
	b, _ := json.Marshal(snap.items)
	snap.bytes = len(b)
	if snap.bytes > 32<<20 {
		return fmt.Errorf("存储投影超过 32 MiB，请缩小查询范围")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	total, countActor := 0, 0
	for id, v := range s.snapshots {
		if now.Sub(v.created) > 2*time.Minute {
			delete(s.snapshots, id)
			continue
		}
		total += v.bytes
		if v.actor == snap.actor {
			countActor++
		}
	}
	for countActor >= 3 || total+snap.bytes > 64<<20 || len(s.snapshots) >= 96 {
		var oldest *storageListSnapshot
		for _, v := range s.snapshots {
			if countActor >= 3 && v.actor != snap.actor {
				continue
			}
			if oldest == nil || v.created.Before(oldest.created) {
				oldest = v
			}
		}
		if oldest == nil {
			break
		}
		delete(s.snapshots, oldest.id)
		total -= oldest.bytes
		if oldest.actor == snap.actor {
			countActor--
		}
	}
	s.snapshots[snap.id] = snap
	return nil
}
func storageSnapshotAuthorize(ctx context.Context, k kubernetes.Interface, q StorageV3VolumeQuery, sources []StorageSourceCoverage) error {
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	for _, source := range sources {
		if source.State != "ready" && source.State != "empty" && source.State != "partial" {
			continue
		}
		var err error
		o := metav1.ListOptions{Limit: 1}
		switch source.Source {
		case "pvcs":
			_, err = k.CoreV1().PersistentVolumeClaims(q.Namespace).List(ctx, o)
		case "pvs":
			_, err = k.CoreV1().PersistentVolumes().List(ctx, o)
		case "storageclasses":
			_, err = k.StorageV1().StorageClasses().List(ctx, o)
		case "pods":
			_, err = k.CoreV1().Pods(q.Namespace).List(ctx, o)
		}
		if err != nil {
			if source.Source == "pvcs" && q.VolumeType == "pvc" || source.Source == "pvs" && q.VolumeType != "pvc" {
				return err
			}
			return ErrStorageSnapshotExpired
		}
	}
	return nil
}
func (s *StorageV3Service) collect(ctx context.Context, k kubernetes.Interface, actor uint, q StorageV3VolumeQuery, loader StorageWorkbenchV2UsageLoader) (*storageListSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	resources := storageWorkbenchV2Resources{kubernetesAPI: "ok"}
	sources := make([]StorageSourceCoverage, 4)
	var errs [4]error
	var cuts [4]bool
	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); resources.pvcs, cuts[0], errs[0] = storageReadPVCs(ctx, k, q.Namespace) }()
	go func() { defer wg.Done(); resources.pvs, cuts[1], errs[1] = storageReadPVs(ctx, k) }()
	go func() { defer wg.Done(); resources.storageClasses, cuts[2], errs[2] = storageReadClasses(ctx, k) }()
	go func() { defer wg.Done(); resources.pods, cuts[3], errs[3] = storageReadPods(ctx, k, q.Namespace) }()
	wg.Wait()
	// Drop rows from a source that failed partway through collection. In
	// particular, a later permission denial must not expose earlier pages.
	if errs[0] != nil {
		resources.pvcs = nil
	}
	if errs[1] != nil {
		resources.pvs = nil
	}
	if errs[2] != nil {
		resources.storageClasses = nil
	}
	if errs[3] != nil {
		resources.pods = nil
	}
	if q.VolumeType == "pvc" && errs[0] != nil {
		return nil, errs[0]
	}
	if q.VolumeType != "pvc" && errs[1] != nil {
		return nil, errs[1]
	}
	resources.persistentVolumeClaims = errs[0] == nil && !cuts[0]
	resources.persistentVolumes = errs[1] == nil && !cuts[1]
	resources.storagePolicies = errs[2] == nil && !cuts[2]
	resources.podConsumers = errs[3] == nil && !cuts[3]
	names := []string{"pvcs", "pvs", "storageclasses", "pods"}
	ns := []int{len(resources.pvcs), len(resources.pvs), len(resources.storageClasses), len(resources.pods)}
	complete := true
	for i := range sources {
		sources[i] = StorageSourceCoverage{Source: names[i], State: storageSourceState(errs[i], cuts[i], ns[i]), Truncated: cuts[i], Scanned: ns[i], ObservedAt: time.Now().UTC().Format(time.RFC3339)}
		if errs[i] != nil || cuts[i] {
			resources.kubernetesAPI = "partial"
		}
		if cuts[i] {
			complete = false
		}
	}
	projection := NewStorageWorkbenchV2Service().projectVolumes(resources)
	metrics := StorageWorkbenchV2MetricsStatus{Prometheus: "not_configured", Metrics: "not_configured"}
	if loader != nil {
		usage, status := loader(ctx, storageWorkbenchV2UsageTargets(projection))
		metrics = normalizeStorageWorkbenchV2MetricsStatus(status)
		applyStorageWorkbenchV2Usage(projection, usage, metrics)
	}
	items := []StorageWorkbenchV2Volume{}
	if q.VolumeType == "pvc" {
		for _, v := range projection {
			if v.Kind == "claim" {
				items = append(items, v)
			}
		}
	} else {
		byPV := map[string]StorageWorkbenchV2Volume{}
		paired := map[string]StorageWorkbenchV2Volume{}
		for _, v := range projection {
			if v.Kind == "orphan_pv" {
				byPV[v.PVName] = v
			} else if v.RelationStatus == "bound" {
				paired[v.PVName] = v
			}
		}
		for i := range resources.pvs {
			pv := &resources.pvs[i]
			v, exists := byPV[pv.Name]
			claim, isPaired := paired[pv.Name]
			if q.VolumeType == "unpaired-pv" && (isPaired || pv.Spec.ClaimRef != nil && !resources.persistentVolumeClaims) {
				if pv.Spec.ClaimRef != nil && !resources.persistentVolumeClaims {
					complete = false
				}
				continue
			}
			if !exists {
				v = storageWorkbenchV2OrphanFromLegacy(pv, buildPVListItem(pv, nil))
				v.Findings = nil
			}
			v.Kind = "pv"
			v.ID = "pv:" + string(pv.UID)
			v.Ref = StorageResourceRef(q.ClusterID, "PersistentVolume", pv)
			if isPaired {
				v.Usage = claim.Usage
				v.RequestedBytes = claim.RequestedBytes
				v.RelationStatus = "bound"
				v.Namespace = claim.Namespace
				v.PVCName = claim.PVCName
				v.ConsumerCount = claim.ConsumerCount
				v.ConsumerNames = claim.ConsumerNames
				v.ConsumerStatus = claim.ConsumerStatus
				v.Findings = claim.Findings
			}
			if pv.Spec.ClaimRef != nil && !resources.persistentVolumeClaims {
				v.RelationStatus = "unknown"
				v.Findings = nil
				v.DataGaps = append(v.DataGaps, StorageWorkbenchV2DataGap{Code: "claim_inventory_unknown", Message: "PVC 清单不完整，关联状态无法核实", Suggestion: "补齐 PVC 读取权限或缩小查询范围"})
				complete = false
			}
			if q.Namespace != "" && v.Namespace != q.Namespace {
				continue
			}
			items = append(items, v)
		}
	}
	for i := range items {
		items[i].Ref.ClusterID = q.ClusterID
	}
	annotateStorageWorkbenchV2DataGaps(resources, items)
	items = filterStorageWorkbenchV2Volumes(items, StorageWorkbenchV2VolumeQuery{Q: q.Q, Namespace: q.Namespace, StorageClass: q.StorageClass})
	sortStorageWorkbenchV2Volumes(items)
	id := make([]byte, 24)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	return &storageListSnapshot{id: hex.EncodeToString(id), actor: actor, cluster: q.ClusterID, signature: storageSnapshotSignature(q), created: time.Now(), items: items, sources: sources, status: storageWorkbenchV2DataStatus(resources, metrics), complete: complete}, nil
}

func (s *StorageV3Service) ListClasses(ctx context.Context, k kubernetes.Interface, q StorageWorkbenchV2PolicyQuery, loader StorageWorkbenchV2UsageLoader) (*StorageWorkbenchV2PolicyPage, error) {
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	select {
	case storageCollectionSlots <- struct{}{}:
		defer func() { <-storageCollectionSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Coverage and findings need the same Pod observations and PVC metrics as
	// the volume page. Skipping those reads turns unobserved data into false
	// missing-usage counts and permission denials.
	page, err := NewStorageWorkbenchV2Service().ListPolicies(ctx, k, q, loader)
	if err != nil {
		return nil, err
	}
	sort.Slice(page.Items, func(i, j int) bool { return page.Items[i].Name < page.Items[j].Name })
	return page, nil
}
