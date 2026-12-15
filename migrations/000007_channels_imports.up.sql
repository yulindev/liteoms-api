-- 000007_channels_imports up：按依赖顺序建立本模块结构。

-- 渠道店铺及履约仓库。
CREATE TABLE channel_stores (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 code VARCHAR(64) NOT NULL UNIQUE, name VARCHAR(200) NOT NULL,
 channel_type VARCHAR(20) NOT NULL DEFAULT 'mock', status VARCHAR(10) NOT NULL DEFAULT 'active',
 warehouse_id BIGINT UNSIGNED NOT NULL, version BIGINT UNSIGNED NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 FOREIGN KEY(warehouse_id) REFERENCES warehouses(id), CHECK(channel_type='mock'), CHECK(status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 渠道 SKU 到全局 SKU 的映射。
CREATE TABLE channel_sku_mappings (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 store_id BIGINT UNSIGNED NOT NULL, external_sku_code VARCHAR(128) COLLATE utf8mb4_bin NOT NULL,
 sku_id BIGINT UNSIGNED NOT NULL, version BIGINT UNSIGNED NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 UNIQUE(store_id,external_sku_code), FOREIGN KEY(store_id) REFERENCES channel_stores(id), FOREIGN KEY(sku_id) REFERENCES product_skus(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 外部订单身份与当前解析指针。
CREATE TABLE external_orders (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 store_id BIGINT UNSIGNED NOT NULL, external_order_no VARCHAR(128) COLLATE utf8mb4_bin NOT NULL,
 raw_payload JSON NOT NULL, normalized_payload JSON NOT NULL, payload_hash BINARY(32) NOT NULL,
 current_resolution_id BIGINT UNSIGNED NULL, order_id BIGINT UNSIGNED NULL UNIQUE,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 UNIQUE(store_id,external_order_no), FOREIGN KEY(store_id) REFERENCES channel_stores(id), FOREIGN KEY(order_id) REFERENCES orders(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 不可变解析版本。
CREATE TABLE external_order_resolutions (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 external_order_id BIGINT UNSIGNED NOT NULL, version INT UNSIGNED NOT NULL,
 warehouse_id BIGINT UNSIGNED NOT NULL, store_version BIGINT UNSIGNED NOT NULL,
 snapshot JSON NOT NULL, actor_key VARCHAR(64) NOT NULL, reason VARCHAR(1000) NOT NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 UNIQUE(external_order_id,version), FOREIGN KEY(external_order_id) REFERENCES external_orders(id), FOREIGN KEY(warehouse_id) REFERENCES warehouses(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 解析表建立后关联当前解析指针。
ALTER TABLE external_orders ADD CONSTRAINT external_resolution_fk FOREIGN KEY(current_resolution_id) REFERENCES external_order_resolutions(id);
-- 导入任务。
CREATE TABLE import_jobs (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 store_id BIGINT UNSIGNED NOT NULL, submitted_by BIGINT UNSIGNED NOT NULL, filename VARCHAR(200) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(store_id) REFERENCES channel_stores(id), FOREIGN KEY(submitted_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 任务明细、租约与处理状态。
CREATE TABLE import_job_items (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 job_id BIGINT UNSIGNED NOT NULL, external_order_id BIGINT UNSIGNED NULL,
 external_order_no VARCHAR(128) COLLATE utf8mb4_bin NOT NULL, observed_payload JSON NOT NULL,
 resolution_id BIGINT UNSIGNED NULL,
 status VARCHAR(20) NOT NULL DEFAULT 'pending',
 error_code VARCHAR(64) NOT NULL DEFAULT '', error_category VARCHAR(20) NOT NULL DEFAULT '',
 error_message VARCHAR(500) NOT NULL DEFAULT '', error_stage VARCHAR(40) NOT NULL DEFAULT '',
 retryable BOOLEAN NOT NULL DEFAULT FALSE, needs_resolution BOOLEAN NOT NULL DEFAULT FALSE,
 round_number INT UNSIGNED NOT NULL DEFAULT 1, attempt_count INT UNSIGNED NOT NULL DEFAULT 0,
 next_run_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 claim_owner VARCHAR(128) NULL, claim_token VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL,
 lease_expires_at DATETIME(6) NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 FOREIGN KEY(job_id) REFERENCES import_jobs(id), FOREIGN KEY(external_order_id) REFERENCES external_orders(id), FOREIGN KEY(resolution_id) REFERENCES external_order_resolutions(id),
 CHECK(status IN ('pending','processing','retry_wait','blocked','failed','succeeded')),
 CHECK((status='processing' AND claim_owner IS NOT NULL AND claim_token IS NOT NULL AND lease_expires_at IS NOT NULL) OR
 (status<>'processing' AND claim_owner IS NULL AND claim_token IS NULL AND lease_expires_at IS NULL)),
 KEY items_due(status,next_run_at,id), KEY items_expired(status,lease_expires_at,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 执行尝试记录。
CREATE TABLE import_attempts (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 item_id BIGINT UNSIGNED NOT NULL, round_number INT UNSIGNED NOT NULL,
 claim_token VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
 resolution_id BIGINT UNSIGNED NULL, status VARCHAR(20) NOT NULL,
 error_code VARCHAR(64) NOT NULL DEFAULT '', error_category VARCHAR(20) NOT NULL DEFAULT '',
 error_message VARCHAR(500) NOT NULL DEFAULT '', error_stage VARCHAR(40) NOT NULL DEFAULT '',
 started_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), finished_at DATETIME(6) NULL,
 FOREIGN KEY(item_id) REFERENCES import_job_items(id), FOREIGN KEY(resolution_id) REFERENCES external_order_resolutions(id),
 CHECK(status IN ('processing','succeeded','blocked','failed','abandoned'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 导入请求幂等记录。
CREATE TABLE import_requests (
 request_id VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
 request_hash BINARY(32) NOT NULL, actor_key VARCHAR(64) NOT NULL, operation VARCHAR(30) NOT NULL,
 response_body JSON NULL, created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 人工恢复与解析版本关联。
CREATE TABLE import_actions (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 item_id BIGINT UNSIGNED NOT NULL, type VARCHAR(20) NOT NULL, actor_key VARCHAR(64) NOT NULL,
 request_id VARCHAR(128) NOT NULL, reason VARCHAR(1000) NOT NULL,
 old_resolution_id BIGINT UNSIGNED NULL, new_resolution_id BIGINT UNSIGNED NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(item_id) REFERENCES import_job_items(id), FOREIGN KEY(old_resolution_id) REFERENCES external_order_resolutions(id), FOREIGN KEY(new_resolution_id) REFERENCES external_order_resolutions(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
