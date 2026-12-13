package asset

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/masterzen/winrm"
)

const winRMOperationTimeoutCode = "2150858793"

var errWinRMCheckIncomplete = errors.New("WinRM 检查可重试")

type windowsAgentCommand func(context.Context, string) (stdout, stderr string, exitCode int, err error)

func (uc *AgentUseCase) windowsAgentRunner(host *Host, credential *Credential) windowsAgentCommand {
	return func(ctx context.Context, script string) (string, string, int, error) {
		return uc.runWinRMAgentCommand(ctx, host, credential, script, true)
	}
}

type winRMCheckError struct {
	message string
	cause   error
}

func (e *winRMCheckError) Error() string { return e.message }
func (e *winRMCheckError) Unwrap() error { return e.cause }

func winRMFaultCode(err error) string {
	var fault *winrm.ExecuteCommandError
	if !errors.As(err, &fault) {
		return ""
	}
	decoder := xml.NewDecoder(strings.NewReader(fault.Body))
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		element, ok := token.(xml.StartElement)
		if ok && element.Name.Local == "WSManFault" {
			for _, attribute := range element.Attr {
				if attribute.Name.Local == "Code" {
					return attribute.Value
				}
			}
			return ""
		}
	}
}

func isRetryableWinRMCheck(err error) bool {
	if errors.Is(err, errWinRMCheckIncomplete) || winRMFaultCode(err) == winRMOperationTimeoutCode {
		return true
	}
	var networkError net.Error
	return (errors.As(err, &networkError) && networkError.Timeout()) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET)
}

// Only call this with read-only checks. An interrupted switch must first be
// reconciled with the installed executable and service state.
func retryWinRMCheck(ctx context.Context, check func() error) error {
	delays := [...]time.Duration{0, 2 * time.Second, 5 * time.Second}
	var lastErr error
	for i, delay := range delays {
		if i > 0 {
			select {
			case <-ctx.Done():
				return errors.Join(lastErr, ctx.Err())
			case <-time.After(delay):
			}
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(lastErr, err)
		}
		lastErr = check()
		if lastErr == nil || !isRetryableWinRMCheck(lastErr) {
			return lastErr
		}
	}
	return fmt.Errorf("检查 %d 次后仍失败，%w", len(delays), lastErr)
}
