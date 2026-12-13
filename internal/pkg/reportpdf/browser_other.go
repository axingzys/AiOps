//go:build !linux

package reportpdf

import "os/exec"

func prepareBrowserPath(string) error {
	return nil
}

func configureBrowserCommand(*exec.Cmd, string) {}
