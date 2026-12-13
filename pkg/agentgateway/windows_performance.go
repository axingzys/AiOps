package agentgateway

// WindowsPerformance is optional and accompanies a Windows gateway self-report.
type WindowsPerformance struct {
	ProcessorQueue *uint32               `json:"processorQueue,omitempty"`
	Disks          []WindowsDiskPressure `json:"disks,omitempty"`
}

type WindowsDiskPressure struct {
	Device       string             `json:"device"`
	Queue        uint32             `json:"queue"`
	ReadLatency  WindowsMeasurement `json:"readLatency"`
	WriteLatency WindowsMeasurement `json:"writeLatency"`
	Busy         WindowsMeasurement `json:"busy"`
}

type WindowsMetricState uint8

const (
	WindowsMetricUnavailable WindowsMetricState = iota
	WindowsMetricWaiting
	WindowsMetricNoIO
	WindowsMetricMeasured
)

// Value is seconds for latency and percent for disk busy time.
type WindowsMeasurement struct {
	State WindowsMetricState `json:"state"`
	Value float64            `json:"value,omitempty"`
}
