package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

const serviceName = "OpsHubSiteGateway"

func defaultConfigPath() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "OpsHub", "SiteGateway", "config.json")
}

func startGateway(options gatewayOptions) error {
	service, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !service {
		return runForeground(options)
	}
	if options.enrollFile != "" || options.checkOnly || options.enrollOnly {
		return errors.New("Windows 服务需要使用已保存的站点网关身份")
	}
	if sink, err := eventlog.Open(serviceName); err == nil {
		defer sink.Close()
		previous := log.Writer()
		defer log.SetOutput(previous)
		log.SetOutput(gatewayEventWriter{sink})
	}
	return svc.Run(serviceName, windowsGatewayService{options})
}

type gatewayEventWriter struct {
	sink *eventlog.Log
}

func (writer gatewayEventWriter) Write(message []byte) (int, error) {
	if err := writer.sink.Info(1, strings.TrimSpace(string(message))); err != nil {
		return 0, err
	}
	return len(message), nil
}

type windowsGatewayService struct {
	options gatewayOptions
}

func (service windowsGatewayService) Execute(_ []string, requests <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	status := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 20000}
	statuses <- status
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func(readySignal chan struct{}) {
		done <- run(ctx, service.options, func() { close(readySignal) })
	}(ready)

	for {
		select {
		case <-ready:
			ready = nil
			if status.State == svc.StartPending {
				status = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
				statuses <- status
			}
		case request, ok := <-requests:
			if !ok {
				requests = nil
				cancel()
				continue
			}
			switch request.Cmd {
			case svc.Interrogate:
				statuses <- status
			case svc.Stop, svc.Shutdown:
				status = svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 20000}
				statuses <- status
				cancel()
			}
		case err := <-done:
			if err != nil {
				log.Printf("站点网关服务退出: %v", err)
				return true, 1
			}
			return false, 0
		}
	}
}
