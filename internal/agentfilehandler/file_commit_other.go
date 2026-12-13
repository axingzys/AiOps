//go:build !windows

package agentfilehandler

import "os"

const fileCommitAtomic = true

func commitAgentUpload(source, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(source, destination)
	}
	// Link is an exclusive commit: another process creating destination cannot
	// be overwritten between an existence check and the final operation.
	if err := os.Link(source, destination); err != nil {
		return err
	}
	_ = os.Remove(source)
	return nil
}
