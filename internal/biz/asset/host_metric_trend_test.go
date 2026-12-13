package asset

import "testing"

func TestBuildDiskPressureTrendSeriesAwaitZeroOpsReturnsNoPoint(t *testing.T) {
	readTime := []prometheusMatrixSeries{metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 1}, {Timestamp: 60, Value: 2}})}
	writeTime := []prometheusMatrixSeries{metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 1}, {Timestamp: 60, Value: 2}})}
	readCount := []prometheusMatrixSeries{metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 10}, {Timestamp: 60, Value: 10}})}
	writeCount := []prometheusMatrixSeries{metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 20}, {Timestamp: 60, Value: 20}})}

	pressure := buildDiskPressureTrendSeries(readCount, writeCount, readTime, writeTime, nil, nil, nil)
	if _, ok := pressure.AwaitSeconds[60]; ok {
		t.Fatal("await should be absent when read/write op rate is zero")
	}
	if got, ok := pressure.IOPS[60]; !ok || got != 0 {
		t.Fatalf("iops at zero op rate = (%v, %v), want (0, true)", got, ok)
	}
}

func TestBuildDiskPressureTrendSeriesAggregatesWorstDeviceAndIOPS(t *testing.T) {
	readCount := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 600}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 60}}),
	}
	writeCount := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 0}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 60}}),
	}
	readTime := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 1.2}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 6}}),
	}
	writeTime := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 0}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 0}}),
	}
	ioTime := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 12}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 30}}),
	}
	weighted := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 18}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 48}}),
	}
	inFlight := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 60, Value: 2}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 60, Value: 5}}),
	}

	pressure := buildDiskPressureTrendSeries(readCount, writeCount, readTime, writeTime, ioTime, weighted, inFlight)
	if got := pressure.BusyRatio[60]; got != 50 {
		t.Fatalf("busy = %.2f, want 50", got)
	}
	if got := pressure.AwaitSeconds[60]; got != 0.05 {
		t.Fatalf("await = %.4f, want 0.05", got)
	}
	if got := pressure.IOPS[60]; got != 12 {
		t.Fatalf("iops = %.2f, want 12", got)
	}
	if got := pressure.QueueDepth[60]; got != 0.8 {
		t.Fatalf("queue depth = %.2f, want 0.8", got)
	}
	if got := pressure.InFlight[60]; got != 5 {
		t.Fatalf("in flight = %.2f, want 5", got)
	}
}

func TestMetricTrendReturnsDiskPressureDeviceSummary(t *testing.T) {
	readCount := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 600}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 60}}),
	}
	writeCount := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 0}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 60}}),
	}
	readTime := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 1.2}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 6}}),
	}
	writeTime := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 0}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 0}}),
	}
	ioTime := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 12}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 30}}),
	}
	weighted := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 18}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 48}}),
	}
	inFlight := []prometheusMatrixSeries{
		metricSeries("sda", []prometheusSample{{Timestamp: 60, Value: 2}}),
		metricSeries("sdb", []prometheusSample{{Timestamp: 60, Value: 5}}),
	}
	deviceInfo := []prometheusMatrixSeries{
		sampleSeries(map[string]string{"device": "sda", "type": "ssd"}, []prometheusSample{{Timestamp: 60, Value: 1}}),
		sampleSeries(map[string]string{"device": "sdb", "type": "hdd"}, []prometheusSample{{Timestamp: 60, Value: 1}}),
	}

	summary := buildDiskPressureDeviceSummary(readCount, writeCount, readTime, writeTime, ioTime, weighted, inFlight, deviceInfo)
	if len(summary) != 2 {
		t.Fatalf("summary len = %d, want 2: %#v", len(summary), summary)
	}
	if summary[0].Device != "sdb" {
		t.Fatalf("first device = %s, want sdb", summary[0].Device)
	}
	if summary[0].Type != "hdd" {
		t.Fatalf("first device type = %s, want hdd", summary[0].Type)
	}
	if summary[0].BusyRatioMax == nil || *summary[0].BusyRatioMax != 50 {
		t.Fatalf("busy max = %#v, want 50", summary[0].BusyRatioMax)
	}
	if summary[0].AwaitSecondsMax == nil || *summary[0].AwaitSecondsMax != 0.05 {
		t.Fatalf("await max = %#v, want 0.05", summary[0].AwaitSecondsMax)
	}
	if summary[0].QueueDepthMax == nil || *summary[0].QueueDepthMax != 0.8 {
		t.Fatalf("queue max = %#v, want 0.8", summary[0].QueueDepthMax)
	}
}

func TestBuildCPUExampleIowaitRatioSeries(t *testing.T) {
	series := []prometheusMatrixSeries{
		modeSeries("user", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 30}}),
		modeSeries("system", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 20}}),
		modeSeries("idle", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 40}}),
		modeSeries("iowait", []prometheusSample{{Timestamp: 0, Value: 0}, {Timestamp: 60, Value: 10}}),
	}

	values := buildCPUIOWaitRatioSeries(series)
	if got := values[60]; got != 10 {
		t.Fatalf("iowait ratio = %.2f, want 10", got)
	}
}

func TestBuildPressureIOWindowSeriesTakes60sWindow(t *testing.T) {
	series := []prometheusMatrixSeries{
		windowSeries("10s", []prometheusSample{{Timestamp: 60, Value: 0.01}}),
		windowSeries("60s", []prometheusSample{{Timestamp: 60, Value: 0.02}}),
		windowSeries("300s", []prometheusSample{{Timestamp: 60, Value: 0.03}}),
	}

	values := buildPressureIOWindowSeries(series, "60s")
	if got := values[60]; got != 0.02 {
		t.Fatalf("pressure io 60s = %.4f, want 0.02", got)
	}
}

func TestNetworkErrorDropRateSumsReceiveAndTransmitCounters(t *testing.T) {
	recv := []prometheusMatrixSeries{
		interfaceSeries("eth0", []prometheusSample{{Timestamp: 0, Value: 1}, {Timestamp: 60, Value: 7}}),
	}
	send := []prometheusMatrixSeries{
		interfaceSeries("eth0", []prometheusSample{{Timestamp: 0, Value: 2}, {Timestamp: 60, Value: 14}}),
	}

	values := counterRateSeries(sumPrometheusSeries(concatPrometheusMatrixSeries(recv, send)))
	if got := values[60]; got != 0.3 {
		t.Fatalf("network error/drop rate = %.4f, want 0.3", got)
	}
}

func TestBuildInodeUsageSeriesTakesWorstMount(t *testing.T) {
	used := []prometheusMatrixSeries{
		mountSeries("/", []prometheusSample{{Timestamp: 60, Value: 20}}),
		mountSeries("/var", []prometheusSample{{Timestamp: 60, Value: 90}}),
	}
	total := []prometheusMatrixSeries{
		mountSeries("/", []prometheusSample{{Timestamp: 60, Value: 100}}),
		mountSeries("/var", []prometheusSample{{Timestamp: 60, Value: 100}}),
	}

	values := buildInodeUsageSeries(used, total, true)
	if got := values[60]; got != 90 {
		t.Fatalf("inode usage = %.2f, want 90", got)
	}
}

func metricSeries(device string, samples []prometheusSample) prometheusMatrixSeries {
	return sampleSeries(map[string]string{"device": device}, samples)
}

func modeSeries(mode string, samples []prometheusSample) prometheusMatrixSeries {
	return sampleSeries(map[string]string{"mode": mode}, samples)
}

func mountSeries(mountPoint string, samples []prometheusSample) prometheusMatrixSeries {
	return sampleSeries(map[string]string{"mount_point": mountPoint, "device": "/dev/sda1"}, samples)
}

func windowSeries(window string, samples []prometheusSample) prometheusMatrixSeries {
	return sampleSeries(map[string]string{"window": window}, samples)
}

func interfaceSeries(name string, samples []prometheusSample) prometheusMatrixSeries {
	return sampleSeries(map[string]string{"interface": name}, samples)
}

func sampleSeries(metric map[string]string, samples []prometheusSample) prometheusMatrixSeries {
	values := make([][]interface{}, 0, len(samples))
	for _, sample := range samples {
		values = append(values, []interface{}{float64(sample.Timestamp), sample.Value})
	}
	return prometheusMatrixSeries{Metric: metric, Values: values}
}
