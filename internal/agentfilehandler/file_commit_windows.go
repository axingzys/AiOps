//go:build windows

package agentfilehandler

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Windows filesystem and sharing semantics do not permit a blanket atomicity
// guarantee. Never delete/truncate destination before the staged move succeeds.
const fileCommitAtomic = false

func commitAgentUpload(source, destination string, overwrite bool) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if overwrite {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	err = windows.MoveFileEx(from, to, flags)
	if errors.Is(err, windows.ERROR_FILE_EXISTS) || errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return &os.PathError{Op: "commit", Path: destination, Err: os.ErrExist}
	}
	return err
}
