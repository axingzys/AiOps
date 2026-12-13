package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	applicationLogUploadFiles  = 128
	applicationLogUploadTarget = 256 << 10
	applicationLogUploadLimit  = 3 << 20
)

func (w *applicationLogWorker) upload(ctx context.Context) error {
	pending, err := w.batches()
	if err != nil {
		return errors.New("读取日志队列失败")
	}
	if len(pending) == 0 {
		return nil
	}
	entries := []applicationLogEntry{}
	selected := []string{}
	estimated := 0
	for _, name := range pending[:min(len(pending), applicationLogUploadFiles)] {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var batch applicationLogBatch
		if applicationLogReadJSON(name, &batch) != nil {
			if len(selected) > 0 {
				break
			}
			return errors.New("日志待传批次损坏，已保留队列")
		}
		raw, err := json.Marshal(batch.Entries)
		if err != nil {
			return errors.New("日志待传批次编码失败，已保留队列")
		}
		// Entry JSON overestimates the wire payload (file/level labels are shared).
		// Never split a durable file into partially acknowledged entries.
		if len(selected) > 0 && estimated+len(raw) > applicationLogUploadTarget {
			break
		}
		selected = append(selected, name)
		entries = append(entries, batch.Entries...)
		estimated += len(raw)
		if estimated >= applicationLogUploadTarget {
			break
		}
	}
	type stream struct {
		Stream map[string]string `json:"stream"`
		Values [][2]string       `json:"values"`
	}
	streams := []stream{}
	indexes := map[string]int{}
	minimum := w.http.minimumTimestamp.Load()
	if minimum == 0 {
		minimum = time.Now().Add(-14*24*time.Hour + time.Minute).UnixNano()
	}
	dropped := 0
	for _, entry := range entries {
		if at, err := strconv.ParseInt(entry.Timestamp, 10, 64); err == nil && at < minimum {
			dropped++
			continue
		}
		key := entry.File + "\x00" + entry.Level
		index, ok := indexes[key]
		if !ok {
			index = len(streams)
			indexes[key] = index
			streams = append(streams, stream{Stream: map[string]string{"job": "opshub_application", "application": w.source.Application, "filename": entry.File, "level": entry.Level}})
		}
		streams[index].Values = append(streams[index].Values, [2]string{entry.Timestamp, entry.Message})
	}
	for i := range streams {
		sort.SliceStable(streams[i].Values, func(a, b int) bool {
			x, _ := strconv.ParseInt(streams[i].Values[a][0], 10, 64)
			y, _ := strconv.ParseInt(streams[i].Values[b][0], 10, 64)
			return x < y
		})
	}
	body, err := json.Marshal(struct {
		Streams []stream `json:"streams"`
	}{streams})
	if err != nil || len(body) > applicationLogUploadLimit {
		return errors.New("日志待传批次超过上传上限，已保留队列")
	}
	if len(streams) > 0 {
		if _, err = w.http.request(ctx, http.MethodPost, fmt.Sprintf("/api/v1/public/application-logs/%d/push", w.source.ID), w.source.Revision, body, w.controlRevision); err != nil {
			return err
		}
	}
	if dropped > 0 && w.state.Warning == "" {
		w.state.Warning = "超出 14 天保存期限的补采日志已跳过"
	}
	w.uploaded += uint64(len(entries) - dropped)
	w.state.UploadedLines = w.uploaded
	if err = w.saveCheckpoint(); err != nil {
		w.markStorageFailed("上传后保存日志断点失败，已保留批次")
		return errors.New("上传后保存日志断点失败，已保留批次")
	}
	// A lost acknowledgement may be retried (at least once), but no file is
	// removed before both remote acknowledgement and a durable local checkpoint.
	defer func() { _, _ = w.batches() }()
	for _, name := range selected {
		if err = os.Remove(name); err != nil {
			return errors.New("清理已确认日志批次失败")
		}
	}
	if dir, e := os.Open(w.dir); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (w *applicationLogWorker) probeFiles() (int, int64, bool, error) {
	active := 0
	var unread int64
	cursorCreated := false
	var issue error
	for _, name := range w.source.Files {
		if filepath.Base(name) != name || !strings.HasSuffix(name, ".log") {
			if issue == nil {
				issue = errors.New("日志文件配置无效")
			}
			continue
		}
		path := filepath.Join(w.source.Directory, name)
		f, info, identity, err := w.open(path)
		if err != nil {
			if issue == nil {
				issue = fmt.Errorf("日志文件不可读：%s", name)
			}
			continue
		}
		active++
		cursor := w.state.Cursors[path]
		if cursor == nil {
			// First subscription starts at EOF per readable file independently so a
			// missing sibling file never blocks or skips subsequent lines on this file.
			cursor = &applicationLogCursor{
				Path:           path,
				Identity:       identity,
				Offset:         info.Size(),
				LastTimestamps: map[string]int64{},
			}
			w.refreshCursorAnchor(f, cursor)
			w.state.Cursors[path] = cursor
			cursorCreated = true
			_ = f.Close()
			continue
		}
		_ = f.Close()
		if cursor.Identity == identity {
			unread += max(0, info.Size()-cursor.Offset)
		} else {
			unread += info.Size()
			if reader := w.readers[path]; reader != nil {
				if st, err := reader.file.Stat(); err == nil {
					unread += max(0, st.Size()-cursor.Offset)
				}
			}
		}
	}
	return active, unread, cursorCreated, issue
}

func (w *applicationLogWorker) hasOldBufferedMessage() bool {
	cutoff := time.Now().Add(-90 * time.Second).UnixNano()
	for _, cursor := range w.state.Cursors {
		if cursor.Message != "" && cursor.MessageTime > 0 && cursor.MessageTime < cutoff {
			return true
		}
	}
	return false
}
func (w *applicationLogWorker) oldestPendingTime() *time.Time {
	files, err := filepath.Glob(filepath.Join(w.dir, "batch-*.json"))
	if err != nil || len(files) == 0 {
		return nil
	}
	sort.Strings(files)
	var batch applicationLogBatch
	if applicationLogReadJSON(files[0], &batch) != nil {
		return nil
	}
	var oldest int64
	for _, entry := range batch.Entries {
		if n, err := strconv.ParseInt(entry.Timestamp, 10, 64); err == nil && n > 0 && (oldest == 0 || n < oldest) {
			oldest = n
		}
	}
	if oldest == 0 {
		return nil
	}
	at := time.Unix(0, oldest).UTC()
	return &at
}
