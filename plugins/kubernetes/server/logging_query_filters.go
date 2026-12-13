package server

import (
	"fmt"
	"regexp"
	"strings"
)

// Keywords remain literal unless the user explicitly selects regular expressions.
// Keep each term bounded before constructing a single RE2 expression for OR.
func appendLoggingFilters(query string, req loggingContextQueryRequest) (string, error) {
	terms := append([]string(nil), req.Keywords...)
	if strings.TrimSpace(req.Keyword) != "" {
		terms = append([]string{req.Keyword}, terms...)
	}
	if len(terms) > 8 {
		return "", fmt.Errorf("最多支持 8 个关键词")
	}
	if req.KeywordMatch != "" && req.KeywordMatch != "all" && req.KeywordMatch != "any" {
		return "", fmt.Errorf("不支持的关键词组合方式")
	}
	mode := req.KeywordMode
	if mode == "" {
		mode = "contains"
	}
	if mode != "contains" && mode != "exclude" && mode != "regex" {
		return "", fmt.Errorf("不支持的关键词模式")
	}
	patterns := []string{}
	for _, term := range terms {
		term = strings.TrimSpace(term)
		if term == "" {
			continue
		}
		if len(term) > 200 {
			return "", fmt.Errorf("单个关键词不能超过 200 字节")
		}
		pattern := regexp.QuoteMeta(term)
		if mode == "regex" {
			if len(term) > 120 {
				return "", fmt.Errorf("正则关键词不能超过 120 字节")
			}
			if _, err := regexp.Compile(term); err != nil {
				return "", fmt.Errorf("正则关键词不合法: %w", err)
			}
			pattern = term
		}
		patterns = append(patterns, "(?:"+pattern+")")
		if req.KeywordMatch != "any" || mode == "exclude" {
			operator, value := "|=", term
			if mode == "exclude" {
				operator = "!="
			}
			if req.IgnoreCase || mode == "regex" {
				operator, value = "|~", pattern
				if mode == "exclude" {
					operator = "!~"
				}
				if req.IgnoreCase {
					value = "(?i)" + value
				}
			}
			query += fmt.Sprintf(` %s "%s"`, operator, escapeLogQLString(value))
		}
	}
	if req.KeywordMatch == "any" && mode != "exclude" && len(patterns) > 0 {
		pattern := strings.Join(patterns, "|")
		if req.IgnoreCase {
			pattern = "(?i)" + pattern
		}
		query += fmt.Sprintf(` |~ "%s"`, escapeLogQLString(pattern))
	}
	return query, nil
}

// Canonical labels take precedence. Aliases are discovered, never supplied as LogQL.
func discoverLoggingLabelMapping(labels []string) map[string]string {
	available := map[string]bool{}
	for _, label := range labels {
		available[label] = true
	}
	aliases := map[string][]string{
		"namespace": {"namespace", "namespace_name", "k8s_namespace_name", "kubernetes_namespace_name"},
		"pod":       {"pod", "pod_name", "k8s_pod_name", "kubernetes_pod_name"},
		"container": {"container", "container_name", "k8s_container_name", "kubernetes_container_name"},
		"level":     {"level", "severity", "severity_text"},
	}
	mapping := map[string]string{}
	for canonical, names := range aliases {
		for _, name := range names {
			if available[name] {
				mapping[canonical] = name
				break
			}
		}
	}
	return mapping
}
