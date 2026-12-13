-- Store Alibaba Cloud DAILY resource-bill coverage without splitting the
-- monthly resource snapshot into daily rows. Safe to run repeatedly on MySQL
-- 8.0, which does not support ADD COLUMN IF NOT EXISTS.

SET @aliyun_bill_date_schema = DATABASE();

SET @aliyun_bill_date_ddl = (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `billing_date_end` char(10) DEFAULT NULL COMMENT ''阿里云按日账单结束日期'' AFTER `billing_date`',
    'SELECT 1'
  )
  FROM information_schema.columns
  WHERE table_schema = @aliyun_bill_date_schema
    AND table_name = 'cloud_bill_records'
    AND column_name = 'billing_date_end'
);
PREPARE aliyun_bill_date_statement FROM @aliyun_bill_date_ddl;
EXECUTE aliyun_bill_date_statement;
DEALLOCATE PREPARE aliyun_bill_date_statement;

SET @aliyun_bill_date_ddl = (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `billing_date_count` int NOT NULL DEFAULT 0 COMMENT ''阿里云按日账单覆盖天数'' AFTER `billing_date_end`',
    'SELECT 1'
  )
  FROM information_schema.columns
  WHERE table_schema = @aliyun_bill_date_schema
    AND table_name = 'cloud_bill_records'
    AND column_name = 'billing_date_count'
);
PREPARE aliyun_bill_date_statement FROM @aliyun_bill_date_ddl;
EXECUTE aliyun_bill_date_statement;
DEALLOCATE PREPARE aliyun_bill_date_statement;
