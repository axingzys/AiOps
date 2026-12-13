package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"golang.org/x/crypto/ssh/knownhosts"
)

type gatewayConfig struct {
	CentralURL     string   `json:"centralUrl"`
	SiteURL        string   `json:"siteUrl"`
	Listen         string   `json:"listen"`
	CertFile       string   `json:"certFile"`
	KeyFile        string   `json:"keyFile"`
	CentralCAFile  string   `json:"centralCaFile"`
	IdentityFile   string   `json:"identityFile"`
	NodeNetworks   []string `json:"nodeNetworks"`
	KnownHostsFile string   `json:"knownHostsFile"`
	WinRMCAFile    string   `json:"winrmCaFile"`
	MetricsListen  string   `json:"metricsListen"`
	FileUploadRoot string   `json:"fileUploadRoot"`
}

type gatewayOptions struct {
	configPath string
	enrollFile string
	checkOnly  bool
	enrollOnly bool
}

var gatewayReleaseVersion = agentgateway.CurrentVersion

func main() {
	var options gatewayOptions
	version := flag.Bool("version", false, "输出站点网关版本")
	update := flag.Bool("update-once", false, "运行一次 Windows 站点网关更新任务")
	flag.StringVar(&options.configPath, "config", defaultConfigPath(), "网关配置文件")
	flag.StringVar(&options.enrollFile, "enroll-token-file", "", "一次性登记令牌文件")
	flag.BoolVar(&options.checkOnly, "check", false, "检查监听地址、站点证书和平台回连")
	flag.BoolVar(&options.enrollOnly, "enroll-only", false, "登记并保存身份后退出")
	flag.Parse()
	if *version {
		fmt.Println(gatewayReleaseVersion)
		return
	}
	if *update {
		if err := runGatewayUpdater(options); err != nil {
			log.Fatal(err)
		}
		return
	}
	if options.checkOnly && (options.enrollFile != "" || options.enrollOnly) {
		log.Fatal("--check 和登记参数不能同时使用")
	}
	if options.enrollOnly && options.enrollFile == "" {
		log.Fatal("--enroll-only 需要 --enroll-token-file")
	}
	if err := startGateway(options); err != nil {
		log.Fatal(err)
	}
}

func runForeground(options gatewayOptions) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return run(ctx, options, nil)
}

func run(ctx context.Context, options gatewayOptions, ready func()) error {
	var cfg gatewayConfig
	if err := readJSONFile(options.configPath, &cfg); err != nil {
		return fmt.Errorf("读取网关配置: %w", err)
	}
	upstreamURL, err := agentgateway.NormalizeHTTPSOrigin(cfg.CentralURL)
	if err != nil {
		return fmt.Errorf("centralUrl: %w", err)
	}
	if cfg.IdentityFile == "" || cfg.Listen == "" {
		return errors.New("请设置 identityFile 和内网 listen 地址")
	}
	certificate, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("读取站点 HTTPS 证书: %w", err)
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		return fmt.Errorf("解析站点 HTTPS 证书: %w", err)
	}
	if cfg.SiteURL != "" || options.checkOnly || options.enrollOnly {
		cfg.SiteURL, err = agentgateway.NormalizeHTTPSOrigin(cfg.SiteURL)
		if err != nil {
			return fmt.Errorf("siteUrl: %w", err)
		}
		if err := verifySiteCertificate(leaf, cfg.SiteURL); err != nil {
			return err
		}
	}
	upstream, _ := url.Parse(upstreamURL)
	transport, err := centralTransport(cfg.CentralCAFile)
	if err != nil {
		return err
	}
	gw := &gateway{upstream: upstream, transport: transport, http: &http.Client{
		Transport: transport, Timeout: 30 * time.Second, CheckRedirect: refuseRedirect,
	}}
	defer transport.CloseIdleConnections()
	for _, network := range cfg.NodeNetworks {
		prefix, err := netip.ParsePrefix(network)
		if err != nil {
			return fmt.Errorf("无效的节点网段 %q", network)
		}
		gw.networks = append(gw.networks, prefix)
	}
	if cfg.KnownHostsFile != "" {
		if gw.hostKey, err = knownhosts.New(cfg.KnownHostsFile); err != nil {
			return fmt.Errorf("读取 SSH known_hosts: %w", err)
		}
	}
	if cfg.WinRMCAFile != "" {
		if gw.winRMCA, err = os.ReadFile(cfg.WinRMCAFile); err != nil {
			return fmt.Errorf("读取 WinRM CA: %w", err)
		}
	}
	dataListener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("无法监听内网地址 %s: %w", cfg.Listen, err)
	}
	defer dataListener.Close()
	var metricsListener net.Listener
	if cfg.MetricsListen != "" {
		addr, err := netip.ParseAddrPort(cfg.MetricsListen)
		if err != nil || !addr.Addr().IsLoopback() {
			return fmt.Errorf("metricsListen 需要使用环回地址")
		}
		metricsListener, err = net.Listen("tcp", cfg.MetricsListen)
		if err != nil {
			return err
		}
		defer metricsListener.Close()
	}
	if options.checkOnly {
		return gw.checkCentral(ctx)
	}
	if options.enrollFile != "" {
		value, err := os.ReadFile(options.enrollFile)
		if err != nil {
			return fmt.Errorf("读取网关登记令牌: %w", err)
		}
		token := strings.TrimSpace(strings.TrimPrefix(string(value), "\uFEFF"))
		if token == "" {
			return errors.New("网关登记令牌文件为空")
		}
		payload := map[string]string{"enrollmentToken": token}
		if cfg.SiteURL != "" {
			payload["siteUrl"] = cfg.SiteURL
		}
		if err := gw.call(ctx, http.MethodPost, "/enroll", payload, &gw.identity); err != nil {
			return fmt.Errorf("网关登记: %w", err)
		}
	} else if err := readJSONFile(cfg.IdentityFile, &gw.identity); err != nil {
		return errors.New("未能读取网关身份，请先用 --enroll-token-file 登记")
	}
	siteURL, err := agentgateway.NormalizeHTTPSOrigin(gw.identity.URL)
	if err != nil || gw.identity.Token == "" || gw.identity.ID == 0 {
		return errors.New("网关身份文件无效")
	}
	if cfg.SiteURL != "" && siteURL != cfg.SiteURL {
		return fmt.Errorf("OpsCenter 的站点地址 %s 与配置的 siteUrl %s 不一致", siteURL, cfg.SiteURL)
	}
	if cfg.SiteURL == "" {
		if err := verifySiteCertificate(leaf, siteURL); err != nil {
			return err
		}
	}
	if options.enrollFile != "" {
		if err := saveIdentity(cfg.IdentityFile, gw.identity); err != nil {
			return fmt.Errorf("写入网关身份失败，可在 OpsCenter 重新签发登记令牌: %w", err)
		}
	}
	if options.enrollOnly {
		return nil
	}

	if runtime.GOOS == "windows" && strings.TrimSpace(cfg.FileUploadRoot) != "" {
		stateDir := filepath.Join(filepath.Dir(options.configPath), "file-transfer-state")
		gw.localFiles, err = newSiteLocalFiles(cfg.FileUploadRoot, stateDir)
		if err != nil {
			log.Printf("网关本机文件服务未启用: %v", err)
		} else if closer, ok := gw.localFiles.(io.Closer); ok {
			defer closer.Close()
		}
	}

	data := &http.Server{Handler: gw.dataHandler(), TLSConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate},
	}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: time.Minute}
	servers := []*http.Server{data}
	errs := make(chan error, 2)
	go func() { errs <- data.ServeTLS(dataListener, "", "") }()
	if metricsListener != nil {
		metrics := &http.Server{Handler: gw.metricsHandler(), ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: time.Minute}
		servers = append(servers, metrics)
		go func() { errs <- metrics.Serve(metricsListener) }()
	}
	workerCtx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()
	go gw.poll(workerCtx)
	log.Printf("站点网关 %d 已启动，接入地址 %s", gw.identity.ID, gw.identity.URL)
	if ready != nil {
		ready()
	}
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errs:
	}
	stopWorkers()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, server := range servers {
		_ = server.Shutdown(shutdownCtx)
	}
	return serveErr
}

func verifySiteCertificate(certificate *x509.Certificate, siteURL string) error {
	origin, err := url.Parse(siteURL)
	if err != nil {
		return err
	}
	if err := certificate.VerifyHostname(origin.Hostname()); err != nil {
		return fmt.Errorf("站点证书未覆盖 %s: %w", origin.Hostname(), err)
	}
	now := time.Now()
	if now.Before(certificate.NotBefore) || now.After(certificate.NotAfter) {
		return fmt.Errorf("站点证书不在有效期内：%s", origin.Hostname())
	}
	return nil
}

func centralTransport(caFile string) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile == "" {
		return transport, nil
	}
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("平台 CA 文件没有有效证书")
	}
	transport.TLSClientConfig.RootCAs = roots
	return transport, nil
}

func readJSONFile(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func saveIdentity(path string, identity agentgateway.Identity) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".gateway-identity-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(json.NewEncoder(file).Encode(identity), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
