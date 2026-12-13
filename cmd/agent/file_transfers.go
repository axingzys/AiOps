package main

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/ydcloud-dy/opshub/internal/agentfilehandler"
)

func (a *agentApp) agentFileService() *agentfilehandler.Service {
	a.fileTransfersOnce.Do(func() {
		a.fileTransfers = agentfilehandler.New(a.fileTransferStateDirectory, resolveAgentRequestedPath)
	})
	return a.fileTransfers
}

func (a *agentApp) fileTransferStateDirectory() (string, error) {
	if a.cfg != nil && a.cfg.FileTransferStateDir != "" {
		return a.cfg.FileTransferStateDir, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "opshub-agent", "file-transfers"), nil
}

func (a *agentApp) handleFileCapabilities(w http.ResponseWriter, r *http.Request) {
	a.agentFileService().Capabilities(w, r)
}

func (a *agentApp) handleFileTransfer(w http.ResponseWriter, r *http.Request) {
	a.agentFileService().Transfer(w, r)
}

func (a *agentApp) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	a.agentFileService().Upload(w, r)
}
