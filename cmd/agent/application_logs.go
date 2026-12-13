package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
)

const (
	applicationLogMaxSources        = agentlogs.MaxSources
	applicationLogMaxRecord         = 128 << 10
	applicationLogMaxQueue          = 16 << 20
	applicationLogReadBudget        = 64 << 10
	applicationLogCatchupReadBudget = 256 << 10
	applicationLogBatchMaxEntries   = 2000
	applicationLogBatchTargetBytes  = 512 << 10
	applicationLogBatchMaxEncoded   = 2 << 20
	applicationLogStepCommitBudget  = 4 << 20
)

var (
	applicationLogHeader     = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}[.,]\d{3})\s+.*?\b(TRACE|DEBUG|INFO|WARN|ERROR|FATAL)\b`)
	applicationLogNginxLevel = regexp.MustCompile(`\[(debug|info|notice|warn|error|crit|alert|emerg)\]`)
	applicationLogSecret     = regexp.MustCompile(`(?i)(["']?(?:password|passwd|secret|access[_-]?token|authorization|api[_-]?key)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
	applicationLogBearer     = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9_.~+/=-]+`)
	applicationLogURLSecret  = regexp.MustCompile(`(https?://)[^/@\s]+:[^/@\s]+@`)
)

type applicationLogHTTP struct {
	minimumTimestamp atomic.Int64
	base             string
	token            string
	version          string
	client           *http.Client
}

type applicationLogHTTPError int

func (e applicationLogHTTPError) Error() string {
	return fmt.Sprintf("平台日志接口返回 HTTP %d", e)
}

func (c *applicationLogHTTP) request(ctx context.Context, method, path, revision string, body []byte, control ...uint) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.version)
	if revision != "" {
		req.Header.Set("X-OpsHub-Log-Revision", revision)
	}
	if len(control) > 0 {
		req.Header.Set("X-OpsHub-Log-Control-Revision", strconv.FormatUint(uint64(control[0]), 10))
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接平台日志接口")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, errors.New("读取平台日志响应失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, applicationLogHTTPError(resp.StatusCode)
	}
	return data, nil
}

type applicationLogTask struct {
	cancel          context.CancelFunc
	done            chan struct{}
	revision        string
	controlRevision uint
}

// Config and log delivery use a separate loop/client, never blocking resource
// snapshots. Authentication is the installed Agent identity, scoped by the server.
func (a *agentApp) runApplicationLogs(ctx context.Context) {
	endpoint, err := url.Parse(a.cfg.ReportURL)
	if err != nil || endpoint.Host == "" || endpoint.User != nil {
		return
	}
	if endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return
	}
	endpoint.Path = ""
	endpoint.RawQuery = ""
	endpoint.Fragment = ""
	client := &applicationLogHTTP{base: strings.TrimRight(endpoint.String(), "/"), token: a.cfg.AccessToken, version: a.cfg.Version, client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	root := strings.TrimSpace(a.cfg.ApplicationLogsStateDir)
	if root == "" {
		root = "/var/lib/opshub-agent/application-logs"
		if runtime.GOOS == "windows" {
			root = filepath.Join(os.Getenv("ProgramData"), "OpsHubAgent", "application-logs")
		}
	}
	sum := sha256.Sum256([]byte(client.base + "/" + strconv.FormatUint(uint64(a.cfg.HostID), 10)))
	root = filepath.Join(root, hex.EncodeToString(sum[:8]))
	budget := newApplicationLogHostBudget(root)
	var history applicationLogBackfillRun
	tasks := map[uint]applicationLogTask{}
	acknowledged := map[uint]agentlogs.Control{}
	stop := func(id uint) { task := tasks[id]; task.cancel(); <-task.done; delete(tasks, id) }
	defer func() {
		if history.cancel != nil {
			history.cancel()
		}
		for id := range tasks {
			stop(id)
		}
	}()
	syncConfig := func() {
		data, err := client.request(ctx, http.MethodGet, "/api/v1/public/application-log-agent/config", "", nil)
		if err != nil {
			var status applicationLogHTTPError
			if errors.As(err, &status) && (status == 401 || status == 403 || status == 404) {
				for id := range tasks {
					stop(id)
				}
			}
			if len(tasks) > 0 {
				log.Printf("application logs: %v", err)
			}
			return
		}
		var envelope struct {
			Code *int                 `json:"code"`
			Data agentlogs.Assignment `json:"data"`
		}
		if json.Unmarshal(data, &envelope) != nil || envelope.Code == nil || *envelope.Code != 0 {
			return
		}
		sources := envelope.Data.Sources
		if envelope.Data.MinimumTimestamp > 0 {
			client.minimumTimestamp.Store(envelope.Data.MinimumTimestamp)
		}
		controls := map[uint]agentlogs.Control{}
		for _, control := range envelope.Data.Controls {
			if control.SourceID == 0 {
				continue
			}
			controls[control.SourceID] = control
			if control.State != "paused" && control.State != "deleted" {
				continue
			}
			if _, ok := tasks[control.SourceID]; ok {
				stop(control.SourceID)
			}
			if old, ok := acknowledged[control.SourceID]; ok && old == control {
				continue
			}
			issue := ""
			if control.State == "deleted" {
				if err := removeApplicationLogState(root, control.SourceID); err != nil {
					issue = err.Error()
				} else {
					budget.queue(filepath.Join(root, strconv.FormatUint(uint64(control.SourceID), 10)), 0)
				}
			}
			if err := client.acknowledge(ctx, control, issue); err == nil && issue == "" {
				acknowledged[control.SourceID] = control
			}
		}
		if len(sources) > applicationLogMaxSources {
			log.Print("application logs: 日志源数量超过 Agent 上限")
			return
		}
		wanted := map[uint]bool{}
		for _, source := range sources {
			if source.ID == 0 || source.Revision != agentlogs.Revision(source) || len(source.Files) == 0 || len(source.Files) > 8 || !filepath.IsAbs(source.Directory) {
				continue
			}
			control, hasControl := controls[source.ID]
			if hasControl && (control.State != "running" || control.ConfigRevision != source.Revision) {
				continue
			}
			wanted[source.ID] = true
			if task, ok := tasks[source.ID]; ok {
				if task.revision == source.Revision && task.controlRevision == control.Revision {
					continue
				}
				stop(source.ID)
			}
			workerCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			worker := &applicationLogWorker{source: source, http: client, dir: filepath.Join(root, strconv.FormatUint(uint64(source.ID), 10)), budget: budget, controlRevision: control.Revision}
			tasks[source.ID] = applicationLogTask{cancel: cancel, done: done, revision: source.Revision, controlRevision: control.Revision}
			delete(acknowledged, source.ID)
			go func() { defer close(done); worker.run(workerCtx) }()
		}
		for id := range tasks {
			if !wanted[id] {
				stop(id)
			}
		}
		for id := range acknowledged {
			if _, ok := controls[id]; !ok {
				delete(acknowledged, id)
			}
		}
		history.sync(ctx, client, envelope.Data.Backfill)
		for _, task := range envelope.Data.Discovery {
			client.discover(ctx, task)
		}
	}
	syncConfig()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			syncConfig()
		}
	}
}

type applicationLogCursor struct {
	Path           string           `json:"path"`
	Identity       string           `json:"identity"`
	Offset         int64            `json:"offset"`
	Anchor         []byte           `json:"anchor,omitempty"`
	Partial        []byte           `json:"partial,omitempty"`
	Discarding     bool             `json:"discarding,omitempty"`
	Message        string           `json:"message,omitempty"`
	MessageTime    int64            `json:"messageTime,omitempty"`
	Level          string           `json:"level,omitempty"`
	Lines          int              `json:"lines,omitempty"`
	LastInput      int64            `json:"lastInput,omitempty"`
	LastTimestamps map[string]int64 `json:"lastTimestamps,omitempty"`
}

type applicationLogCheckpoint struct {
	Warning       string                           `json:"warning,omitempty"`
	Sequence      uint64                           `json:"sequence"`
	UploadedLines uint64                           `json:"uploadedLines"`
	Cursors       map[string]*applicationLogCursor `json:"cursors"`
}

type applicationLogEntry struct {
	File      string `json:"file"`
	Level     string `json:"level"`
	Timestamp string `json:"timestamp"`
	Message   string `json:"message"`
}

type applicationLogBatch struct {
	Checkpoint applicationLogCheckpoint `json:"checkpoint"`
	Entries    []applicationLogEntry    `json:"entries"`
}

type applicationLogReader struct {
	file     *os.File
	eofSince time.Time
}

type applicationLogWorker struct {
	pendingBatches  int
	unreadBytes     int64
	backfilling     bool
	draining        bool
	oldestPendingAt *time.Time

	controlRevision uint
	budget          *applicationLogHostBudget
	source          agentlogs.Source
	http            *applicationLogHTTP
	dir             string
	state              applicationLogCheckpoint
	readers            map[string]*applicationLogReader
	entries            []applicationLogEntry
	entriesBytes       int
	stepCommittedBytes int
	pending            int64
	uploaded           uint64
	lastIssue          string
	lastHeartbeat      time.Time
	retryAt            time.Time
	retryDelay         time.Duration
	storageFailed      bool
	storageRetryAt     time.Time
	nextFile           int
	historical         bool
}

func applicationLogAtomicJSON(name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(name+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name+".tmp", name); err != nil {
		return err
	}
	// Directory sync is supported by the Linux deployment; Windows may reject it.
	if dir, e := os.Open(filepath.Dir(name)); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func applicationLogReadJSON(name string, out any) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(out)
}

func (w *applicationLogWorker) load() error {
	if err := os.MkdirAll(w.dir, 0700); err != nil {
		return err
	}
	_ = os.Chmod(w.dir, 0700)
	w.state.Cursors = map[string]*applicationLogCursor{}
	err := applicationLogReadJSON(filepath.Join(w.dir, "checkpoint.json"), &w.state)
	if err != nil && !os.IsNotExist(err) {
		return errors.New("读取日志断点失败，未重置已有位置")
	}
	pending, err := w.batches()
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		var batch applicationLogBatch
		if err = applicationLogReadJSON(pending[len(pending)-1], &batch); err != nil {
			return errors.New("读取日志待传队列失败")
		}
		if batch.Checkpoint.Sequence > w.state.Sequence {
			w.state = batch.Checkpoint
		}
	}
	if w.state.Cursors == nil {
		w.state.Cursors = map[string]*applicationLogCursor{}
	}
	w.uploaded = w.state.UploadedLines
	wanted := map[string]bool{}
	for _, name := range w.source.Files {
		wanted[filepath.Join(w.source.Directory, name)] = true
	}
	for path := range w.state.Cursors {
		if !wanted[path] {
			delete(w.state.Cursors, path)
		}
	}
	return w.saveCheckpoint()
}

func (w *applicationLogWorker) saveCheckpoint() error {
	return applicationLogAtomicJSON(filepath.Join(w.dir, "checkpoint.json"), w.state)
}
func (w *applicationLogWorker) batches() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(w.dir, "batch-*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	w.pending = 0
	for _, p := range files {
		f, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		w.pending += f.Size()
	}
	w.pendingBatches = len(files)
	w.budget.queue(w.dir, w.pending)
	return files, nil
}

func (w *applicationLogWorker) run(ctx context.Context) {
	w.readers = map[string]*applicationLogReader{}
	defer func() {
		for _, r := range w.readers {
			_ = r.file.Close()
		}
	}()
	if err := w.load(); err != nil {
		w.lastIssue = err.Error()
		w.storageFailed = true
		w.heartbeat(ctx, 0)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.heartbeat(ctx, 0)
			}
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	w.step(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			w.step(ctx)
		}
	}
}

func (w *applicationLogWorker) markStorageFailed(msg string) {
	w.storageFailed = true
	w.storageRetryAt = time.Now().Add(15 * time.Second)
	if msg != "" {
		w.lastIssue = msg
	}
}

func (w *applicationLogWorker) refreshCursorAnchor(file *os.File, cursor *applicationLogCursor) {
	if file == nil || cursor == nil || cursor.Offset <= 0 {
		return
	}
	anchor := make([]byte, int(min(cursor.Offset, 64)))
	n, _ := file.ReadAt(anchor, cursor.Offset-int64(len(anchor)))
	cursor.Anchor = anchor[:n]
}

func (w *applicationLogWorker) step(ctx context.Context) {
	if !w.budget.enter(ctx) {
		return
	}
	defer w.budget.leave()
	if w.storageFailed {
		if !w.storageRetryAt.IsZero() && time.Now().After(w.storageRetryAt) {
			if _, err := w.batches(); err == nil && w.saveCheckpoint() == nil {
				w.storageFailed = false
				w.storageRetryAt = time.Time{}
			} else {
				w.storageRetryAt = time.Now().Add(30 * time.Second)
			}
		}
		if w.storageFailed {
			w.heartbeat(ctx, 0)
			return
		}
	}
	issue := ""
	queueErr := error(nil)
	if _, err := w.batches(); err != nil {
		queueErr = err
		issue = "读取日志队列失败"
	}
	if w.pending >= 8<<20 || w.pendingBatches >= 128 {
		w.draining = true
	}
	// Deliver durable work before reading more bytes. One bounded request may
	// acknowledge many old files; an outage never discards or rewrites them.
	if queueErr == nil && !w.storageFailed && time.Now().After(w.retryAt) {
		if err := w.upload(ctx); err != nil {
			issue = err.Error()
			if w.retryDelay == 0 {
				w.retryDelay = time.Second
			} else {
				w.retryDelay = min(w.retryDelay*2, time.Minute)
			}
			w.retryAt = time.Now().Add(w.retryDelay)
		} else {
			w.retryDelay = 0
			w.retryAt = time.Time{}
		}
	}
	if w.storageFailed {
		if issue != "" {
			w.lastIssue = issue
		}
		w.heartbeat(ctx, 0)
		return
	}
	if w.draining && w.pending <= 1<<20 && w.pendingBatches <= 16 {
		w.draining = false
	}
	active, unread, cursorCreated, probeErr := w.probeFiles()
	if cursorCreated && queueErr == nil {
		if err := w.saveCheckpoint(); err != nil {
			issue = "持久化日志断点或队列失败，已暂停读取"
			w.markStorageFailed(issue)
			w.heartbeat(ctx, active)
			return
		}
	}
	if probeErr != nil && issue == "" {
		issue = probeErr.Error()
	}
	w.unreadBytes = unread
	w.entries = nil
	w.entriesBytes = 0
	w.stepCommittedBytes = 0
	// Queue pressure is flow control, not a file or transport error. Missing sibling
	// files report an issue while still allowing readable files to advance.
	deferredRead := w.draining || w.pending >= applicationLogMaxQueue
	canRead := queueErr == nil && !w.storageFailed && !deferredRead && active > 0
	if canRead && !w.budget.beginRead() {
		canRead = false
		deferredRead = true
	}
	if canRead {
		func() {
			defer w.budget.endRead()
			budget := applicationLogReadBudget
			if w.backfilling || unread >= int64(applicationLogReadBudget) {
				budget = applicationLogCatchupReadBudget
			}
			if w.budget != nil {
				if err := w.budget.reads.WaitN(ctx, budget); err != nil {
					return
				}
			}
			changed := false
			for offset := range w.source.Files {
				if ctx.Err() != nil || w.storageFailed || budget <= 0 {
					break
				}
				name := w.source.Files[(w.nextFile+offset)%len(w.source.Files)]
				if filepath.Base(name) != name || !strings.HasSuffix(name, ".log") {
					if issue == "" {
						issue = "日志文件配置无效"
					}
					continue
				}
				_, dirty, err := w.read(filepath.Join(w.source.Directory, name), &budget)
				if err != nil {
					if w.storageFailed {
						issue = "持久化日志断点或队列失败，已暂停读取"
						break
					}
					if issue == "" {
						issue = err.Error()
					}
				}
				changed = changed || dirty
			}
			if len(w.source.Files) > 0 {
				w.nextFile = (w.nextFile + 1) % len(w.source.Files)
			}
			if !w.storageFailed && (changed || len(w.entries) > 0) {
				if err := w.commit(); err != nil {
					issue = "持久化日志断点或队列失败，已暂停读取"
					w.markStorageFailed(issue)
				}
			}
			if _, err := w.batches(); err != nil && issue == "" {
				issue = "读取日志队列失败"
			}
		}()
		var postCursorCreated bool
		active, w.unreadBytes, postCursorCreated, probeErr = w.probeFiles()
		if postCursorCreated && !w.storageFailed {
			_ = w.saveCheckpoint()
		}
		if probeErr != nil && issue == "" {
			issue = probeErr.Error()
		}
	}
	if !w.retryAt.IsZero() && time.Now().Before(w.retryAt) && issue == "" {
		issue = "日志上传重试中"
	}
	w.backfilling = deferredRead || w.pending >= 256<<10 || w.pendingBatches >= 32 || w.unreadBytes >= int64(applicationLogReadBudget) || w.hasOldBufferedMessage()
	w.lastIssue = issue
	w.heartbeat(ctx, active)
}

func (w *applicationLogWorker) writeBatchSlice(slice []applicationLogEntry) error {
	if len(slice) == 0 {
		return nil
	}
	nextSeq := w.state.Sequence + 1
	checkpointCopy := w.state
	checkpointCopy.Sequence = nextSeq
	batch := applicationLogBatch{Checkpoint: checkpointCopy, Entries: slice}
	encoded, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	if len(encoded) > applicationLogBatchMaxEncoded && len(slice) > 1 {
		mid := len(slice) / 2
		if err := w.writeBatchSlice(slice[:mid]); err != nil {
			return err
		}
		return w.writeBatchSlice(slice[mid:])
	}
	if len(encoded) > applicationLogQueueReservation {
		return errors.New("单条日志批次超过容量上限")
	}
	w.state.Sequence = nextSeq
	name := filepath.Join(w.dir, fmt.Sprintf("batch-%020d.json", w.state.Sequence))
	if err := applicationLogAtomicJSON(name, batch); err != nil {
		return err
	}
	w.stepCommittedBytes += len(encoded)
	return nil
}

func (w *applicationLogWorker) commit() error {
	w.state.UploadedLines = w.uploaded
	if len(w.entries) > 0 {
		pendingEntries := w.entries
		w.entries = nil
		w.entriesBytes = 0
		if err := w.writeBatchSlice(pendingEntries); err != nil {
			return err
		}
	}
	// This must be durable before acknowledging/deleting any queued batch. An
	// interrupted checkpoint can be recovered from the newest durable batch.
	return w.saveCheckpoint()
}

func (w *applicationLogWorker) heartbeat(ctx context.Context, active int) {
	if time.Since(w.lastHeartbeat) < 30*time.Second {
		return
	}
	w.lastHeartbeat = time.Now()
	_, _ = w.batches()
	w.oldestPendingAt = w.oldestPendingTime()
	if w.oldestPendingAt != nil && time.Since(*w.oldestPendingAt) > 90*time.Second {
		w.backfilling = true
	}
	health := agentlogs.Health{Healthy: w.lastIssue == "" && active == len(w.source.Files) && !w.storageFailed, Revision: w.source.Revision, Error: w.lastIssue, ActiveFiles: active, PendingBytes: w.pending, UploadedLines: w.uploaded, ControlRevision: w.controlRevision, Warning: w.state.Warning, Backfilling: w.backfilling, PendingBatches: w.pendingBatches, UnreadBytes: w.unreadBytes, OldestPendingAt: w.oldestPendingAt}
	data, _ := json.Marshal(health)
	_, err := w.http.request(ctx, http.MethodPost, fmt.Sprintf("/api/v1/public/application-logs/%d/heartbeat", w.source.ID), w.source.Revision, data, w.controlRevision)
	if err != nil {
		log.Printf("application logs source %d health: %v", w.source.ID, err)
	}
}

func (w *applicationLogWorker) read(path string, budget *int) (bool, bool, error) {
	cursor := w.state.Cursors[path]
	reader := w.readers[path]
	dirty := false
	if reader == nil {
		file, info, identity, err := w.open(path)
		if err != nil {
			return false, false, errors.New("日志文件不可读：" + filepath.Base(path))
		}
		if cursor == nil {
			cursor = &applicationLogCursor{Path: path, Identity: identity, Offset: info.Size(), LastTimestamps: map[string]int64{}}
			w.state.Cursors[path] = cursor
			dirty = true
		} else if cursor.Identity != identity {
			// Keep draining the renamed file when its identity is still present under
			// the configured log directory. Never follow symlinked directories.
			if old := w.findRotated(cursor.Identity); old != nil {
				_ = file.Close()
				file = old
			} else {
				w.state.Warning = "原断点文件已无法读取，暂停或离线期间部分日志无法补采"
				if len(cursor.Partial) > 0 {
					w.line(cursor, path, cursor.Partial)
				}
				w.flush(cursor, path)
				cursor.Identity = identity
				cursor.Offset = 0
				cursor.Anchor = nil
				cursor.Partial = nil
				dirty = true
			}
		}
		reader = &applicationLogReader{file: file}
		w.readers[path] = reader
	}
	info, err := reader.file.Stat()
	if err != nil {
		return false, false, errors.New("读取日志文件状态失败")
	}
	if info.Size() < cursor.Offset || !applicationLogAnchorMatches(reader.file, cursor) {
		if len(cursor.Partial) > 0 {
			w.line(cursor, path, cursor.Partial)
			cursor.Partial = nil
		}
		w.flush(cursor, path)
		cursor.Offset = 0
		cursor.Anchor = nil
		cursor.Discarding = false
		dirty = true
	}
	amount := min(*budget, int(min(info.Size()-cursor.Offset, int64(applicationLogCatchupReadBudget))))
	if amount > 0 {
		raw := make([]byte, amount)
		n, readErr := reader.file.ReadAt(raw, cursor.Offset)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return false, dirty, errors.New("读取日志文件失败")
		}
		raw = raw[:n]
		consumed := 0
		if n > 0 {
			cursor.LastInput = time.Now().UnixNano()
			reader.eofSince = time.Time{}
		}
		for len(raw) > 0 {
			if w.stepCommittedBytes >= applicationLogStepCommitBudget || w.pending+int64(w.stepCommittedBytes) >= applicationLogMaxQueue {
				*budget = 0
				break
			}
			end := bytes.IndexByte(raw, '\n')
			part := raw
			stepBytes := len(raw)
			if end >= 0 {
				part = raw[:end]
				stepBytes = end + 1
			}
			remaining := applicationLogMaxRecord - len(cursor.Partial)
			if len(part) > remaining {
				cursor.Partial = append(cursor.Partial, part[:remaining]...)
				cursor.Discarding = true
			} else {
				cursor.Partial = append(cursor.Partial, part...)
			}
			cursor.Offset += int64(stepBytes)
			consumed += stepBytes
			dirty = true
			if end < 0 {
				break
			}
			if cursor.Discarding {
				cursor.Partial = append(cursor.Partial, []byte(" [记录过长，已截断]")...)
			}
			w.line(cursor, path, cursor.Partial)
			cursor.Partial = nil
			cursor.Discarding = false
			raw = raw[end+1:]
			if len(w.entries) >= applicationLogBatchMaxEntries || w.entriesBytes >= applicationLogBatchTargetBytes {
				w.refreshCursorAnchor(reader.file, cursor)
				if err := w.commit(); err != nil {
					w.markStorageFailed("持久化日志断点或队列失败，已暂停读取")
					return false, false, err
				}
				dirty = false
			}
		}
		*budget = max(0, *budget-consumed)
	}
	if cursor.Offset > 0 {
		w.refreshCursorAnchor(reader.file, cursor)
	}
	if cursor.LastInput > 0 && time.Since(time.Unix(0, cursor.LastInput)) >= 3*time.Second {
		if len(cursor.Partial) > 0 {
			w.line(cursor, path, cursor.Partial)
			cursor.Partial = nil
			dirty = true
		}
		if cursor.Message != "" {
			w.flush(cursor, path)
			dirty = true
		}
	}
	if cursor.Offset >= info.Size() {
		if reader.eofSince.IsZero() {
			reader.eofSince = time.Now()
		}
		file, _, identity, openErr := w.open(path)
		if openErr == nil {
			_ = file.Close()
			if identity != cursor.Identity && time.Since(reader.eofSince) >= 3*time.Second {
				if len(cursor.Partial) > 0 {
					w.line(cursor, path, cursor.Partial)
					cursor.Partial = nil
				}
				w.flush(cursor, path)
				_ = reader.file.Close()
				delete(w.readers, path)
				cursor.Identity = identity
				cursor.Offset = 0
				cursor.Anchor = nil
				cursor.Discarding = false
				dirty = true
			}
		} else {
			return false, dirty, errors.New("当前日志文件不可读：" + filepath.Base(path))
		}
	}
	return true, dirty, nil
}

func applicationLogAnchorMatches(file *os.File, cursor *applicationLogCursor) bool {
	if len(cursor.Anchor) == 0 {
		return true
	}
	if cursor.Offset < int64(len(cursor.Anchor)) {
		return false
	}
	b := make([]byte, len(cursor.Anchor))
	n, err := file.ReadAt(b, cursor.Offset-int64(len(b)))
	return (err == nil || err == io.EOF) && n == len(b) && bytes.Equal(b, cursor.Anchor)
}

func (w *applicationLogWorker) open(path string) (*os.File, os.FileInfo, string, error) {
	dir, err := filepath.EvalSymlinks(w.source.Directory)
	if err != nil {
		return nil, nil, "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, nil, "", err
	}
	rel, err := filepath.Rel(dir, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, nil, "", errors.New("日志文件越过配置目录")
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, nil, "", err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, "", errors.New("日志路径不是普通文件")
	}
	identity, err := applicationLogFileIdentity(f, info)
	if err != nil {
		_ = f.Close()
		return nil, nil, "", err
	}
	return f, info, identity, nil
}

func (w *applicationLogWorker) findRotated(identity string) *os.File {
	var result *os.File
	inspected := 0
	root, err := filepath.EvalSymlinks(w.source.Directory)
	if err != nil {
		return nil
	}
	_ = filepath.WalkDir(root, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		inspected++
		if inspected > 5000 {
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(root, path)
		if item.IsDir() {
			if strings.Count(rel, string(filepath.Separator)) >= 2 {
				return filepath.SkipDir
			}
			return nil
		}
		if !item.Type().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		info, err := f.Stat()
		if err == nil {
			if id, e := applicationLogFileIdentity(f, info); e == nil && id == identity {
				result = f
				return filepath.SkipAll
			}
		}
		_ = f.Close()
		return nil
	})
	return result
}

func (w *applicationLogWorker) line(cursor *applicationLogCursor, path string, raw []byte) {
	line := strings.TrimSuffix(string(bytes.ToValidUTF8(raw, []byte("�"))), "\r")
	if line == "" {
		return
	}
	if w.source.Format == "line" {
		w.flush(cursor, path)
		cursor.MessageTime = w.defaultLogTimestamp()
		cursor.Level = "INFO"
		cursor.Message = line
		cursor.Lines = 1
		if strings.Contains(strings.ToLower(filepath.Base(path)), "error") {
			cursor.Level = "ERROR"
		}
		if level := applicationLogNginxLevel.FindStringSubmatch(line); len(level) > 0 {
			switch level[1] {
			case "debug":
				cursor.Level = "DEBUG"
			case "info", "notice":
				cursor.Level = "INFO"
			case "warn":
				cursor.Level = "WARN"
			default:
				cursor.Level = "ERROR"
			}
		}
		// Nginx error and combined access formats carry independent timestamps.
		if len(line) >= 19 {
			if at, err := time.ParseInLocation("2006/01/02 15:04:05", line[:19], time.FixedZone("Asia/Shanghai", 8*3600)); err == nil {
				cursor.MessageTime = at.UnixNano()
			}
		}
		if start := strings.Index(line, "["); start >= 0 {
			if end := strings.Index(line[start:], "]"); end > 0 {
				if at, err := time.Parse("02/Jan/2006:15:04:05 -0700", line[start+1:start+end]); err == nil {
					cursor.MessageTime = at.UnixNano()
				}
			}
		}
		w.flush(cursor, path)
		return
	}
	header := applicationLogHeader.FindStringSubmatch(line)
	// Logback exception class names need not be indented. Everything after a
	// timestamped header belongs to that record until the next header or timeout.
	continuation := len(header) == 0 && cursor.Message != ""
	if !continuation {
		w.flush(cursor, path)
		cursor.MessageTime = w.defaultLogTimestamp()
		cursor.Level = "INFO"
		file := strings.ToLower(filepath.Base(path))
		if strings.Contains(file, "error") {
			cursor.Level = "ERROR"
		} else if strings.Contains(file, "warn") {
			cursor.Level = "WARN"
		}
		if len(header) > 0 {
			cursor.Level = header[2]
			stamp := strings.ReplaceAll(header[1], ",", ".")
			if at, err := time.ParseInLocation("2006-01-02 15:04:05.000", stamp, time.FixedZone("Asia/Shanghai", 8*3600)); err == nil {
				cursor.MessageTime = at.UnixNano()
			}
		}
		cursor.Lines = 0
		cursor.Message = ""
	}
	if cursor.Lines < 256 && len(cursor.Message) < applicationLogMaxRecord {
		if cursor.Message != "" {
			cursor.Message += "\n"
		}
		cursor.Message += line
		if len(cursor.Message) > applicationLogMaxRecord {
			cursor.Message = cursor.Message[:applicationLogMaxRecord]
			for !utf8.ValidString(cursor.Message) {
				cursor.Message = cursor.Message[:len(cursor.Message)-1]
			}
			cursor.Message += " [记录过长，已截断]"
		}
	}
	if cursor.Lines == 256 {
		cursor.Message += "\n[异常堆栈超过 256 行，已截断]"
	}
	cursor.Lines++
}

func (w *applicationLogWorker) defaultLogTimestamp() int64 {
	if w.historical {
		return 0
	}
	return time.Now().UnixNano()
}

func (w *applicationLogWorker) flush(cursor *applicationLogCursor, path string) {
	if cursor.Message == "" {
		return
	}
	message := applicationLogBearer.ReplaceAllString(cursor.Message, "Bearer [REDACTED]")
	message = applicationLogSecret.ReplaceAllString(message, "${1}[REDACTED]")
	message = applicationLogURLSecret.ReplaceAllString(message, "${1}[REDACTED]@")
	ts := cursor.MessageTime
	// Preserve the timestamp in the application record. Concurrent application
	// threads can append slightly out of order; moving it to the previous event's
	// time would change incident windows and the report's discovery time.
	entry := applicationLogEntry{File: path, Level: cursor.Level, Timestamp: strconv.FormatInt(ts, 10), Message: message}
	w.entries = append(w.entries, entry)
	w.entriesBytes += len(entry.File) + len(entry.Level) + len(entry.Timestamp) + len(entry.Message) + 64
	cursor.Message = ""
	cursor.Lines = 0
}
