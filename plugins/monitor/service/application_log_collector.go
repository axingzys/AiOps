package service

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// The archive is returned once to an authorized operator. It is never persisted
// in the application, and contains no SSH or Kubernetes credentials.
func (s *ApplicationLogService) CollectorBundle(ctxSourceID uint, base string, srcDir string, application string, files []string, token string) ([]byte, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("平台访问地址无效")
	}
	endpoint := strings.TrimRight(u.String(), "/") + fmt.Sprintf("/api/v1/public/application-logs/%d", ctxSourceID)
	var targets []string
	for _, f := range files {
		targets = append(targets, fmt.Sprintf("    {__path__ = %s, job = \"opshub_application\", application = %s},", strconv.Quote("/logs/"+f), strconv.Quote(application)))
	}
	headerRegex := `^(?P<logtime>\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}[.,]\d{3})\s+.*?\b(?P<level>TRACE|DEBUG|INFO|WARN|ERROR|FATAL)\b`
	config := fmt.Sprintf(`logging { level = "warn" }
loki.source.file "application" {
  targets = [
%s
  ]
  tail_from_end = true
  forward_to = [loki.process.application.receiver]
}
loki.process "application" {
  stage.multiline {
    firstline = "^\\d{4}-\\d{2}-\\d{2} "
    max_wait_time = "3s"
    max_lines = 256
  }
  stage.regex { expression = %s }
  stage.timestamp {
    source = "logtime"
    format = "2006-01-02 15:04:05.000"
    fallback_formats = ["2006-01-02 15:04:05,000"]
    location = "Asia/Shanghai"
    action_on_failure = "skip"
  }
  stage.labels { values = {level = "level"} }
  stage.replace {
    expression = "(?i)(?:password|passwd|secret|access[_-]?token|api[_-]?key)[\\\"']?\\s*[:=]\\s*[\\\"']?([^\\s,;\\\"']+)"
    replace = "[REDACTED]"
  }
  stage.replace {
    expression = "(?i)Bearer\\s+([A-Za-z0-9_.~+/=-]+)"
    replace = "[REDACTED]"
  }
  forward_to = [loki.write.opshub.receiver]
}
loki.write "opshub" {
  endpoint {
    url = %s
    authorization {
      type = "Bearer"
      credentials_file = "/etc/opshub-logs/collector.token"
    }
    batch_wait = "1s"
    batch_size = "256KiB"
    remote_timeout = "15s"
    min_backoff_period = "1s"
    max_backoff_period = "1m"
    max_backoff_retries = 20
  }
}
`, strings.Join(targets, "\n"), strconv.Quote(headerRegex), strconv.Quote(endpoint+"/push"))
	port := 23000 + int(ctxSourceID%10000)
	var checks []string
	for _, f := range files {
		checks = append(checks, "[ -r "+shellApplicationLogQuote(srcDir+"/"+f)+" ] || healthy=false")
	}
	health := fmt.Sprintf(`#!/bin/sh
set -eu
cd "$(dirname "$0")"
healthy=true
%s
metrics=$(curl -fsS --max-time 5 http://127.0.0.1:%d/metrics 2>/dev/null) || healthy=false
active=$(printf '%%s\n' "$metrics" | awk '/^loki_source_file_files_active_total[ {]/ { n += $NF } END {print n+0}')
[ "$active" -ge %d ] || healthy=false
failures=$(printf '%%s\n' "$metrics" | awk '/^loki_write_(batch_retries|dropped_entries)_total[ {]/ { n += $NF } END {print n+0}')
previous=$(cat .health-failures 2>/dev/null || printf '0')
[ "$failures" = "$previous" ] || healthy=false
printf '%%s' "$failures" > .health-failures
printf '{"healthy":%%s}' "$healthy" | curl -fsS --max-time 10 --config authorization.curl -H 'Content-Type: application/json' --data-binary @- %s >/dev/null
`, strings.Join(checks, "\n"), port, len(files), shellApplicationLogQuote(endpoint+"/heartbeat"))
	install := fmt.Sprintf(`#!/bin/sh
set -eu
cd "$(dirname "$0")"
[ "$(id -u)" = 0 ] || { printf '请以 root 安装采集器\n' >&2; exit 1; }
command -v docker >/dev/null
command -v curl >/dev/null
command -v systemctl >/dev/null
chmod 700 .
chmod 600 config.alloy collector.token
printf 'header = "Authorization: Bearer %%s"\n' "$(cat collector.token)" > authorization.curl
chmod 600 authorization.curl
chmod 700 heartbeat.sh
mkdir -p data
image=${OPSHUB_ALLOY_IMAGE:-grafana/alloy:v1.19.2}
docker image inspect "$image" >/dev/null 2>&1 || docker pull "$image"
legacy=${OPSHUB_ALLOY_LEGACY_RUNTIME:-auto}
if [ "$legacy" = auto ]; then
  case "$(docker version --format '{{.Server.Version}}')" in
    1[0-9].*|20.10.[0-9]|20.10.[0-9]-*) legacy=1 ;;
    *) legacy=0 ;;
  esac
fi
set --
if [ "$legacy" = 1 ]; then
  command -v cc >/dev/null || { printf '旧版 Docker 需要 C 编译器构建采集兼容启动器\n' >&2; exit 1; }
  cc -Os -Wall -Wextra -o legacy-launcher legacy-launcher.c
  chmod 700 legacy-launcher
  set -- --entrypoint /etc/opshub-logs/legacy-launcher -v "$PWD/legacy-launcher:/etc/opshub-logs/legacy-launcher:ro"
fi
if docker container inspect opshub-log-collector-%d >/dev/null 2>&1; then docker rm -f opshub-log-collector-%d >/dev/null; fi
docker run -d --name opshub-log-collector-%d --restart unless-stopped --user 0:0 --read-only --cap-drop ALL --security-opt no-new-privileges --cpus 0.5 --memory 256m "$@" -p 127.0.0.1:%d:12345 -v "$PWD/config.alloy:/etc/opshub-logs/config.alloy:ro" -v "$PWD/collector.token:/etc/opshub-logs/collector.token:ro" -v %s -v "$PWD/data:/var/lib/alloy" "$image" run --server.http.listen-addr=0.0.0.0:12345 --storage.path=/var/lib/alloy /etc/opshub-logs/config.alloy >/dev/null
cat > /etc/systemd/system/opshub-log-health-%d.service <<UNIT
[Unit]
Description=OpsCenter application log collector health %d
After=docker.service network-online.target
[Service]
Type=oneshot
ExecStart=$PWD/heartbeat.sh
UNIT
cat > /etc/systemd/system/opshub-log-health-%d.timer <<UNIT
[Unit]
Description=OpsCenter application log health timer %d
[Timer]
OnBootSec=30s
OnUnitActiveSec=30s
AccuracySec=2s
[Install]
WantedBy=timers.target
UNIT
systemctl daemon-reload
systemctl enable --now opshub-log-health-%d.timer >/dev/null
printf '日志采集器已启动，业务服务未重启。\n'
`, ctxSourceID, ctxSourceID, ctxSourceID, port, shellApplicationLogQuote(srcDir+":/logs:ro"), ctxSourceID, ctxSourceID, ctxSourceID, ctxSourceID, ctxSourceID)
	manifest, _ := json.MarshalIndent(map[string]any{"sourceId": ctxSourceID, "application": application, "directory": srcDir, "files": files, "collector": "Alloy", "platform": base, "initialRead": "new entries only; existing historical logs are not replayed"}, "", "  ")
	contents := map[string]string{"config.alloy": config, "collector.token": token, "heartbeat.sh": health, "install.sh": install, "source.json": string(manifest), "README.txt": "将本目录安全放到所属应用主机，例如 /opt/opshub-logs/source-ID，使用 root 执行 sh install.sh。\n新安装从文件末尾开始，读取位置保存在 data，后续重启继续增量采集。日志路径只读挂载，不修改业务日志。\n此目录包含专用采集凭据，只能用于当前日志源写入；请勿放到代码仓库。重新生成采集配置会使旧凭据失效。\n卸载：停用并删除对应 opshub-log-health-ID.timer/service，再删除 opshub-log-collector-ID 容器。不要删除业务日志目录。\n"}
	contents["legacy-launcher.c"] = applicationLogLegacyLauncher
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"config.alloy", "collector.token", "heartbeat.sh", "install.sh", "legacy-launcher.c", "source.json", "README.txt"} {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0600)
		if strings.HasSuffix(name, ".sh") {
			h.SetMode(0700)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err = w.Write([]byte(contents[name])); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
func shellApplicationLogQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// Older Docker filters return EPERM for clone3, preventing glibc's fallback to
// clone. Layer one additional denial with ENOSYS; the Docker filter remains in
// force. This never permits a syscall rejected by the original container filter.
const applicationLogLegacyLauncher = `#include <errno.h>
#include <stddef.h>
#include <stdio.h>
#include <unistd.h>
#include <sys/prctl.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#if !defined(__x86_64__) && !defined(__aarch64__)
#error Unsupported legacy collector architecture
#endif
int main(int argc, char **argv) {
  struct sock_filter filter[] = {
    BPF_STMT(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, nr)),
    BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, 435, 0, 1),
    BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ERRNO | ENOSYS),
    BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ALLOW),
  };
  struct sock_fprog program = {sizeof(filter) / sizeof(filter[0]), filter};
  (void)argc;
  if (prctl(PR_SET_NO_NEW_PRIVS, 1UL, 0UL, 0UL, 0UL) ||
      prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &program)) {
    perror("collector compatibility filter");
    return 1;
  }
  argv[0] = "/bin/alloy";
  execv(argv[0], argv);
  perror("start collector");
  return 1;
}
`
