package availabilityprobe

import (
	"testing"

	"github.com/gosnmp/gosnmp"
)

func TestHuaweiIdentityFallback(t *testing.T) {
	description := "Huawei YunShan OS Version 1.24.1.1 (Eudemon V600R024C10SPC100) Copyright Huawei Technologies. HUAWEI Eudemon1000E-C10"
	health := SNMPDeviceHealth{Description: description}
	fillHuaweiIdentity(&health)
	if health.Model != "Eudemon1000E-C10" || health.Version != "V600R024C10SPC100" {
		t.Fatalf("model = %q, version = %q", health.Model, health.Version)
	}

	health = SNMPDeviceHealth{Description: description, Model: "entity model", Version: "entity version"}
	fillHuaweiIdentity(&health)
	if health.Model != "entity model" || health.Version != "entity version" {
		t.Fatalf("entity model and version changed: %#v", health)
	}
}

func TestHuaweiSessionGauge(t *testing.T) {
	for _, value := range []uint64{0, 7414} {
		reading := readSessionGauge(gosnmp.SnmpPDU{Type: gosnmp.Counter64, Value: value})
		if reading == nil || *reading != value {
			t.Fatalf("Counter64 reading = %v, want %d", reading, value)
		}
	}
	for _, invalid := range []gosnmp.SnmpPDU{
		{Type: gosnmp.NoSuchInstance},
		{Type: gosnmp.Integer, Value: -1},
	} {
		if reading := readSessionGauge(invalid); reading != nil {
			t.Fatalf("invalid %s reading = %d", invalid.Type, *reading)
		}
	}
}

func TestDigestInterfaceNonUnicastCounters(t *testing.T) {
	port := &SNMPInterface{Index: 16}
	for col, val := range map[string]uint64{
		"6":  1000,
		"8":  12,
		"9":  34,
		"10": 2000,
		"12": 56,
		"13": 78,
	} {
		digestInterfaceVariable(port, col, true, gosnmp.SnmpPDU{Type: gosnmp.Counter64, Value: val})
	}
	if port.InBytes == nil || *port.InBytes != 1000 ||
		port.InMulticastPkts == nil || *port.InMulticastPkts != 12 ||
		port.InBroadcastPkts == nil || *port.InBroadcastPkts != 34 ||
		port.OutBytes == nil || *port.OutBytes != 2000 ||
		port.OutMulticastPkts == nil || *port.OutMulticastPkts != 56 ||
		port.OutBroadcastPkts == nil || *port.OutBroadcastPkts != 78 {
		t.Fatalf("unexpected non-unicast counters: %+v", port)
	}
}
