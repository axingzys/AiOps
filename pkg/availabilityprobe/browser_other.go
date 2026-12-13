//go:build !linux

package availabilityprobe

import "os/exec"

func prepareBrowserProfile(string) error              { return nil }
func configureBrowserCommand(cmd *exec.Cmd, _ string) { cmd.Env = []string{} }
