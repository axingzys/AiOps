package agentlogs

import (
	"net/http"
	"strconv"
	"strings"
)

// RoutineResponseStatus identifies the exact transport routes and their normal response.
func RoutineResponseStatus(method, path string) int {
	if method == http.MethodGet && path == "/api/v1/public/application-log-agent/config" {
		return http.StatusOK
	}
	if method != http.MethodPost {
		return 0
	}
	rest, ok := strings.CutPrefix(path, "/api/v1/public/application-logs/")
	if !ok {
		return 0
	}
	id, operation, ok := strings.Cut(rest, "/")
	if !ok || (operation != "push" && operation != "heartbeat") {
		return 0
	}
	sourceID, err := strconv.ParseUint(id, 10, 32)
	if err != nil || sourceID == 0 {
		return 0
	}
	return http.StatusNoContent
}
