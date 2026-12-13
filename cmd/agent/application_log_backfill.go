package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"golang.org/x/time/rate"
)

const backfillBatchBytes = 64 << 10

type applicationLogBackfillRun struct {
	id     uint
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *applicationLogBackfillRun) sync(ctx context.Context, client *applicationLogHTTP, task *agentlogs.BackfillTask) {
	if r.done != nil {
		if task == nil || task.ID != r.id {
			r.cancel()
		}
		select {
		case <-r.done:
			r.cancel()
			*r = applicationLogBackfillRun{}
		default:
			return
		}
	}
	if task == nil {
		return
	}
	jobCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	*r = applicationLogBackfillRun{id: task.ID, cancel: cancel, done: done}
	go func() {
		defer close(done)
		client.backfill(jobCtx, *task)
	}()
}

type backfillReader struct {
	ctx    context.Context
	reader io.Reader
	limit  *rate.Limiter
}

func (r backfillReader) Read(buf []byte) (int, error) {
	if err := r.limit.WaitN(r.ctx, len(buf)); err != nil {
		return 0, err
	}
	return r.reader.Read(buf)
}

func (c *applicationLogHTTP) backfill(ctx context.Context, task agentlogs.BackfillTask) {
	if task.ID == 0 || task.Source.ID == 0 || task.Source.Revision != agentlogs.Revision(task.Source) ||
		!agentlogs.LogFileName.MatchString(task.File) || !slices.Contains(task.Source.Files, task.File) ||
		!filepath.IsAbs(task.Source.Directory) || !task.StartAt.Before(task.EndAt) {
		return
	}
	endpoint := fmt.Sprintf("/api/v1/public/application-logs/%d/push?backfill=%d", task.Source.ID, task.ID)
	send := func(batch agentlogs.BackfillBatch) error {
		body, err := json.Marshal(batch)
		if err == nil {
			_, err = c.request(ctx, http.MethodPost, endpoint, task.Source.Revision, body, task.ControlRevision)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("application log backfill %d: %v", task.ID, err)
		}
		return err
	}
	fail := func(message string) {
		if ctx.Err() == nil {
			_ = send(agentlogs.BackfillBatch{Error: message})
		}
	}

	filePath := filepath.Join(task.Source.Directory, task.File)
	parser := applicationLogWorker{source: task.Source, historical: true}
	file, info, identity, err := parser.open(filePath)
	if err != nil {
		fail("无法读取待补采文件")
		return
	}
	defer file.Close()
	size := info.Size()
	offset := task.Offset
	if task.Snapshot == "" {
		offset = max(0, size-agentlogs.BackfillReadLimit)
	} else {
		size = task.SnapshotBytes
	}
	if size < 0 || size > info.Size() || offset < 0 || offset > size {
		fail("补采文件大小已变化，请检查文件是否轮转")
		return
	}
	snapshot, err := backfillFileSnapshot(file, identity, size)
	if err != nil || (task.Snapshot != "" && snapshot != task.Snapshot) {
		fail("补采文件已轮转或被改写，已保留已入库记录")
		return
	}
	skipPartial := false
	if task.Snapshot == "" && offset > 0 {
		var previous [1]byte
		if _, err := file.ReadAt(previous[:], offset-1); err != nil {
			fail("无法读取补采文件的起始位置")
			return
		}
		skipPartial = previous[0] != '\n'
	}
	reads := rate.NewLimiter(backfillBatchBytes, backfillBatchBytes)
	sends := rate.NewLimiter(1, 1)
	for ctx.Err() == nil {
		reader := backfillReader{ctx: ctx, reader: io.NewSectionReader(file, offset, size-offset), limit: reads}
		batch, err := readApplicationLogBackfillBatch(reader, task, filePath, snapshot, size, offset, skipPartial)
		if err != nil {
			fail("补采读取中断，请检查文件是否被截断或轮转")
			return
		}
		if current, err := backfillFileSnapshot(file, identity, size); err != nil || current != snapshot {
			fail("补采文件在读取期间被改写，已保留已入库记录")
			return
		}
		if err := sends.Wait(ctx); err != nil || send(batch) != nil {
			return
		}
		if batch.Done {
			return
		}
		offset, skipPartial = batch.NextOffset, false
	}
}

func backfillFileSnapshot(file *os.File, identity string, size int64) (string, error) {
	anchor := make([]byte, min(size, 256))
	if len(anchor) > 0 {
		if _, err := file.ReadAt(anchor, size-int64(len(anchor))); err != nil {
			return "", err
		}
	}
	hash := sha256.New()
	fmt.Fprintf(hash, "%s:%d:", identity, size)
	hash.Write(anchor)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func readApplicationLogBackfillBatch(input io.Reader, task agentlogs.BackfillTask, filename, snapshot string, size, offset int64, skipPartial bool) (agentlogs.BackfillBatch, error) {
	result := agentlogs.BackfillBatch{Snapshot: snapshot, SnapshotBytes: size, Offset: offset, NextOffset: offset}
	reader := bufio.NewReaderSize(input, backfillBatchBytes)
	parser := applicationLogWorker{source: task.Source, historical: true}
	cursor := applicationLogCursor{}
	for result.NextOffset < size {
		line, count, err := backfillLine(reader)
		if err != nil || count == 0 || result.NextOffset+count > size {
			return result, errors.New("日志文件未达到补采快照长度")
		}
		startsRecord := task.Source.Format == "line" || applicationLogHeader.Match(line)
		if !skipPartial && startsRecord && (result.NextOffset-offset >= backfillBatchBytes || len(parser.entries) >= 128) {
			break
		}
		result.NextOffset += count
		if skipPartial {
			skipPartial = false
			continue
		}
		parser.line(&cursor, filename, line)
	}
	parser.flush(&cursor, filename)
	for _, entry := range parser.entries {
		stamp, err := strconv.ParseInt(entry.Timestamp, 10, 64)
		if err != nil || stamp == 0 {
			result.Skipped++
			continue
		}
		if stamp >= task.StartAt.UnixNano() && stamp < task.EndAt.UnixNano() {
			result.Entries = append(result.Entries, agentlogs.BackfillEntry{Timestamp: stamp, Level: entry.Level, Message: entry.Message})
		}
	}
	result.Done = result.NextOffset == size
	return result, nil
}

func backfillLine(reader *bufio.Reader) ([]byte, int64, error) {
	part, err := reader.ReadSlice('\n')
	count := int64(len(part))
	if !errors.Is(err, bufio.ErrBufferFull) {
		if errors.Is(err, io.EOF) {
			err = nil
		}
		if len(part) > 0 && part[len(part)-1] == '\n' {
			part = part[:len(part)-1]
		}
		return part, count, err
	}
	// Keep the header and bound memory while advancing over an oversized line.
	line := append([]byte(nil), part...)
	for errors.Is(err, bufio.ErrBufferFull) {
		part, err = reader.ReadSlice('\n')
		count += int64(len(part))
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return append(line, []byte(" [历史日志行已截断]")...), count, err
}
