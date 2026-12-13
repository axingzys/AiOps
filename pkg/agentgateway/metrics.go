package agentgateway

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/golang/snappy"
	"google.golang.org/protobuf/encoding/protowire"
)

const MaxRemoteWriteBytes = 8 << 20

// ValidateRemoteWriteScope reads the remote-write 1.0 WriteRequest envelope.
// Each TimeSeries must be labeled for an Agent on the authenticated site.
// Samples are forwarded unchanged to Prometheus for decoding and storage.
func ValidateRemoteWriteScope(compressed []byte, gatewayID uint, hosts map[string]struct{}) error {
	decoded, err := snappy.DecodedLen(compressed)
	if err != nil || decoded == 0 || decoded > 32<<20 {
		return fmt.Errorf("invalid remote-write payload size")
	}
	body, err := snappy.Decode(nil, compressed)
	if err != nil {
		return err
	}
	siteLabel := strconv.FormatUint(uint64(gatewayID), 10)
	return visitProtoFields(body, func(field protowire.Number, kind protowire.Type, value []byte) error {
		// WriteRequest field 1 is the repeated TimeSeries. Its optional metadata
		// does not carry an asset identity and is disabled in the site config.
		if field != 1 || kind != protowire.BytesType {
			return fmt.Errorf("unsupported remote-write field")
		}
		labels, err := metricSeriesLabels(value)
		if err != nil {
			return err
		}
		_, owned := hosts[labels["host_id"]]
		metric := labels["__name__"]
		if !owned || labels[MetricGatewayLabel] != siteLabel || labels["job"] != "opshub_agent" ||
			(metric != "up" && !strings.HasPrefix(metric, "opshub_agent_")) {
			return fmt.Errorf("sample outside site metrics scope")
		}
		return nil
	})
}

func metricSeriesLabels(series []byte) (map[string]string, error) {
	labels := make(map[string]string)
	err := visitProtoFields(series, func(field protowire.Number, kind protowire.Type, value []byte) error {
		if field != 1 {
			return nil
		}
		if kind != protowire.BytesType {
			return fmt.Errorf("invalid remote-write label")
		}
		var name, label string
		var gotName, gotLabel bool
		err := visitProtoFields(value, func(field protowire.Number, kind protowire.Type, value []byte) error {
			if kind != protowire.BytesType {
				return fmt.Errorf("invalid remote-write label value")
			}
			switch field {
			case 1:
				if gotName {
					return fmt.Errorf("repeated remote-write label name")
				}
				gotName, name = true, string(value)
			case 2:
				if gotLabel {
					return fmt.Errorf("repeated remote-write label value")
				}
				gotLabel, label = true, string(value)
			}
			return nil
		})
		if err != nil || name == "" {
			return fmt.Errorf("invalid remote-write label")
		}
		if _, exists := labels[name]; exists {
			return fmt.Errorf("duplicate remote-write label")
		}
		labels[name] = label
		return nil
	})
	return labels, err
}

func visitProtoFields(raw []byte, visit func(protowire.Number, protowire.Type, []byte) error) error {
	for len(raw) > 0 {
		number, kind, tagLen := protowire.ConsumeTag(raw)
		if tagLen < 0 {
			return protowire.ParseError(tagLen)
		}
		raw = raw[tagLen:]
		var value []byte
		var size int
		if kind == protowire.BytesType {
			value, size = protowire.ConsumeBytes(raw)
		} else if kind == protowire.StartGroupType || kind == protowire.EndGroupType {
			return fmt.Errorf("unsupported remote-write field encoding")
		} else {
			size = protowire.ConsumeFieldValue(number, kind, raw)
		}
		if size < 0 {
			return protowire.ParseError(size)
		}
		if err := visit(number, kind, value); err != nil {
			return err
		}
		raw = raw[size:]
	}
	return nil
}
