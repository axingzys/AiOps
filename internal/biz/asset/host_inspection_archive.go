package asset

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
)

// ExportBatchArchive reuses each stored report, including full process details.
// Exporting never starts another inspection or changes its frozen results.
func (uc *HostInspectionUseCase) ExportBatchArchive(ctx context.Context, id uint, format string, includeSummary bool) ([]byte, string, error) {
	if uc == nil || uc.repo == nil {
		return nil, "", errors.New("主机巡检用例未配置")
	}
	batch, err := uc.repo.GetBatchByID(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if batch == nil {
		return nil, "", errors.New("巡检批次不存在")
	}
	if !isTerminalHostInspectionStatus(batch.Status) {
		return nil, "", errors.New("批量巡检完成后才能导出报告")
	}
	items, err := uc.repo.GetBatchItems(ctx, id)
	if err != nil {
		return nil, "", err
	}
	format = normalizeHostInspectionEmailAttachmentFormat(format)
	batchNo := sanitizeArchivePathSegment(batch.BatchNo)
	if batchNo == "" {
		batchNo = fmt.Sprintf("batch-%d", id)
	}
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	defer archive.Close()
	entryNames := map[string]struct{}{}
	add := func(name string, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := archive.CreateHeader(&zip.FileHeader{
			Name:     uniqueHostInspectionZipEntryName(name, entryNames),
			Method:   zip.Deflate,
			Modified: time.Now(),
		})
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	}
	if includeSummary {
		var data []byte
		switch format {
		case "xlsx":
			data, _, err = uc.ExportBatchXLSX(ctx, id)
		case "pdf":
			data, _, err = uc.ExportBatchPDF(ctx, id)
		default:
			data, _, err = uc.ExportBatchDOCX(ctx, id)
		}
		if err != nil {
			return nil, "", err
		}
		if err := add("汇总报告-"+batchNo+"."+format, data); err != nil {
			return nil, "", err
		}
	}
	added := 0
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if item == nil || item.ReportID == 0 || !isTerminalHostInspectionStatus(item.Status) {
			continue
		}
		var data []byte
		var filename string
		switch format {
		case "xlsx":
			data, filename, err = uc.ExportReportXLSX(ctx, item.ReportID)
		case "pdf":
			data, filename, err = uc.ExportReportPDF(ctx, item.ReportID)
		default:
			data, filename, err = uc.ExportReportDOCX(ctx, item.ReportID)
		}
		if err != nil {
			return nil, "", fmt.Errorf("导出主机 %s 报告失败: %w", firstNonEmptyString(item.HostIPSnapshot, item.HostNameSnapshot), err)
		}
		name := hostInspectionSingleReportZipEntryName(item, filename, format)
		if includeSummary {
			name = "主机明细/" + name
		}
		if err := add(name, data); err != nil {
			return nil, "", err
		}
		added++
	}
	if added == 0 && !includeSummary {
		return nil, "", errors.New("未找到可导出的主机巡检报告")
	}
	if err := archive.Close(); err != nil {
		return nil, "", err
	}
	suffix := "-host-reports.zip"
	if includeSummary {
		suffix = "-all-reports.zip"
	}
	return buf.Bytes(), batchNo + suffix, nil
}
