package service

import (
	"context"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

// Resolvers must re-check the active principal, current object permissions and
// stable identity on every call. Errors and non-ready results never carry names,
// object bodies, request payloads or externally supplied links into the UI.
type ExternalAssetResolver interface {
	Resolve(context.Context, uint, model.ExternalAssetRef) (model.ExternalAssetResolution, error)
	Evidence(context.Context, uint, model.ExternalAssetRef, model.EvidenceWindow) ([]model.EvidenceSourceResult, error)
}

type ApplicationKubernetesResolver interface {
	Resolve(context.Context, uint, model.ResourceRef) (model.ApplicationResourceResolution, error)
	Evidence(context.Context, uint, model.ResourceRef, model.EvidenceWindow) ([]model.EvidenceSourceResult, error)
}
