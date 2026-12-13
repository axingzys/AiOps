// Package agentfilehandler implements the Agent file interface for both
// directly managed Agents and site gateways with a scoped upload directory.
package agentfilehandler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/google/uuid"
)

type Service struct {
	resolvePath   func(string) (string, bool, error)
	transferStore func() (*agentFileTransferStore, error)
	root          *os.Root
}

// New retains the ordinary Agent's directory policy and lazy receipt store.
func New(stateDirectory func() (string, error), resolvePath func(string) (string, bool, error)) *Service {
	return &Service{
		resolvePath: resolvePath,
		transferStore: sync.OnceValues(func() (*agentFileTransferStore, error) {
			stateDir, err := stateDirectory()
			if err != nil {
				return nil, err
			}
			return newAgentFileTransferStore(stateDir, os.Remove)
		}),
	}
}

// NewScoped opens an administrator-provisioned directory for upload and browse.
// All destination I/O is relative to an OS directory handle. The authenticated
// site stream is responsible for granting access to this handler.
func NewScoped(rootPath, stateDir string) (*Service, error) {
	if !filepath.IsAbs(rootPath) || !filepath.IsAbs(stateDir) {
		return nil, errors.New("upload and transfer state directories require absolute paths")
	}
	rootPath, stateDir = filepath.Clean(rootPath), filepath.Clean(stateDir)
	if filepath.Dir(rootPath) == rootPath {
		return nil, errors.New("site file upload requires a dedicated directory")
	}
	if runtime.GOOS == "windows" {
		if err := validateAgentWindowsUploadDirectory(rootPath); err != nil {
			return nil, err
		}
	}
	if _, err := pathRelativeTo(rootPath, stateDir); err == nil {
		return nil, errors.New("transfer state directory must be outside the upload directory")
	}
	if err := checkUnlinkedDirectory(rootPath); err != nil {
		return nil, fmt.Errorf("verify upload directory: %w", err)
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, fmt.Errorf("create transfer state directory: %w", err)
	}
	if err := checkUnlinkedDirectory(stateDir); err != nil {
		return nil, fmt.Errorf("verify transfer state directory: %w", err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, fmt.Errorf("open upload directory: %w", err)
	}
	s := &Service{root: root}
	store, err := newAgentFileTransferStore(stateDir, s.removeStaging)
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	s.transferStore = func() (*agentFileTransferStore, error) { return store, nil }
	return s, nil
}

func checkUnlinkedDirectory(path string) error {
	physicalPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if relative, err := filepath.Rel(path, physicalPath); err != nil || relative != "." {
		return errors.New("directory cannot be a symbolic link or junction")
	}
	return nil
}

func (s *Service) Close() error {
	if s.root == nil {
		return nil
	}
	return s.root.Close()
}

func (s *Service) rootPath() string {
	if s.root == nil {
		return ""
	}
	return s.root.Name()
}

func pathRelativeTo(root, name string) (string, error) {
	if !filepath.IsAbs(name) {
		return "", errors.New("destination requires an absolute path")
	}
	relative, err := filepath.Rel(root, name)
	if err != nil || !filepath.IsLocal(relative) {
		return "", errors.New("destination must be inside the authorized upload directory")
	}
	return relative, nil
}

func (s *Service) removeStaging(name string) error {
	relative, err := pathRelativeTo(s.root.Name(), name)
	if err != nil {
		return err
	}
	return s.root.Remove(relative)
}

type uploadDirectory struct {
	path string
	root *os.Root
}

func (s *Service) uploadDirectory(requestPath string) (uploadDirectory, error) {
	if runtime.GOOS == "windows" {
		if err := validateAgentWindowsUploadDirectory(requestPath); err != nil {
			return uploadDirectory{}, err
		}
	}
	if s.root != nil {
		relative, err := pathRelativeTo(s.root.Name(), requestPath)
		if err != nil {
			return uploadDirectory{}, err
		}
		directory, err := s.root.OpenRoot(relative)
		if err != nil {
			return uploadDirectory{}, errors.New("upload destination is not an accessible directory inside the authorized root")
		}
		return uploadDirectory{path: filepath.Join(s.root.Name(), relative), root: directory}, nil
	}

	path, isRoot, err := s.resolvePath(requestPath)
	if err != nil || runtime.GOOS == "windows" && isRoot {
		return uploadDirectory{}, errors.New("upload requires an absolute destination directory")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return uploadDirectory{}, errors.New("upload destination is not an accessible directory")
	}
	return uploadDirectory{path: path}, nil
}

func (d uploadDirectory) close() {
	if d.root != nil {
		_ = d.root.Close()
	}
}

func (d uploadDirectory) createTemp(transferID string) (*os.File, error) {
	prefix := agentUploadTempPrefix + transferID + "-"
	if d.root == nil {
		return os.CreateTemp(d.path, prefix+"*.tmp")
	}
	return d.root.OpenFile(prefix+uuid.NewString()+".tmp", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
}

func (d uploadDirectory) openReadWrite(name string) (*os.File, error) {
	if d.root == nil {
		return os.OpenFile(filepath.Join(d.path, name), os.O_RDWR, 0600)
	}
	return d.root.OpenFile(name, os.O_RDWR, 0600)
}

func (d uploadDirectory) remove(name string) error {
	if d.root == nil {
		return os.Remove(filepath.Join(d.path, name))
	}
	return d.root.Remove(name)
}

func (d uploadDirectory) lstat(name string) (os.FileInfo, error) {
	if d.root == nil {
		return os.Lstat(filepath.Join(d.path, name))
	}
	return d.root.Lstat(name)
}

func (d uploadDirectory) commit(source, destination string, overwrite bool) error {
	if d.root == nil {
		return commitAgentUpload(filepath.Join(d.path, source), filepath.Join(d.path, destination), overwrite)
	}
	if overwrite {
		return d.root.Rename(source, destination)
	}
	// An exclusive hard link preserves a file that appears after the conflict
	// check. The staging name is removed by receive after the commit.
	return d.root.Link(source, destination)
}

type directoryEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	IsDir   bool   `json:"isDir"`
	ModTime string `json:"modTime"`
}

func (s *Service) Browse(w http.ResponseWriter, r *http.Request) {
	if s.root == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	requestPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if requestPath == "" {
		requestPath = s.rootPath()
	}
	directory, err := s.uploadDirectory(requestPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer directory.close()
	handle, err := directory.root.Open(".")
	if err != nil {
		http.Error(w, "cannot read upload directory", http.StatusBadRequest)
		return
	}
	defer handle.Close()

	// Keep a large or busy directory from exhausting the gateway's memory.
	const maxEntries = 10000
	items, err := handle.ReadDir(maxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "cannot read upload directory", http.StatusBadRequest)
		return
	}
	if len(items) > maxEntries {
		http.Error(w, "upload directory contains too many entries", http.StatusUnprocessableEntity)
		return
	}
	entries := make([]directoryEntry, 0, len(items))
	for _, item := range items {
		name := item.Name()
		if strings.HasPrefix(name, agentUploadTempPrefix) {
			continue
		}
		info, err := directory.lstat(name)
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}
		entries = append(entries, directoryEntry{
			Name:    name,
			Path:    filepath.Join(directory.path, name),
			Size:    info.Size(),
			Mode:    info.Mode().String(),
			IsDir:   info.IsDir(),
			ModTime: info.ModTime().Format("2006-01-02 15:04:05"),
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	writeAgentFileJSON(w, entries)
}
