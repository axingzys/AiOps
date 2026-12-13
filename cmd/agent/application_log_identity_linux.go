package main

import (
	"fmt"
	"os"
	"syscall"
)

func applicationLogFileIdentity(file *os.File, info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("无法读取日志文件标识")
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}
