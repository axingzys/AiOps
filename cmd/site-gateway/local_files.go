package main

import (
	"net/http"

	"github.com/ydcloud-dy/opshub/internal/agentfilehandler"
)

type siteLocalFiles struct {
	*http.ServeMux
	files *agentfilehandler.Service
}

func newSiteLocalFiles(root, stateDir string) (http.Handler, error) {
	files, err := agentfilehandler.NewScoped(root, stateDir)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/files", files.Browse)
	mux.HandleFunc("/files/capabilities", files.Capabilities)
	mux.HandleFunc("/files/upload", files.Upload)
	mux.HandleFunc("/files/transfers/", files.Transfer)
	return &siteLocalFiles{ServeMux: mux, files: files}, nil
}

func (f *siteLocalFiles) Close() error { return f.files.Close() }
