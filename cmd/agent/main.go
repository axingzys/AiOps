package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/ydcloud-dy/opshub/internal/agentfilehandler"
	"github.com/ydcloud-dy/opshub/pkg/agentmetrics"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	"github.com/ydcloud-dy/opshub/pkg/collector"
	"github.com/ydcloud-dy/opshub/pkg/publicip"
)

const defaultVersion = "opshub-agent/0.2.25"

const (
	maxProcessMetrics       = 10
	maxPortMetrics          = 64
	maxTopProcesses         = 20
	maxTopIOProcesses       = 10
	maxProcessCommandLength = 500
)

var (
	processCommandSensitiveKeyValuePattern = regexp.MustCompile(`(?i)((?:^|\s)(?:--|-D)?[A-Za-z0-9_.-]*(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)[A-Za-z0-9_.-]*\s*=\s*)("[^"]*"|'[^']*'|[^\s]+)`)
	processCommandSensitiveFlagPattern     = regexp.MustCompile(`(?i)((?:^|\s)--(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)\s+)("[^"]*"|'[^']*'|[^\s]+)`)
	httpWatchLookupIP                      = net.LookupIP
)

type agentConfig struct {
	DatabaseMonitorCredentialsPath string                 `json:"databaseMonitorCredentialsPath,omitempty"`
	Role                           string                 `json:"role,omitempty"`
	FileTransferStateDir           string                 `json:"fileTransferStateDir,omitempty"`
	ApplicationLogsStateDir        string                 `json:"applicationLogsStateDir,omitempty"`
	AgentID                        string                 `json:"agentId"`
	AccessToken                    string                 `json:"accessToken"`
	ReportURL                      string                 `json:"reportUrl"`
	IntervalSeconds                int                    `json:"intervalSeconds"`
	ListenAddr                     string                 `json:"listenAddr"`
	Version                        string                 `json:"version"`
	HostID                         uint                   `json:"hostId"`
	ServiceName                    string                 `json:"serviceName"`
	Watches                        []agentWatchConfig     `json:"watches"`
	DatabaseArchiver               databaseArchiverConfig `json:"databaseArchiver"`
}

type reportPayload struct {
	Version         string                       `json:"version"`
	Hostname        string                       `json:"hostname"`
	OS              string                       `json:"os"`
	Kernel          string                       `json:"kernel"`
	Arch            string                       `json:"arch"`
	Uptime          string                       `json:"uptime"`
	ListenPort      int                          `json:"listenPort"`
	PrivateIPs      []string                     `json:"privateIps"`
	PublicIPs       []string                     `json:"publicIps"`
	PublicNetwork   *publicip.Observation        `json:"publicNetwork,omitempty"`
	Interfaces      []collector.NetworkInterface `json:"interfaces"`
	Load            loadInfo                     `json:"load"`
	Network         []networkIOInfo              `json:"network"`
	PressureIO      []pressureIOInfo             `json:"pressureIo,omitempty"`
	DiskIO          []diskIOInfo                 `json:"diskIo"`
	CPUSeconds      []cpuTimeInfo                `json:"cpuSeconds,omitempty"`
	CPU             collector.CPUInfo            `json:"cpu"`
	Memory          collector.MemoryInfo         `json:"memory"`
	Disk            []diskInfo                   `json:"disk"`
	DiskDevices     []diskDeviceInfo             `json:"diskDevices,omitempty"`
	DiskHealth      []diskHealthInfo             `json:"diskHealth,omitempty"`
	TopProcesses    []processInfo                `json:"topProcesses"`
	ListeningPorts  []portInfo                   `json:"listeningPorts"`
	WatchResults    []watchResult                `json:"watchResults"`
	ConfigSummary   configSummary                `json:"configSummary"`
	MachineIdentity machineIdentity              `json:"machineIdentity"`
}

type loadInfo struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

type diskInfo = collector.DiskInfo

type networkIOInfo struct {
	Name       string `json:"name"`
	BytesRecv  uint64 `json:"bytesRecv"`
	BytesSent  uint64 `json:"bytesSent"`
	ErrorsRecv uint64 `json:"errorsRecv,omitempty"`
	ErrorsSent uint64 `json:"errorsSent,omitempty"`
	DropRecv   uint64 `json:"dropRecv,omitempty"`
	DropSent   uint64 `json:"dropSent,omitempty"`
}

type pressureIOInfo struct {
	Type   string  `json:"type"`
	Window string  `json:"window"`
	Ratio  float64 `json:"ratio"`
}

type diskIOInfo struct {
	Device                string  `json:"device"`
	ReadBytes             uint64  `json:"readBytes"`
	WriteBytes            uint64  `json:"writeBytes"`
	ReadCount             uint64  `json:"readCount,omitempty"`
	WriteCount            uint64  `json:"writeCount,omitempty"`
	ReadTimeSeconds       float64 `json:"readTimeSeconds,omitempty"`
	WriteTimeSeconds      float64 `json:"writeTimeSeconds,omitempty"`
	IOTimeSeconds         float64 `json:"ioTimeSeconds,omitempty"`
	WeightedIOTimeSeconds float64 `json:"weightedIoTimeSeconds,omitempty"`
	InFlight              uint64  `json:"inFlight,omitempty"`
}

type cpuTimeInfo struct {
	Mode    string  `json:"mode"`
	Seconds float64 `json:"seconds"`
}

type diskDeviceInfo struct {
	Device     string `json:"device"`
	Rotational string `json:"rotational"`
	Type       string `json:"type"`
}

type diskHealthInfo struct {
	Device             string  `json:"device"`
	Type               string  `json:"type,omitempty"`
	Healthy            bool    `json:"healthy"`
	Available          bool    `json:"available"`
	TemperatureCelsius float64 `json:"temperatureCelsius,omitempty"`
	MediaErrors        uint64  `json:"mediaErrors,omitempty"`
	CriticalWarning    uint64  `json:"criticalWarning,omitempty"`
	Message            string  `json:"message,omitempty"`
}

type processInfo struct {
	PID            int     `json:"pid"`
	Name           string  `json:"name"`
	DisplayName    string  `json:"displayName,omitempty"`
	Command        string  `json:"command"`
	CPUPercent     float64 `json:"cpuPercent"`
	MemoryPercent  float64 `json:"memoryPercent"`
	ReadBytesRate  float64 `json:"readBytesRate,omitempty"`
	WriteBytesRate float64 `json:"writeBytesRate,omitempty"`
	ReadOpsRate    float64 `json:"readOpsRate,omitempty"`
	WriteOpsRate   float64 `json:"writeOpsRate,omitempty"`
}

type topIOProcessInfo struct {
	PID            int     `json:"pid"`
	Name           string  `json:"name"`
	DisplayName    string  `json:"displayName,omitempty"`
	Command        string  `json:"command"`
	ReadBytesRate  float64 `json:"readBytesRate"`
	WriteBytesRate float64 `json:"writeBytesRate"`
	ReadOpsRate    float64 `json:"readOpsRate"`
	WriteOpsRate   float64 `json:"writeOpsRate"`
}

type processIOSample struct {
	PID        int
	Name       string
	Command    string
	ReadBytes  uint64
	WriteBytes uint64
	ReadOps    uint64
	WriteOps   uint64
}

type portInfo struct {
	Protocol    string `json:"protocol"`
	Port        int    `json:"port"`
	ListenAddr  string `json:"listenAddr"`
	ProcessName string `json:"processName"`
	DisplayName string `json:"displayName,omitempty"`
	Command     string `json:"command,omitempty"`
	PID         int    `json:"pid"`
}

type processIdentity struct {
	Name        string
	DisplayName string
	Command     string
}

type agentWatchConfig struct {
	WatchID        string `json:"watchId"`
	Type           string `json:"type"`
	NameRegex      string `json:"nameRegex"`
	CmdlineRegex   string `json:"cmdlineRegex"`
	MinCount       int    `json:"minCount"`
	Protocol       string `json:"protocol"`
	Address        string `json:"address"`
	Port           int    `json:"port"`
	Expected       string `json:"expected"`
	Scheme         string `json:"scheme"`
	Path           string `json:"path"`
	Method         string `json:"method"`
	ExpectedStatus int    `json:"expectedStatus"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	BodyRegex      string `json:"bodyRegex"`
}

type watchResult struct {
	ProcessConfigHash       string  `json:"processConfigHash,omitempty"`
	WatchID                 string  `json:"watchId"`
	Type                    string  `json:"type"`
	Matched                 bool    `json:"matched"`
	Count                   int     `json:"count"`
	Value                   float64 `json:"value"`
	CPUPercent              float64 `json:"cpuPercent"`
	MemoryPercent           float64 `json:"memoryPercent"`
	Port                    int     `json:"port,omitempty"`
	Protocol                string  `json:"protocol,omitempty"`
	ListenAddr              string  `json:"listenAddr,omitempty"`
	ProcessName             string  `json:"processName,omitempty"`
	PID                     int     `json:"pid,omitempty"`
	ProcessStartedAt        string  `json:"processStartedAt,omitempty"`
	Restarted               bool    `json:"restarted,omitempty"`
	RestartCount            int     `json:"restartCount,omitempty"`
	LastRestartAt           string  `json:"lastRestartAt,omitempty"`
	StatusCode              int     `json:"statusCode,omitempty"`
	LatencyMs               int64   `json:"latencyMs,omitempty"`
	Healthy                 bool    `json:"healthy,omitempty"`
	HeapUsage               float64 `json:"heapUsage,omitempty"`
	NonHeapUsage            float64 `json:"nonHeapUsage,omitempty"`
	ThreadCount             float64 `json:"threadCount,omitempty"`
	GCCollectionCount       float64 `json:"gcCollectionCount,omitempty"`
	GCCollectionTimeSeconds float64 `json:"gcCollectionTimeSeconds,omitempty"`
	ClassesLoaded           float64 `json:"classesLoaded,omitempty"`
	ClassesUnloadedTotal    float64 `json:"classesUnloadedTotal,omitempty"`
	Message                 string  `json:"message,omitempty"`
}

type watchRuntimeState struct {
	PID           int
	StartedAt     string
	RestartCount  int
	LastRestartAt string
}

type jvmHTTPMetrics struct {
	HeapUsage               float64
	NonHeapUsage            float64
	ThreadCount             float64
	GCCollectionCount       float64
	GCCollectionTimeSeconds float64
	ClassesLoaded           float64
	ClassesUnloadedTotal    float64
}

type configSummary struct {
	OSRelease        string           `json:"osRelease"`
	Kernel           string           `json:"kernel"`
	Arch             string           `json:"arch"`
	Timezone         string           `json:"timezone"`
	ServiceManager   string           `json:"serviceManager"`
	ContainerRuntime string           `json:"containerRuntime"`
	Mounts           []string         `json:"mounts"`
	AgentVersion     string           `json:"agentVersion"`
	DiskHealth       []diskHealthInfo `json:"diskHealth,omitempty"`
}

type machineIdentitySignal struct {
	Key        string `json:"key"`
	Value      string `json:"value"`
	Conclusion string `json:"conclusion,omitempty"`
}

type machineIdentity struct {
	MachineType          string                  `json:"machineType"`
	Confidence           int                     `json:"confidence"`
	VirtualizationVendor string                  `json:"virtualizationVendor,omitempty"`
	DetectorVersion      string                  `json:"detectorVersion"`
	Signals              []machineIdentitySignal `json:"signals,omitempty"`
}

type fileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	IsDir   bool   `json:"isDir"`
	ModTime string `json:"modTime"`
}

type responseEnvelope struct {
	Code    *int            `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type agentReportRuntimeConfig struct {
	Watches *[]agentWatchConfig `json:"watches"`
}

type agentMetrics struct {
	up                   prometheus.Gauge
	reportTS             prometheus.Gauge
	cpuUsage             prometheus.Gauge
	load1                prometheus.Gauge
	load5                prometheus.Gauge
	load15               prometheus.Gauge
	memoryTotal          prometheus.Gauge
	memoryUsed           prometheus.Gauge
	memoryAvailable      prometheus.Gauge
	memoryUsage          prometheus.Gauge
	memoryAvailablePct   prometheus.Gauge
	swapUsage            prometheus.Gauge
	cpuSeconds           *prometheus.GaugeVec
	diskUsage            *prometheus.GaugeVec
	diskTotal            *prometheus.GaugeVec
	diskUsed             *prometheus.GaugeVec
	filesystemFilesTotal *prometheus.GaugeVec
	filesystemFilesFree  *prometheus.GaugeVec
	filesystemFilesUsed  *prometheus.GaugeVec
	filesystemReadonly   *prometheus.GaugeVec
	filesystemInfo       *prometheus.GaugeVec
	networkRecv          *prometheus.GaugeVec
	networkSend          *prometheus.GaugeVec
	networkErrorsRecv    *prometheus.GaugeVec
	networkErrorsSent    *prometheus.GaugeVec
	networkDropRecv      *prometheus.GaugeVec
	networkDropSent      *prometheus.GaugeVec
	pressureIOSome       *prometheus.GaugeVec
	pressureIOFull       *prometheus.GaugeVec
	diskReadBytes        *prometheus.GaugeVec
	diskWriteBytes       *prometheus.GaugeVec
	diskReads            *prometheus.GaugeVec
	diskWrites           *prometheus.GaugeVec
	diskReadTime         *prometheus.GaugeVec
	diskWriteTime        *prometheus.GaugeVec
	diskIOTime           *prometheus.GaugeVec
	diskWeightedIOTime   *prometheus.GaugeVec
	diskInFlight         *prometheus.GaugeVec
	diskDeviceInfo       *prometheus.GaugeVec
	diskHealth           *prometheus.GaugeVec
	diskTemperature      *prometheus.GaugeVec
	diskMediaErrors      *prometheus.GaugeVec
	diskCriticalWarning  *prometheus.GaugeVec
	processCPU           *prometheus.GaugeVec
	processMemory        *prometheus.GaugeVec
	portListening        *prometheus.GaugeVec
	processWatchCount    *prometheus.GaugeVec
	processWatchCPU      *prometheus.GaugeVec
	processWatchMemory   *prometheus.GaugeVec
	processWatchRestart  *prometheus.GaugeVec
	portWatchState       *prometheus.GaugeVec
	httpWatchState       *prometheus.GaugeVec
	httpWatchLatency     *prometheus.GaugeVec
	jvmHeapUsage         *prometheus.GaugeVec
	jvmNonHeapUsage      *prometheus.GaugeVec
	jvmThreadCount       *prometheus.GaugeVec
	jvmGCCount           *prometheus.GaugeVec
	jvmGCTime            *prometheus.GaugeVec
	jvmClassesLoaded     *prometheus.GaugeVec
	jvmClassesUnloaded   *prometheus.GaugeVec
	processCount         prometheus.Gauge
	listenPortInfo       prometheus.Gauge
}

type agentApp struct {
	processPreviewOnce            sync.Once
	processPreviewGate            chan struct{}
	fileTransfersOnce             sync.Once
	fileTransfers                 *agentfilehandler.Service
	cfg                           *agentConfig
	httpClient                    *http.Client
	metrics                       *agentMetrics
	databaseArchiverBackoffMu     sync.Mutex
	databaseArchiverFailures      map[uint]int
	databaseArchiverBackoffUntil  map[uint]time.Time
	databaseArchiverProcessMu     sync.Mutex
	databaseArchiverProcesses     map[uint]*agentStreamingProcess
	databaseArchiverProcessStarts map[uint]int
	databaseArchiverAutoFlushMu   sync.Mutex
	databaseArchiverAutoFlushAt   map[uint]time.Time
	watchStateMu                  sync.Mutex
	watchStates                   map[string]watchRuntimeState
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "unwrap-response":
			mustHandleUnwrapResponse()
			return
		case "json-field":
			mustHandleJSONField()
			return
		case "--version":
			fmt.Println(defaultVersion)
			return
		}
	}

	handled, err := handlePlatformCommand(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	if handled {
		return
	}

	configPath, err := parseConfigPath(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runAgent(ctx, cfg); err != nil {
		log.Fatal(err)
	}
}

func parseConfigPath(args []string) (string, error) {
	fs := newFlagSet("agent")
	var configPath string
	fs.StringVar(&configPath, "config", "", "agent config path")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	configPath = strings.TrimSpace(configPath)
	if configPath == "" {
		return "", errors.New("missing --config")
	}
	return configPath, nil
}

func runAgent(ctx context.Context, cfg *agentConfig) error {
	app := &agentApp{
		cfg:                           cfg,
		httpClient:                    &http.Client{Timeout: 20 * time.Second},
		metrics:                       newAgentMetrics(),
		watchStates:                   map[string]watchRuntimeState{},
		databaseArchiverFailures:      map[uint]int{},
		databaseArchiverBackoffUntil:  map[uint]time.Time{},
		databaseArchiverProcesses:     map[uint]*agentStreamingProcess{},
		databaseArchiverProcessStarts: map[uint]int{},
		databaseArchiverAutoFlushAt:   map[uint]time.Time{},
	}

	metricsErrCh, err := app.serveMetrics(ctx)
	if err != nil {
		return fmt.Errorf("serve metrics: %w", err)
	}
	if !dedicatedDatabaseRunner(cfg) {
		go app.runApplicationLogs(ctx)
		go app.runDatabaseMonitoring(ctx)
	}
	if archiverCfg, err := resolveDatabaseArchiverConfig(cfg); err != nil {
		return fmt.Errorf("database archiver config: %w", err)
	} else if archiverCfg.Enabled {
		go app.runDatabaseArchiver(ctx, archiverCfg)
	}

	runDone := make(chan struct{})
	go func() {
		app.run(ctx)
		close(runDone)
	}()

	select {
	case err, ok := <-metricsErrCh:
		if ok && err != nil {
			return fmt.Errorf("metrics server stopped: %w", err)
		}
		return nil
	case <-runDone:
		return nil
	case <-ctx.Done():
		return nil
	}
}

func loadConfig(path string) (*agentConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))

	var cfg agentConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.ReportURL) == "" {
		return nil, errors.New("reportUrl is required")
	}
	if strings.TrimSpace(cfg.AccessToken) == "" {
		return nil, errors.New("accessToken is required")
	}
	if cfg.IntervalSeconds <= 0 {
		cfg.IntervalSeconds = 60
	}
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		cfg.ListenAddr = "0.0.0.0:19100"
	}
	// Installed host Agents report the version of the running binary after
	// in-place upgrades. Runner configurations can carry their own version.
	if strings.TrimSpace(cfg.Version) == "" || !dedicatedDatabaseRunner(&cfg) {
		cfg.Version = defaultVersion
	}
	if strings.TrimSpace(cfg.FileTransferStateDir) == "" {
		cfg.FileTransferStateDir = filepath.Join(filepath.Dir(path), "file-transfers")
	}
	if strings.TrimSpace(cfg.DatabaseMonitorCredentialsPath) == "" {
		cfg.DatabaseMonitorCredentialsPath = filepath.Join(filepath.Dir(path), "database-monitor.json")
	}
	return &cfg, nil
}

func newAgentMetrics() *agentMetrics {
	items := &agentMetrics{
		up: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_up",
			Help: "Whether the OpsHub agent process is running.",
		}),
		reportTS: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_last_report_timestamp_seconds",
			Help: "Unix timestamp of the last successful report.",
		}),
		cpuUsage: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_cpu_usage_percent",
			Help: "CPU usage percent.",
		}),
		load1: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_load1",
			Help: "1 minute load average.",
		}),
		load5: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_load5",
			Help: "5 minute load average.",
		}),
		load15: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_load15",
			Help: "15 minute load average.",
		}),
		memoryTotal: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_memory_total_bytes",
			Help: "Total memory bytes.",
		}),
		memoryUsed: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_memory_used_bytes",
			Help: "Used memory bytes.",
		}),
		memoryAvailable: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_memory_available_bytes",
			Help: "Available memory bytes.",
		}),
		memoryUsage: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_memory_usage_percent",
			Help: "Memory usage percent.",
		}),
		memoryAvailablePct: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_memory_available_percent",
			Help: "Available memory percent.",
		}),
		swapUsage: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_swap_usage_percent",
			Help: "Swap usage percent.",
		}),
		cpuSeconds: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_cpu_seconds_total",
			Help: "CPU seconds by mode since boot.",
		}, []string{"mode"}),
		diskUsage: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_usage_percent",
			Help: "Disk usage percent by mount point.",
		}, []string{"mount_point", "device"}),
		diskTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_total_bytes",
			Help: "Disk total bytes by mount point.",
		}, []string{"mount_point", "device"}),
		diskUsed: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_used_bytes",
			Help: "Disk used bytes by mount point.",
		}, []string{"mount_point", "device"}),
		filesystemFilesTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_filesystem_files_total",
			Help: "Filesystem inode total by mount point.",
		}, []string{"mount_point", "device", "fstype"}),
		filesystemFilesFree: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_filesystem_files_free",
			Help: "Filesystem inode free by mount point.",
		}, []string{"mount_point", "device", "fstype"}),
		filesystemFilesUsed: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_filesystem_files_used",
			Help: "Filesystem inode used by mount point.",
		}, []string{"mount_point", "device", "fstype"}),
		filesystemReadonly: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_filesystem_readonly",
			Help: "Filesystem readonly state, 1 means readonly.",
		}, []string{"mount_point", "device", "fstype"}),
		filesystemInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_filesystem_info",
			Help: "Filesystem static information.",
		}, []string{"mount_point", "device", "fstype"}),
		networkRecv: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_network_receive_bytes_total",
			Help: "Network receive bytes by interface since boot.",
		}, []string{"interface"}),
		networkSend: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_network_transmit_bytes_total",
			Help: "Network transmit bytes by interface since boot.",
		}, []string{"interface"}),
		networkErrorsRecv: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_network_receive_errors_total",
			Help: "Network receive errors by interface since boot.",
		}, []string{"interface"}),
		networkErrorsSent: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_network_transmit_errors_total",
			Help: "Network transmit errors by interface since boot.",
		}, []string{"interface"}),
		networkDropRecv: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_network_receive_drops_total",
			Help: "Network receive drops by interface since boot.",
		}, []string{"interface"}),
		networkDropSent: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_network_transmit_drops_total",
			Help: "Network transmit drops by interface since boot.",
		}, []string{"interface"}),
		pressureIOSome: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_pressure_io_some_ratio",
			Help: "Linux PSI IO some pressure ratio by window.",
		}, []string{"window"}),
		pressureIOFull: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_pressure_io_full_ratio",
			Help: "Linux PSI IO full pressure ratio by window.",
		}, []string{"window"}),
		diskReadBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_read_bytes_total",
			Help: "Disk read bytes by device since boot.",
		}, []string{"device"}),
		diskWriteBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_write_bytes_total",
			Help: "Disk write bytes by device since boot.",
		}, []string{"device"}),
		diskReads: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_reads_completed_total",
			Help: "Disk reads completed by device since boot.",
		}, []string{"device"}),
		diskWrites: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_writes_completed_total",
			Help: "Disk writes completed by device since boot.",
		}, []string{"device"}),
		diskReadTime: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_read_time_seconds_total",
			Help: "Disk read time seconds by device since boot.",
		}, []string{"device"}),
		diskWriteTime: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_write_time_seconds_total",
			Help: "Disk write time seconds by device since boot.",
		}, []string{"device"}),
		diskIOTime: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_io_time_seconds_total",
			Help: "Disk IO time seconds by device since boot.",
		}, []string{"device"}),
		diskWeightedIOTime: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_io_weighted_time_seconds_total",
			Help: "Disk weighted IO time seconds by device since boot.",
		}, []string{"device"}),
		diskInFlight: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_io_in_flight",
			Help: "Disk in-flight IO count by device.",
		}, []string{"device"}),
		diskDeviceInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_device_info",
			Help: "Disk device static information.",
		}, []string{"device", "rotational", "type"}),
		diskHealth: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_health",
			Help: "Disk health state, 1 means healthy.",
		}, []string{"device", "type"}),
		diskTemperature: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_temperature_celsius",
			Help: "Disk temperature in Celsius.",
		}, []string{"device", "type"}),
		diskMediaErrors: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_media_errors_total",
			Help: "Disk media errors by device.",
		}, []string{"device", "type"}),
		diskCriticalWarning: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_disk_critical_warning",
			Help: "Disk critical warning bitfield or count by device.",
		}, []string{"device", "type"}),
		processCPU: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_top_process_cpu_percent",
			Help: "CPU usage percent of top processes, capped by rank.",
		}, []string{"rank", "process_name"}),
		processMemory: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_top_process_memory_percent",
			Help: "Memory usage percent of top processes, capped by rank.",
		}, []string{"rank", "process_name"}),
		portListening: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_port_listening",
			Help: "Listening ports exposed by the host.",
		}, []string{"port", "protocol", "process_name"}),
		processWatchCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_process_watch_count",
			Help: "Matched process count for configured low-cardinality watches.",
		}, []string{"watch_id"}),
		processWatchCPU: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_process_watch_cpu_percent",
			Help: "Maximum CPU percent among matched processes for configured watches.",
		}, []string{"watch_id"}),
		processWatchMemory: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_process_watch_memory_percent",
			Help: "Maximum memory percent among matched processes for configured watches.",
		}, []string{"watch_id"}),
		processWatchRestart: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_process_watch_restarted",
			Help: "Configured process watch restart state, 1 means restarted in this sample.",
		}, []string{"watch_id"}),
		portWatchState: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_port_watch_state",
			Help: "Configured port watch state, 1 means listening and 0 means missing.",
		}, []string{"watch_id"}),
		httpWatchState: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_http_watch_state",
			Help: "Configured HTTP watch state, 1 means healthy.",
		}, []string{"watch_id"}),
		httpWatchLatency: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_http_watch_latency_milliseconds",
			Help: "Configured HTTP watch latency in milliseconds.",
		}, []string{"watch_id"}),
		jvmHeapUsage: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_heap_usage_percent",
			Help: "Configured JVM HTTP watch heap usage percent.",
		}, []string{"watch_id"}),
		jvmNonHeapUsage: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_non_heap_usage_percent",
			Help: "Configured JVM HTTP watch non-heap usage percent.",
		}, []string{"watch_id"}),
		jvmThreadCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_thread_count",
			Help: "Configured JVM HTTP watch thread count.",
		}, []string{"watch_id"}),
		jvmGCCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_gc_collection_count_total",
			Help: "Configured JVM HTTP watch GC collection count.",
		}, []string{"watch_id"}),
		jvmGCTime: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_gc_collection_time_seconds_total",
			Help: "Configured JVM HTTP watch GC collection time seconds.",
		}, []string{"watch_id"}),
		jvmClassesLoaded: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_classes_loaded",
			Help: "Configured JVM HTTP watch loaded class count.",
		}, []string{"watch_id"}),
		jvmClassesUnloaded: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opshub_agent_jvm_classes_unloaded_total",
			Help: "Configured JVM HTTP watch unloaded class count total.",
		}, []string{"watch_id"}),
		processCount: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_process_count",
			Help: "Process count reported by the agent.",
		}),
		listenPortInfo: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opshub_agent_listen_port",
			Help: "Listen port exposed by the agent.",
		}),
	}

	prometheus.MustRegister(
		items.up,
		items.reportTS,
		items.cpuUsage,
		items.load1,
		items.load5,
		items.load15,
		items.memoryTotal,
		items.memoryUsed,
		items.memoryAvailable,
		items.memoryUsage,
		items.memoryAvailablePct,
		items.swapUsage,
		items.cpuSeconds,
		items.diskUsage,
		items.diskTotal,
		items.diskUsed,
		items.filesystemFilesTotal,
		items.filesystemFilesFree,
		items.filesystemFilesUsed,
		items.filesystemReadonly,
		items.filesystemInfo,
		items.networkRecv,
		items.networkSend,
		items.networkErrorsRecv,
		items.networkErrorsSent,
		items.networkDropRecv,
		items.networkDropSent,
		items.pressureIOSome,
		items.pressureIOFull,
		items.diskReadBytes,
		items.diskWriteBytes,
		items.diskReads,
		items.diskWrites,
		items.diskReadTime,
		items.diskWriteTime,
		items.diskIOTime,
		items.diskWeightedIOTime,
		items.diskInFlight,
		items.diskDeviceInfo,
		items.diskHealth,
		items.diskTemperature,
		items.diskMediaErrors,
		items.diskCriticalWarning,
		items.processCPU,
		items.processMemory,
		items.portListening,
		items.processWatchCount,
		items.processWatchCPU,
		items.processWatchMemory,
		items.processWatchRestart,
		items.portWatchState,
		items.httpWatchState,
		items.httpWatchLatency,
		items.jvmHeapUsage,
		items.jvmNonHeapUsage,
		items.jvmThreadCount,
		items.jvmGCCount,
		items.jvmGCTime,
		items.jvmClassesLoaded,
		items.jvmClassesUnloaded,
		items.processCount,
		items.listenPortInfo,
	)

	items.up.Set(1)
	return items
}

func (a *agentApp) serveMetrics(ctx context.Context) (<-chan error, error) {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/api/v1/availability/probe", a.requireAgentAuth(a.handleAvailabilityProbe))
	mux.HandleFunc("/api/v1/snapshot", a.requireAgentAuth(a.handleSnapshot))
	mux.HandleFunc("/snapshot", a.requireAgentAuth(a.handleSnapshot))
	mux.HandleFunc("/api/v1/processes/preview", a.requireAgentAuth(a.handleProcessPreview))
	mux.HandleFunc(agentprocess.SnapshotPath, a.requireAgentAuth(a.handleProcessSnapshot))
	mux.HandleFunc("/files", a.requireAgentAuth(a.handleFiles))
	mux.HandleFunc("/files/upload", a.requireAgentAuth(a.handleFileUpload))
	mux.HandleFunc("/files/capabilities", a.requireAgentAuth(a.handleFileCapabilities))
	mux.HandleFunc("/files/transfers/", a.requireAgentAuth(a.handleFileTransfer))
	mux.HandleFunc("/files/download", a.requireAgentAuth(a.handleFileDownload))

	listener, err := net.Listen("tcp", a.cfg.ListenAddr)
	if err != nil {
		return nil, err
	}

	server := &http.Server{
		Addr:              a.cfg.ListenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	go func() {
		defer close(errCh)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	return errCh, nil
}

func (a *agentApp) requireAgentAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if extractBearerToken(r.Header.Get("Authorization")) != strings.TrimSpace(a.cfg.AccessToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (a *agentApp) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	payload, err := collectPayload(r.Context(), a.cfg, a.httpClient)
	if err != nil {
		http.Error(w, fmt.Sprintf("collect snapshot failed: %v", err), http.StatusInternalServerError)
		return
	}

	a.updateMetrics(payload)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func (a *agentApp) handleFiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.handleFileList(w, r)
	case http.MethodDelete:
		a.handleFileDelete(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *agentApp) handleFileList(w http.ResponseWriter, r *http.Request) {
	requestPath := strings.TrimSpace(r.URL.Query().Get("path"))
	fullPath, isRoot, err := resolveAgentRequestedPath(requestPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var entries []*fileEntry
	if runtime.GOOS == "windows" && isRoot {
		entries, err = listWindowsDriveEntries()
	} else {
		entries, err = listLocalFileEntries(fullPath)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(entries)
}

func (a *agentApp) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	requestPath := strings.TrimSpace(r.URL.Query().Get("path"))
	fullPath, isRoot, err := resolveAgentRequestedPath(requestPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if runtime.GOOS == "windows" && isRoot {
		http.Error(w, "请指定具体文件路径", http.StatusBadRequest)
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("读取文件信息失败: %v", err), http.StatusBadRequest)
		return
	}
	if info.IsDir() {
		http.Error(w, "暂不支持下载目录", http.StatusBadRequest)
		return
	}

	file, err := os.Open(fullPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("打开文件失败: %v", err), http.StatusInternalServerError)
		return
	}
	defer file.Close()

	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UTC().UnixNano()))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(fullPath)))
	http.ServeContent(w, r, filepath.Base(fullPath), info.ModTime(), file)
}

func (a *agentApp) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	requestPath := strings.TrimSpace(r.URL.Query().Get("path"))
	fullPath, isRoot, err := resolveAgentRequestedPath(requestPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if runtime.GOOS == "windows" && isRoot {
		http.Error(w, "请指定具体文件路径", http.StatusBadRequest)
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("读取文件信息失败: %v", err), http.StatusBadRequest)
		return
	}
	if info.IsDir() {
		http.Error(w, "当前版本仅支持删除文件", http.StatusBadRequest)
		return
	}

	if err := os.Remove(fullPath); err != nil {
		http.Error(w, fmt.Sprintf("删除文件失败: %v", err), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func resolveAgentRequestedPath(requestPath string) (string, bool, error) {
	if runtime.GOOS == "windows" {
		normalized := normalizeWindowsAgentPath(requestPath)
		if normalized == "" {
			return "", true, nil
		}
		if !isWindowsAbsolutePath(normalized) {
			return "", false, fmt.Errorf("Windows 文件路径必须是绝对路径")
		}
		return normalized, false, nil
	}

	normalized := strings.TrimSpace(requestPath)
	if normalized == "" {
		normalized = "/"
	}
	normalized = filepath.Clean(normalized)
	if !filepath.IsAbs(normalized) {
		return "", false, fmt.Errorf("文件路径必须是绝对路径")
	}
	return normalized, false, nil
}

func normalizeWindowsAgentPath(path string) string {
	path = strings.TrimSpace(strings.ReplaceAll(path, "/", `\`))
	if path == "" {
		return ""
	}
	if len(path) == 2 && path[1] == ':' {
		return path + `\`
	}
	if len(path) >= 3 && path[1] == ':' && path[2] != '\\' {
		return path[:2] + `\` + path[2:]
	}
	return filepath.Clean(path)
}

func isWindowsAbsolutePath(path string) bool {
	return len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/')
}

func listWindowsDriveEntries() ([]*fileEntry, error) {
	entries := make([]*fileEntry, 0, 8)
	for drive := 'A'; drive <= 'Z'; drive++ {
		drivePath := fmt.Sprintf("%c:\\", drive)
		info, err := os.Stat(drivePath)
		if err != nil || !info.IsDir() {
			continue
		}

		modTime := ""
		if !info.ModTime().IsZero() {
			modTime = info.ModTime().Format("2006-01-02 15:04:05")
		}

		entries = append(entries, &fileEntry{
			Name:    fmt.Sprintf("%c:", drive),
			Path:    drivePath,
			Size:    0,
			Mode:    "drive",
			IsDir:   true,
			ModTime: modTime,
		})
	}
	return entries, nil
}

func listLocalFileEntries(directory string) ([]*fileEntry, error) {
	info, err := os.Stat(directory)
	if err != nil {
		return nil, fmt.Errorf("访问目录失败: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("路径不是目录: %s", directory)
	}

	items, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("读取目录失败: %w", err)
	}

	entries := make([]*fileEntry, 0, len(items))
	for _, item := range items {
		itemInfo, err := item.Info()
		if err != nil {
			continue
		}

		entries = append(entries, &fileEntry{
			Name:    item.Name(),
			Path:    filepath.Join(directory, item.Name()),
			Size:    itemInfo.Size(),
			Mode:    itemInfo.Mode().String(),
			IsDir:   item.IsDir(),
			ModTime: itemInfo.ModTime().Format("2006-01-02 15:04:05"),
		})
	}

	return entries, nil
}

func extractBearerToken(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(header), "bearer ") {
		return strings.TrimSpace(header[7:])
	}
	return header
}

func (a *agentApp) run(ctx context.Context) {
	if dedicatedDatabaseRunner(a.cfg) {
		// Archiver identity is authenticated by its own protocol, not the host
		// registration API. Keep the service and archiver running without a fake
		// host report every minute (and without collecting host payloads).
		<-ctx.Done()
		return
	}
	a.reportOnce(ctx)

	ticker := time.NewTicker(time.Duration(a.cfg.IntervalSeconds) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.reportOnce(ctx)
		}
	}
}

func (a *agentApp) reportOnce(ctx context.Context) {
	payload, err := a.collectPayload(ctx)
	if err != nil {
		log.Printf("collect payload: %v", err)
		return
	}

	if err := a.sendReport(ctx, payload); err != nil {
		log.Printf("send report: %v", err)
		return
	}

	a.updateMetrics(payload)
}

func (a *agentApp) collectPayload(ctx context.Context) (*reportPayload, error) {
	return collectPayloadWithWatchState(ctx, a.cfg, a.httpClient, a.watchStates, &a.watchStateMu)
}

func collectPayload(ctx context.Context, cfg *agentConfig, httpClient *http.Client) (*reportPayload, error) {
	return collectPayloadWithWatchState(ctx, cfg, httpClient, nil, nil)
}

func collectPayloadWithWatchState(ctx context.Context, cfg *agentConfig, httpClient *http.Client, watchStates map[string]watchRuntimeState, watchStateMu *sync.Mutex) (*reportPayload, error) {
	info, err := host.InfoWithContext(ctx)
	if err != nil {
		return nil, err
	}

	cpuItems, err := cpu.InfoWithContext(ctx)
	if err != nil {
		return nil, err
	}
	topIOStartedAt := time.Now()
	topIOBefore := collectProcessIOSamples(ctx)
	cpuPercent, err := cpu.PercentWithContext(ctx, time.Second, false)
	if err != nil {
		return nil, err
	}

	memory, err := collector.CollectLocalMemory(ctx)
	if err != nil {
		return nil, err
	}

	privateIPs, interfacePublicIPs, interfaces, err := collector.CollectLocalInterfaces()
	if err != nil {
		return nil, err
	}
	publicIPs, publicNetwork := collectPublicNetwork(ctx, cfg.ReportURL, httpClient, interfacePublicIPs)
	loadAvg := collectLoad(ctx)
	networkIO := collectNetworkIO(ctx)
	pressureIO := collectPressureIO()
	diskIO := collectDiskIO(ctx)
	disks := collector.CollectLocalDisks(ctx)
	cpuSeconds := collectCPUTimes(ctx)
	diskDevices := collectDiskDevices(disks, diskIO)
	diskHealth := collectDiskHealth(ctx, diskDevices)
	processes := collectProcesses(ctx)
	topIO := buildTopIOProcesses(topIOBefore, collectProcessIOSamples(ctx), time.Since(topIOStartedAt), maxTopIOProcesses)
	processes = mergeTopIOProcesses(processes, topIO, maxTopProcesses)
	ports := collectListeningPorts(ctx)
	watchResults := collectWatchResults(ctx, cfg.Watches, ports, httpClient, watchStates, watchStateMu)
	machineIdentity := detectMachineIdentity(ctx)

	payload := &reportPayload{
		Version:         cfg.Version,
		Hostname:        info.Hostname,
		OS:              strings.TrimSpace(strings.Join([]string{info.Platform, info.PlatformVersion}, " ")),
		Kernel:          info.KernelVersion,
		Arch:            info.KernelArch,
		Uptime:          collector.FormatUptime(info.Uptime),
		ListenPort:      extractListenPort(cfg.ListenAddr),
		PrivateIPs:      privateIPs,
		PublicIPs:       publicIPs,
		PublicNetwork:   publicNetwork,
		Interfaces:      interfaces,
		Load:            loadAvg,
		Network:         networkIO,
		PressureIO:      pressureIO,
		DiskIO:          diskIO,
		CPUSeconds:      cpuSeconds,
		Disk:            disks,
		DiskDevices:     diskDevices,
		DiskHealth:      diskHealth,
		TopProcesses:    processes,
		ListeningPorts:  ports,
		WatchResults:    watchResults,
		MachineIdentity: machineIdentity,
		ConfigSummary: configSummary{
			OSRelease:        strings.TrimSpace(strings.Join([]string{info.Platform, info.PlatformFamily, info.PlatformVersion}, " ")),
			Kernel:           info.KernelVersion,
			Arch:             info.KernelArch,
			Timezone:         time.Now().Location().String(),
			ServiceManager:   detectServiceManager(),
			ContainerRuntime: detectContainerRuntime(),
			Mounts:           collectMounts(disks),
			DiskHealth:       diskHealth,
			AgentVersion:     cfg.Version,
		},
	}

	payload.CPU = collector.LocalCPUInfo(ctx, cpuItems, cpuPercent)
	payload.Memory = memory

	if strings.TrimSpace(payload.OS) == "" {
		payload.OS = info.OS
	}
	if strings.TrimSpace(payload.Arch) == "" {
		payload.Arch = info.KernelArch
	}

	return payload, nil
}

func resolveAgentEchoURL(reportURL string) string {
	reportURL = strings.TrimSpace(reportURL)
	if reportURL == "" {
		return ""
	}

	parsed, err := url.Parse(reportURL)
	if err != nil {
		return ""
	}

	if strings.HasSuffix(parsed.Path, "/report") {
		parsed.Path = strings.TrimSuffix(parsed.Path, "/report") + "/echo-ip"
	} else {
		parsed.Path = strings.TrimRight(parsed.Path, "/") + "/echo-ip"
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func queryObservedPublicIP(ctx context.Context, httpClient *http.Client, endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", errors.New("empty endpoint")
	}

	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.8")

	client := httpClient
	if baseTransport, ok := http.DefaultTransport.(*http.Transport); ok {
		directTransport := baseTransport.Clone()
		directTransport.Proxy = nil
		client = &http.Client{
			Timeout:   5 * time.Second,
			Transport: directTransport,
		}
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return "", err
	}

	return extractObservedPublicIP(data), nil
}

func extractObservedPublicIP(data []byte) string {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return ""
	}

	if strings.HasPrefix(text, "{") {
		var payload struct {
			ObservedIP string `json:"observedIp"`
			IP         string `json:"ip"`
		}
		if err := json.Unmarshal([]byte(text), &payload); err == nil {
			if ip := normalizeObservedPublicIP(payload.ObservedIP); ip != "" {
				return ip
			}
			if ip := normalizeObservedPublicIP(payload.IP); ip != "" {
				return ip
			}
		}
	}

	return normalizeObservedPublicIP(text)
}

func appendUniquePublicIP(items []string, candidate string) []string {
	candidate = normalizeObservedPublicIP(candidate)
	if candidate == "" {
		return items
	}
	for _, existing := range items {
		if existing == candidate {
			return items
		}
	}
	return append(items, candidate)
}

func normalizeObservedPublicIP(candidate string) string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(candidate); err == nil {
		candidate = host
	}
	candidate = strings.Trim(candidate, "[]")

	ip := net.ParseIP(candidate)
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return ""
	}
	return ip.String()
}

func collectLoad(ctx context.Context) loadInfo {
	avg, err := load.AvgWithContext(ctx)
	if err != nil || avg == nil {
		return loadInfo{}
	}
	return loadInfo{
		Load1:  avg.Load1,
		Load5:  avg.Load5,
		Load15: avg.Load15,
	}
}

func collectCPUTimes(ctx context.Context) []cpuTimeInfo {
	stats, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(stats) == 0 {
		return nil
	}
	stat := stats[0]
	items := []cpuTimeInfo{
		{Mode: "user", Seconds: stat.User},
		{Mode: "system", Seconds: stat.System},
		{Mode: "idle", Seconds: stat.Idle},
		{Mode: "nice", Seconds: stat.Nice},
		{Mode: "iowait", Seconds: stat.Iowait},
		{Mode: "irq", Seconds: stat.Irq},
		{Mode: "softirq", Seconds: stat.Softirq},
		{Mode: "steal", Seconds: stat.Steal},
		{Mode: "guest", Seconds: stat.Guest},
		{Mode: "guest_nice", Seconds: stat.GuestNice},
	}

	result := make([]cpuTimeInfo, 0, len(items))
	for _, item := range items {
		if item.Mode == "" || item.Seconds < 0 {
			continue
		}
		result = append(result, item)
	}
	return result
}

func collectNetworkIO(ctx context.Context) []networkIOInfo {
	stats, err := gnet.IOCountersWithContext(ctx, true)
	if err != nil {
		return nil
	}

	items := make([]networkIOInfo, 0, len(stats))
	for _, stat := range stats {
		item := buildNetworkIOInfo(stat)
		if shouldIgnoreMetricInterface(item.Name) {
			continue
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Name < items[j].Name
	})
	return items
}

func buildNetworkIOInfo(stat gnet.IOCountersStat) networkIOInfo {
	return networkIOInfo{
		Name:       strings.TrimSpace(stat.Name),
		BytesRecv:  stat.BytesRecv,
		BytesSent:  stat.BytesSent,
		ErrorsRecv: stat.Errin,
		ErrorsSent: stat.Errout,
		DropRecv:   stat.Dropin,
		DropSent:   stat.Dropout,
	}
}

func collectPressureIO() []pressureIOInfo {
	if runtime.GOOS != "linux" {
		return nil
	}
	data, err := os.ReadFile("/proc/pressure/io")
	if err != nil {
		return nil
	}
	return parsePressureIO(data)
}

func parsePressureIO(data []byte) []pressureIOInfo {
	items := make([]pressureIOInfo, 0, 6)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		pressureType := strings.TrimSpace(fields[0])
		if pressureType != "some" && pressureType != "full" {
			continue
		}
		for _, field := range fields[1:] {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			window := ""
			switch key {
			case "avg10":
				window = "10s"
			case "avg60":
				window = "60s"
			case "avg300":
				window = "300s"
			default:
				continue
			}
			percent, err := strconv.ParseFloat(value, 64)
			if err != nil {
				continue
			}
			items = append(items, pressureIOInfo{
				Type:   pressureType,
				Window: window,
				Ratio:  percent / 100,
			})
		}
	}
	return items
}

func collectDiskIO(ctx context.Context) []diskIOInfo {
	stats, err := disk.IOCountersWithContext(ctx)
	if err != nil {
		return nil
	}

	items := make([]diskIOInfo, 0, len(stats))
	for device, stat := range stats {
		name := strings.TrimSpace(device)
		if shouldIgnoreDiskIODevice(name) {
			continue
		}
		items = append(items, buildDiskIOInfo(name, stat))
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Device < items[j].Device
	})
	return items
}

func buildDiskIOInfo(name string, stat disk.IOCountersStat) diskIOInfo {
	return diskIOInfo{
		Device:                strings.TrimSpace(name),
		ReadBytes:             stat.ReadBytes,
		WriteBytes:            stat.WriteBytes,
		ReadCount:             stat.ReadCount,
		WriteCount:            stat.WriteCount,
		ReadTimeSeconds:       diskCounterMillisecondsToSeconds(stat.ReadTime),
		WriteTimeSeconds:      diskCounterMillisecondsToSeconds(stat.WriteTime),
		IOTimeSeconds:         diskCounterMillisecondsToSeconds(stat.IoTime),
		WeightedIOTimeSeconds: diskCounterMillisecondsToSeconds(stat.WeightedIO),
		InFlight:              stat.IopsInProgress,
	}
}

func diskCounterMillisecondsToSeconds(value uint64) float64 {
	return float64(value) / 1000
}

func filesystemMetricLabels(item diskInfo) prometheus.Labels {
	return prometheus.Labels{
		"mount_point": item.MountPoint,
		"device":      item.Device,
		"fstype":      sanitizeMetricLabel(item.Fstype, "unknown"),
	}
}

func collectDiskDevices(disks []diskInfo, diskIO []diskIOInfo) []diskDeviceInfo {
	if runtime.GOOS != "linux" {
		return nil
	}

	allowed := buildMountedDiskIODeviceSet(disks)
	seen := make(map[string]struct{})
	items := make([]diskDeviceInfo, 0, len(diskIO))
	for _, item := range diskIO {
		device := normalizeMetricDiskDeviceName(item.Device)
		if device == "" || shouldIgnoreDiskIODevice(device) {
			continue
		}
		if len(allowed) > 0 {
			if _, ok := allowed[device]; !ok {
				continue
			}
		}
		if _, ok := seen[device]; ok {
			continue
		}
		seen[device] = struct{}{}
		rotational, ok := readLinuxDiskRotational(device)
		rotationalLabel := "unknown"
		rotationalPtr := (*bool)(nil)
		if ok {
			rotationalPtr = &rotational
			rotationalLabel = strconv.FormatBool(rotational)
		}
		items = append(items, diskDeviceInfo{
			Device:     device,
			Rotational: rotationalLabel,
			Type:       classifyLinuxDiskDeviceType(device, rotationalPtr),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Device < items[j].Device
	})
	return items
}

func collectDiskHealth(ctx context.Context, devices []diskDeviceInfo) []diskHealthInfo {
	if runtime.GOOS != "linux" || len(devices) == 0 {
		return nil
	}

	smartctlPath, smartctlErr := exec.LookPath("smartctl")
	smartctlOK := smartctlErr == nil
	nvmePath, nvmeErr := exec.LookPath("nvme")
	nvmeOK := nvmeErr == nil
	if !smartctlOK && !nvmeOK {
		return nil
	}

	items := make([]diskHealthInfo, 0, len(devices))
	for _, device := range devices {
		name := normalizeMetricDiskDeviceName(device.Device)
		if name == "" || shouldIgnoreDiskIODevice(name) {
			continue
		}
		path := "/dev/" + name
		var item diskHealthInfo
		var ok bool
		if strings.EqualFold(device.Type, "nvme") && nvmeOK {
			item, ok = collectNVMeHealth(ctx, nvmePath, name, path)
		}
		if !ok && smartctlOK {
			item, ok = collectSmartctlHealth(ctx, smartctlPath, name, path)
		}
		if !ok {
			continue
		}
		item.Type = defaultString(device.Type, item.Type)
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Device < items[j].Device
	})
	return items
}

func collectSmartctlHealth(ctx context.Context, binary, deviceName, devicePath string) (diskHealthInfo, bool) {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, _ := exec.CommandContext(cmdCtx, binary, "-a", "-j", devicePath).Output()
	if len(output) == 0 {
		return diskHealthInfo{}, false
	}
	return parseSmartctlHealthJSON(deviceName, output)
}

func collectNVMeHealth(ctx context.Context, binary, deviceName, devicePath string) (diskHealthInfo, bool) {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, _ := exec.CommandContext(cmdCtx, binary, "smart-log", "-o", "json", devicePath).Output()
	if len(output) == 0 {
		return diskHealthInfo{}, false
	}
	return parseNVMeHealthJSON(deviceName, output)
}

func parseSmartctlHealthJSON(device string, data []byte) (diskHealthInfo, bool) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return diskHealthInfo{}, false
	}

	item := diskHealthInfo{
		Device:    normalizeMetricDiskDeviceName(device),
		Available: true,
		Type:      "unknown",
		Healthy:   true,
	}
	seen := false
	if status := jsonObject(raw["smart_status"]); status != nil {
		if passed, ok := jsonBool(status["passed"]); ok {
			item.Healthy = passed
			seen = true
		}
	}
	if temp := jsonObject(raw["temperature"]); temp != nil {
		if value, ok := jsonFloat(temp["current"]); ok {
			item.TemperatureCelsius = value
			seen = true
		}
	}
	if nvme := jsonObject(raw["nvme_smart_health_information_log"]); nvme != nil {
		if value, ok := jsonUint64(nvme["media_errors"]); ok {
			item.MediaErrors = value
			seen = true
		}
		if value, ok := jsonUint64(nvme["critical_warning"]); ok {
			item.CriticalWarning = value
			item.Healthy = item.Healthy && value == 0
			seen = true
		}
		item.Type = "nvme"
	}
	if item.Device == "" || !seen {
		return diskHealthInfo{}, false
	}
	return item, true
}

func parseNVMeHealthJSON(device string, data []byte) (diskHealthInfo, bool) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return diskHealthInfo{}, false
	}

	item := diskHealthInfo{
		Device:    normalizeMetricDiskDeviceName(device),
		Available: true,
		Type:      "nvme",
		Healthy:   true,
	}
	seen := false
	if value, ok := jsonUint64(raw["critical_warning"]); ok {
		item.CriticalWarning = value
		item.Healthy = value == 0
		seen = true
	}
	if value, ok := jsonFloat(raw["temperature"]); ok {
		if value > 200 {
			value -= 273
		}
		item.TemperatureCelsius = math.Round(value)
		seen = true
	}
	if value, ok := jsonUint64(raw["media_errors"]); ok {
		item.MediaErrors = value
		seen = true
	}
	if item.Device == "" || !seen {
		return diskHealthInfo{}, false
	}
	return item, true
}

func jsonObject(value any) map[string]any {
	if item, ok := value.(map[string]any); ok {
		return item
	}
	return nil
}

func jsonBool(value any) (bool, bool) {
	if item, ok := value.(bool); ok {
		return item, true
	}
	return false, false
}

func jsonFloat(value any) (float64, bool) {
	switch item := value.(type) {
	case float64:
		return item, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(item), 64)
		if err == nil {
			return parsed, true
		}
	case json.Number:
		parsed, err := item.Float64()
		if err == nil {
			return parsed, true
		}
	}
	return 0, false
}

func jsonUint64(value any) (uint64, bool) {
	switch item := value.(type) {
	case float64:
		if item < 0 {
			return 0, false
		}
		return uint64(item), true
	case string:
		parsed, err := strconv.ParseUint(strings.TrimSpace(item), 10, 64)
		if err == nil {
			return parsed, true
		}
	case json.Number:
		parsed, err := strconv.ParseUint(item.String(), 10, 64)
		if err == nil {
			return parsed, true
		}
	}
	return 0, false
}

func collectProcessIOSamples(ctx context.Context) map[int]processIOSample {
	if runtime.GOOS != "linux" {
		return nil
	}
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil
	}

	items := make(map[int]processIOSample, len(ps))
	for _, proc := range ps {
		if proc == nil || proc.Pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(int(proc.Pid)), "io"))
		if err != nil {
			continue
		}
		stats, ok := parseLinuxProcessIOStats(data)
		if !ok {
			continue
		}
		name, _ := proc.NameWithContext(ctx)
		cmdline, _ := proc.CmdlineWithContext(ctx)
		stats.PID = int(proc.Pid)
		stats.Name = strings.TrimSpace(name)
		stats.Command = strings.TrimSpace(cmdline)
		items[stats.PID] = stats
	}
	return items
}

func parseLinuxProcessIOStats(data []byte) (processIOSample, bool) {
	var sample processIOSample
	seen := false
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		counter, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(key) {
		case "read_bytes":
			sample.ReadBytes = counter
			seen = true
		case "write_bytes":
			sample.WriteBytes = counter
			seen = true
		case "syscr":
			sample.ReadOps = counter
			seen = true
		case "syscw":
			sample.WriteOps = counter
			seen = true
		}
	}
	return sample, seen
}

func buildTopIOProcesses(before, after map[int]processIOSample, elapsed time.Duration, limit int) []topIOProcessInfo {
	if elapsed <= 0 || limit <= 0 || len(before) == 0 || len(after) == 0 {
		return nil
	}
	seconds := elapsed.Seconds()
	items := make([]topIOProcessInfo, 0, minInt(len(before), len(after)))
	for pid, next := range after {
		prev, ok := before[pid]
		if !ok {
			continue
		}
		readBytesRate := counterRate(prev.ReadBytes, next.ReadBytes, seconds)
		writeBytesRate := counterRate(prev.WriteBytes, next.WriteBytes, seconds)
		readOpsRate := counterRate(prev.ReadOps, next.ReadOps, seconds)
		writeOpsRate := counterRate(prev.WriteOps, next.WriteOps, seconds)
		if readBytesRate <= 0 && writeBytesRate <= 0 && readOpsRate <= 0 && writeOpsRate <= 0 {
			continue
		}
		name := firstNonEmptyString(next.Name, prev.Name)
		command := firstNonEmptyString(next.Command, prev.Command)
		items = append(items, topIOProcessInfo{
			PID:            pid,
			Name:           strings.TrimSpace(name),
			DisplayName:    buildProcessDisplayName(name, command),
			Command:        sanitizeProcessCommand(command),
			ReadBytesRate:  readBytesRate,
			WriteBytesRate: writeBytesRate,
			ReadOpsRate:    readOpsRate,
			WriteOpsRate:   writeOpsRate,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		leftBytes := items[i].ReadBytesRate + items[i].WriteBytesRate
		rightBytes := items[j].ReadBytesRate + items[j].WriteBytesRate
		if leftBytes == rightBytes {
			leftOps := items[i].ReadOpsRate + items[i].WriteOpsRate
			rightOps := items[j].ReadOpsRate + items[j].WriteOpsRate
			if leftOps == rightOps {
				return items[i].PID < items[j].PID
			}
			return leftOps > rightOps
		}
		return leftBytes > rightBytes
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func mergeTopIOProcesses(processes []processInfo, topIO []topIOProcessInfo, limit int) []processInfo {
	if limit <= 0 {
		return nil
	}
	merged := make([]processInfo, 0, minInt(limit, len(processes)+len(topIO)))
	indexByPID := make(map[int]int, len(processes))
	for _, item := range processes {
		if len(merged) >= limit {
			break
		}
		merged = append(merged, item)
		indexByPID[item.PID] = len(merged) - 1
	}
	for _, item := range topIO {
		if idx, ok := indexByPID[item.PID]; ok {
			merged[idx].ReadBytesRate = item.ReadBytesRate
			merged[idx].WriteBytesRate = item.WriteBytesRate
			merged[idx].ReadOpsRate = item.ReadOpsRate
			merged[idx].WriteOpsRate = item.WriteOpsRate
			if merged[idx].DisplayName == "" {
				merged[idx].DisplayName = item.DisplayName
			}
			if merged[idx].Command == "" {
				merged[idx].Command = item.Command
			}
			continue
		}
		if len(merged) >= limit {
			continue
		}
		merged = append(merged, processInfo{
			PID:            item.PID,
			Name:           item.Name,
			DisplayName:    item.DisplayName,
			Command:        item.Command,
			ReadBytesRate:  item.ReadBytesRate,
			WriteBytesRate: item.WriteBytesRate,
			ReadOpsRate:    item.ReadOpsRate,
			WriteOpsRate:   item.WriteOpsRate,
		})
		indexByPID[item.PID] = len(merged) - 1
	}
	return merged
}

func counterRate(previous, current uint64, seconds float64) float64 {
	if seconds <= 0 || current < previous {
		return 0
	}
	return float64(current-previous) / seconds
}

func collectProcesses(ctx context.Context) []processInfo {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil
	}

	items := make([]processInfo, 0, len(ps))
	for _, proc := range ps {
		name, _ := proc.NameWithContext(ctx)
		cmdline, _ := proc.CmdlineWithContext(ctx)
		cpuPercent, _ := proc.CPUPercentWithContext(ctx)
		memPercent, _ := proc.MemoryPercentWithContext(ctx)
		displayName := buildProcessDisplayName(name, cmdline)

		items = append(items, processInfo{
			PID:           int(proc.Pid),
			Name:          name,
			DisplayName:   displayName,
			Command:       sanitizeProcessCommand(cmdline),
			CPUPercent:    cpuPercent,
			MemoryPercent: float64(memPercent),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].CPUPercent == items[j].CPUPercent {
			return items[i].MemoryPercent > items[j].MemoryPercent
		}
		return items[i].CPUPercent > items[j].CPUPercent
	})

	if len(items) > maxTopProcesses {
		items = items[:maxTopProcesses]
	}
	return items
}

func collectListeningPorts(ctx context.Context) []portInfo {
	conns, err := gnet.ConnectionsWithContext(ctx, "inet")
	if err != nil {
		return nil
	}

	items := make([]portInfo, 0, len(conns))
	seen := make(map[string]struct{})
	for _, conn := range conns {
		if conn.Status != "LISTEN" || conn.Laddr.Port == 0 {
			continue
		}

		key := fmt.Sprintf("%s:%d:%d", conn.Laddr.IP, conn.Laddr.Port, conn.Pid)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}

		identity := processIdentity{}
		if conn.Pid > 0 {
			if proc, err := process.NewProcessWithContext(ctx, conn.Pid); err == nil {
				name, _ := proc.NameWithContext(ctx)
				cmdline, _ := proc.CmdlineWithContext(ctx)
				identity = buildProcessIdentity(name, cmdline)
			}
		}

		items = append(items, portInfo{
			Protocol:    "tcp",
			Port:        int(conn.Laddr.Port),
			ListenAddr:  conn.Laddr.IP,
			ProcessName: identity.Name,
			DisplayName: identity.DisplayName,
			Command:     identity.Command,
			PID:         int(conn.Pid),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Port == items[j].Port {
			return items[i].PID < items[j].PID
		}
		return items[i].Port < items[j].Port
	})

	if len(items) > 100 {
		items = items[:100]
	}
	return items
}

func buildProcessIdentity(name, cmdline string) processIdentity {
	name = strings.TrimSpace(name)
	return processIdentity{
		Name:        name,
		DisplayName: buildProcessDisplayName(name, cmdline),
		Command:     sanitizeProcessCommand(cmdline),
	}
}

func buildProcessDisplayName(name, cmdline string) string {
	fallback := strings.TrimSpace(name)
	tokens := splitCommandLine(cmdline)
	if !isJavaProcess(fallback, tokens) {
		return fallback
	}

	if appName := javaSpringApplicationName(tokens); appName != "" {
		return appName
	}
	if jarName := javaJarName(tokens); jarName != "" {
		return jarName
	}
	if mainClass := javaMainClass(tokens); mainClass != "" {
		return mainClass
	}
	if fallback != "" {
		return fallback
	}
	return "java"
}

func sanitizeProcessCommand(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = processCommandSensitiveKeyValuePattern.ReplaceAllString(value, `${1}******`)
	value = processCommandSensitiveFlagPattern.ReplaceAllString(value, `${1}******`)
	return truncate(value, maxProcessCommandLength)
}

func splitCommandLine(command string) []string {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	tokens := make([]string, 0, 8)
	var builder strings.Builder
	var quote rune
	flush := func() {
		if builder.Len() == 0 {
			return
		}
		tokens = append(tokens, builder.String())
		builder.Reset()
	}

	for _, r := range command {
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			builder.WriteRune(r)
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			builder.WriteRune(r)
		}
	}
	flush()
	return tokens
}

func isJavaProcess(name string, tokens []string) bool {
	if isJavaExecutableName(name) {
		return true
	}
	if len(tokens) == 0 {
		return false
	}
	return isJavaExecutableName(baseExecutableName(tokens[0]))
}

func isJavaExecutableName(name string) bool {
	name = strings.ToLower(baseExecutableName(strings.TrimSpace(name)))
	return name == "java" || name == "java.exe"
}

func baseExecutableName(value string) string {
	value = strings.ReplaceAll(value, "\\", "/")
	return filepath.Base(value)
}

func javaSpringApplicationName(tokens []string) string {
	for index, token := range tokens {
		for _, prefix := range []string{"-Dspring.application.name=", "--spring.application.name="} {
			if strings.HasPrefix(token, prefix) {
				return cleanDisplayName(strings.TrimPrefix(token, prefix))
			}
		}
		if token == "--spring.application.name" && index+1 < len(tokens) {
			return cleanDisplayName(tokens[index+1])
		}
	}
	return ""
}

func javaJarName(tokens []string) string {
	for index, token := range tokens {
		if token != "-jar" || index+1 >= len(tokens) {
			continue
		}
		return cleanDisplayName(baseExecutableName(tokens[index+1]))
	}
	return ""
}

func javaMainClass(tokens []string) string {
	for index := 1; index < len(tokens); index++ {
		token := tokens[index]
		if token == "-jar" {
			return ""
		}
		if javaOptionConsumesNext(token) {
			index++
			continue
		}
		if strings.HasPrefix(token, "-") {
			continue
		}
		if strings.Contains(token, "/") || strings.Contains(token, "\\") {
			continue
		}
		return cleanDisplayName(token)
	}
	return ""
}

func javaOptionConsumesNext(token string) bool {
	switch token {
	case "-cp", "-classpath", "--class-path", "-p", "--module-path", "--upgrade-module-path":
		return true
	default:
		return false
	}
}

func cleanDisplayName(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, `"'`)
	return value
}

func collectWatchResults(ctx context.Context, watches []agentWatchConfig, ports []portInfo, httpClient *http.Client, watchStates map[string]watchRuntimeState, watchStateMu *sync.Mutex) []watchResult {
	if len(watches) == 0 {
		return nil
	}
	results := make([]watchResult, 0, len(watches))
	for _, watch := range watches {
		watch.Type = strings.ToLower(strings.TrimSpace(watch.Type))
		watch.WatchID = normalizeWatchID(watch)
		switch watch.Type {
		case "process":
			result := collectProcessWatchResult(ctx, watch)
			if watchStateMu != nil {
				watchStateMu.Lock()
				applyProcessWatchRestartState(watchStates, &result, time.Now())
				watchStateMu.Unlock()
			} else {
				applyProcessWatchRestartState(watchStates, &result, time.Now())
			}
			results = append(results, result)
		case "port":
			results = append(results, collectPortWatchResult(watch, ports))
		case "http":
			results = append(results, collectHTTPWatchResult(ctx, watch, httpClient))
		case "jvm_http":
			results = append(results, collectJVMHTTPWatchResult(ctx, watch, httpClient))
		}
	}
	return results
}

func collectProcessWatchResult(ctx context.Context, watch agentWatchConfig) watchResult {
	result := watchResult{
		WatchID: watch.WatchID,
		Type:    "process",
	}
	if strings.TrimSpace(watch.NameRegex) == "" && strings.TrimSpace(watch.CmdlineRegex) == "" {
		result.Message = "process watch requires nameRegex or cmdlineRegex"
		return result
	}

	minCount := watch.MinCount
	if minCount <= 0 {
		minCount = 1
	}
	processes, err := process.ProcessesWithContext(ctx)
	if err != nil {
		result.Message = err.Error()
		return result
	}

	complete := true
	for _, proc := range processes {
		name, nameErr := proc.NameWithContext(ctx)
		cmdline, cmdlineErr := proc.CmdlineWithContext(ctx)
		if (watch.NameRegex != "" && nameErr != nil) || (watch.CmdlineRegex != "" && cmdlineErr != nil) {
			complete = false
		}
		if !matchAgentWatchText(name, watch.NameRegex) || !matchAgentWatchText(cmdline, watch.CmdlineRegex) {
			continue
		}
		cpuPercent, cpuErr := proc.CPUPercentWithContext(ctx)
		memPercent, memErr := proc.MemoryPercentWithContext(ctx)
		if cpuErr != nil || memErr != nil {
			complete = false
		}
		result.Count++
		if cpuPercent > result.CPUPercent {
			result.CPUPercent = cpuPercent
		}
		if float64(memPercent) > result.MemoryPercent {
			result.MemoryPercent = float64(memPercent)
		}
		if result.PID == 0 {
			result.PID = int(proc.Pid)
			result.ProcessName = name
			if startedAt, err := proc.CreateTimeWithContext(ctx); err == nil && startedAt > 0 {
				result.ProcessStartedAt = time.UnixMilli(startedAt).Format("2006-01-02 15:04:05")
			}
		}
	}
	result.Value = float64(result.Count)
	if complete && ctx.Err() == nil {
		result.ProcessConfigHash = agentprocess.PatternKey(watch.NameRegex, watch.CmdlineRegex)
	}
	result.Matched = result.Count >= minCount
	return result
}

func applyProcessWatchRestartState(states map[string]watchRuntimeState, result *watchResult, now time.Time) {
	if states == nil || result == nil || result.Type != "process" || !result.Matched || result.PID <= 0 || strings.TrimSpace(result.ProcessStartedAt) == "" {
		return
	}
	key := sanitizeMetricLabel(result.WatchID, "watch")
	previous, exists := states[key]
	state := watchRuntimeState{
		PID:           result.PID,
		StartedAt:     result.ProcessStartedAt,
		RestartCount:  previous.RestartCount,
		LastRestartAt: previous.LastRestartAt,
	}
	if exists && (previous.PID != result.PID || previous.StartedAt != result.ProcessStartedAt) {
		state.RestartCount++
		state.LastRestartAt = now.Format("2006-01-02 15:04:05")
		result.Restarted = true
	}
	result.RestartCount = state.RestartCount
	result.LastRestartAt = state.LastRestartAt
	states[key] = state
}

func collectPortWatchResult(watch agentWatchConfig, ports []portInfo) watchResult {
	result := watchResult{
		WatchID:  watch.WatchID,
		Type:     "port",
		Port:     watch.Port,
		Protocol: defaultString(strings.ToLower(strings.TrimSpace(watch.Protocol)), "tcp"),
	}
	if watch.Port <= 0 {
		result.Message = "port watch requires port"
		return result
	}

	minCount := watch.MinCount
	if minCount <= 0 {
		minCount = 1
	}
	for _, item := range ports {
		if item.Port != watch.Port {
			continue
		}
		if !strings.EqualFold(defaultString(item.Protocol, "tcp"), result.Protocol) {
			continue
		}
		if !agentWatchAddressMatches(strings.TrimSpace(watch.Address), strings.TrimSpace(item.ListenAddr)) {
			continue
		}
		result.Count++
		if result.ListenAddr == "" {
			result.ListenAddr = item.ListenAddr
			result.ProcessName = item.ProcessName
			result.PID = item.PID
		}
	}
	result.Matched = result.Count >= minCount
	if result.Matched {
		result.Value = 1
	}
	return result
}

func collectHTTPWatchResult(ctx context.Context, watch agentWatchConfig, httpClient *http.Client) watchResult {
	startedAt := time.Now()
	target := buildHTTPWatchURL(watch)
	if err := validateHTTPWatchURL(target); err != nil {
		return evaluateHTTPWatchResponse(watch, 0, nil, 0, err)
	}

	timeout := clampHTTPWatchTimeout(watch.TimeoutSeconds)
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	method := strings.ToUpper(strings.TrimSpace(watch.Method))
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(requestCtx, method, target, nil)
	if err != nil {
		return evaluateHTTPWatchResponse(watch, 0, nil, 0, err)
	}
	req.Header.Set("User-Agent", defaultVersion)

	client := buildHTTPWatchClient(httpClient, timeout)
	resp, err := client.Do(req)
	if err != nil {
		return evaluateHTTPWatchResponse(watch, 0, nil, time.Since(startedAt), err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return evaluateHTTPWatchResponse(watch, resp.StatusCode, body, time.Since(startedAt), readErr)
	}
	return evaluateHTTPWatchResponse(watch, resp.StatusCode, body, time.Since(startedAt), nil)
}

func collectJVMHTTPWatchResult(ctx context.Context, watch agentWatchConfig, httpClient *http.Client) watchResult {
	watch.Type = "jvm_http"
	startedAt := time.Now()
	target := buildHTTPWatchURL(watch)
	if err := validateHTTPWatchURL(target); err != nil {
		result := evaluateHTTPWatchResponse(watch, 0, nil, 0, err)
		result.Type = "jvm_http"
		return result
	}

	timeout := clampHTTPWatchTimeout(watch.TimeoutSeconds)
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	method := strings.ToUpper(strings.TrimSpace(watch.Method))
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(requestCtx, method, target, nil)
	if err != nil {
		result := evaluateHTTPWatchResponse(watch, 0, nil, 0, err)
		result.Type = "jvm_http"
		return result
	}
	req.Header.Set("User-Agent", defaultVersion)

	client := buildHTTPWatchClient(httpClient, timeout)
	resp, err := client.Do(req)
	if err != nil {
		result := evaluateHTTPWatchResponse(watch, 0, nil, time.Since(startedAt), err)
		result.Type = "jvm_http"
		return result
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	result := evaluateHTTPWatchResponse(watch, resp.StatusCode, body, time.Since(startedAt), readErr)
	result.Type = "jvm_http"
	if result.Healthy {
		if metrics, ok := parseJVMHTTPMetrics(body); ok {
			result.HeapUsage = metrics.HeapUsage
			result.NonHeapUsage = metrics.NonHeapUsage
			result.ThreadCount = metrics.ThreadCount
			result.GCCollectionCount = metrics.GCCollectionCount
			result.GCCollectionTimeSeconds = metrics.GCCollectionTimeSeconds
			result.ClassesLoaded = metrics.ClassesLoaded
			result.ClassesUnloadedTotal = metrics.ClassesUnloadedTotal
		} else if isSpringActuatorMetricsPath(watch.Path) {
			if metrics, ok := collectSpringActuatorJVMHTTPMetrics(ctx, watch, httpClient); ok {
				result.HeapUsage = metrics.HeapUsage
				result.NonHeapUsage = metrics.NonHeapUsage
				result.ThreadCount = metrics.ThreadCount
				result.GCCollectionCount = metrics.GCCollectionCount
				result.GCCollectionTimeSeconds = metrics.GCCollectionTimeSeconds
				result.ClassesLoaded = metrics.ClassesLoaded
				result.ClassesUnloadedTotal = metrics.ClassesUnloadedTotal
			} else {
				result.Matched = false
				result.Healthy = false
				result.Value = 0
				result.Message = "jvm metrics not found"
			}
		} else {
			result.Matched = false
			result.Healthy = false
			result.Value = 0
			result.Message = "jvm metrics not found"
		}
	}
	return result
}

func buildHTTPWatchURL(watch agentWatchConfig) string {
	scheme := strings.ToLower(strings.TrimSpace(watch.Scheme))
	if scheme == "" {
		scheme = "http"
	}
	address := strings.TrimSpace(watch.Address)
	if address == "" {
		address = "127.0.0.1"
	}
	path := normalizeHTTPWatchPath(watch.Path)
	host := address
	if watch.Port > 0 {
		host = net.JoinHostPort(strings.Trim(address, "[]"), strconv.Itoa(watch.Port))
	}
	return (&url.URL{Scheme: scheme, Host: host, Path: path}).String()
}

func normalizeHTTPWatchPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

func buildHTTPWatchClient(base *http.Client, timeout time.Duration) *http.Client {
	client := &http.Client{Timeout: timeout}
	if base != nil && base.Transport != nil {
		client.Transport = base.Transport
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		return validateHTTPWatchURL(req.URL.String())
	}
	return client
}

func clampHTTPWatchTimeout(seconds int) time.Duration {
	if seconds <= 0 {
		seconds = 3
	}
	if seconds > 10 {
		seconds = 10
	}
	return time.Duration(seconds) * time.Second
}

func validateHTTPWatchURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("unsupported http watch scheme %q", parsed.Scheme)
	}
	if parsed.User != nil {
		return errors.New("http watch url must not include userinfo")
	}
	host := parsed.Hostname()
	if host == "" {
		return errors.New("http watch url requires host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if disallowedHTTPWatchIP(ip) {
			return fmt.Errorf("disallowed http watch target %s", host)
		}
		return nil
	}
	resolved, lookupErr := httpWatchLookupIP(host)
	if lookupErr != nil {
		return fmt.Errorf("resolve http watch target %s: %w", host, lookupErr)
	}
	for _, item := range resolved {
		if disallowedHTTPWatchIP(item) {
			return fmt.Errorf("disallowed http watch target %s resolves to %s", host, item.String())
		}
	}
	return nil
}

func disallowedHTTPWatchIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

func evaluateHTTPWatchResponse(watch agentWatchConfig, statusCode int, body []byte, elapsed time.Duration, err error) watchResult {
	result := watchResult{
		WatchID:    normalizeWatchID(watch),
		Type:       defaultString(strings.ToLower(strings.TrimSpace(watch.Type)), "http"),
		Port:       watch.Port,
		StatusCode: statusCode,
		LatencyMs:  elapsed.Milliseconds(),
	}
	if err != nil {
		result.Message = err.Error()
		result.Value = 0
		return result
	}
	expectedStatus := watch.ExpectedStatus
	if expectedStatus <= 0 {
		expectedStatus = http.StatusOK
	}
	if statusCode != expectedStatus {
		result.Message = fmt.Sprintf("unexpected status %d, want %d", statusCode, expectedStatus)
		result.Value = 0
		return result
	}
	if pattern := strings.TrimSpace(watch.BodyRegex); pattern != "" {
		re, compileErr := regexp.Compile(pattern)
		if compileErr != nil {
			result.Message = compileErr.Error()
			result.Value = 0
			return result
		}
		if !re.Match(body) {
			result.Message = "body regex not matched"
			result.Value = 0
			return result
		}
	}
	result.Matched = true
	result.Healthy = true
	result.Value = 1
	return result
}

func parseJVMHTTPMetrics(data []byte) (jvmHTTPMetrics, bool) {
	if metrics, ok := parseJolokiaJVMHTTPMetrics(data); ok {
		return metrics, true
	}
	return parsePrometheusJVMHTTPMetrics(data)
}

func parseJolokiaJVMHTTPMetrics(data []byte) (jvmHTTPMetrics, bool) {
	var raw map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(data), &raw); err != nil {
		return jvmHTTPMetrics{}, false
	}
	value := jsonObject(raw["value"])
	if value == nil {
		value = raw
	}
	var metrics jvmHTTPMetrics
	seen := false
	if heap := jsonObject(value["HeapMemoryUsage"]); heap != nil {
		if used, usedOK := jsonFloat(heap["used"]); usedOK {
			if maxValue, maxOK := jsonFloat(heap["max"]); maxOK && maxValue > 0 {
				metrics.HeapUsage = used / maxValue * 100
				seen = true
			}
		}
	}
	if nonHeap := jsonObject(value["NonHeapMemoryUsage"]); nonHeap != nil {
		if used, usedOK := jsonFloat(nonHeap["used"]); usedOK {
			if maxValue, maxOK := jsonFloat(nonHeap["max"]); maxOK && maxValue > 0 {
				metrics.NonHeapUsage = used / maxValue * 100
				seen = true
			}
		}
	}
	if value, ok := jsonFloat(value["ThreadCount"]); ok {
		metrics.ThreadCount = value
		seen = true
	}
	if value, ok := jsonFloat(value["CollectionCount"]); ok {
		metrics.GCCollectionCount = value
		seen = true
	}
	if value, ok := jsonFloat(value["CollectionTime"]); ok {
		metrics.GCCollectionTimeSeconds = value / 1000
		seen = true
	}
	if value, ok := jsonFloat(value["LoadedClassCount"]); ok {
		metrics.ClassesLoaded = value
		seen = true
	}
	if value, ok := jsonFloat(value["UnloadedClassCount"]); ok {
		metrics.ClassesUnloadedTotal = value
		seen = true
	}
	return metrics, seen
}

func parsePrometheusJVMHTTPMetrics(data []byte) (jvmHTTPMetrics, bool) {
	var metrics jvmHTTPMetrics
	var heapUsed, heapMax, nonHeapUsed, nonHeapMax float64
	var seen bool
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		value, ok := parsePrometheusTextSampleValue(line)
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(line, "jvm_memory_used_bytes") && strings.Contains(line, `area="heap"`):
			heapUsed += value
			seen = true
		case strings.HasPrefix(line, "jvm_memory_max_bytes") && strings.Contains(line, `area="heap"`):
			heapMax += value
			seen = true
		case strings.HasPrefix(line, "jvm_memory_used_bytes") && strings.Contains(line, `area="nonheap"`):
			nonHeapUsed += value
			seen = true
		case strings.HasPrefix(line, "jvm_memory_max_bytes") && strings.Contains(line, `area="nonheap"`):
			nonHeapMax += value
			seen = true
		case strings.HasPrefix(line, "jvm_threads_current"):
			metrics.ThreadCount = value
			seen = true
		case strings.HasPrefix(line, "jvm_gc_collection_seconds_count"):
			metrics.GCCollectionCount += value
			seen = true
		case strings.HasPrefix(line, "jvm_gc_collection_seconds_sum"):
			metrics.GCCollectionTimeSeconds += value
			seen = true
		case strings.HasPrefix(line, "jvm_classes_loaded"):
			metrics.ClassesLoaded = value
			seen = true
		case strings.HasPrefix(line, "jvm_classes_unloaded_total"):
			metrics.ClassesUnloadedTotal = value
			seen = true
		}
	}
	if heapMax > 0 {
		metrics.HeapUsage = heapUsed / heapMax * 100
	}
	if nonHeapMax > 0 {
		metrics.NonHeapUsage = nonHeapUsed / nonHeapMax * 100
	}
	return metrics, seen
}

func isSpringActuatorMetricsPath(path string) bool {
	path = normalizeHTTPWatchPath(path)
	path = strings.TrimRight(path, "/")
	return path == "/actuator/metrics" || strings.HasSuffix(path, "/actuator/metrics")
}

func collectSpringActuatorJVMHTTPMetrics(ctx context.Context, watch agentWatchConfig, httpClient *http.Client) (jvmHTTPMetrics, bool) {
	fetch := func(metricName string, tags []string, statistic string) (float64, bool) {
		target, err := buildSpringActuatorMetricURL(watch, metricName, tags...)
		if err != nil {
			return 0, false
		}
		if err := validateHTTPWatchURL(target); err != nil {
			return 0, false
		}
		timeout := clampHTTPWatchTimeout(watch.TimeoutSeconds)
		requestCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, target, nil)
		if err != nil {
			return 0, false
		}
		req.Header.Set("User-Agent", defaultVersion)
		client := buildHTTPWatchClient(httpClient, timeout)
		resp, err := client.Do(req)
		if err != nil {
			return 0, false
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return 0, false
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		if err != nil {
			return 0, false
		}
		return parseSpringActuatorMetricValue(body, statistic)
	}

	var metrics jvmHTTPMetrics
	seen := false
	if used, usedOK := fetch("jvm.memory.used", []string{"area:heap"}, "VALUE"); usedOK {
		if maxValue, maxOK := fetch("jvm.memory.max", []string{"area:heap"}, "VALUE"); maxOK && maxValue > 0 {
			metrics.HeapUsage = used / maxValue * 100
			seen = true
		}
	}
	if used, usedOK := fetch("jvm.memory.used", []string{"area:nonheap"}, "VALUE"); usedOK {
		if maxValue, maxOK := fetch("jvm.memory.max", []string{"area:nonheap"}, "VALUE"); maxOK && maxValue > 0 {
			metrics.NonHeapUsage = used / maxValue * 100
			seen = true
		}
	}
	if value, ok := fetch("jvm.threads.live", nil, "VALUE"); ok {
		metrics.ThreadCount = value
		seen = true
	}
	if value, ok := fetch("jvm.gc.pause", nil, "COUNT"); ok {
		metrics.GCCollectionCount = value
		seen = true
	}
	if value, ok := fetch("jvm.gc.pause", nil, "TOTAL_TIME"); ok {
		metrics.GCCollectionTimeSeconds = value
		seen = true
	}
	if value, ok := fetch("jvm.classes.loaded", nil, "VALUE"); ok {
		metrics.ClassesLoaded = value
		seen = true
	}
	if value, ok := fetch("jvm.classes.unloaded", nil, "VALUE"); ok {
		metrics.ClassesUnloadedTotal = value
		seen = true
	}
	return metrics, seen
}

func buildSpringActuatorMetricURL(watch agentWatchConfig, metricName string, tags ...string) (string, error) {
	parsed, err := url.Parse(buildHTTPWatchURL(watch))
	if err != nil {
		return "", err
	}
	root := strings.TrimRight(normalizeHTTPWatchPath(watch.Path), "/")
	if root == "" {
		root = "/actuator/metrics"
	}
	parsed.Path = root + "/" + strings.TrimPrefix(metricName, "/")
	query := url.Values{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag != "" {
			query.Add("tag", tag)
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func parseSpringActuatorMetricValue(data []byte, statistic string) (float64, bool) {
	var raw struct {
		Measurements []struct {
			Statistic string  `json:"statistic"`
			Value     float64 `json:"value"`
		} `json:"measurements"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &raw); err != nil {
		return 0, false
	}
	statistic = strings.ToUpper(strings.TrimSpace(statistic))
	for _, item := range raw.Measurements {
		if strings.ToUpper(strings.TrimSpace(item.Statistic)) == statistic {
			return item.Value, true
		}
	}
	return 0, false
}

func parsePrometheusTextSampleValue(line string) (float64, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, false
	}
	value, err := strconv.ParseFloat(fields[len(fields)-1], 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

func normalizeWatchID(watch agentWatchConfig) string {
	if value := strings.TrimSpace(watch.WatchID); value != "" {
		return sanitizeMetricLabel(value, "watch")
	}
	switch strings.ToLower(strings.TrimSpace(watch.Type)) {
	case "port":
		return sanitizeMetricLabel(fmt.Sprintf("port_%s_%d", defaultString(watch.Protocol, "tcp"), watch.Port), "watch")
	case "process":
		key := firstNonEmpty(watch.NameRegex, watch.CmdlineRegex, "process")
		return sanitizeMetricLabel("process_"+key, "watch")
	case "http":
		key := firstNonEmpty(watch.Path, strconv.Itoa(watch.Port), "http")
		return sanitizeMetricLabel("http_"+key, "watch")
	case "jvm_http":
		key := firstNonEmpty(watch.Path, strconv.Itoa(watch.Port), "jvm")
		return sanitizeMetricLabel("jvm_"+key, "watch")
	default:
		return "watch"
	}
}

func matchAgentWatchText(value, pattern string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return true
	}
	if re, err := regexp.Compile(pattern); err == nil {
		return re.MatchString(value)
	}
	return strings.Contains(strings.ToLower(value), strings.ToLower(pattern))
}

func agentWatchAddressMatches(expected, actual string) bool {
	expected = strings.Trim(expected, "[] ")
	actual = strings.Trim(actual, "[] ")
	if expected == "" || expected == "*" {
		return true
	}
	if expected == actual {
		return true
	}
	if actual == "0.0.0.0" || actual == "::" || actual == "" {
		return true
	}
	return false
}

func (a *agentApp) sendReport(ctx context.Context, payload *reportPayload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.ReportURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.AccessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return readErr
	}

	if resp.StatusCode >= 300 {
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}
	return applyAgentReportResponse(a.cfg, responseBody)
}

func applyAgentReportResponse(cfg *agentConfig, data []byte) error {
	if cfg == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	raw := bytes.TrimSpace(data)
	var envelope responseEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("decode Agent report response: %w", err)
	}
	if envelope.Code != nil && *envelope.Code != 0 {
		return fmt.Errorf("Agent report rejected (code %d): %s", *envelope.Code, strings.TrimSpace(envelope.Message))
	}
	if len(bytes.TrimSpace(envelope.Data)) > 0 && string(bytes.TrimSpace(envelope.Data)) != "null" {
		raw = bytes.TrimSpace(envelope.Data)
	}

	var runtimeConfig agentReportRuntimeConfig
	if err := json.Unmarshal(raw, &runtimeConfig); err != nil {
		return err
	}
	if runtimeConfig.Watches == nil {
		return nil
	}
	cfg.Watches = normalizeRuntimeWatchConfigs(*runtimeConfig.Watches)
	return nil
}

func normalizeRuntimeWatchConfigs(watches []agentWatchConfig) []agentWatchConfig {
	if len(watches) == 0 {
		return []agentWatchConfig{}
	}
	items := make([]agentWatchConfig, 0, len(watches))
	seen := make(map[string]struct{}, len(watches))
	for _, watch := range watches {
		watch.Type = strings.ToLower(strings.TrimSpace(watch.Type))
		watch.WatchID = normalizeWatchID(watch)
		if watch.WatchID == "" {
			continue
		}
		if _, ok := seen[watch.WatchID]; ok {
			continue
		}
		seen[watch.WatchID] = struct{}{}
		items = append(items, watch)
	}
	if items == nil {
		return []agentWatchConfig{}
	}
	return items
}

func (a *agentApp) updateMetrics(payload *reportPayload) {
	now := float64(time.Now().Unix())
	a.metrics.reportTS.Set(now)
	a.metrics.cpuUsage.Set(payload.CPU.Usage)
	a.metrics.load1.Set(payload.Load.Load1)
	a.metrics.load5.Set(payload.Load.Load5)
	a.metrics.load15.Set(payload.Load.Load15)
	a.metrics.memoryTotal.Set(float64(payload.Memory.Total))
	a.metrics.memoryUsed.Set(float64(payload.Memory.Used))
	a.metrics.memoryAvailable.Set(float64(payload.Memory.Available))
	a.metrics.memoryUsage.Set(payload.Memory.Usage)
	if payload.Memory.Total > 0 {
		a.metrics.memoryAvailablePct.Set(float64(payload.Memory.Available) / float64(payload.Memory.Total) * 100)
	} else {
		a.metrics.memoryAvailablePct.Set(0)
	}
	if payload.Memory.SwapTotal > 0 {
		a.metrics.swapUsage.Set(float64(payload.Memory.SwapUsed) / float64(payload.Memory.SwapTotal) * 100)
	} else {
		a.metrics.swapUsage.Set(0)
	}
	a.metrics.processCount.Set(float64(len(payload.TopProcesses)))
	a.metrics.listenPortInfo.Set(float64(payload.ListenPort))

	a.metrics.cpuSeconds.Reset()
	for _, item := range payload.CPUSeconds {
		mode := sanitizeMetricLabel(item.Mode, "unknown")
		a.metrics.cpuSeconds.With(prometheus.Labels{"mode": mode}).Set(item.Seconds)
	}

	a.metrics.diskUsage.Reset()
	a.metrics.diskTotal.Reset()
	a.metrics.diskUsed.Reset()
	a.metrics.filesystemFilesTotal.Reset()
	a.metrics.filesystemFilesFree.Reset()
	a.metrics.filesystemFilesUsed.Reset()
	a.metrics.filesystemReadonly.Reset()
	a.metrics.filesystemInfo.Reset()
	for _, item := range payload.Disk {
		diskLabels := prometheus.Labels{
			"mount_point": item.MountPoint,
			"device":      item.Device,
		}
		fsLabels := filesystemMetricLabels(item)
		a.metrics.diskUsage.With(diskLabels).Set(item.Usage)
		a.metrics.diskTotal.With(diskLabels).Set(float64(item.Total))
		a.metrics.diskUsed.With(diskLabels).Set(float64(item.Used))
		a.metrics.filesystemFilesTotal.With(fsLabels).Set(float64(item.InodesTotal))
		a.metrics.filesystemFilesFree.With(fsLabels).Set(float64(item.InodesFree))
		a.metrics.filesystemFilesUsed.With(fsLabels).Set(float64(item.InodesUsed))
		if !shouldIgnoreMountedDiskMetric(item) {
			if item.ReadOnly {
				a.metrics.filesystemReadonly.With(fsLabels).Set(1)
			} else {
				a.metrics.filesystemReadonly.With(fsLabels).Set(0)
			}
		}
		a.metrics.filesystemInfo.With(fsLabels).Set(1)
	}

	a.metrics.networkRecv.Reset()
	a.metrics.networkSend.Reset()
	a.metrics.networkErrorsRecv.Reset()
	a.metrics.networkErrorsSent.Reset()
	a.metrics.networkDropRecv.Reset()
	a.metrics.networkDropSent.Reset()
	for _, item := range payload.Network {
		labels := prometheus.Labels{"interface": sanitizeMetricLabel(item.Name, "unknown")}
		a.metrics.networkRecv.With(labels).Set(float64(item.BytesRecv))
		a.metrics.networkSend.With(labels).Set(float64(item.BytesSent))
		a.metrics.networkErrorsRecv.With(labels).Set(float64(item.ErrorsRecv))
		a.metrics.networkErrorsSent.With(labels).Set(float64(item.ErrorsSent))
		a.metrics.networkDropRecv.With(labels).Set(float64(item.DropRecv))
		a.metrics.networkDropSent.With(labels).Set(float64(item.DropSent))
	}

	a.metrics.pressureIOSome.Reset()
	a.metrics.pressureIOFull.Reset()
	for _, item := range payload.PressureIO {
		labels := prometheus.Labels{"window": sanitizeMetricLabel(item.Window, "unknown")}
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "some":
			a.metrics.pressureIOSome.With(labels).Set(item.Ratio)
		case "full":
			a.metrics.pressureIOFull.With(labels).Set(item.Ratio)
		}
	}

	a.metrics.diskReadBytes.Reset()
	a.metrics.diskWriteBytes.Reset()
	a.metrics.diskReads.Reset()
	a.metrics.diskWrites.Reset()
	a.metrics.diskReadTime.Reset()
	a.metrics.diskWriteTime.Reset()
	a.metrics.diskIOTime.Reset()
	a.metrics.diskWeightedIOTime.Reset()
	a.metrics.diskInFlight.Reset()
	allowedDiskDevices := buildMountedDiskIODeviceSet(payload.Disk)
	for _, item := range payload.DiskIO {
		if len(allowedDiskDevices) > 0 {
			if _, ok := allowedDiskDevices[normalizeMetricDiskDeviceName(item.Device)]; !ok {
				continue
			}
		}
		labels := prometheus.Labels{"device": sanitizeMetricLabel(item.Device, "unknown")}
		a.metrics.diskReadBytes.With(labels).Set(float64(item.ReadBytes))
		a.metrics.diskWriteBytes.With(labels).Set(float64(item.WriteBytes))
		a.metrics.diskReads.With(labels).Set(float64(item.ReadCount))
		a.metrics.diskWrites.With(labels).Set(float64(item.WriteCount))
		a.metrics.diskReadTime.With(labels).Set(item.ReadTimeSeconds)
		a.metrics.diskWriteTime.With(labels).Set(item.WriteTimeSeconds)
		a.metrics.diskIOTime.With(labels).Set(item.IOTimeSeconds)
		a.metrics.diskWeightedIOTime.With(labels).Set(item.WeightedIOTimeSeconds)
		a.metrics.diskInFlight.With(labels).Set(float64(item.InFlight))
	}

	a.metrics.diskDeviceInfo.Reset()
	for _, item := range payload.DiskDevices {
		a.metrics.diskDeviceInfo.With(prometheus.Labels{
			"device":     sanitizeMetricLabel(item.Device, "unknown"),
			"rotational": sanitizeMetricLabel(item.Rotational, "unknown"),
			"type":       sanitizeMetricLabel(item.Type, "unknown"),
		}).Set(1)
	}

	a.metrics.diskHealth.Reset()
	a.metrics.diskTemperature.Reset()
	a.metrics.diskMediaErrors.Reset()
	a.metrics.diskCriticalWarning.Reset()
	for _, item := range payload.DiskHealth {
		labels := prometheus.Labels{
			"device": sanitizeMetricLabel(item.Device, "unknown"),
			"type":   sanitizeMetricLabel(item.Type, "unknown"),
		}
		if item.Healthy {
			a.metrics.diskHealth.With(labels).Set(1)
		} else {
			a.metrics.diskHealth.With(labels).Set(0)
		}
		a.metrics.diskTemperature.With(labels).Set(item.TemperatureCelsius)
		a.metrics.diskMediaErrors.With(labels).Set(float64(item.MediaErrors))
		a.metrics.diskCriticalWarning.With(labels).Set(float64(item.CriticalWarning))
	}

	a.metrics.processCPU.Reset()
	a.metrics.processMemory.Reset()
	for idx, item := range payload.TopProcesses[:minInt(len(payload.TopProcesses), maxProcessMetrics)] {
		labels := prometheus.Labels{
			"rank":         strconv.Itoa(idx + 1),
			"process_name": sanitizeMetricLabel(item.Name, "unknown"),
		}
		a.metrics.processCPU.With(labels).Set(item.CPUPercent)
		a.metrics.processMemory.With(labels).Set(item.MemoryPercent)
	}

	a.metrics.portListening.Reset()
	for _, item := range payload.ListeningPorts[:minInt(len(payload.ListeningPorts), maxPortMetrics)] {
		labels := prometheus.Labels{
			"port":         strconv.Itoa(item.Port),
			"protocol":     sanitizeMetricLabel(item.Protocol, "tcp"),
			"process_name": sanitizeMetricLabel(item.ProcessName, "unknown"),
		}
		a.metrics.portListening.With(labels).Set(1)
	}

	a.metrics.processWatchCount.Reset()
	a.metrics.processWatchCPU.Reset()
	a.metrics.processWatchMemory.Reset()
	a.metrics.processWatchRestart.Reset()
	a.metrics.portWatchState.Reset()
	a.metrics.httpWatchState.Reset()
	a.metrics.httpWatchLatency.Reset()
	a.metrics.jvmHeapUsage.Reset()
	a.metrics.jvmNonHeapUsage.Reset()
	a.metrics.jvmThreadCount.Reset()
	a.metrics.jvmGCCount.Reset()
	a.metrics.jvmGCTime.Reset()
	a.metrics.jvmClassesLoaded.Reset()
	a.metrics.jvmClassesUnloaded.Reset()
	for _, item := range payload.WatchResults {
		watchID := sanitizeMetricLabel(item.WatchID, "watch")
		labels := prometheus.Labels{"watch_id": watchID}
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "process":
			a.metrics.processWatchCount.With(labels).Set(float64(item.Count))
			a.metrics.processWatchCPU.With(labels).Set(item.CPUPercent)
			a.metrics.processWatchMemory.With(labels).Set(item.MemoryPercent)
			if item.Restarted {
				a.metrics.processWatchRestart.With(labels).Set(1)
			} else {
				a.metrics.processWatchRestart.With(labels).Set(0)
			}
		case "port":
			a.metrics.portWatchState.With(labels).Set(item.Value)
		case "http":
			a.metrics.httpWatchState.With(labels).Set(item.Value)
			a.metrics.httpWatchLatency.With(labels).Set(float64(item.LatencyMs))
		case "jvm_http":
			a.metrics.httpWatchState.With(labels).Set(item.Value)
			a.metrics.httpWatchLatency.With(labels).Set(float64(item.LatencyMs))
			a.metrics.jvmHeapUsage.With(labels).Set(item.HeapUsage)
			a.metrics.jvmNonHeapUsage.With(labels).Set(item.NonHeapUsage)
			a.metrics.jvmThreadCount.With(labels).Set(item.ThreadCount)
			a.metrics.jvmGCCount.With(labels).Set(item.GCCollectionCount)
			a.metrics.jvmGCTime.With(labels).Set(item.GCCollectionTimeSeconds)
			a.metrics.jvmClassesLoaded.With(labels).Set(item.ClassesLoaded)
			a.metrics.jvmClassesUnloaded.With(labels).Set(item.ClassesUnloadedTotal)
		}
	}
}

func mustHandleUnwrapResponse() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return
	}

	var envelope responseEnvelope
	if err := json.Unmarshal(trimmed, &envelope); err != nil || len(bytes.TrimSpace(envelope.Data)) == 0 || string(bytes.TrimSpace(envelope.Data)) == "null" {
		_, _ = os.Stdout.Write(trimmed)
		return
	}

	_, _ = os.Stdout.Write(bytes.TrimSpace(envelope.Data))
}

func mustHandleJSONField() {
	if len(os.Args) < 3 {
		log.Fatal("missing field name")
	}

	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		log.Fatal(err)
	}

	value, ok := payload[os.Args[2]]
	if !ok || value == nil {
		return
	}

	switch item := value.(type) {
	case string:
		fmt.Print(item)
	case float64:
		if item == math.Trunc(item) {
			fmt.Print(strconv.FormatInt(int64(item), 10))
		} else {
			fmt.Print(strconv.FormatFloat(item, 'f', -1, 64))
		}
	case bool:
		fmt.Print(strconv.FormatBool(item))
	default:
		raw, err := json.Marshal(item)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(string(raw))
	}
}

func extractListenPort(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 19100
	}
	value, err := strconv.Atoi(port)
	if err != nil {
		return 19100
	}
	return value
}

func detectServiceManager() string {
	if manager := platformServiceManager(); manager != "" {
		return manager
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		return "systemd"
	}
	if _, err := exec.LookPath("rc-service"); err == nil {
		return "openrc"
	}
	return "unknown"
}

func detectContainerRuntime() string {
	switch {
	case fileExists("/var/run/docker.sock") || commandExists("docker"):
		return "docker"
	case fileExists("/run/containerd/containerd.sock") || commandExists("containerd"):
		return "containerd"
	case fileExists("/var/run/crio/crio.sock") || commandExists("crio"):
		return "cri-o"
	case commandExists("podman"):
		return "podman"
	default:
		return "unknown"
	}
}

func collectMounts(disks []diskInfo) []string {
	mounts := make([]string, 0, len(disks))
	for _, item := range disks {
		if item.MountPoint == "" {
			continue
		}
		mounts = append(mounts, item.MountPoint)
	}
	sort.Strings(mounts)
	return mounts
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func sanitizeMetricLabel(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func shouldIgnoreMetricInterface(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return true
	}

	ignoredPrefixes := []string{
		"lo",
		"docker",
		"br-",
		"veth",
		"cni",
		"flannel",
		"cali",
		"tunl",
		"virbr",
		"podman",
		"kube-ipvs",
		"cbr",
	}
	for _, prefix := range ignoredPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

var evalDiskDeviceSymlinks = filepath.EvalSymlinks

func shouldIgnoreDiskIODevice(name string) bool {
	return agentmetrics.IgnoreDiskIODevice(name)
}

func buildMountedDiskIODeviceSet(disks []diskInfo) map[string]struct{} {
	if len(disks) == 0 {
		return nil
	}

	devices := make(map[string]struct{}, len(disks))
	for _, disk := range disks {
		if shouldIgnoreMountedDiskMetric(disk) {
			continue
		}
		rawDevice := strings.TrimSpace(disk.Device)
		name := normalizeMetricDiskDeviceName(rawDevice)
		if name == "" {
			continue
		}
		devices[name] = struct{}{}
		if strings.HasPrefix(rawDevice, "/dev/") && evalDiskDeviceSymlinks != nil {
			if resolved, err := evalDiskDeviceSymlinks(rawDevice); err == nil {
				resolvedName := normalizeMetricDiskDeviceName(resolved)
				if resolvedName != "" && !shouldIgnoreDiskIODevice(resolvedName) {
					devices[resolvedName] = struct{}{}
				}
			}
		}
	}
	if len(devices) == 0 {
		return nil
	}
	return devices
}

func normalizeMetricDiskDeviceName(value string) string {
	return agentmetrics.NormalizeDiskDeviceName(value)
}

func readLinuxDiskRotational(device string) (bool, bool) {
	base := linuxBlockBaseDeviceName(device)
	if base == "" {
		return false, false
	}
	data, err := os.ReadFile(filepath.Join("/sys/block", base, "queue", "rotational"))
	if err != nil {
		return false, false
	}
	value := strings.TrimSpace(string(data))
	switch value {
	case "1":
		return true, true
	case "0":
		return false, true
	default:
		return false, false
	}
}

func classifyLinuxDiskDeviceType(device string, rotational *bool) string {
	device = linuxBlockBaseDeviceName(device)
	if strings.HasPrefix(device, "nvme") {
		return "nvme"
	}
	if rotational != nil {
		if *rotational {
			return "hdd"
		}
		return "ssd"
	}
	return "unknown"
}

func linuxBlockBaseDeviceName(device string) string {
	device = normalizeMetricDiskDeviceName(device)
	if device == "" {
		return ""
	}
	if strings.HasPrefix(device, "nvme") {
		if idx := strings.LastIndex(device, "p"); idx > 0 {
			suffix := device[idx+1:]
			if suffix != "" && allDigits(suffix) {
				return device[:idx]
			}
		}
		return device
	}
	for _, prefix := range []string{"mmcblk"} {
		if strings.HasPrefix(device, prefix) {
			if idx := strings.LastIndex(device, "p"); idx > len(prefix) {
				suffix := device[idx+1:]
				if suffix != "" && allDigits(suffix) {
					return device[:idx]
				}
			}
			return device
		}
	}
	for _, prefix := range []string{"sd", "vd", "xvd", "hd"} {
		if strings.HasPrefix(device, prefix) {
			return strings.TrimRight(device, "0123456789")
		}
	}
	return device
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func shouldIgnoreMountedDiskMetric(disk diskInfo) bool {
	return agentmetrics.IgnoreMountedDisk(disk.Device, disk.MountPoint)
}

func truncate(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func dedicatedDatabaseRunner(cfg *agentConfig) bool {
	if cfg == nil || cfg.HostID != 0 || !strings.HasPrefix(strings.TrimSpace(cfg.AgentID), "ssh:") {
		return false
	}
	if cfg.Role == "database_runner" || strings.HasPrefix(cfg.ServiceName, "opshub-agent-runner") {
		return true
	}
	archiver, err := resolveDatabaseArchiverConfig(cfg)
	return err == nil && archiver.Enabled
}
