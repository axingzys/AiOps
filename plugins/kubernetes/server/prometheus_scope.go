package server

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	prometheusScopeDedicated = "dedicated"
	prometheusScopeShared    = "shared"
)

type prometheusScopeError struct{ Code, Message string }

func (e *prometheusScopeError) Error() string { return e.Message }

var prometheusScopeLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func validatePrometheusScope(scope, label, value string) error {
	switch scope {
	case prometheusScopeDedicated:
		return nil
	case prometheusScopeShared:
		if !prometheusScopeLabel.MatchString(label) || label == "__name__" || strings.TrimSpace(value) == "" {
			return &prometheusScopeError{"PROMETHEUS_SCOPE_INVALID", "共享数据源必须填写有效的集群标签及对应值"}
		}
		return nil
	default:
		return &prometheusScopeError{"PROMETHEUS_SCOPE_UNCONFIRMED", "请在监控数据源设置中确认独立或共享集群范围后重新查询"}
	}
}

// scopePrometheusQuery scopes every vector selector in server-owned PromQL at
// the shared transport boundary, including probes, alerts and storage queries.
// It preserves string literals, range durations, function names and grouping
// labels. This is intentionally not a user-supplied PromQL endpoint.
func scopePrometheusQuery(candidate prometheusServiceCandidate, query string) (string, error) {
	// This connectivity probe has no vector selector or cluster data.
	if strings.TrimSpace(query) == "vector(1)" {
		return query, nil
	}
	if err := validatePrometheusScope(candidate.Scope, candidate.ClusterLabel, candidate.ClusterValue); err != nil {
		return "", err
	}
	if candidate.Scope == prometheusScopeDedicated {
		return query, nil
	}
	matcher := labelMatcher(candidate.ClusterLabel, "=", candidate.ClusterValue)
	var out strings.Builder
	for i := 0; i < len(query); {
		switch query[i] {
		case '"', '\'', '`':
			end, err := prometheusQuotedEnd(query, i)
			if err != nil {
				return "", err
			}
			out.WriteString(query[i:end])
			i = end
		case '{':
			end, err := prometheusDelimitedEnd(query, i, '}')
			if err != nil {
				return "", err
			}
			inside := strings.TrimSpace(query[i+1 : end-1])
			out.WriteByte('{')
			out.WriteString(inside)
			if inside != "" && !strings.HasSuffix(inside, ",") {
				out.WriteByte(',')
			}
			out.WriteString(matcher)
			out.WriteByte('}')
			i = end
		case '[':
			end, err := prometheusDelimitedEnd(query, i, ']')
			if err != nil {
				return "", err
			}
			out.WriteString(query[i:end])
			i = end
		default:
			if query[i] >= '0' && query[i] <= '9' {
				end := i + 1
				for end < len(query) && (prometheusIdentByte(query[end]) || query[end] == '.') {
					end++
				}
				out.WriteString(query[i:end])
				i = end
				continue
			}
			if !prometheusIdentByte(query[i]) {
				out.WriteByte(query[i])
				i++
				continue
			}
			end := i + 1
			for end < len(query) && prometheusIdentByte(query[end]) {
				end++
			}
			word := query[i:end]
			out.WriteString(word)
			next := end
			for next < len(query) && strings.ContainsRune(" \t\n\r", rune(query[next])) {
				next++
			}
			if prometheusGroupingKeyword(word) && next < len(query) && query[next] == '(' {
				closing, err := prometheusDelimitedEnd(query, next, ')')
				if err != nil {
					return "", err
				}
				out.WriteString(query[end:closing])
				i = closing
				continue
			}
			if !prometheusExpressionKeyword(word) && (next == len(query) || (query[next] != '(' && query[next] != '{')) {
				out.WriteByte('{')
				out.WriteString(matcher)
				out.WriteByte('}')
			}
			i = end
		}
	}
	return out.String(), nil
}

func prometheusIdentByte(b byte) bool {
	return b == '_' || b == ':' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}
func prometheusGroupingKeyword(s string) bool {
	switch s {
	case "by", "without", "on", "ignoring", "group_left", "group_right":
		return true
	}
	return false
}
func prometheusExpressionKeyword(s string) bool {
	if prometheusGroupingKeyword(s) {
		return true
	}
	switch s {
	case "sum", "min", "max", "avg", "group", "stddev", "stdvar", "count", "count_values", "bottomk", "topk", "quantile", "limitk", "limit_ratio", "and", "or", "unless", "bool", "offset", "Inf", "NaN":
		return true
	}
	return false
}
func prometheusQuotedEnd(query string, start int) (int, error) {
	quote := query[start]
	for i := start + 1; i < len(query); i++ {
		if quote != '`' && query[i] == '\\' {
			i++
			continue
		}
		if query[i] == quote {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("Prometheus 查询包含未闭合字符串")
}
func prometheusDelimitedEnd(query string, start int, closing byte) (int, error) {
	for i := start + 1; i < len(query); i++ {
		if query[i] == '"' || query[i] == '\'' || query[i] == '`' {
			end, err := prometheusQuotedEnd(query, i)
			if err != nil {
				return 0, err
			}
			i = end - 1
			continue
		}
		if query[i] == closing {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("Prometheus 查询包含未闭合选择器")
}
