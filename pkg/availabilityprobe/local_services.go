package availabilityprobe

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func commandOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = io.Discard
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	b, e := io.ReadAll(io.LimitReader(stdout, MaxBody+1))
	if e != nil || len(b) > MaxBody {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("output exceeded limit")
	}
	if e = cmd.Wait(); e != nil {
		return nil, e
	}
	return b, nil
}
func localProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "unknown", Message: "执行主机缺少对应查询工具或服务不可读取"}
	switch c.Type {
	case "docker":
		if _, e := exec.LookPath("docker"); e != nil {
			return Result{Status: "unknown", Message: "所选 Agent 未安装 Docker CLI"}
		}
		if _, e := commandOutput(ctx, "docker", "version", "--format", "{{.Server.Version}}"); e != nil {
			return Result{Status: "unknown", Message: "所选主机的 Docker 服务不可查询"}
		}
		b, e := commandOutput(ctx, "docker", "inspect", "--type", "container", "--format", "{{json .State}}", c.Target)
		if e != nil {
			return Result{Status: "abnormal", Message: "容器不存在或 Docker 查询失败"}
		}
		var state struct {
			Status  string
			Running bool
			Health  *struct{ Status string }
		}
		if json.Unmarshal(b, &state) != nil {
			return fail
		}
		r := Result{Status: "normal", Message: "Docker 容器运行正常", Observed: state.Status}
		if !state.Running {
			r.Status = "abnormal"
			r.Message = "Docker 容器未运行"
		}
		if state.Health != nil {
			r.Observed += " / " + state.Health.Status
			if state.Health.Status != "healthy" {
				r.Status = "abnormal"
				r.Message = "Docker 容器健康检查未通过"
			}
		}
		return r
	case "system_service":
		return systemServiceProbe(ctx, c)
	case "pm2":
		if runtime.GOOS != "linux" {
			return Result{Status: "unknown", Message: "PM2 检测需要 Linux Agent"}
		}
		home := os.Getenv("PM2_HOME")
		if home == "" {
			userHome, e := os.UserHomeDir()
			if e != nil {
				return fail
			}
			home = filepath.Join(userHome, ".pm2")
		}
		if _, e := os.Stat(filepath.Join(home, "rpc.sock")); e != nil {
			return Result{Status: "abnormal", Message: "当前 Agent 账号下未发现运行中的 PM2"}
		}
		b, e := commandOutput(ctx, "pm2", "jlist")
		if e != nil {
			return fail
		}
		var rows []struct {
			Name string `json:"name"`
			ID   int    `json:"pm_id"`
			Env  struct {
				Status string `json:"status"`
			} `json:"pm2_env"`
		}
		if json.Unmarshal(b, &rows) != nil {
			return fail
		}
		found := 0
		for _, r := range rows {
			if r.Name != c.Target {
				continue
			}
			found++
			if r.Env.Status != "online" {
				return Result{Status: "abnormal", Message: "PM2 进程未在线", Observed: r.Env.Status}
			}
		}
		if found == 0 {
			return Result{Status: "abnormal", Message: "未找到指定 PM2 进程"}
		}
		return Result{Status: "normal", Message: "PM2 进程在线", Observed: "online"}
	}
	return fail
}
func linuxServiceProbe(ctx context.Context, c Config) Result {
	b, e := commandOutput(ctx, "systemctl", "show", "--property=ActiveState", "--value", "--", c.Target)
	if e != nil {
		return Result{Status: "unknown", Message: "systemd 服务不可读取"}
	}
	state := strings.TrimSpace(string(b))
	if state != "active" {
		return Result{Status: "abnormal", Message: "系统服务未运行", Observed: state}
	}
	return Result{Status: "normal", Message: "系统服务运行正常", Observed: state}
}
