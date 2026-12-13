package agentgateway

import (
	"testing"

	"github.com/golang/snappy"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestRemoteWriteCannotClaimAnotherSite(t *testing.T) {
	hosts := map[string]struct{}{"24": {}}
	for _, tc := range []struct {
		name, site, host, job, metric string
		allowed                       bool
	}{
		{"bound host", "3", "24", "opshub_agent", "up", true},
		{"node metrics", "3", "24", "opshub_agent", "opshub_agent_cpu_usage_percent", true},
		{"wrong host", "3", "25", "opshub_agent", "up", false},
		{"wrong site", "4", "24", "opshub_agent", "up", false},
		{"wrong job", "3", "24", "other", "up", false},
		{"wrong metric", "3", "24", "opshub_agent", "prometheus_build_info", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var series []byte
			for _, pair := range [][2]string{{"host_id", tc.host}, {MetricGatewayLabel, tc.site}, {"job", tc.job}, {"__name__", tc.metric}} {
				var label []byte
				label = appendBytesField(label, 1, []byte(pair[0]))
				label = appendBytesField(label, 2, []byte(pair[1]))
				series = appendBytesField(series, 1, label)
			}
			err := ValidateRemoteWriteScope(snappy.Encode(nil, appendBytesField(nil, 1, series)), 3, hosts)
			if (err == nil) != tc.allowed {
				t.Fatalf("validate result %v, want allowed %v", err, tc.allowed)
			}
		})
	}
}

func appendBytesField(dst []byte, field protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(dst, field, protowire.BytesType), value)
}
