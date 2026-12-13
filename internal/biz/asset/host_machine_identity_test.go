package asset

import (
	"testing"
	"time"
)

func TestApplyHostMachineIdentityObservationAppliesStrongEvidence(t *testing.T) {
	host := &Host{MachineType: HostMachineTypeUnknown, MachineTypeSource: HostMachineTypeSourceUnknown}
	decision := ApplyHostMachineIdentityObservation(host, HostMachineIdentityObservation{
		MachineType:          HostMachineTypeVirtual,
		Source:               HostMachineTypeSourceAgent,
		Confidence:           95,
		VirtualizationVendor: "kvm",
		Evidence:             map[string]any{"signal": "systemd-detect-virt=kvm"},
		ObservedAt:           time.Now(),
	})

	if !decision.Applied || decision.Conflict {
		t.Fatalf("decision = %+v, want applied without conflict", decision)
	}
	if host.MachineType != HostMachineTypeVirtual || host.MachineTypeSource != HostMachineTypeSourceAgent || host.MachineTypeConfidence != 95 {
		t.Fatalf("host identity = (%q, %q, %d)", host.MachineType, host.MachineTypeSource, host.MachineTypeConfidence)
	}
	if host.VirtualizationVendor != "kvm" || host.MachineTypeDetectedAt == nil || host.MachineTypeEvidence == "" {
		t.Fatalf("identity evidence was not persisted on host: %+v", host)
	}
}

func TestApplyHostMachineIdentityObservationPreservesManualLock(t *testing.T) {
	host := &Host{
		MachineType:           HostMachineTypePhysical,
		MachineTypeSource:     HostMachineTypeSourceManual,
		MachineTypeLocked:     true,
		MachineTypeConfidence: 100,
	}
	decision := ApplyHostMachineIdentityObservation(host, HostMachineIdentityObservation{
		MachineType: HostMachineTypeVirtual,
		Source:      HostMachineTypeSourceVirtualization,
		Confidence:  100,
	})

	if decision.Applied || !decision.Conflict {
		t.Fatalf("decision = %+v, want blocked conflict", decision)
	}
	if host.MachineType != HostMachineTypePhysical || !host.MachineTypeConflict || host.MachineTypeConflictMsg == "" {
		t.Fatalf("manual identity should be preserved with conflict: %+v", host)
	}
}

func TestApplyHostMachineIdentityObservationUsesSourcePriorityAsTieBreaker(t *testing.T) {
	host := &Host{
		MachineType:           HostMachineTypeVirtual,
		MachineTypeSource:     HostMachineTypeSourceCloud,
		MachineTypeConfidence: 90,
	}
	decision := ApplyHostMachineIdentityObservation(host, HostMachineIdentityObservation{
		MachineType: HostMachineTypeVirtual,
		Source:      HostMachineTypeSourceVirtualization,
		Confidence:  90,
	})

	if !decision.Applied || host.MachineTypeSource != HostMachineTypeSourceVirtualization {
		t.Fatalf("higher-priority source was not applied: decision=%+v host=%+v", decision, host)
	}
}

func TestCloudMachineIdentityObservationRecognizesBareMetal(t *testing.T) {
	awsMetal := cloudMachineIdentityObservation("aws", CloudInstance{InstanceID: "i-1", InstanceType: "m5.metal"}, time.Now())
	if awsMetal.MachineType != HostMachineTypePhysical || awsMetal.Confidence < 95 {
		t.Fatalf("AWS metal observation = %+v", awsMetal)
	}
	aliyunEBM := cloudMachineIdentityObservation("aliyun", CloudInstance{InstanceID: "i-2", InstanceType: "ecs.ebmc6.26xlarge"}, time.Now())
	if aliyunEBM.MachineType != HostMachineTypePhysical {
		t.Fatalf("Aliyun EBM observation = %+v", aliyunEBM)
	}
	regular := cloudMachineIdentityObservation("tencent", CloudInstance{InstanceID: "ins-1", InstanceType: "S5.MEDIUM4"}, time.Now())
	if regular.MachineType != HostMachineTypeVirtual {
		t.Fatalf("regular cloud observation = %+v", regular)
	}
}
