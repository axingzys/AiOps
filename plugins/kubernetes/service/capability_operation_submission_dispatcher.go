// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"gorm.io/gorm"
)

type capabilityOperationSubmitter interface {
	Submit(context.Context, CapabilityOperationSubmissionRequest) (CapabilityOperationSubmissionResult, error)
}

// CapabilityOperationSubmissionDispatcher is the only submission surface that
// should be injected into an enabled HTTP route. Exceptional actions have
// different transactional invariants from ordinary Helm lifecycle actions and
// must never fall through to the generic service.
type CapabilityOperationSubmissionDispatcher struct {
	ordinary  capabilityOperationSubmitter
	migration capabilityOperationSubmitter
	recovery  capabilityOperationSubmitter
}

func NewCapabilityOperationSubmissionDispatcher(
	db *gorm.DB,
	preflights *CapabilityPreflightService,
	gate CapabilityOperationSubmissionGate,
) (*CapabilityOperationSubmissionDispatcher, error) {
	ordinary, err := NewCapabilityOperationSubmissionService(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	migration, err := NewCapabilityOwnershipMigrationSubmissionService(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	recovery, err := NewCapabilityRecoverySubmissionService(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	return newCapabilityOperationSubmissionDispatcher(ordinary, migration, recovery)
}

func newCapabilityOperationSubmissionDispatcher(
	ordinary capabilityOperationSubmitter,
	migration capabilityOperationSubmitter,
	recovery capabilityOperationSubmitter,
) (*CapabilityOperationSubmissionDispatcher, error) {
	if ordinary == nil || migration == nil || recovery == nil {
		return nil, errors.New("capability operation submission dispatcher dependencies are incomplete")
	}
	return &CapabilityOperationSubmissionDispatcher{ordinary: ordinary, migration: migration, recovery: recovery}, nil
}

func (dispatcher *CapabilityOperationSubmissionDispatcher) Submit(
	ctx context.Context,
	request CapabilityOperationSubmissionRequest,
) (CapabilityOperationSubmissionResult, error) {
	if dispatcher == nil || dispatcher.ordinary == nil || dispatcher.migration == nil || dispatcher.recovery == nil {
		return CapabilityOperationSubmissionResult{}, errors.New("capability operation submission dispatcher is unavailable")
	}
	switch request.Body.Action {
	case capability.ActionInstallationInstall,
		capability.ActionInstallationUpgrade,
		capability.ActionInstallationRollback,
		capability.ActionInstallationReconcile,
		capability.ActionInstallationUninstall:
		return dispatcher.ordinary.Submit(ctx, request)
	case capability.ActionInstallationMigrate:
		return dispatcher.migration.Submit(ctx, request)
	case capability.ActionInstallationResolveRecovery:
		return dispatcher.recovery.Submit(ctx, request)
	default:
		return CapabilityOperationSubmissionResult{}, ErrCapabilityOperationSubmissionInvalid
	}
}
