// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
)

func TestRecoverySubmissionSpecsAreMutuallyExclusive(t *testing.T) {
	detach := `{"strategy":"detach","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID +
		`","confirmedReleaseName":"opshub-logging","reason":"verified external ownership handoff","ticket":"OPS-42"}`
	spec, err := decodeCapabilityRecoverySubmissionSpec(detach, "opshub-logging")
	if err != nil || spec.Strategy != lifecycle.InstallationRecoveryDetach {
		t.Fatalf("detach spec = %#v, error = %v", spec, err)
	}
	accept := `{"strategy":"acceptObserved","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID + `"}`
	if spec, err = decodeCapabilityRecoverySubmissionSpec(accept, "opshub-logging"); err != nil || spec.Strategy != lifecycle.InstallationRecoveryAcceptObserved {
		t.Fatalf("accept spec = %#v, error = %v", spec, err)
	}
	reconcile := `{"strategy":"reconcileToRevision","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID +
		`","targetRevisionId":"` + exceptionalTestVersionUID + `","failurePolicy":{"timeoutSeconds":300}}`
	if spec, err = decodeCapabilityRecoverySubmissionSpec(reconcile, "opshub-logging"); err != nil || spec.Strategy != lifecycle.InstallationRecoveryReconcileToRevision {
		t.Fatalf("reconcile spec = %#v, error = %v", spec, err)
	}
}

func TestRecoverySubmissionSpecsFailClosed(t *testing.T) {
	tests := map[string]string{
		"detach without confirmation": `{"strategy":"detach","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID + `","reason":"long enough recovery reason"}`,
		"detach without reason":       `{"strategy":"detach","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID + `","confirmedReleaseName":"opshub-logging"}`,
		"accept with target":          `{"strategy":"acceptObserved","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID + `","targetRevisionId":"` + exceptionalTestVersionUID + `"}`,
		"reconcile without target":    `{"strategy":"reconcileToRevision","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID + `"}`,
		"unknown field":               `{"strategy":"acceptObserved","holdGeneration":3,"observeReportId":"` + exceptionalTestReportUID + `","unsafe":true}`,
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := decodeCapabilityRecoverySubmissionSpec(raw, "opshub-logging")
			if !errors.Is(err, ErrCapabilityRecoverySubmissionInvalid) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
