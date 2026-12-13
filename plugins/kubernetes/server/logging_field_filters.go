package server

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

func appendLoggingFieldFilters(query string, filters []loggingFieldFilter, cfg loggingAddonConfig) (string, error) {
	if len(filters) > 8 {
		return "", fmt.Errorf("最多支持 8 个字段筛选")
	}
	// Apply label predicates before parsers, keeping resource/cluster selectors intact.
	for _, f := range filters {
		if !loggingSafeLabelName.MatchString(f.Field) || len(f.Field) > 128 {
			return "", fmt.Errorf("字段名称必须是最多 128 字节的标签标识符")
		}
		if len(f.Value) > 512 || !utf8.ValidString(f.Value) || strings.ContainsAny(f.Value, "\x00\r\n") {
			return "", fmt.Errorf("字段值不能超过 512 字节或包含换行、空字符")
		}
		if f.Source != "label" && f.Source != "json" && f.Source != "logfmt" {
			return "", fmt.Errorf("不支持的字段来源")
		}
		if f.Operator != "eq" && f.Operator != "neq" {
			return "", fmt.Errorf("字段筛选仅支持 eq / neq")
		}
		if f.Source == "label" {
			field := f.Field
			if actual := cfg.LabelMapping[field]; actual != "" && loggingSafeLabelName.MatchString(actual) {
				field = actual
			}
			query += " | " + field + loggingFieldOperator(f.Operator) + strconv.Quote(f.Value)
		}
	}
	for i, f := range filters {
		if f.Source == "label" {
			continue
		}
		alias := fmt.Sprintf("__opshub_field_%d", i)
		// Do not reuse any real resource, authorization, or user-selected label.
		for loggingFieldAliasInUse(alias, filters, cfg) {
			alias += "_"
		}
		parser := f.Source
		if parser == "logfmt" {
			parser += " --strict"
		}
		// Drop any coincident stream label before extraction, and remove the temporary
		// value afterwards so it cannot affect grouping, identity, or later filters.
		query += " | drop " + alias + " | " + parser + " " + alias + "=" + strconv.Quote(f.Field) +
			` | __error__="" | ` + alias + loggingFieldOperator(f.Operator) + strconv.Quote(f.Value) + " | drop " + alias
	}
	return query, nil
}

func loggingFieldOperator(operator string) string {
	if operator == "neq" {
		return "!="
	}
	return "="
}

func loggingFieldAliasInUse(alias string, filters []loggingFieldFilter, cfg loggingAddonConfig) bool {
	if cfg.DataScope.ClusterLabel == alias {
		return true
	}
	for _, actual := range cfg.LabelMapping {
		if actual == alias {
			return true
		}
	}
	for _, f := range filters {
		if f.Source == "label" && f.Field == alias {
			return true
		}
	}
	return false
}
