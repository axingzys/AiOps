package aiops

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	pemBlockRe      = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	urlUserPassRe   = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):([^@\s/]+)@`)
	bearerTokenRe   = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	jwtTokenRe      = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	secretKeyValRe  = regexp.MustCompile(`(?i)(--requirepass|[A-Za-z0-9_.-]*(?:password|passwd|pwd|_pass|secret|access[_-]?key|api[_-]?key|private[_-]?key|token|authorization|cookie|set-cookie)[A-Za-z0-9_.-]*)(\s*[:=]?\s+|--|\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s"',;&\]]+)`)
	skKeyRe         = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}\b`)
	endpointAddrRe  = regexp.MustCompile(`\b((?:\d{1,3}\.){3}\d{1,3}|[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+):(\d{2,5})\b`)
	multiQuestionRe = regexp.MustCompile(`\(\s*\?(?:\s*,\s*\?){3,}\s*\)`)
)

// SafeTruncateUTF8 truncates s to at most maxBytes without splitting multi-byte UTF-8 runes.
func SafeTruncateUTF8(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut == 0 {
		return ""
	}
	return strings.TrimSpace(s[:cut]) + " ..."
}

// RedactText masks credentials, tokens, private keys and secret values while
// strictly preserving hostnames, service names, K8s config keys, table names and IP:Port endpoints.
func RedactText(s string) string {
	if s == "" {
		return ""
	}
	out := pemBlockRe.ReplaceAllString(s, "<REDACTED_PRIVATE_KEY>")
	out = urlUserPassRe.ReplaceAllString(out, "${1}:***@")
	out = bearerTokenRe.ReplaceAllString(out, "${1} <REDACTED>")
	out = jwtTokenRe.ReplaceAllString(out, "<REDACTED_JWT>")
	out = skKeyRe.ReplaceAllString(out, "sk-<REDACTED>")
	out = secretKeyValRe.ReplaceAllString(out, "${1}${2}<REDACTED>")
	return out
}

// ParameterizeSQL replaces literal constants (strings, hex blobs, standalone numbers)
// with '?' while 100% preserving schema names, table names, aliases, column names,
// JOIN conditions, WHERE/GROUP BY/ORDER BY structure and SQL keywords.
func ParameterizeSQL(sqlText string) string {
	sqlText = strings.TrimSpace(sqlText)
	if sqlText == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(sqlText))
	n := len(sqlText)
	i := 0
	lastSpace := false

	writeSpace := func() {
		if !lastSpace && b.Len() > 0 {
			b.WriteByte(' ')
			lastSpace = true
		}
	}

	for i < n {
		ch := sqlText[i]

		// Collapse whitespace
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			writeSpace()
			i++
			continue
		}

		// Strip line comments `-- ...` or `# ...` (may contain business literals)
		if (ch == '-' && i+1 < n && sqlText[i+1] == '-') || ch == '#' {
			for i < n && sqlText[i] != '\n' {
				i++
			}
			writeSpace()
			continue
		}

		// Strip block comments `/* ... */` unless optimizer hint `/*+ ... */`
		if ch == '/' && i+1 < n && sqlText[i+1] == '*' {
			isHint := i+2 < n && sqlText[i+2] == '+'
			end := strings.Index(sqlText[i+2:], "*/")
			if end < 0 {
				break
			}
			if isHint {
				b.WriteString(sqlText[i : i+2+end+2])
				lastSpace = false
			} else {
				writeSpace()
			}
			i += 2 + end + 2
			continue
		}

		// Single-quoted string literal -> ?
		if ch == '\'' {
			i++
			for i < n {
				if sqlText[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if sqlText[i] == '\'' {
					if i+1 < n && sqlText[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteByte('?')
			lastSpace = false
			continue
		}

		// Backtick or double-quoted identifier -> preserve identifier!
		if ch == '`' || ch == '"' {
			quote := ch
			start := i
			i++
			for i < n {
				if sqlText[i] == quote {
					if i+1 < n && sqlText[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(sqlText[start:i])
			lastSpace = false
			continue
		}

		// Hex literal 0x... -> ?
		if ch == '0' && i+1 < n && (sqlText[i+1] == 'x' || sqlText[i+1] == 'X') {
			i += 2
			for i < n && isHexDigit(sqlText[i]) {
				i++
			}
			b.WriteByte('?')
			lastSpace = false
			continue
		}

		// Identifier (table, column, keyword, schema.table) -> preserve completely!
		if isIdentStart(ch) {
			start := i
			i++
			for i < n && isIdentPart(sqlText[i]) {
				i++
			}
			b.WriteString(sqlText[start:i])
			lastSpace = false
			continue
		}

		// Standalone numeric literal (integer / float) -> ?
		if ch >= '0' && ch <= '9' {
			i++
			for i < n && ((sqlText[i] >= '0' && sqlText[i] <= '9') || sqlText[i] == '.') {
				i++
			}
			if i < n && (sqlText[i] == 'e' || sqlText[i] == 'E') {
				i++
				if i < n && (sqlText[i] == '+' || sqlText[i] == '-') {
					i++
				}
				for i < n && (sqlText[i] >= '0' && sqlText[i] <= '9') {
					i++
				}
			}
			b.WriteByte('?')
			lastSpace = false
			continue
		}

		// Multi-byte UTF-8 identifier rune
		if ch >= 0x80 {
			r, size := utf8.DecodeRuneInString(sqlText[i:])
			if unicode.IsLetter(r) {
				start := i
				i += size
				for i < n {
					rn, sz := utf8.DecodeRuneInString(sqlText[i:])
					if unicode.IsLetter(rn) || unicode.IsDigit(rn) || rn == '_' {
						i += sz
					} else {
						break
					}
				}
				b.WriteString(sqlText[start:i])
				lastSpace = false
				continue
			}
		}

		b.WriteByte(ch)
		lastSpace = false
		i++
	}

	collapsed := multiQuestionRe.ReplaceAllString(strings.TrimSpace(b.String()), "(?, ?, ...)")
	return SafeTruncateUTF8(collapsed, 1200)
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '@' || b == '$'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// ExtractEndpoints finds distinct host:port or ip:port endpoints mentioned in logs or configs.
func ExtractEndpoints(texts ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range texts {
		if t == "" {
			continue
		}
		matches := endpointAddrRe.FindAllStringSubmatch(t, 40)
		for _, m := range matches {
			if len(m) < 3 {
				continue
			}
			host := strings.ToLower(m[1])
			port := m[2]
			if host == "127.0.0.1" || host == "0.0.0.0" || host == "localhost" {
				continue
			}
			// Ignore source code line numbers like Main.java:128 or foo.go:84
			if strings.HasSuffix(host, ".java") || strings.HasSuffix(host, ".go") ||
				strings.HasSuffix(host, ".py") || strings.HasSuffix(host, ".js") ||
				strings.HasSuffix(host, ".ts") || strings.HasSuffix(host, ".vue") ||
				strings.HasSuffix(host, ".cs") || strings.HasSuffix(host, ".cpp") {
				continue
			}
			ep := host + ":" + port
			if !seen[ep] {
				seen[ep] = true
				out = append(out, ep)
				if len(out) >= 12 {
					return out
				}
			}
		}
	}
	return out
}
