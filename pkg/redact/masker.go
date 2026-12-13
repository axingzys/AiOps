package redact

import (
	"regexp"
	"strings"
)

const (
	redactedSecret     = "[REDACTED]"
	redactedPrivateKey = "[PRIVATE_KEY_REDACTED]"
	redactedEmail      = "[EMAIL_REDACTED]"
	redactedPhone      = "[PHONE_REDACTED]"
)

var (
	privateKeyPattern         = regexp.MustCompile(`(?is)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	authHeaderPattern         = regexp.MustCompile(`(?im)^(\s*authorization\s*:\s*).+$`)
	cookieHeaderPattern       = regexp.MustCompile(`(?im)^(\s*cookie\s*:\s*).+$`)
	inlineAuthHeaderPattern   = regexp.MustCompile(`(?i)(authorization\s*:\s*)(bearer\s+)?[^\s,;]+`)
	inlineCookieHeaderPattern = regexp.MustCompile(`(?i)(cookie\s*:\s*)[^\n]+`)
	uriCredentialPattern      = regexp.MustCompile(`(?i)\b(mysql|postgres|postgresql|redis|mongodb)(://)([^@\s]+)@`)
	mysqlPasswordFlagPattern  = regexp.MustCompile(`(?i)(\s-p)([^\s]+)`)
	flagSecretPattern         = regexp.MustCompile(`(?i)(--(?:password|passwd|pwd|token|secret|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|cookie|authorization)(?:=|\s+))("[^"]*"|'[^']*'|[^\s,;&]+)`)
	keyValueSecretPattern     = regexp.MustCompile(`(?i)(["']?(?:password|passwd|pwd|token|secret|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|cookie|authorization)["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&}]+)`)
	emailPattern              = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	phonePattern              = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
)

func MaskSensitive(input string) string {
	if input == "" {
		return ""
	}

	out := input
	out = privateKeyPattern.ReplaceAllString(out, redactedPrivateKey)
	out = authHeaderPattern.ReplaceAllString(out, "${1}"+redactedSecret)
	out = cookieHeaderPattern.ReplaceAllString(out, "${1}"+redactedSecret)
	out = inlineAuthHeaderPattern.ReplaceAllString(out, "${1}"+redactedSecret)
	out = inlineCookieHeaderPattern.ReplaceAllString(out, "${1}"+redactedSecret)
	out = uriCredentialPattern.ReplaceAllString(out, "$1$2"+redactedSecret+"@")
	out = mysqlPasswordFlagPattern.ReplaceAllString(out, "$1"+redactedSecret)
	out = flagSecretPattern.ReplaceAllString(out, "$1"+redactedSecret)
	out = keyValueSecretPattern.ReplaceAllString(out, "$1"+redactedSecret)
	out = emailPattern.ReplaceAllString(out, redactedEmail)
	out = phonePattern.ReplaceAllString(out, redactedPhone)

	return strings.TrimSpace(out)
}
