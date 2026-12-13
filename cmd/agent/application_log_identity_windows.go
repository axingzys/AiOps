package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func applicationLogFileIdentity(file *os.File, info os.FileInfo) (string, error) {
	var identity windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &identity); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", identity.VolumeSerialNumber, identity.FileIndexHigh, identity.FileIndexLow), nil
}
