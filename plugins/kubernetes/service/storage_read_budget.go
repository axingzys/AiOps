package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const storageReadTimeout = 10 * time.Second
const storageSourceByteBudget = 32 << 20

// Storage observation clients reject mutations at the transport boundary.
func StorageReadConfig(ctx context.Context, config *rest.Config) *rest.Config {
	copy := rest.CopyConfig(config)
	copy.Timeout = storageReadTimeout
	previous := copy.WrapTransport
	copy.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		if previous != nil {
			base = previous(base)
		}
		return applicationEvidenceReadTransport{base, ctx}
	}
	return copy
}

var storageSensitiveText = regexp.MustCompile(`(?i)(password|passwd|token|authorization|credential|secret|access[_-]?key)(\s*[:=]\s*)([^\s,;]+)`)
var storageCredentialURL = regexp.MustCompile(`(https?://)[^\s/@]+:[^\s/@]+@`)
var storageBearerText = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[^\s,;]+`)

func storageEvidenceText(value string) string {
	value = storageBearerText.ReplaceAllString(value, "${1} [redacted]")
	value = storageCredentialURL.ReplaceAllString(value, "${1}[redacted]@")
	value = storageSensitiveText.ReplaceAllString(value, "${1}${2}[redacted]")
	value = strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value)
	runes := []rune(value)
	if len(runes) > 1024 {
		value = string(runes[:1024]) + "…"
	}
	return value
}

// Includes the persisted datasource revision/credentials without exposing them
// in a cache key, so edits cannot reuse samples from the previous binding.
func StorageMetricConfigDigest(binding interface{}) string { return operationDigest(binding) }

// Returns an explicitly bounded inventory. A partial inventory must never be
// used to infer absence of consumers, claims or drivers.
func storagePagedItems[T any](ctx context.Context, max int, read func(context.Context, metav1.ListOptions) ([]T, string, error)) ([]T, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	items := []T{}
	token := ""
	size := 0
	for {
		if err := ctx.Err(); err != nil {
			return items, true, err
		}
		limit := min(500, max-len(items))
		if limit <= 0 {
			return items, true, nil
		}
		page, next, err := read(ctx, metav1.ListOptions{Limit: int64(limit), Continue: token})
		if err != nil {
			return items, len(items) > 0, err
		}
		for _, item := range page {
			raw, err := json.Marshal(item)
			if err != nil {
				return items, true, err
			}
			size += len(raw)
			if len(items) >= max || size > storageSourceByteBudget {
				return items, true, nil
			}
			items = append(items, item)
		}
		if next == "" {
			return items, false, nil
		}
		if next == token {
			return items, true, fmt.Errorf("存储读取游标未前进")
		}
		token = next
	}
}

func storageReadPVCs(ctx context.Context, k kubernetes.Interface, ns string) ([]corev1.PersistentVolumeClaim, bool, error) {
	return storagePagedItems(ctx, 10000, func(ctx context.Context, o metav1.ListOptions) ([]corev1.PersistentVolumeClaim, string, error) {
		l, e := k.CoreV1().PersistentVolumeClaims(ns).List(ctx, o)
		if e != nil {
			return nil, "", e
		}
		return l.Items, l.Continue, nil
	})
}
func storageReadPVs(ctx context.Context, k kubernetes.Interface) ([]corev1.PersistentVolume, bool, error) {
	return storagePagedItems(ctx, 10000, func(ctx context.Context, o metav1.ListOptions) ([]corev1.PersistentVolume, string, error) {
		l, e := k.CoreV1().PersistentVolumes().List(ctx, o)
		if e != nil {
			return nil, "", e
		}
		return l.Items, l.Continue, nil
	})
}
func storageReadClasses(ctx context.Context, k kubernetes.Interface) ([]storagev1.StorageClass, bool, error) {
	return storagePagedItems(ctx, 2000, func(ctx context.Context, o metav1.ListOptions) ([]storagev1.StorageClass, string, error) {
		l, e := k.StorageV1().StorageClasses().List(ctx, o)
		if e != nil {
			return nil, "", e
		}
		return l.Items, l.Continue, nil
	})
}
func storageReadPods(ctx context.Context, k kubernetes.Interface, ns string) ([]corev1.Pod, bool, error) {
	return storagePagedItems(ctx, 20000, func(ctx context.Context, o metav1.ListOptions) ([]corev1.Pod, string, error) {
		l, e := k.CoreV1().Pods(ns).List(ctx, o)
		if e != nil {
			return nil, "", e
		}
		return l.Items, l.Continue, nil
	})
}
