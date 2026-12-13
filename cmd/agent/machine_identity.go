package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const machineIdentityDetectorVersion = "agent-machine-identity/v1"

type machineIdentityFacts struct {
	SystemdVirtualization string
	SystemVendor          string
	ProductName           string
	ProductVersion        string
	ChassisType           string
	HypervisorType        string
	CPUHypervisorFlag     bool
	HypervisorPresent     bool
}

func detectMachineIdentity(ctx context.Context) machineIdentity {
	facts := collectMachineIdentityFacts(ctx)
	return classifyMachineIdentityFacts(facts)
}

func collectMachineIdentityFacts(ctx context.Context) machineIdentityFacts {
	switch runtime.GOOS {
	case "linux":
		return collectLinuxMachineIdentityFacts(ctx)
	case "windows":
		return collectWindowsMachineIdentityFacts(ctx)
	default:
		return machineIdentityFacts{}
	}
}

func collectLinuxMachineIdentityFacts(ctx context.Context) machineIdentityFacts {
	facts := machineIdentityFacts{
		SystemVendor:   readMachineIdentityFile("/sys/class/dmi/id/sys_vendor"),
		ProductName:    readMachineIdentityFile("/sys/class/dmi/id/product_name"),
		ProductVersion: readMachineIdentityFile("/sys/class/dmi/id/product_version"),
		ChassisType:    readMachineIdentityFile("/sys/class/dmi/id/chassis_type"),
		HypervisorType: readMachineIdentityFile("/sys/hypervisor/type"),
	}

	commandCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	if output, err := exec.CommandContext(commandCtx, "systemd-detect-virt", "--vm").Output(); err == nil {
		value := strings.TrimSpace(string(output))
		if value != "" && !strings.EqualFold(value, "none") {
			facts.SystemdVirtualization = value
		}
	}
	if cpuInfo, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		lower := strings.ToLower(string(cpuInfo))
		facts.CPUHypervisorFlag = strings.Contains(lower, " hypervisor ") || strings.Contains(lower, " hypervisor\n")
	}
	return facts
}

func collectWindowsMachineIdentityFacts(ctx context.Context) machineIdentityFacts {
	commandCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	const script = `$computer = Get-CimInstance Win32_ComputerSystem; $enclosure = Get-CimInstance Win32_SystemEnclosure | Select-Object -First 1; [PSCustomObject]@{ Manufacturer=$computer.Manufacturer; Model=$computer.Model; HypervisorPresent=$computer.HypervisorPresent; ChassisTypes=@($enclosure.ChassisTypes) } | ConvertTo-Json -Compress`
	output, err := exec.CommandContext(commandCtx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return machineIdentityFacts{}
	}
	var value struct {
		Manufacturer      string `json:"Manufacturer"`
		Model             string `json:"Model"`
		HypervisorPresent bool   `json:"HypervisorPresent"`
		ChassisTypes      []int  `json:"ChassisTypes"`
	}
	if json.Unmarshal(output, &value) != nil {
		return machineIdentityFacts{}
	}
	chassis := ""
	if len(value.ChassisTypes) > 0 {
		parts := make([]string, 0, len(value.ChassisTypes))
		for _, item := range value.ChassisTypes {
			parts = append(parts, strconv.Itoa(item))
		}
		chassis = strings.Join(parts, ",")
	}
	return machineIdentityFacts{
		SystemVendor:      strings.TrimSpace(value.Manufacturer),
		ProductName:       strings.TrimSpace(value.Model),
		ChassisType:       chassis,
		HypervisorPresent: value.HypervisorPresent,
	}
}

func readMachineIdentityFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func classifyMachineIdentityFacts(facts machineIdentityFacts) machineIdentity {
	result := machineIdentity{
		MachineType:     "unknown",
		DetectorVersion: machineIdentityDetectorVersion,
		Signals:         make([]machineIdentitySignal, 0, 8),
	}
	addSignal := func(key, value, conclusion string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		result.Signals = append(result.Signals, machineIdentitySignal{Key: key, Value: value, Conclusion: conclusion})
	}

	combined := strings.ToLower(strings.Join([]string{facts.SystemVendor, facts.ProductName, facts.ProductVersion}, " "))
	if strings.Contains(combined, ".metal") || strings.Contains(combined, "bare metal") || strings.Contains(combined, "baremetal") {
		addSignal("dmi.system_vendor", facts.SystemVendor, "physical")
		addSignal("dmi.product_name", facts.ProductName, "physical")
		result.MachineType = "physical"
		result.Confidence = 97
		result.VirtualizationVendor = detectVirtualizationVendor(combined)
		return result
	}

	if value := strings.TrimSpace(facts.SystemdVirtualization); value != "" && !strings.EqualFold(value, "none") {
		addSignal("systemd_detect_virt", value, "virtual")
		addSignal("dmi.system_vendor", facts.SystemVendor, "virtual")
		addSignal("dmi.product_name", facts.ProductName, "virtual")
		result.MachineType = "virtual"
		result.Confidence = 98
		result.VirtualizationVendor = detectVirtualizationVendor(value + " " + combined)
		return result
	}

	if vendor := detectVirtualizationVendor(combined); vendor != "" {
		addSignal("dmi.system_vendor", facts.SystemVendor, "virtual")
		addSignal("dmi.product_name", facts.ProductName, "virtual")
		result.MachineType = "virtual"
		result.Confidence = 95
		result.VirtualizationVendor = vendor
		return result
	}

	if value := strings.TrimSpace(facts.HypervisorType); value != "" && !strings.EqualFold(value, "none") {
		addSignal("hypervisor.type", value, "virtual")
		result.MachineType = "virtual"
		result.Confidence = 94
		result.VirtualizationVendor = detectVirtualizationVendor(value)
		return result
	}

	if facts.CPUHypervisorFlag {
		addSignal("cpu.hypervisor_flag", "true", "virtual")
		result.MachineType = "virtual"
		result.Confidence = 82
		return result
	}

	if isPhysicalChassisType(facts.ChassisType) && isKnownHardwareVendor(facts.SystemVendor) {
		addSignal("dmi.system_vendor", facts.SystemVendor, "physical")
		addSignal("dmi.product_name", facts.ProductName, "physical")
		addSignal("dmi.chassis_type", facts.ChassisType, "physical")
		result.MachineType = "physical"
		result.Confidence = 93
		return result
	}

	if isKnownHardwareVendor(facts.SystemVendor) && strings.TrimSpace(facts.ProductName) != "" {
		addSignal("dmi.system_vendor", facts.SystemVendor, "physical")
		addSignal("dmi.product_name", facts.ProductName, "physical")
		result.MachineType = "physical"
		result.Confidence = 86
		return result
	}

	addSignal("dmi.system_vendor", facts.SystemVendor, "unknown")
	addSignal("dmi.product_name", facts.ProductName, "unknown")
	addSignal("dmi.chassis_type", facts.ChassisType, "unknown")
	if facts.HypervisorPresent {
		// HypervisorPresent also becomes true on a physical Hyper-V host, so it
		// is retained as evidence but never used alone to classify the machine.
		addSignal("windows.hypervisor_present", "true", "unknown")
	}
	return result
}

func detectVirtualizationVendor(value string) string {
	lower := strings.ToLower(value)
	patterns := []struct {
		needles []string
		vendor  string
	}{
		{[]string{"vmware"}, "vmware"},
		{[]string{"kvm", "qemu", "proxmox"}, "kvm"},
		{[]string{"virtualbox", "innotek"}, "virtualbox"},
		{[]string{"microsoft corporation virtual machine", "hyper-v", "virtual machine"}, "hyper-v"},
		{[]string{"xen"}, "xen"},
		{[]string{"amazon ec2", "amazon elastic compute"}, "aws"},
		{[]string{"google compute engine"}, "gce"},
		{[]string{"alibaba cloud", "aliyun"}, "aliyun"},
		{[]string{"tencent cloud"}, "tencent"},
		{[]string{"openstack"}, "openstack"},
		{[]string{"parallels"}, "parallels"},
		{[]string{"bhyve"}, "bhyve"},
	}
	for _, pattern := range patterns {
		for _, needle := range pattern.needles {
			if strings.Contains(lower, needle) {
				return pattern.vendor
			}
		}
	}
	return ""
}

func isKnownHardwareVendor(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, vendor := range []string{
		"dell", "hewlett", "hpe", "lenovo", "supermicro", "inspur", "huawei", "fujitsu", "cisco",
		"gigabyte", "intel", "ibm", "apple", "jginyue", "asustek", "asus", "asrock", "micro-star",
		"msi", "colorful", "biostar", "maxsun", "onda", "foxconn", "acer",
	} {
		if strings.Contains(lower, vendor) {
			return true
		}
	}
	return false
}

func isPhysicalChassisType(value string) bool {
	for _, part := range strings.Split(value, ",") {
		code, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		if (code >= 3 && code <= 24) || (code >= 28 && code <= 36) {
			return true
		}
	}
	return false
}
