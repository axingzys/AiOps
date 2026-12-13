package aiops

import (
	"strings"
	"testing"
)

func TestValidateAndNormalizeResultPreservesOperationalChineseAndHostnames(t *testing.T) {
	bundle := &ContextBundle{
		Scenario: ScenarioK8sPod,
		Layers: []LayerSummary{
			{
				Key: LayerL1Instance,
				Facts: []EvidenceFact{
					{ID: "E1", Title: "Pod order-service-7d9f 在 prod-node-02 上 CrashLoopBackOff"},
				},
			},
			{
				Key: LayerL2Change,
				Facts: []EvidenceFact{
					{ID: "E2", Title: "修改配置 ConfigMap order-config"},
				},
			},
		},
	}

	raw := EliminationResult{
		Verdict:         "prod-node-02 上的 ids-order-service 在修改配置 ConfigMap 后进程启动报错并反复重启，非内核 OOM 杀掉进程。",
		PrimaryCategory: "config_change",
		Confidence:      "high",
		DimensionChecks: []DimensionCheck{
			{
				Dimension:   "config_release",
				Verdict:     "confirmed",
				Reason:      "修改配置后触发 Deployment 滚动重启，时间完全吻合",
				EvidenceIDs: []string{"E2", "E999"},
			},
		},
		Hypotheses: []HypothesisItem{
			{
				Title:            "修改配置 DB_HOST 错误导致服务反复重启与停止服务",
				Confidence:       "high",
				EvidenceIDs:      []string{"E1", "E2"},
				VerificationStep: "检查 ConfigMap 并回滚配置后观察 Pod 是否恢复",
			},
		},
		RecommendedCommands: []RecommendedCommand{
			{Env: "k8s", Purpose: "查看崩溃前日志", Command: "kubectl -n ids-service-dev logs order-service-7d9f --previous --tail=80"},
			{Env: "k8s", Purpose: "非法导出密钥应被拦截", Command: "kubectl -n ids-service-dev get secret db-secret -o yaml"},
			{Env: "linux", Purpose: "非法重启应被拦截", Command: "systemctl restart nginx"},
		},
	}

	got := ValidateAndNormalizeResult(bundle, raw)
	if !strings.Contains(got.Verdict, "prod-node-02") || !strings.Contains(got.Verdict, "修改配置") || !strings.Contains(got.Verdict, "反复重启") {
		t.Fatalf("expected verdict to preserve operational terms and node names, got: %q", got.Verdict)
	}
	if len(got.Hypotheses) != 1 || !strings.Contains(got.Hypotheses[0].Title, "反复重启") {
		t.Fatalf("expected hypothesis to be preserved, got: %+v", got.Hypotheses)
	}
	if len(got.DimensionChecks) != 4 || got.DimensionChecks[0].Verdict != "confirmed" {
		t.Fatalf("expected 4 normalized dimensions with first confirmed, got: %+v", got.DimensionChecks)
	}
	// Fake E999 should be stripped
	if len(got.DimensionChecks[0].EvidenceIDs) != 1 || got.DimensionChecks[0].EvidenceIDs[0] != "E2" {
		t.Fatalf("expected fake evidence ID E999 to be stripped, got: %+v", got.DimensionChecks[0].EvidenceIDs)
	}
	if len(got.RecommendedCommands) != 1 || !strings.Contains(got.RecommendedCommands[0].Command, "kubectl -n ids-service-dev logs") {
		t.Fatalf("expected only safe kubectl logs command to remain, got: %+v", got.RecommendedCommands)
	}
}

func TestParameterizeSQLPreservesSchemaTableAndColumns(t *testing.T) {
	sql := `SELECT o.id, o.order_no, u.mobile
		FROM trade_db.t_orders o
		INNER JOIN trade_db.t_users u ON o.user_id = u.id
		WHERE o.tenant_id = 10086
		  AND u.mobile = '13800138000'
		  AND o.status IN (1, 2, 3, 4, 5)
		ORDER BY o.created_at DESC LIMIT 50`

	got := ParameterizeSQL(sql)
	for _, mustKeep := range []string{"trade_db.t_orders", "trade_db.t_users", "o.tenant_id", "u.mobile", "o.created_at"} {
		if !strings.Contains(got, mustKeep) {
			t.Fatalf("expected %q to be preserved in parameterized SQL: %s", mustKeep, got)
		}
	}
	for _, mustHide := range []string{"13800138000", "10086"} {
		if strings.Contains(got, mustHide) {
			t.Fatalf("expected literal %q to be parameterized out, got: %s", mustHide, got)
		}
	}
}

func TestValidateReadOnlyCommandMatrix(t *testing.T) {
	allowed := []string{
		"kubectl -n ids-service-dev describe pod order-api-7d9f8b-x2k",
		"kubectl -n ids-service-dev get pods -o wide",
		"kubectl -n ids-service-dev logs order-api-7d9f8b-x2k --previous --tail=100",
		"kubectl top pod -n ids-service-dev",
		"kubectl -n ids-service-dev rollout history deployment/order-api",
		"dmesg -T | grep -i oom",
		"ps -eo pid,ppid,rss,pcpu,comm --sort=-rss | head -n 20",
		"journalctl -u kubelet -n 80 --no-pager",
		"ss -tunlp",
		"iostat -xz 1 3",
		"cat /proc/pressure/io",
	}
	for _, c := range allowed {
		if _, ok := ValidateReadOnlyCommand(c); !ok {
			t.Errorf("expected safe read-only command to pass: %q", c)
		}
	}

	blocked := []string{
		"kubectl -n default get secret my-sec -o yaml",
		"kubectl delete pod order-api-7d9f8b-x2k",
		"kubectl exec -it order-api -- sh",
		"kubectl --token=abc get pods",
		"uptime; rm -rf /tmp/x",
		"free -m && reboot",
		"ps aux > /tmp/out",
		"cat /etc/shadow",
		"journalctl --vacuum-time=1d",
		"ip link set eth0 down",
		"top", // interactive without -b -n 1
		"dmesg -T | awk '{system(\"id\")}'",
	}
	for _, c := range blocked {
		if _, ok := ValidateReadOnlyCommand(c); ok {
			t.Errorf("expected unsafe command to be rejected: %q", c)
		}
	}
}

func TestRedactTextAndExtractEndpoints(t *testing.T) {
	raw := "jdbc:mysql://root:SuperSecret123!@10.0.4.99:3306/order_db Authorization: Bearer abcdef1234567890 MYSQL_ROOT_PASSWORD=ContainerRootPass99! at Main.java:142 and redis 192.168.170.75:6379"
	redacted := RedactText(raw)
	if strings.Contains(redacted, "SuperSecret123!") || strings.Contains(redacted, "abcdef1234567890") || strings.Contains(redacted, "ContainerRootPass99!") {
		t.Fatalf("expected secrets to be redacted, got: %s", redacted)
	}
	if !strings.Contains(redacted, "10.0.4.99:3306") {
		t.Fatalf("expected endpoint host:port to be preserved, got: %s", redacted)
	}
	eps := ExtractEndpoints(redacted)
	if len(eps) != 2 || eps[0] != "10.0.4.99:3306" || eps[1] != "192.168.170.75:6379" {
		t.Fatalf("expected endpoints [10.0.4.99:3306, 192.168.170.75:6379] without Main.java:142, got: %v", eps)
	}
}

func TestValidateReadOnlyHostSSHCommandAndSensitivePathGuard(t *testing.T) {
	allowed := []string{
		"du -xh --max-depth=1 /var",
		"du -xh --max-depth=1 / 2>/dev/null | sort -rh | head -n 15",
		"du -xh --max-depth=2 /home/work 2> /dev/null | sort -rh | head -n 20",
		"ss -ant | grep ESTAB | sort | uniq -c | head -n 10",
		"du -sh /var/log",
		"ls -lhS /var/log/nginx",
		"tail -n 80 /var/log/nginx/error.log",
		"grep -i error /var/log/messages | tail -n 30",
		"find /var/log -maxdepth 2 -size +100M",
		"ss -antp | head -n 40",
		"lsof -i :8080",
		"systemctl status nginx --no-pager",
		"docker ps -a",
		`docker ps -a --format "table {{.Names}}\t{{.Image}}\t{{.Status}}\t{{.Ports}}"`,
		"docker inspect p1c",
		"docker compose ps",
		"docker stats --no-stream",
		"docker logs --tail=100 opshub-backend",
		"crontab -l",
		"mount",
		"cat /etc/resolv.conf",
		"cat /home/work/start-middlewares.sh",
	}
	for _, c := range allowed {
		if _, reason, ok := ValidateReadOnlyHostSSHCommand(c); !ok {
			t.Errorf("expected safe host investigation command %q to pass, rejected with: %s", c, reason)
		}
	}

	blocked := []string{
		"cat /etc/shadow",
		"cat /etc/passwd",
		"cat /root/.ssh/id_rsa",
		"cat /root/.bash_history",
		"cat /proc/1/environ",
		"cat /app/.env",
		"cat /home/work/.env.production",
		"du -a /", // unbounded root du without --max-depth=1
		"ls -la /var > /tmp/out.txt",
		"ls -la /var 2>/tmp/err.txt",
		"ls -la /var >> /dev/null",
		"ss -ant | grep ESTAB | sort | uniq -c | sort -rn | head -n 10 | wc -l", // 6 pipes > max 4 pipes
		"ls -la /run/secrets/opshub",
		"tail -f /var/log/nginx/error.log",
		"find /var/log -name '*.log' -delete",
		"find /tmp -exec rm {} ;",
		"docker logs -f opshub-backend",
		"docker exec -it opshub-backend sh",
		"kubectl get pods", // kubectl is blocked on host SSH channel
		"rm -rf /var/log/old.log",
	}
	for _, c := range blocked {
		if _, _, ok := ValidateReadOnlyHostSSHCommand(c); ok {
			t.Errorf("expected sensitive or mutating host SSH command %q to be blocked", c)
		}
	}
}
