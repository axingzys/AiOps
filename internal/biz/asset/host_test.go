package asset

import (
	"reflect"
	"testing"
)

func TestNormalizeHostTags(t *testing.T) {
	got := SplitHostTags(" prod，web;linux-agent  web\n物理机 192.168.1.10 ")
	want := []string{"prod", "web", "linux-agent", "物理机", "192.168.1.10"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected tags: got %#v want %#v", got, want)
	}

	if normalized := NormalizeHostTags("prod，web web"); normalized != "prod,web" {
		t.Fatalf("unexpected normalized tags: %s", normalized)
	}
}

func TestNormalizeHostMachineType(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "physical", raw: " Physical ", want: HostMachineTypePhysical},
		{name: "virtual", raw: "VIRTUAL", want: HostMachineTypeVirtual},
		{name: "unknown", raw: "unknown", want: HostMachineTypeUnknown},
		{name: "empty", raw: "", want: HostMachineTypeUnknown},
		{name: "unsupported", raw: "container", want: HostMachineTypeUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeHostMachineType(tt.raw); got != tt.want {
				t.Fatalf("NormalizeHostMachineType(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestHostRequestToModelMachineIdentity(t *testing.T) {
	tests := []struct {
		name       string
		request    HostRequest
		wantSource string
		wantType   string
		wantOrigin string
	}{
		{
			name:       "manual physical host",
			request:    HostRequest{Type: HostSourceTypeSelf, MachineType: HostMachineTypePhysical},
			wantSource: HostSourceTypeSelf,
			wantType:   HostMachineTypePhysical,
			wantOrigin: HostMachineTypeSourceManual,
		},
		{
			name:       "legacy cloud request defaults to virtual",
			request:    HostRequest{Type: HostSourceTypeCloud},
			wantSource: HostSourceTypeCloud,
			wantType:   HostMachineTypeVirtual,
			wantOrigin: HostMachineTypeSourceCloud,
		},
		{
			name:       "explicitly unclassified cloud host stays manual",
			request:    HostRequest{Type: HostSourceTypeCloud, MachineType: HostMachineTypeUnknown},
			wantSource: HostSourceTypeCloud,
			wantType:   HostMachineTypeUnknown,
			wantOrigin: HostMachineTypeSourceManual,
		},
		{
			name:       "unclassified self-hosted request",
			request:    HostRequest{},
			wantSource: HostSourceTypeSelf,
			wantType:   HostMachineTypeUnknown,
			wantOrigin: HostMachineTypeSourceUnknown,
		},
		{
			name: "virtualization classification keeps authoritative source",
			request: HostRequest{
				Type:              HostSourceTypeSelf,
				MachineType:       HostMachineTypeVirtual,
				MachineTypeSource: HostMachineTypeSourceVirtualization,
			},
			wantSource: HostSourceTypeSelf,
			wantType:   HostMachineTypeVirtual,
			wantOrigin: HostMachineTypeSourceVirtualization,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := tt.request.ToModel()
			if host.Type != tt.wantSource || host.MachineType != tt.wantType || host.MachineTypeSource != tt.wantOrigin {
				t.Fatalf("identity = (%q, %q, %q), want (%q, %q, %q)",
					host.Type, host.MachineType, host.MachineTypeSource,
					tt.wantSource, tt.wantType, tt.wantOrigin)
			}
		})
	}
}
