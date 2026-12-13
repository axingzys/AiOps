//go:build windows

package availabilityprobe

import (
	"context"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func systemServiceProbe(ctx context.Context, c Config) Result {
	if ctx.Err() != nil {
		return Result{Status: "unknown", Message: "查询超时"}
	}
	m, e := mgr.Connect()
	if e != nil {
		return Result{Status: "unknown", Message: "Windows 服务管理器不可读取"}
	}
	defer m.Disconnect()
	s, e := m.OpenService(c.Target)
	if e != nil {
		return Result{Status: "abnormal", Message: "Windows 服务不存在或不可读取"}
	}
	defer s.Close()
	state, e := s.Query()
	if e != nil {
		return Result{Status: "unknown", Message: "Windows 服务状态不可读取"}
	}
	if state.State != svc.Running {
		return Result{Status: "abnormal", Message: "Windows 服务未运行", Observed: "已停止"}
	}
	return Result{Status: "normal", Message: "Windows 服务运行正常", Observed: "运行中"}
}
