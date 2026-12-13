-- Aliyun QueryInstanceBill occasionally supplies payment/service timing and
-- duration fields. Keep them normalized locally without changing any billing
-- amount. Stable RecordID + SubOrderId are also retained for later validated
-- detailed-bill enrichment.

-- MySQL 8.0 does not accept ADD COLUMN IF NOT EXISTS. Check each column via
-- information_schema so this migration remains safe whether GORM AutoMigrate
-- has already created the model fields or not.
SET @cloud_bill_schema = DATABASE();

SET @cloud_bill_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `provider_record_id` varchar(255) NOT NULL DEFAULT '''' COMMENT ''云厂商稳定账单记录标识'' AFTER `payment_time`',
    'SELECT 1'
  )
  FROM information_schema.columns
  WHERE table_schema = @cloud_bill_schema AND table_name = 'cloud_bill_records' AND column_name = 'provider_record_id'
);
PREPARE cloud_bill_statement FROM @cloud_bill_ddl;
EXECUTE cloud_bill_statement;
DEALLOCATE PREPARE cloud_bill_statement;

SET @cloud_bill_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `sub_order_id` varchar(255) NOT NULL DEFAULT '''' COMMENT ''云厂商子订单标识'' AFTER `provider_record_id`',
    'SELECT 1'
  )
  FROM information_schema.columns
  WHERE table_schema = @cloud_bill_schema AND table_name = 'cloud_bill_records' AND column_name = 'sub_order_id'
);
PREPARE cloud_bill_statement FROM @cloud_bill_ddl;
EXECUTE cloud_bill_statement;
DEALLOCATE PREPARE cloud_bill_statement;

SET @cloud_bill_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `service_period` varchar(64) DEFAULT NULL COMMENT ''云厂商声明的服务时长'' AFTER `usage_end_time`',
    'SELECT 1'
  )
  FROM information_schema.columns
  WHERE table_schema = @cloud_bill_schema AND table_name = 'cloud_bill_records' AND column_name = 'service_period'
);
PREPARE cloud_bill_statement FROM @cloud_bill_ddl;
EXECUTE cloud_bill_statement;
DEALLOCATE PREPARE cloud_bill_statement;

SET @cloud_bill_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `service_period_unit` varchar(32) DEFAULT NULL COMMENT ''服务时长单位'' AFTER `service_period`',
    'SELECT 1'
  )
  FROM information_schema.columns
  WHERE table_schema = @cloud_bill_schema AND table_name = 'cloud_bill_records' AND column_name = 'service_period_unit'
);
PREPARE cloud_bill_statement FROM @cloud_bill_ddl;
EXECUTE cloud_bill_statement;
DEALLOCATE PREPARE cloud_bill_statement;

-- Existing snapshots already keep the provider payload locally. Backfill only
-- missing fields; this issues no external API call and never changes amount,
-- account, resource, or current summary rows.
UPDATE `cloud_bill_records`
SET `payment_time` = JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.PaymentTime'))
WHERE `provider` = 'aliyun'
  AND (`payment_time` IS NULL OR `payment_time` = '')
  AND JSON_VALID(`raw_payload`)
  AND JSON_TYPE(JSON_EXTRACT(`raw_payload`, '$.PaymentTime')) = 'STRING'
  AND JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.PaymentTime')) <> '';

UPDATE `cloud_bill_records`
SET `provider_record_id` = JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.RecordID'))
WHERE `provider` = 'aliyun'
  AND (`provider_record_id` IS NULL OR `provider_record_id` = '')
  AND JSON_VALID(`raw_payload`)
  AND JSON_TYPE(JSON_EXTRACT(`raw_payload`, '$.RecordID')) = 'STRING'
  AND JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.RecordID')) <> '';

UPDATE `cloud_bill_records`
SET `sub_order_id` = JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.SubOrderId'))
WHERE `provider` = 'aliyun'
  AND (`sub_order_id` IS NULL OR `sub_order_id` = '')
  AND JSON_VALID(`raw_payload`)
  AND JSON_TYPE(JSON_EXTRACT(`raw_payload`, '$.SubOrderId')) = 'STRING'
  AND JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.SubOrderId')) <> '';

UPDATE `cloud_bill_records`
SET `usage_start_time` = COALESCE(
  NULLIF(JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.UsageStartTime')), ''),
  JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.StartTime'))
)
WHERE `provider` = 'aliyun'
  AND (`usage_start_time` IS NULL OR `usage_start_time` = '')
  AND JSON_VALID(`raw_payload`)
  AND COALESCE(
    NULLIF(JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.UsageStartTime')), ''),
    JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.StartTime'))
  ) IS NOT NULL
  AND COALESCE(
    NULLIF(JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.UsageStartTime')), ''),
    JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.StartTime'))
  ) <> '';

UPDATE `cloud_bill_records`
SET `usage_end_time` = COALESCE(
  NULLIF(JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.UsageEndTime')), ''),
  JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.EndTime'))
)
WHERE `provider` = 'aliyun'
  AND (`usage_end_time` IS NULL OR `usage_end_time` = '')
  AND JSON_VALID(`raw_payload`)
  AND COALESCE(
    NULLIF(JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.UsageEndTime')), ''),
    JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.EndTime'))
  ) IS NOT NULL
  AND COALESCE(
    NULLIF(JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.UsageEndTime')), ''),
    JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.EndTime'))
  ) <> '';

UPDATE `cloud_bill_records`
SET `service_period` = JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.ServicePeriod'))
WHERE `provider` = 'aliyun'
  AND (`service_period` IS NULL OR `service_period` = '')
  AND JSON_VALID(`raw_payload`)
  AND JSON_TYPE(JSON_EXTRACT(`raw_payload`, '$.ServicePeriod')) IN ('STRING', 'INTEGER', 'DOUBLE')
  AND JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.ServicePeriod')) <> '';

UPDATE `cloud_bill_records`
SET `service_period_unit` = JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.ServicePeriodUnit'))
WHERE `provider` = 'aliyun'
  AND (`service_period_unit` IS NULL OR `service_period_unit` = '')
  AND JSON_VALID(`raw_payload`)
  AND JSON_TYPE(JSON_EXTRACT(`raw_payload`, '$.ServicePeriodUnit')) = 'STRING'
  AND JSON_UNQUOTE(JSON_EXTRACT(`raw_payload`, '$.ServicePeriodUnit')) <> '';
