package service

import (
	"context"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"strings"
)

// Minimal administrator context never returns the submitting actor, plan body,
// task result or events. Current target read rights are checked independently.
type StorageOperationVerification struct {
	SourceDependencyHeld bool               `json:"sourceDependencyHeld"`
	SourceSnapshot       *model.ResourceRef `json:"sourceSnapshot,omitempty"`
	ID                   string             `json:"id"`
	Kind                 string             `json:"kind"`
	Target               model.ResourceRef  `json:"target"`
	Status               string             `json:"status"`
	LiveRef              *model.ResourceRef `json:"liveRef,omitempty"`
	ResourceAbsent       bool               `json:"resourceAbsent"`
	Resolved             bool               `json:"resolved"`
}

func (s *StoragePlanService) VerificationContext(ctx context.Context, actor, cluster uint, id string) (*StorageOperationVerification, error) {
	if err := s.requireAdministrator(ctx, actor, cluster); err != nil {
		return nil, err
	}
	var op model.ResourceOperation
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&op).Error; err != nil {
		return nil, err
	}
	if !strings.HasPrefix(op.Kind, "storage.") || op.Target.ClusterID != cluster {
		return nil, ErrClusterAccessDenied
	}
	cfg, err := s.config(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	if err = storageSSAR(ctx, k, op.Target, "get"); err != nil {
		return nil, err
	}
	out := &StorageOperationVerification{ID: op.ID, Kind: op.Kind, Target: op.Target, Status: op.Status, Resolved: op.ResolvedAt != nil}
	if op.Kind == "storage.snapshot.restore" {
		var use model.StorageSnapshotUse
		if e := s.db.WithContext(ctx).Where("operation_id = ? AND released_at IS NULL", op.ID).First(&use).Error; e == nil {
			if e = storageSSAR(ctx, k, use.Source, "get"); e != nil {
				return nil, e
			}
			out.SourceDependencyHeld = true
			out.SourceSnapshot = &use.Source
		}
	}
	var obj metav1.Object
	switch op.Target.Kind {
	case "PersistentVolumeClaim":
		obj, err = k.CoreV1().PersistentVolumeClaims(op.Target.Namespace).Get(ctx, op.Target.Name, metav1.GetOptions{})
	case "PersistentVolume":
		obj, err = k.CoreV1().PersistentVolumes().Get(ctx, op.Target.Name, metav1.GetOptions{})
	case "StorageClass":
		obj, err = k.StorageV1().StorageClasses().Get(ctx, op.Target.Name, metav1.GetOptions{})
	default:
		return s.snapshotVerificationContext(ctx, cfg, out)
	}
	if apierrors.IsNotFound(err) {
		out.ResourceAbsent = true
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	r := StorageResourceRef(cluster, op.Target.Kind, obj)
	out.LiveRef = &r
	return out, nil
}
