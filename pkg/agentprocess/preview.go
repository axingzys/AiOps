package agentprocess

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

const PreviewPath = "/api/v1/processes/preview"

func PatternKey(nameRegex, cmdlineRegex string) string {
	identity, _ := json.Marshal([]string{strings.TrimSpace(nameRegex), strings.TrimSpace(cmdlineRegex)})
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:16])
}

type Request struct {
	NameRegex     string `json:"nameRegex"`
	CmdlineRegex  string `json:"cmdlineRegex"`
	IncludeCPU    bool   `json:"includeCPU,omitempty"`
	IncludeMemory bool   `json:"includeMemory,omitempty"`
}

type Result struct {
	Complete      bool      `json:"complete"`
	Count         int       `json:"count"`
	CPUPercent    *float64  `json:"cpuPercent,omitempty"`
	MemoryPercent *float64  `json:"memoryPercent,omitempty"`
	CollectedAt   time.Time `json:"collectedAt"`
}

func (r Request) Compile() (*regexp.Regexp, *regexp.Regexp, error) {
	if strings.TrimSpace(r.NameRegex) == "" && strings.TrimSpace(r.CmdlineRegex) == "" {
		return nil, nil, fmt.Errorf("请填写进程名或命令行匹配条件")
	}
	var patterns [2]*regexp.Regexp
	for i, pattern := range []string{r.NameRegex, r.CmdlineRegex} {
		if len(pattern) > 4096 {
			return nil, nil, fmt.Errorf("进程匹配条件过长")
		}
		if pattern == "" {
			continue
		}
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, nil, fmt.Errorf("进程匹配正则无效")
		}
		patterns[i] = compiled
	}
	return patterns[0], patterns[1], nil
}

func (r Result) ValidFor(request Request, now time.Time, maxAge time.Duration) bool {
	if !r.Complete || r.Count < 0 || r.CollectedAt.IsZero() || r.CollectedAt.After(now.Add(5*time.Second)) || now.Sub(r.CollectedAt) > maxAge {
		return false
	}
	for _, value := range []*float64{r.CPUPercent, r.MemoryPercent} {
		if value != nil && (*value < 0 || math.IsNaN(*value) || math.IsInf(*value, 0)) {
			return false
		}
	}
	return (!request.IncludeCPU || r.CPUPercent != nil) && (!request.IncludeMemory || r.MemoryPercent != nil)
}
