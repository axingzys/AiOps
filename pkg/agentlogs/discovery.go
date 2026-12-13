package agentlogs

import (
	"errors"
	"path"
	"regexp"
	"strings"
	"time"
)

type DiscoveryRequest struct {
	Root           string `json:"root"`
	ServicePattern string `json:"servicePattern"`
	LogSubdir      string `json:"logSubdir"`
}
type DiscoveryTask struct {
	ID      string           `json:"id"`
	Request DiscoveryRequest `json:"request"`
}
type DiscoveredFile struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
}
type DiscoveredSource struct {
	Application string           `json:"application"`
	Directory   string           `json:"directory"`
	Profile     string           `json:"profile"`
	Files       []DiscoveredFile `json:"files"`
	Error       string           `json:"error,omitempty"`
	ExistingID  uint             `json:"existingId,omitempty"`
}
type DiscoveryResult struct {
	Candidates []DiscoveredSource `json:"candidates"`
	ScannedAt  time.Time          `json:"scannedAt"`
	Error      string             `json:"error,omitempty"`
}

const applicationNamePattern = `[A-Za-z0-9][A-Za-z0-9_.-]{0,119}`

var ApplicationName = regexp.MustCompile(`^` + applicationNamePattern + `$`)
var LogFileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,119}\.log$`)
var logSubdirectory = regexp.MustCompile(`^` + applicationNamePattern + `(/` + applicationNamePattern + `)*$`)

func NormalizeDiscovery(r DiscoveryRequest) (DiscoveryRequest, error) {
	r.Root = strings.TrimRight(r.Root, "/")
	return r, ValidateDiscovery(r)
}

func ValidateDiscovery(r DiscoveryRequest) error {
	if !path.IsAbs(r.Root) || path.Clean(r.Root) != r.Root || len(r.Root) < 5 || len(r.Root) > 900 || strings.ContainsAny(r.Root, "\r\n\x00\\") {
		return errors.New("请填写有效的公共绝对目录")
	}
	if r.ServicePattern == "" || len(r.ServicePattern) > 120 || strings.ContainsAny(r.ServicePattern, "/\\\r\n\x00") {
		return errors.New("服务目录匹配只能包含一层目录名")
	}
	if _, err := path.Match(r.ServicePattern, "service"); err != nil {
		return errors.New("服务目录匹配无效")
	}
	if len(r.LogSubdir) > 120 || !logSubdirectory.MatchString(r.LogSubdir) {
		return errors.New("请填写有效的相对日志子目录，如 logs 或 package/logs")
	}
	return nil
}
