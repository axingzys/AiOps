//go:build !windows

package main

import "errors"

func runGatewayUpdater(gatewayOptions) error {
	return errors.New("站点网关在线升级目前支持 Windows x64")
}

func defaultConfigPath() string {
	return "/etc/opshub-site-gateway/config.json"
}

func startGateway(options gatewayOptions) error {
	return runForeground(options)
}
