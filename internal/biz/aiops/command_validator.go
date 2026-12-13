package aiops

import (
	"regexp"
	"strings"
)

var (
	safeArgTokenRe         = regexp.MustCompile(`^[a-zA-Z0-9._:/@=,%+-]+$`)
	safeGoTemplateFormatRe = regexp.MustCompile(`^[a-zA-Z0-9._:/@=,%+\-\s\{\}\[\]\(\)\|\\\t]+$`)
	safeProcPathRe         = regexp.MustCompile(`^/proc/(meminfo|loadavg|vmstat|mounts|uptime|stat|version|cpuinfo|diskstats|net/dev|net/sockstat|net/snmp|net/tcp|pressure/cpu|pressure/io|pressure/memory|[0-9]+/(status|limits|cgroup|cmdline|io|fd))$`)
	safeReadableFileRe     = regexp.MustCompile(`^/(var|opt|srv|home|work|data|usr|etc|tmp|app)/[a-zA-Z0-9._/@+-]+(/[a-zA-Z0-9._/@+-]+)*$`)
	sensitivePathRe        = regexp.MustCompile(`(?i)(^|/)(shadow|gshadow|passwd|sudoers|opasswd|master\.passwd|\.ssh|id_rsa|id_ed25519|id_ecdsa|id_dsa|authorized_keys|known_hosts|environ|kcore|mem|kmem|secrets?|credentials?|keyring|tokens?|private|\.env(\.[a-z0-9_.-]+)?|kubeconfig|config\.json|\.aws|\.aliyun|\.kube|\.bash_history|\.zsh_history|\.mysql_history|\.rediscli_history|\.psql_history)($|/)|(\.(pem|key|p12|pfx|jks|keystore|kdbx|crt\.key)$)`)
	safeK8sKinds    = map[string]bool{
		"pod": true, "pods": true, "po": true,
		"deploy": true, "deployment": true, "deployments": true,
		"sts": true, "statefulset": true, "statefulsets": true,
		"ds": true, "daemonset": true, "daemonsets": true,
		"rs": true, "replicaset": true, "replicasets": true,
		"job": true, "jobs": true, "cronjob": true, "cronjobs": true,
		"svc": true, "service": true, "services": true,
		"ep": true, "endpoints": true, "endpointslice": true, "endpointslices": true,
		"ing": true, "ingress": true, "ingresses": true,
		"cm": true, "configmap": true, "configmaps": true,
		"event": true, "events": true, "ev": true,
		"node": true, "nodes": true, "no": true,
		"pvc": true, "persistentvolumeclaim": true, "persistentvolumeclaims": true,
		"pv": true, "persistentvolume": true, "persistentvolumes": true,
		"hpa": true, "ns": true, "namespace": true, "namespaces": true,
	}
	forbiddenKubectlFlags = []string{
		"--kubeconfig", "--token", "--as", "--as-group", "--client-key",
		"--client-certificate", "--certificate-authority", "--server", "-s",
	}
)

// stripSafeStderrDevNull recognizes harmless unquoted `2>/dev/null` (or `2> /dev/null`) stderr suppression,
// returning `normalized` (preserving `2>/dev/null` for clean remote execution) and `validationCopy`
// (with `2>/dev/null` replaced by spaces so any other `>` or `<` redirection is still strictly rejected).
func stripSafeStderrDevNull(s string) (normalized string, validationCopy string) {
	var normBuf, valBuf strings.Builder
	normBuf.Grow(len(s))
	valBuf.Grow(len(s))
	inSingle, inDouble := false, false
	n := len(s)

	isBoundaryBefore := func(idx int) bool {
		if idx == 0 {
			return true
		}
		prev := s[idx-1]
		return prev == ' ' || prev == '\t'
	}
	isBoundaryAfter := func(idx int) bool {
		if idx >= n {
			return true
		}
		next := s[idx]
		return next == ' ' || next == '\t' || next == '|'
	}

	for i := 0; i < n; {
		c := s[i]
		if c == '\\' && !inSingle && i+1 < n {
			normBuf.WriteByte(c)
			normBuf.WriteByte(s[i+1])
			valBuf.WriteByte(c)
			valBuf.WriteByte(s[i+1])
			i += 2
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			normBuf.WriteByte(c)
			valBuf.WriteByte(c)
			i++
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			normBuf.WriteByte(c)
			valBuf.WriteByte(c)
			i++
			continue
		}
		if !inSingle && !inDouble && i+2 < n && s[i] == '2' && s[i+1] == '>' && isBoundaryBefore(i) {
			j := i + 2
			for j < n && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			const devNull = "/dev/null"
			if j+len(devNull) <= n && s[j:j+len(devNull)] == devNull && isBoundaryAfter(j+len(devNull)) {
				normBuf.WriteString("2>/dev/null")
				valBuf.WriteByte(' ')
				i = j + len(devNull)
				continue
			}
		}
		normBuf.WriteByte(c)
		valBuf.WriteByte(c)
		i++
	}
	return strings.TrimSpace(normBuf.String()), strings.TrimSpace(valBuf.String())
}

// ValidateReadOnlyCommand deterministically validates a single diagnostic CLI command
// using lexical tokenization and command/subcommand AST rules. It never touches natural
// language prose and strictly rejects mutations, secret exports, redirects or command substitution.
func ValidateReadOnlyCommand(raw string) (string, bool) {
	cmd := strings.TrimSpace(raw)
	cmd = strings.TrimPrefix(cmd, "$ ")
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || len(cmd) > 320 {
		return "", false
	}
	normCmd, valCmd := stripSafeStderrDevNull(cmd)
	// Reject multiline, subshells, substitutions, redirections, chaining & backgrounding
	if strings.ContainsAny(valCmd, "\r\n;`><&") ||
		strings.Contains(valCmd, "$(") || strings.Contains(valCmd, "${") ||
		strings.Contains(valCmd, "&&") || strings.Contains(valCmd, "||") {
		return "", false
	}

	// Split up to 4 read-only filter pipes `|` (primary command + up to 4 read-only filters)
	segments := splitUnquotedPipes(valCmd)
	if segments == nil || len(segments) == 0 || len(segments) > 5 {
		return "", false
	}
	mainTokens, ok := shellTokenize(segments[0])
	if !ok || len(mainTokens) == 0 {
		return "", false
	}
	if !validatePrimaryCommand(mainTokens) {
		return "", false
	}
	for _, seg := range segments[1:] {
		filterTokens, ok := shellTokenize(seg)
		if !ok || !validateFilterPipe(filterTokens) {
			return "", false
		}
	}
	return normCmd, true
}

// IsSensitiveTargetPath blocks reading or probing credential, key, secret, shadow, or process-env paths.
func IsSensitiveTargetPath(arg string) bool {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		return false
	}
	if idx := strings.IndexByte(trimmed, '='); idx > 0 && strings.HasPrefix(trimmed, "-") {
		trimmed = trimmed[idx+1:]
	}
	if strings.Contains(trimmed, "..") || strings.HasPrefix(trimmed, "~") {
		return true
	}
	low := strings.ToLower(trimmed)
	if strings.HasPrefix(low, "/run/secrets") ||
		strings.HasPrefix(low, "/var/lib/opshub/secrets") ||
		strings.HasPrefix(low, "/etc/security") ||
		strings.HasPrefix(low, "/etc/ssl/private") ||
		strings.HasPrefix(low, "/etc/pki/tls/private") {
		return true
	}
	return sensitivePathRe.MatchString(low)
}

// ValidateReadOnlyHostSSHCommand validates a single non-interactive read-only Linux diagnostic command
// for AI host investigation, returning the normalized command or a concrete Chinese rejection reason.
func ValidateReadOnlyHostSSHCommand(raw string) (string, string, bool) {
	cmd := strings.TrimSpace(raw)
	cmd = strings.TrimPrefix(cmd, "$ ")
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", "命令不能为空", false
	}
	if len(cmd) > 320 {
		return "", "单条只读命令长度不能超过 320 个字符", false
	}
	normCmd, valCmd := stripSafeStderrDevNull(cmd)
	if strings.ContainsAny(valCmd, "\r\n;`><&") ||
		strings.Contains(valCmd, "$(") || strings.Contains(valCmd, "${") ||
		strings.Contains(valCmd, "&&") || strings.Contains(valCmd, "||") {
		return "", "禁止包含多命令连接符、子进程替换或文件写入重定向（仅允许 2>/dev/null 静默错误流）", false
	}

	segments := splitUnquotedPipes(valCmd)
	if segments == nil || len(segments) == 0 || len(segments) > 5 {
		return "", "单条只读排查命令最多允许 4 级只读过滤管道", false
	}
	mainTokens, ok := shellTokenize(segments[0])
	if !ok || len(mainTokens) == 0 {
		return "", "命令语法解析失败或包含未闭合引号/变量展开", false
	}
	if mainTokens[0] == "kubectl" {
		return "", "主机 SSH 通道仅执行宿主机 Linux 只读命令，查询 K8s 请使用 inspect_k8s_pods_and_logs 工具", false
	}
	for _, tok := range mainTokens[1:] {
		if IsSensitiveTargetPath(tok) {
			return "", "目标路径涉及凭据、密钥、环境变量或系统敏感文件，已被安全护栏拦截", false
		}
	}
	if !validatePrimaryCommand(mainTokens) {
		return "", "该命令不在允许的只读诊断白名单内（或缺少非阻塞参数如 top -b -n 1 / ping -c / du 根目录需带 --max-depth=1）", false
	}
	for _, seg := range segments[1:] {
		filterTokens, ok := shellTokenize(seg)
		if !ok || len(filterTokens) == 0 {
			return "", "管道过滤段语法不合法", false
		}
		for _, tok := range filterTokens[1:] {
			if IsSensitiveTargetPath(tok) {
				return "", "管道过滤参数涉及敏感路径，已被拦截", false
			}
		}
		if !validateFilterPipe(filterTokens) {
			return "", "管道右侧仅允许 head / tail / grep / wc / sort / uniq / cut 只读过滤", false
		}
	}
	return normCmd, "", true
}

func splitUnquotedPipes(s string) []string {
	var parts []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && !inSingle && i+1 < len(s) {
			cur.WriteByte(c)
			cur.WriteByte(s[i+1])
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if c == '|' && !inSingle && !inDouble {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if inSingle || inDouble {
		return nil
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts
}

func shellTokenize(s string) ([]string, bool) {
	var tokens []string
	var cur strings.Builder
	inToken := false
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if inDouble {
			if c == '"' {
				inDouble = false
			} else if c == '\\' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else if c == '$' || c == '`' {
				return nil, false
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		switch c {
		case ' ', '\t':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case '\\':
			if i+1 >= len(s) {
				return nil, false
			}
			i++
			cur.WriteByte(s[i])
			inToken = true
		default:
			if c == '$' || c == '`' {
				return nil, false
			}
			cur.WriteByte(c)
			inToken = true
		}
	}
	if inSingle || inDouble {
		return nil, false
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, true
}

func validatePrimaryCommand(tokens []string) bool {
	prog := tokens[0]
	args := tokens[1:]
	switch prog {
	case "kubectl":
		return validateKubectl(args)
	case "uptime", "lscpu", "lsblk":
		return len(args) <= 4 && allSafeSimpleFlags(args)
	case "mount":
		return len(args) <= 3 && allSafeSimpleFlags(args)
	case "crontab":
		return len(args) == 1 && args[0] == "-l"
	case "wc":
		return len(args) >= 1 && len(args) <= 3 && validateHeadTailReadOnly(args)
	case "uname":
		return len(args) == 1 && (args[0] == "-a" || args[0] == "-r")
	case "free":
		return len(args) <= 2 && allInSet(args, "-h", "-m", "-g", "-w")
	case "df":
		return len(args) <= 4 && allSafePathOrSimpleArgs(args)
	case "du":
		return validateDuReadOnly(args)
	case "ls", "stat":
		return len(args) <= 5 && allSafePathOrSimpleArgs(args)
	case "find":
		return validateFindReadOnly(args)
	case "tail", "head":
		return validateHeadTailReadOnly(args)
	case "grep", "egrep":
		return validateGrepReadOnly(args)
	case "vmstat", "iostat", "mpstat":
		return len(args) <= 5 && allSafeSimpleArgs(args)
	case "ps":
		return len(args) >= 1 && len(args) <= 6 && allSafeSimpleArgs(args)
	case "lsof":
		return len(args) >= 1 && len(args) <= 5 && validateLsofReadOnly(args)
	case "top":
		// Only batch single-iteration mode is safe
		return containsFlag(args, "-b") && (containsPair(args, "-n", "1") || containsFlag(args, "-n1"))
	case "ss":
		return len(args) >= 1 && len(args) <= 5 && validateSSOrNetstat(args)
	case "netstat":
		return len(args) >= 1 && len(args) <= 3 && allInSet(args, "-tunlp", "-tulnp", "-anp", "-antp", "-an", "-rn", "-s", "-i")
	case "ip":
		return validateIPReadOnly(args)
	case "cat":
		if len(args) != 1 || IsSensitiveTargetPath(args[0]) {
			return false
		}
		return safeProcPathRe.MatchString(args[0]) || safeReadableFileRe.MatchString(args[0])
	case "systemctl":
		return len(args) >= 1 && len(args) <= 5 && validateSystemctlReadOnly(args)
	case "journalctl":
		return len(args) >= 1 && len(args) <= 10 && validateJournalctl(args)
	case "dmesg":
		return len(args) <= 3 && allInSet(args, "-T", "-H", "-k", "--level=err,warn", "--nopager")
	case "nginx":
		return len(args) == 1 && (args[0] == "-t" || args[0] == "-v" || args[0] == "-V")
	case "docker":
		return validateDockerReadOnly(args)
	case "ping":
		return containsFlag(args, "-c") && len(args) <= 6 && allSafeSimpleArgs(args)
	case "nslookup", "dig":
		return len(args) >= 1 && len(args) <= 3 && allSafeSimpleArgs(args)
	case "date", "hostname", "id", "whoami":
		return len(args) <= 1 && allSafeSimpleFlags(args)
	default:
		return false
	}
}

func validateKubectl(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, a := range args {
		low := strings.ToLower(a)
		for _, bad := range forbiddenKubectlFlags {
			if low == bad || strings.HasPrefix(low, bad+"=") {
				return false
			}
		}
		if strings.Contains(a, "..") {
			return false
		}
	}

	// Extract subcommand skipping leading -n / --namespace / -A
	idx := 0
	for idx < len(args) {
		a := args[idx]
		if a == "-n" || a == "--namespace" {
			if idx+1 >= len(args) || !safeArgTokenRe.MatchString(args[idx+1]) {
				return false
			}
			idx += 2
			continue
		}
		if strings.HasPrefix(a, "-n=") || strings.HasPrefix(a, "--namespace=") || a == "-A" || a == "--all-namespaces" {
			idx++
			continue
		}
		break
	}
	if idx >= len(args) {
		return false
	}
	sub := args[idx]
	rest := args[idx+1:]

	switch sub {
	case "get", "describe":
		if len(rest) == 0 {
			return false
		}
		// Find first positional resource token
		foundRes := false
		for i := 0; i < len(rest); i++ {
			t := rest[i]
			if t == "-n" || t == "--namespace" || t == "-o" || t == "--output" || t == "-l" || t == "--selector" || t == "--sort-by" || t == "--field-selector" {
				if i+1 >= len(rest) {
					return false
				}
				i++
				continue
			}
			if strings.HasPrefix(t, "-") {
				continue
			}
			if !foundRes {
				kind := strings.ToLower(t)
				if slash := strings.IndexByte(kind, '/'); slash > 0 {
					kind = kind[:slash]
				}
				// Multi-kind e.g. pods,svc
				for _, part := range strings.Split(kind, ",") {
					if !safeK8sKinds[part] {
						return false
					}
				}
				foundRes = true
			} else if !safeArgTokenRe.MatchString(t) {
				return false
			}
		}
		return foundRes
	case "logs":
		if len(rest) == 0 {
			return false
		}
		for _, t := range rest {
			if t == "-f" || t == "--follow" {
				return false // avoid infinite streaming hang
			}
			if !strings.HasPrefix(t, "-") && !safeArgTokenRe.MatchString(t) {
				return false
			}
		}
		return true
	case "top":
		if len(rest) == 0 {
			return false
		}
		k := strings.ToLower(rest[0])
		return k == "pod" || k == "pods" || k == "po" || k == "node" || k == "nodes" || k == "no"
	case "rollout":
		if len(rest) < 2 {
			return false
		}
		return (rest[0] == "status" || rest[0] == "history") && safeArgTokenRe.MatchString(rest[1])
	default:
		return false
	}
}

func validateIPReadOnly(args []string) bool {
	if len(args) == 0 || len(args) > 4 {
		return false
	}
	idx := 0
	for idx < len(args) && (args[idx] == "-s" || args[idx] == "-4" || args[idx] == "-6" || args[idx] == "-br") {
		idx++
	}
	if idx >= len(args) {
		return false
	}
	obj := args[idx]
	if obj != "addr" && obj != "address" && obj != "a" && obj != "link" && obj != "route" && obj != "r" && obj != "neigh" {
		return false
	}
	for _, rem := range args[idx+1:] {
		if rem != "show" && rem != "list" && !safeArgTokenRe.MatchString(rem) {
			return false
		}
		if rem == "set" || rem == "add" || rem == "del" || rem == "delete" || rem == "flush" || rem == "replace" {
			return false
		}
	}
	return true
}

func validateJournalctl(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if strings.HasPrefix(low, "--rotate") || strings.HasPrefix(low, "--vacuum") || strings.HasPrefix(low, "--flush") || low == "-f" || low == "--follow" {
			return false
		}
		if strings.ContainsAny(a, "`$><;&|") {
			return false
		}
	}
	return true
}

func validateFilterPipe(tokens []string) bool {
	if len(tokens) == 0 || len(tokens) > 8 {
		return false
	}
	switch tokens[0] {
	case "head", "tail", "wc", "sort", "uniq", "cut":
		return allSafeSimpleArgs(tokens[1:])
	case "grep", "egrep":
		for _, a := range tokens[1:] {
			if a == "-f" || strings.HasPrefix(a, "--file") {
				return false
			}
		}
		return len(tokens) >= 2
	default:
		return false
	}
}

func allSafeSimpleFlags(args []string) bool {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") || !safeArgTokenRe.MatchString(a) {
			return false
		}
	}
	return true
}

func allSafeSimpleArgs(args []string) bool {
	for _, a := range args {
		if strings.Contains(a, "..") || !safeArgTokenRe.MatchString(a) {
			return false
		}
	}
	return true
}

func allInSet(args []string, allowed ...string) bool {
	set := map[string]bool{}
	for _, x := range allowed {
		set[x] = true
	}
	for _, a := range args {
		if !set[a] {
			return false
		}
	}
	return true
}

func containsFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func containsPair(args []string, k, v string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == k && args[i+1] == v {
			return true
		}
	}
	return false
}

func allSafePathOrSimpleArgs(args []string) bool {
	for _, a := range args {
		if IsSensitiveTargetPath(a) || !safeArgTokenRe.MatchString(a) {
			return false
		}
	}
	return true
}

func validateDuReadOnly(args []string) bool {
	if len(args) == 0 || len(args) > 7 {
		return false
	}
	hasPath := false
	boundedRoot := containsFlagPrefix(args, "--max-depth=1") ||
		containsPair(args, "--max-depth", "1") ||
		containsPair(args, "-d", "1") ||
		containsFlag(args, "-d1") ||
		containsFlag(args, "-s") ||
		containsFlag(args, "-sh")
	for _, a := range args {
		if IsSensitiveTargetPath(a) || !safeArgTokenRe.MatchString(a) {
			return false
		}
		if !strings.HasPrefix(a, "-") {
			if !strings.HasPrefix(a, "/") {
				return false
			}
			if a == "/" && !boundedRoot {
				return false
			}
			hasPath = true
		}
	}
	return hasPath
}

func validateFindReadOnly(args []string) bool {
	if len(args) < 1 || len(args) > 10 {
		return false
	}
	if !strings.HasPrefix(args[0], "/") || args[0] == "/" || IsSensitiveTargetPath(args[0]) {
		return false
	}
	forbidden := map[string]bool{
		"-exec": true, "-execdir": true, "-ok": true, "-okdir": true,
		"-delete": true, "-fls": true, "-fprint": true, "-fprint0": true, "-fprintf": true,
	}
	for _, a := range args {
		low := strings.ToLower(a)
		if forbidden[low] || IsSensitiveTargetPath(a) || strings.ContainsAny(a, ";`$|><") {
			return false
		}
	}
	return true
}

func validateHeadTailReadOnly(args []string) bool {
	if len(args) == 0 || len(args) > 5 {
		return false
	}
	hasFile := false
	for _, a := range args {
		low := strings.ToLower(a)
		if low == "-f" || low == "-F" || strings.HasPrefix(low, "--follow") || strings.HasPrefix(low, "-f") && low != "-n" {
			if low == "-f" || a == "-F" || strings.HasPrefix(low, "--follow") {
				return false
			}
		}
		if IsSensitiveTargetPath(a) || !safeArgTokenRe.MatchString(a) {
			return false
		}
		if !strings.HasPrefix(a, "-") {
			if strings.HasPrefix(a, "/") {
				if !safeProcPathRe.MatchString(a) && !safeReadableFileRe.MatchString(a) {
					return false
				}
				hasFile = true
			}
		}
	}
	return hasFile
}

func validateGrepReadOnly(args []string) bool {
	if len(args) < 2 || len(args) > 6 {
		return false
	}
	hasFile := false
	for _, a := range args {
		low := strings.ToLower(a)
		if low == "-r" || low == "-R" || strings.HasPrefix(low, "--recursive") || low == "-f" || strings.HasPrefix(low, "--file") {
			return false
		}
		if IsSensitiveTargetPath(a) {
			return false
		}
		if strings.HasPrefix(a, "/") {
			if !safeProcPathRe.MatchString(a) && !safeReadableFileRe.MatchString(a) {
				return false
			}
			hasFile = true
		}
	}
	return hasFile
}

func validateLsofReadOnly(args []string) bool {
	for _, a := range args {
		if IsSensitiveTargetPath(a) || !safeArgTokenRe.MatchString(a) {
			return false
		}
	}
	return true
}

func validateSSOrNetstat(args []string) bool {
	allowedFlags := map[string]bool{
		"-s": true, "-i": true, "-tunlp": true, "-tan": true, "-tulnp": true,
		"-tnp": true, "-ant": true, "-antp": true, "-an": true, "-t": true,
		"-u": true, "-l": true, "-p": true, "-n": true, "-4": true, "-6": true,
		"state": true, "established": true, "time-wait": true, "close-wait": true, "listening": true,
	}
	for _, a := range args {
		if allowedFlags[strings.ToLower(a)] {
			continue
		}
		if strings.HasPrefix(a, "sport") || strings.HasPrefix(a, "dport") || strings.HasPrefix(a, ":") {
			if safeArgTokenRe.MatchString(a) {
				continue
			}
		}
		return false
	}
	return true
}

func validateSystemctlReadOnly(args []string) bool {
	sub := args[0]
	if sub == "--failed" && len(args) <= 2 {
		return allSafeSimpleFlags(args)
	}
	if sub != "status" && sub != "is-active" && sub != "is-failed" && sub != "list-units" && sub != "list-timers" {
		return false
	}
	return allSafeSimpleArgs(args[1:])
}

func validateDockerReadOnly(args []string) bool {
	if len(args) == 0 || len(args) > 8 {
		return false
	}
	switch args[0] {
	case "ps", "images", "version", "info":
		return validateDockerArgsWithFormat(args[1:])
	case "compose":
		if len(args) < 2 {
			return false
		}
		sub := args[1]
		if sub != "ps" && sub != "ls" && sub != "version" {
			return false
		}
		return validateDockerArgsWithFormat(args[2:])
	case "network", "volume":
		if len(args) < 2 || args[1] != "ls" {
			return false
		}
		return validateDockerArgsWithFormat(args[2:])
	case "inspect":
		if len(args) < 2 {
			return false
		}
		return validateDockerArgsWithFormat(args[1:])
	case "stats":
		return containsFlag(args[1:], "--no-stream") && validateDockerArgsWithFormat(args[1:])
	case "logs":
		if len(args) < 2 {
			return false
		}
		for _, a := range args[1:] {
			if a == "-f" || a == "--follow" || !safeArgTokenRe.MatchString(a) {
				return false
			}
		}
		return containsFlag(args[1:], "--tail") || containsFlagPrefix(args[1:], "--tail=")
	default:
		return false
	}
}

func validateDockerArgsWithFormat(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--format" || a == "-f" {
			if i+1 >= len(args) {
				return false
			}
			fmtVal := args[i+1]
			if strings.ContainsAny(fmtVal, "$`;><&") || !safeGoTemplateFormatRe.MatchString(fmtVal) {
				return false
			}
			i++
			continue
		}
		if strings.HasPrefix(a, "--format=") {
			fmtVal := strings.TrimPrefix(a, "--format=")
			if fmtVal == "" || strings.ContainsAny(fmtVal, "$`;><&") || !safeGoTemplateFormatRe.MatchString(fmtVal) {
				return false
			}
			continue
		}
		if IsSensitiveTargetPath(a) || !safeArgTokenRe.MatchString(a) {
			return false
		}
	}
	return true
}

func containsFlagPrefix(args []string, prefix string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}
