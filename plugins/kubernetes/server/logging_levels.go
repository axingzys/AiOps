package server

import (
	"regexp"
	"strings"
)

const loggingLevelTokens = `error|err|fatal|critical|panic|exception|warn|warning|info|debug|trace`

var loggingLineLevelRE = regexp.MustCompile(loggingLineLevelPattern("__opshub_level"))
var loggingLevelExtractionNameRE = regexp.MustCompile(`^__opshub_level_*(_extracted)?$`)

// Use the same first explicit level marker in Go and in Loki. In particular,
// words in the message and business fields such as warningThreshold are not levels.
func loggingLineLevelPattern(alias string) string {
	keys := `(?:level|severity|severity_text|log\.level)`
	jsonField := `(?:\{|,)[[:space:]]*"` + keys + `"[[:space:]]*:[[:space:]]*"`
	logfmtValue := `(?:"(?:\\.|[^"\\])*"|'[^']*'|[^[:space:]"']+)`
	logfmtField := `^[\t ]*(?:[A-Za-z_][A-Za-z0-9_.-]*=` + logfmtValue + `[\t ]+)*?` + keys + `=["']?`
	// A delimited header ends before JSON or quoted message content begins.
	delimitedHeader := `^[^"{}\r\n]*?[\[|][\t ]*`
	timestamp := `(?:\d{4}-\d{2}-\d{2}[T ])?\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?`
	plainHeader := `^[\t ]*(?:` + timestamp + `[\t ]+)?(?:\[[^\]\r\n]*\][\t ]+)*?`
	return `(?i)(?:` + jsonField + `|` + logfmtField + `|` + delimitedHeader + `|` + plainHeader +
		`)(?P<` + alias + `>` + loggingLevelTokens + `)(?:[[:space:]"'|\]:,}]|$)`
}

func detectLevelFromLine(line string) string {
	match := loggingLineLevelRE.FindStringSubmatch(line)
	if len(match) < 2 {
		return ""
	}
	return normalizeLoggingLevel(match[1])
}

func normalizeLoggingLevel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "error", "err", "fatal", "critical", "panic", "exception":
		return "error"
	case "warn", "warning":
		return "warn"
	case "debug", "trace":
		return "debug"
	case "info":
		return "info"
	default:
		return ""
	}
}

func loggingLevelPattern(level string) string {
	switch level {
	case "error":
		return `(?i)^(error|err|fatal|critical|panic|exception)$`
	case "warn":
		return `(?i)^(warn|warning)$`
	case "debug":
		return `(?i)^(debug|trace)$`
	default:
		return `(?i)^info$`
	}
}

func loggingLevelExtractionAlias(matchers map[string]string, cfg loggingAddonConfig, filters []loggingFieldFilter) string {
	alias := "__opshub_level"
	for {
		extracted := alias + "_extracted"
		inUse := false
		for _, name := range []string{alias, extracted, alias + "_original", extracted + "_original"} {
			inUse = inUse || loggingFieldAliasInUse(name, filters, cfg)
			for key := range matchers {
				if strings.TrimSuffix(key, "~") == name {
					inUse = true
				}
			}
		}
		if !inUse {
			return alias
		}
		alias += "_"
	}
}
