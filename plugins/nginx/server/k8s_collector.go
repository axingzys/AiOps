package server

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

var (
	ingressControllerLogPrefix = regexp.MustCompile(`^[IWEF][0-9]{4}[ \t]+[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]+[ \t]+[0-9]+[ \t]+[^ \t\]]+\.go:[0-9]+\]`)
	ingressWorkerLogPrefix     = regexp.MustCompile(`^[0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} \[(emerg|alert|crit|error|warn|notice|info|debug)\] [0-9]+#[0-9]+:`)
)

func isIngressDiagnosticLog(line string) bool {
	return ingressControllerLogPrefix.MatchString(line) || ingressWorkerLogPrefix.MatchString(line)
}

type k8sPodCheckpointState struct {
	checkpoint   *model.NginxCollectCheckpoint
	bytesRead    int64
	lineTotal    int64
	lastLineHash string
}

func (h *Handler) collectK8sIngressLogs(source *model.NginxSource, triggerType string) (_ int, collectErr error) {
	lockOwner, err := h.acquireCollectLock(source.ID)
	if err != nil {
		return 0, err
	}
	defer h.releaseCollectLock(source.ID, lockOwner)
	failureRecorded := false
	defer func() {
		if collectErr != nil && !failureRecorded {
			_ = h.saveCollectHealth(h.db, source.ID, sourceHealthFailed, nil, 0, 0, 0, collectErr.Error(), time.Now())
		}
	}()

	if source.ClusterID == nil || *source.ClusterID == 0 {
		return 0, fmt.Errorf("K8s 数据源未关联集群")
	}
	selector := strings.TrimSpace(source.K8sPodSelector)
	if selector == "" {
		return 0, fmt.Errorf("K8s 数据源必须配置 Ingress Controller Pod selector")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	clientset, err := k8sservice.NewClusterService(h.db).GetCachedClientset(ctx, *source.ClusterID)
	if err != nil {
		return 0, fmt.Errorf("获取 Kubernetes 集群连接失败: %w", err)
	}
	namespace := strings.TrimSpace(source.Namespace)
	if namespace == "" {
		namespace = corev1.NamespaceAll
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return 0, fmt.Errorf("查询 Ingress Controller Pod 失败: %w", err)
	}
	if len(pods.Items) == 0 {
		return 0, fmt.Errorf("未找到匹配 Pod selector 的 Ingress Controller Pod")
	}

	sinceSeconds := int64(source.CollectInterval)
	if sinceSeconds <= 0 {
		sinceSeconds = 60
	}
	if source.LastCollectAt != nil {
		elapsed := int64(time.Since(*source.LastCollectAt).Seconds()) + 30
		if elapsed > sinceSeconds {
			sinceSeconds = elapsed
		}
	}
	if sinceSeconds > 24*3600 {
		sinceSeconds = 24 * 3600
	}

	startedAt := time.Now()
	batch := &model.NginxCollectBatch{
		SourceID:    source.ID,
		TriggerType: triggerType,
		Status:      collectBatchStatusRunning,
		FilePath:    k8sLogSourcePath(source, "", ""),
		StartedAt:   startedAt,
	}
	accessLogs := make([]model.NginxAccessLog, 0)
	failedSamples := make([]model.NginxParseFailureSample, 0)
	podCheckpointStates := make([]k8sPodCheckpointState, 0, len(pods.Items))
	podSummaries := make([]string, 0, len(pods.Items))
	var lineTotal, lineParsed, lineFailed, diagnosticLines, bytesRead int64
	var failedSample, podReadError string

	for _, pod := range pods.Items {
		podPath := k8sLogSourcePath(source, pod.Name, string(pod.UID))
		checkpoint, err := h.getCollectCheckpoint(source, podPath)
		if err != nil {
			return 0, fmt.Errorf("获取 K8s Pod checkpoint 失败: %w", err)
		}
		options := &corev1.PodLogOptions{
			Container: strings.TrimSpace(source.K8sContainerName),
		}
		if checkpoint != nil && checkpoint.LastCollectAt != nil {
			sinceTime := metav1.NewTime(checkpoint.LastCollectAt.Add(-5 * time.Second))
			options.SinceTime = &sinceTime
		} else {
			options.SinceSeconds = &sinceSeconds
		}
		stream, err := clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, options).Stream(ctx)
		if err != nil {
			if podReadError == "" {
				podReadError = fmt.Sprintf("读取 Pod %s 日志失败: %v", pod.Name, err)
			}
			continue
		}
		output, readErr := io.ReadAll(io.LimitReader(stream, int64(maxIncrementalChunkSize)+1))
		_ = stream.Close()
		if readErr != nil {
			return 0, fmt.Errorf("读取 Pod 日志失败: %w", readErr)
		}
		if len(output) > maxIncrementalChunkSize {
			return 0, fmt.Errorf("Pod %s 日志超过单次采集限制", pod.Name)
		}
		bytesRead += int64(len(output))
		lines, _ := splitCompleteLogLines(output, 0, false)
		podSummaries = append(podSummaries, fmt.Sprintf("%s:%d行/%s", pod.Name, len(lines), formatBytesText(int64(len(output)))))
		podCheckpointStates = append(podCheckpointStates, k8sPodCheckpointState{
			checkpoint:   checkpoint,
			bytesRead:    int64(len(output)),
			lineTotal:    int64(len(lines)),
			lastLineHash: checkpointLineHash(lines),
		})
		for _, rawLine := range lines {
			if isIngressDiagnosticLog(rawLine.Text) {
				diagnosticLines++
				continue
			}
			lineTotal++
			entry, parseErr := parseNginxLogLineForSource(rawLine.Text, source)
			if parseErr != nil {
				lineFailed++
				if failedSample == "" {
					failedSample = truncateString(rawLine.Text, 300)
				}
				if len(failedSamples) < maxStoredParseFailureLines {
					failedSamples = append(failedSamples, h.newParseFailureSample(source, podPath, 0, rawLine.OffsetStart, rawLine.Text, parseErr))
				}
				continue
			}
			lineParsed++
			if excludeSuccessfulAgentLogRequest(source, entry) {
				continue
			}
			log := h.buildAccessLogFromEntry(source, entry, podPath, 0, rawLine.OffsetStart, rawLine.Text, "")
			log.RawHash = k8sStableRawHash(source.ID, k8sLogSourcePath(source, pod.Name, ""), entry.Timestamp, rawLine.Text)
			if strings.TrimSpace(log.IngressName) == "" {
				log.IngressName = truncateString(source.IngressName, 100)
			}
			if strings.TrimSpace(log.ServiceName) == "" {
				log.ServiceName = truncateString(source.K8sPodSelector, 100)
			}
			if strings.TrimSpace(log.PodName) == "" {
				log.PodName = truncateString(pod.Name, 100)
			}
			accessLogs = append(accessLogs, log)
		}
	}

	batch.BytesRead = bytesRead
	batch.LineTotal = lineTotal
	batch.LineParsed = lineParsed
	batch.LineFailed = lineFailed
	batchMessage := "K8s Pod 采集: " + strings.Join(podSummaries, ", ")
	if diagnosticLines > 0 {
		batchMessage += fmt.Sprintf("；跳过 %d 行控制器运行日志", diagnosticLines)
	}
	if podReadError != "" {
		batchMessage += "；" + podReadError
	}
	if len(podCheckpointStates) == 0 || (lineTotal > 0 && (lineParsed == 0 || parseFailureRatio(lineFailed, lineTotal) > maxParseFailureRatio)) {
		msg := podReadError
		if len(podCheckpointStates) > 0 {
			msg = fmt.Sprintf("K8s 日志解析失败率过高: %d/%d", lineFailed, lineTotal)
			if failedSample != "" {
				msg += "，样例: " + failedSample
			}
		}
		if err := h.recordFailedCollectBatch(batch, msg, nil, failedSamples); err != nil {
			return 0, err
		}
		failureRecorded = true
		return 0, fmt.Errorf("%s", msg)
	}
	if lineTotal == 0 {
		now := time.Now()
		batch.Status = collectBatchStatusSuccess
		healthStatus := sourceHealthHealthy
		lastError := ""
		batch.ErrorMessage = truncateString("未读取到访问日志；"+batchMessage, 1000)
		if diagnosticLines > 0 || podReadError != "" {
			batch.Status = collectBatchStatusWarning
			healthStatus = sourceHealthWarning
			lastError = batch.ErrorMessage
		}
		batch.FinishedAt = &now
		if err := h.db.Transaction(func(tx *gorm.DB) error {
			if err := persistCollectBatch(tx, batch, 0, podReadError != ""); err != nil {
				return err
			}
			healthBatch := batch
			if batch.ID == 0 {
				healthBatch = nil
			}
			if err := h.saveCollectHealth(tx, source.ID, healthStatus, healthBatch, bytesRead, 0, 0, batch.ErrorMessage, now); err != nil {
				return err
			}
			for _, state := range podCheckpointStates {
				if err := h.saveCollectCheckpoint(tx, state.checkpoint, state.bytesRead, state.lineTotal, 0, state.lastLineHash, now); err != nil {
					return err
				}
			}
			return tx.Model(&model.NginxSource{}).Where("id = ?", source.ID).Updates(map[string]interface{}{
				"last_collect_at":   now,
				"last_collect_logs": 0,
				"last_error":        lastError,
			}).Error
		}); err != nil {
			return 0, err
		}
		return 0, nil
	}
	insertedLogs := make([]model.NginxAccessLog, 0, len(accessLogs))
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		newLogs, duplicateCount, err := filterDuplicateAccessLogs(tx, source.ID, accessLogs)
		if err != nil {
			return err
		}
		if err := persistCollectBatch(tx, batch, len(newLogs), lineFailed > 0 || podReadError != ""); err != nil {
			return err
		}
		if batch.ID > 0 {
			if err := h.recordParseFailureSamples(tx, batch, failedSamples); err != nil {
				return err
			}
		}
		for i := range newLogs {
			newLogs[i].CollectBatchID = batch.ID
		}
		if len(newLogs) > 0 {
			facts, err := h.buildFactAccessLogs(tx, newLogs)
			if err != nil {
				return err
			}
			newFacts, factDuplicateCount, err := filterDuplicateFactLogs(tx, source.ID, facts)
			if err != nil {
				return err
			}
			if len(newFacts) > 0 {
				logsByRawHash := make(map[string]model.NginxAccessLog, len(newLogs))
				for _, log := range newLogs {
					logsByRawHash[log.RawHash] = log
				}
				if source.SessionEnabled {
					if _, err := h.applySessionTracking(tx, source, newFacts, logsByRawHash); err != nil {
						return err
					}
				}
				if err := tx.CreateInBatches(newFacts, 1000).Error; err != nil {
					return err
				}
				if err := h.recordSecurityEvents(tx, newFacts, logsByRawHash); err != nil {
					return err
				}
			}
			duplicateCount += factDuplicateCount
		}
		insertedLogs = newLogs
		now := time.Now()
		batch.Status = collectBatchStatusSuccess
		if lineFailed > 0 {
			batchMessage = fmt.Sprintf("部分 K8s 日志解析失败: %d/%d；%s", lineFailed, lineTotal, batchMessage)
		}
		if lineFailed > 0 || podReadError != "" {
			batch.Status = collectBatchStatusWarning
		}
		batch.ErrorMessage = truncateString(batchMessage, 1000)
		batch.LineInserted = int64(len(newLogs))
		batch.LineDuplicate = int64(duplicateCount)
		batch.FinishedAt = &now
		if batch.ID > 0 {
			if err := tx.Save(batch).Error; err != nil {
				return err
			}
		}
		healthStatus := sourceHealthHealthy
		if batch.Status == collectBatchStatusWarning {
			healthStatus = sourceHealthWarning
		}
		healthBatch := batch
		if batch.ID == 0 {
			healthBatch = nil
		}
		if err := h.saveCollectHealth(tx, source.ID, healthStatus, healthBatch, bytesRead, 0, 0, batch.ErrorMessage, now); err != nil {
			return err
		}
		for _, state := range podCheckpointStates {
			if err := h.saveCollectCheckpoint(tx, state.checkpoint, state.bytesRead, state.lineTotal, 0, state.lastLineHash, now); err != nil {
				return err
			}
		}
		return tx.Model(&model.NginxSource{}).Where("id = ?", source.ID).Updates(map[string]interface{}{
			"last_collect_at":   now,
			"last_collect_logs": len(newLogs),
			"last_error":        batch.ErrorMessage,
		}).Error
	}); err != nil {
		return 0, err
	}
	if len(insertedLogs) > 0 {
		if err := h.rebuildAggregatesForInsertedLogs(source.ID, insertedLogs); err != nil {
			fmt.Printf("更新 K8s Nginx 聚合失败: %v\n", err)
		}
	}
	return len(insertedLogs), nil
}

func k8sLogSourcePath(source *model.NginxSource, podName, podUID string) string {
	clusterID := uint(0)
	if source.ClusterID != nil {
		clusterID = *source.ClusterID
	}
	namespace := strings.TrimSpace(source.Namespace)
	if namespace == "" {
		namespace = "*"
	}
	container := strings.TrimSpace(source.K8sContainerName)
	if container == "" {
		container = "*"
	}
	if podName == "" {
		return fmt.Sprintf("k8s://%d/%s/%s", clusterID, namespace, container)
	}
	podPath := fmt.Sprintf("k8s://%d/%s/%s/%s", clusterID, namespace, podName, container)
	if strings.TrimSpace(podUID) == "" {
		return podPath
	}
	return fmt.Sprintf("%s?uid=%s", podPath, strings.TrimSpace(podUID))
}

func k8sStableRawHash(sourceID uint, streamIdentity string, timestamp time.Time, rawLine string) string {
	return sha256Hex(fmt.Sprintf("k8s:%d:%s:%s:%s", sourceID, strings.TrimSpace(streamIdentity), timestamp.Format(time.RFC3339Nano), rawLine))
}
