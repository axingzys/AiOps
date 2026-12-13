package asset

import (
	"context"
	"errors"
	"time"
)

func (uc *HostInspectionScheduleUseCase) dispatchDeliveryOnce(ctx context.Context, repo HostInspectionDeliveryRepo) (bool, error) {
	row, claimed, err := repo.ClaimDelivery(ctx, uc.currentTime().UTC())
	if err != nil || !claimed {
		return claimed, err
	}
	leaseCtx, cancel := context.WithCancel(ctx)
	leaseDone := make(chan struct{})
	go func() {
		defer close(leaseDone)
		ticker := time.NewTicker(HostInspectionDeliveryLease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				renewed, err := repo.RenewDeliveryLease(leaseCtx, row.ID, row.ClaimToken, uc.currentTime().UTC())
				if err != nil || !renewed {
					return
				}
			}
		}
	}()
	sendErr := uc.sendDelivery(ctx, row)
	cancel()
	<-leaseDone
	now := uc.currentTime().UTC()
	var next *time.Time
	message := ""
	if sendErr != nil {
		message = sendErr.Error()
		if row.Attempts < row.MaxAttempts {
			at := now.Add(hostInspectionDeliveryBackoff(row.Attempts))
			next = &at
		}
	}
	// A canceled scheduler still commits the send result while its lease is valid.
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finishCancel()
	_, err = repo.FinishDelivery(finishCtx, row.ID, row.ClaimToken, now, message, next)
	if err != nil {
		return true, err
	}
	// Delivery failures are persisted with backoff and must not block other rows.
	return true, nil
}

func (uc *HostInspectionScheduleUseCase) sendDelivery(ctx context.Context, row *HostInspectionDelivery) error {
	snapshot, err := decodeHostInspectionDeliverySnapshot(row.PayloadJSON)
	if err != nil {
		return err
	}
	if len(snapshot.Channels) != 1 {
		return errors.New("通知通道快照无效")
	}
	dispatcher, ok := uc.dispatcher.(HostInspectionSnapshotDispatcher)
	if !ok {
		return errors.New("通知快照发送器未配置")
	}
	if uc.inspectionUC == nil {
		return errors.New("主机巡检用例未配置")
	}
	batch, err := uc.repo.GetBatchByID(ctx, row.BatchID)
	if err != nil {
		return errors.New("巡检批次读取失败")
	}
	summary, err := uc.inspectionUC.BuildBatchSummary(ctx, batch.ID)
	if err != nil {
		return errors.New("巡检汇总生成失败")
	}
	schedule := &snapshot.Schedule
	message := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary)
	scope := ""
	if row.Purpose == HostInspectionDeliveryEmailReport {
		message.SubjectText = buildHostInspectionScheduleEmailSubject(schedule, batch)
		message.DirectEmails = hostInspectionScheduleEmailReceivers(schedule)
		message.Attachments, scope, err = uc.buildScheduleEmailReportAttachments(ctx, schedule, batch)
	} else if row.ChannelType == "email" {
		message.Attachments, err = uc.buildScheduleEmailAttachment(ctx, schedule, batch)
	}
	if err != nil {
		return errors.New("巡检报告附件生成失败")
	}
	// Recheck the claim after potentially expensive document generation. A
	// worker that lost its lease must not start a new external send.
	if repo, ok := uc.repo.(HostInspectionDeliveryRepo); ok {
		owned, err := repo.RenewDeliveryLease(ctx, row.ID, row.ClaimToken, uc.currentTime().UTC())
		if err != nil || !owned {
			return errors.New("通知投递租约已失效")
		}
	}
	var emailLog *HostInspectionEmailLog
	if row.Purpose == HostInspectionDeliveryEmailReport {
		emailLog = buildHostInspectionScheduleEmailLog(schedule, batch, []uint{row.ChannelID}, message.SubjectText, message.DirectEmails, message.Attachments, scope)
		if err := uc.repo.CreateEmailLog(ctx, emailLog); err != nil {
			return errors.New("邮件发送记录创建失败")
		}
	}
	_, err = dispatcher.DispatchSnapshot(message, snapshot.Channels[0].Snapshot, row.IdempotencyKey)
	if err != nil {
		// Transport errors can contain webhook tokens, SMTP credentials and recipient
		// addresses. Persist a useful safe category; never persist the transport text.
		safeErr := errors.New("通道发送失败，请检查通道连接和接收配置")
		_ = uc.finishScheduleEmailLog(ctx, emailLog, HostInspectionEmailLogStatusFailed, safeErr)
		return safeErr
	}
	// Once delivery succeeds, a log write failure must never cause another send.
	_ = uc.finishScheduleEmailLog(ctx, emailLog, HostInspectionEmailLogStatusSuccess, nil)
	return nil
}
