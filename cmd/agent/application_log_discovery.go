package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
)

// Discovery only stats regular .log files in the requested subdirectory of
// matching services. It does not read log contents.
func discoverApplicationLogs(ctx context.Context, request agentlogs.DiscoveryRequest) agentlogs.DiscoveryResult {
	out := agentlogs.DiscoveryResult{ScannedAt: time.Now().UTC(), Candidates: []agentlogs.DiscoveredSource{}}
	request, err := agentlogs.NormalizeDiscovery(request)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if runtime.GOOS != "linux" {
		out.Error = "批量目录发现目前支持 Linux Agent"
		return out
	}
	rootPath, err := filepath.EvalSymlinks(request.Root)
	if err != nil || rootPath != request.Root {
		out.Error = "公共目录不可读或包含符号链接"
		return out
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		out.Error = "公共目录不可读"
		return out
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		out.Error = "公共目录不可读"
		return out
	}
	defer f.Close()
	entries, err := f.ReadDir(1001)
	if err != nil && err != io.EOF && len(entries) == 0 {
		out.Error = "读取公共目录失败"
		return out
	}
	if len(entries) > 1000 {
		out.Error = "公共目录超过 1000 项，请缩小扫描范围"
		return out
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if ctx.Err() != nil {
			out.Error = "扫描超时，请缩小目录范围"
			return out
		}
		matched, _ := filepath.Match(request.ServicePattern, e.Name())
		if !matched || !e.IsDir() || !agentlogs.ApplicationName.MatchString(e.Name()) {
			continue
		}
		relative := filepath.Join(e.Name(), filepath.FromSlash(request.LogSubdir))
		d, err := openDiscoveryLogDir(root, relative)
		if os.IsNotExist(err) {
			continue
		}
		row := agentlogs.DiscoveredSource{Application: e.Name(), Directory: filepath.Join(rootPath, relative), Profile: "generic", Files: []agentlogs.DiscoveredFile{}}
		if err != nil {
			row.Error = "日志目录不可读"
			out.Candidates = append(out.Candidates, row)
			continue
		}
		files, readErr := d.ReadDir(2001)
		_ = d.Close()
		if len(files) > 2000 {
			row.Error = "日志目录超过 2000 项"
		} else if readErr != nil && readErr != io.EOF && len(files) == 0 {
			row.Error = "读取日志目录失败"
		} else {
			for _, file := range files {
				if !agentlogs.LogFileName.MatchString(file.Name()) || file.Type()&os.ModeSymlink != 0 {
					continue
				}
				info, err := file.Info()
				if err != nil || !info.Mode().IsRegular() {
					continue
				}
				row.Files = append(row.Files, agentlogs.DiscoveredFile{Name: file.Name(), Size: info.Size(), ModifiedAt: info.ModTime().UTC()})
			}
		}
		sort.Slice(row.Files, func(i, j int) bool { return row.Files[i].Name < row.Files[j].Name })
		for _, file := range row.Files {
			if file.Name == "log_error.log" || file.Name == "log_warn.log" {
				row.Profile = "java"
				break
			}
			if file.Name == "access.log" || file.Name == "host.access.log" || file.Name == "error.log" {
				row.Profile = "nginx"
			}
		}
		if len(row.Files) == 0 && row.Error == "" {
			row.Profile = "empty"
		}
		out.Candidates = append(out.Candidates, row)
	}
	return out
}

func openDiscoveryLogDir(root *os.Root, relative string) (*os.File, error) {
	current := root
	defer func() {
		if current != root {
			_ = current.Close()
		}
	}()
	for _, name := range strings.Split(relative, string(filepath.Separator)) {
		before, err := current.Lstat(name)
		if err != nil || !before.IsDir() {
			return nil, os.ErrNotExist
		}
		next, err := current.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		// Check that the opened directory is the one inspected above. This also
		// handles a directory being replaced with a symlink while scanning.
		after, err := next.Stat(".")
		if err != nil || !os.SameFile(before, after) {
			_ = next.Close()
			return nil, os.ErrNotExist
		}
		if current != root {
			_ = current.Close()
		}
		current = next
	}
	return current.Open(".")
}

func (c *applicationLogHTTP) discover(ctx context.Context, task agentlogs.DiscoveryTask) {
	scanCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result := discoverApplicationLogs(scanCtx, task.Request)
	body, _ := json.Marshal(result)
	if len(body) > 1<<20 {
		body, _ = json.Marshal(agentlogs.DiscoveryResult{ScannedAt: time.Now().UTC(), Candidates: []agentlogs.DiscoveredSource{}, Error: "扫描结果过多，请缩小目录范围"})
	}
	_, _ = c.request(ctx, http.MethodPost, "/api/v1/public/application-log-agent/discovery/"+task.ID, "", body)
}
