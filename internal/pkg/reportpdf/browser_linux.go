//go:build linux

package reportpdf

import (
	"os"
	"os/exec"
	"syscall"
)

func prepareBrowserPath(path string) error {
	if os.Geteuid() == 0 {
		return os.Chown(path, 65534, 65534)
	}
	return nil
}

func configureBrowserCommand(cmd *exec.Cmd, profile string) {
	// Chromium runs under nobody without inheriting application secrets.
	args := append([]string{}, cmd.Args...)
	cmd.Path = "/usr/bin/env"
	cmd.Args = append([]string{"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + profile, "TMPDIR=" + profile, "LANG=C.UTF-8"}, args...)
	cmd.Env = []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: 65534, Gid: 65534}
	}
}
