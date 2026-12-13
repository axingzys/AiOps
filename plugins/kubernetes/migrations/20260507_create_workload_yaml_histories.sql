-- Copyright (c) 2026 DYCloud J.
--
-- Permission is hereby granted, free of charge, to any person obtaining a copy of
-- this software and associated documentation files (the "Software"), to deal in
-- the Software without restriction, including without limitation the rights to
-- use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
-- the Software, and to permit persons to whom the Software is furnished to do so,
-- subject to the following conditions:
--
-- The above copyright notice and this permission notice shall be included in all
-- copies or substantial portions of the Software.
--
-- THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
-- IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
-- FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
-- AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
-- LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
-- OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
-- SOFTWARE.

CREATE TABLE IF NOT EXISTS `k8s_workload_yaml_histories` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `namespace` VARCHAR(255) NOT NULL,
  `resource_type` VARCHAR(64) NOT NULL,
  `resource_name` VARCHAR(255) NOT NULL,
  `operation` VARCHAR(32) NOT NULL,
  `operator_id` BIGINT UNSIGNED DEFAULT 0,
  `operator_name` VARCHAR(100) DEFAULT '',
  `before_yaml` LONGTEXT,
  `after_yaml` LONGTEXT,
  `diff_summary` TEXT,
  `resource_version_before` VARCHAR(100) DEFAULT '',
  `resource_version_after` VARCHAR(100) DEFAULT '',
  `success` TINYINT(1) NOT NULL DEFAULT 1,
  `error_message` TEXT,
  `client_ip` VARCHAR(64) DEFAULT '',
  `user_agent` VARCHAR(500) DEFAULT '',
  `created_at` DATETIME DEFAULT CURRENT_TIMESTAMP,
  `updated_at` DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_k8s_workload_yaml_resource` (`cluster_id`, `namespace`, `resource_type`, `resource_name`),
  KEY `idx_k8s_workload_yaml_histories_operation` (`operation`),
  KEY `idx_k8s_workload_yaml_histories_operator_id` (`operator_id`),
  KEY `idx_k8s_workload_yaml_histories_success` (`success`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='Kubernetes 工作负载 YAML 变更历史';

