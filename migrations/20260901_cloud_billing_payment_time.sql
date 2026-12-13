-- Displayable provider settlement/charge time for cloud billing records.
-- Tencent resource summaries expose this as PayTime; keep it separate from
-- BillingMonth because it is an order settlement timestamp, not the month key.
ALTER TABLE `cloud_bill_records`
  ADD COLUMN IF NOT EXISTS `payment_time` varchar(40) NOT NULL DEFAULT '' COMMENT '云厂商结算扣费时间' AFTER `billing_date`;

-- Existing Tencent records retain their provider payload locally. Backfill only
-- a missing normalized value; this neither changes amounts nor reissues a cloud
-- API request.
UPDATE `cloud_bill_records`
SET `payment_time` = JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.PayTime'))
  WHERE `provider` = 'tencent'
    AND (`payment_time` IS NULL OR `payment_time` = '')
    AND JSON_VALID(`raw_payload`)
    AND JSON_TYPE(JSON_EXTRACT(`raw_payload`, '$.PayTime')) = 'STRING'
    AND JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.PayTime')) <> '';
