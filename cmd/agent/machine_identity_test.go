package main

import "testing"

func TestClassifyMachineIdentityFactsVirtualMachine(t *testing.T) {
	result := classifyMachineIdentityFacts(machineIdentityFacts{
		SystemdVirtualization: "kvm",
		SystemVendor:          "QEMU",
		ProductName:           "Standard PC",
	})
	if result.MachineType != "virtual" || result.Confidence != 98 || result.VirtualizationVendor != "kvm" {
		t.Fatalf("result = %+v", result)
	}
}

func TestClassifyMachineIdentityFactsPhysicalServer(t *testing.T) {
	result := classifyMachineIdentityFacts(machineIdentityFacts{
		SystemVendor: "Dell Inc.",
		ProductName:  "PowerEdge R750",
		ChassisType:  "23",
	})
	if result.MachineType != "physical" || result.Confidence < 90 {
		t.Fatalf("result = %+v", result)
	}
}

func TestClassifyMachineIdentityFactsPhysicalWorkstationVendor(t *testing.T) {
	result := classifyMachineIdentityFacts(machineIdentityFacts{
		SystemVendor: "JGINYUE",
		ProductName:  "B760I GAMING",
		ChassisType:  "3",
	})
	if result.MachineType != "physical" || result.Confidence < 90 {
		t.Fatalf("result = %+v", result)
	}
}

func TestClassifyMachineIdentityFactsDoesNotGuessFromHyperVRoleAlone(t *testing.T) {
	result := classifyMachineIdentityFacts(machineIdentityFacts{HypervisorPresent: true})
	if result.MachineType != "unknown" {
		t.Fatalf("result = %+v, HypervisorPresent alone is ambiguous on a physical Hyper-V host", result)
	}
}

func TestClassifyMachineIdentityFactsCloudBareMetalWins(t *testing.T) {
	result := classifyMachineIdentityFacts(machineIdentityFacts{
		SystemVendor: "Amazon EC2",
		ProductName:  "m5.metal",
	})
	if result.MachineType != "physical" || result.Confidence < 95 {
		t.Fatalf("result = %+v", result)
	}
}
