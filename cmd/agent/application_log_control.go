package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
)

func (c *applicationLogHTTP) acknowledge(ctx context.Context, control agentlogs.Control, issue string) error {
	body, _ := json.Marshal(agentlogs.ControlResult{Control: control, Error: issue})
	_, err := c.request(ctx, http.MethodPost, "/api/v1/public/application-log-agent/control", "", body)
	return err
}

// This path is derived solely from the Agent's own state root and numeric source
// ID. The configured business log directory is never used for deletion.
func removeApplicationLogState(root string, id uint) error {
	if id == 0 {
		return errors.New("采集状态编号无效")
	}
	dir := filepath.Join(root, strconv.FormatUint(uint64(id), 10))
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errors.New("读取采集缓存失败")
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("采集状态目录无效，未清理")
	}
	if err = os.RemoveAll(dir); err != nil {
		return errors.New("清理采集缓存失败")
	}
	return nil
}
