CREATE TABLE dictionary_types (
 id BIGINT UNSIGNED PRIMARY KEY AUTO_INCREMENT,
 code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
 name VARCHAR(100) NOT NULL, description VARCHAR(1000) NOT NULL DEFAULT '',
 source VARCHAR(16) NOT NULL DEFAULT 'custom', status VARCHAR(16) NOT NULL DEFAULT 'active',
 sort_order INT NOT NULL DEFAULT 0, version BIGINT UNSIGNED NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 CONSTRAINT chk_dictionary_type CHECK(source IN ('builtin','custom') AND status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE dictionary_items (
 id BIGINT UNSIGNED PRIMARY KEY AUTO_INCREMENT, type_id BIGINT UNSIGNED NOT NULL,
 code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL, label VARCHAR(100) NOT NULL,
 description VARCHAR(1000) NOT NULL DEFAULT '', status VARCHAR(16) NOT NULL DEFAULT 'active',
 sort_order INT NOT NULL DEFAULT 0, version BIGINT UNSIGNED NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 UNIQUE KEY uq_dictionary_item(type_id,code), FOREIGN KEY(type_id) REFERENCES dictionary_types(id),
 CONSTRAINT chk_dictionary_item CHECK(status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE dictionary_state (
 id TINYINT PRIMARY KEY, dataset_id CHAR(36) CHARACTER SET ascii NOT NULL,
 revision BIGINT UNSIGNED NOT NULL DEFAULT 1,
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6), CHECK(id=1)
) ENGINE=InnoDB;
INSERT INTO dictionary_state(id,dataset_id) VALUES(1,UUID());
CREATE TABLE dictionary_requests (
 operator_id BIGINT UNSIGNED NOT NULL, request_id VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
 request_hash BINARY(32) NOT NULL, response_body JSON NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), PRIMARY KEY(operator_id,request_id),
 FOREIGN KEY(operator_id) REFERENCES users(id)
) ENGINE=InnoDB;
CREATE TABLE dictionary_audit_logs (
 id BIGINT UNSIGNED PRIMARY KEY AUTO_INCREMENT, operator_id BIGINT UNSIGNED NOT NULL,
 request_id VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
 action VARCHAR(32) NOT NULL, type_id BIGINT UNSIGNED NOT NULL, item_id BIGINT UNSIGNED NULL,
 before_body JSON NULL, after_body JSON NOT NULL, created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 UNIQUE KEY uq_dictionary_audit(operator_id,request_id), FOREIGN KEY(type_id) REFERENCES dictionary_types(id),
 FOREIGN KEY(operator_id) REFERENCES users(id)
) ENGINE=InnoDB;
INSERT INTO dictionary_types(code,name,description,source,sort_order) VALUES
 ('order_cancel_reason','订单取消原因','订单取消时选择原因分类','builtin',10),
 ('inventory_adjustment_reason','库存调整原因','盘点调整时选择原因分类','builtin',20);
INSERT INTO dictionary_items(type_id,code,label,sort_order) SELECT id,'customer_request','客户主动取消',10 FROM dictionary_types WHERE code='order_cancel_reason';
INSERT INTO dictionary_items(type_id,code,label,sort_order) SELECT id,'out_of_stock','库存不足',20 FROM dictionary_types WHERE code='order_cancel_reason';
INSERT INTO dictionary_items(type_id,code,label,sort_order) SELECT id,'stocktake_difference','盘点差异',10 FROM dictionary_types WHERE code='inventory_adjustment_reason';
INSERT INTO dictionary_items(type_id,code,label,sort_order) SELECT id,'entry_correction','录入纠错',20 FROM dictionary_types WHERE code='inventory_adjustment_reason';
INSERT INTO dictionary_items(type_id,code,label,sort_order) SELECT id,'other','其他原因',100 FROM dictionary_types;
ALTER TABLE inventory_movements ADD reason_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '', ADD reason_label_snapshot VARCHAR(100) NOT NULL DEFAULT '';
ALTER TABLE order_cancellations ADD reason_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '', ADD reason_label_snapshot VARCHAR(100) NOT NULL DEFAULT '';
ALTER TABLE order_events ADD reason_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '', ADD reason_label_snapshot VARCHAR(100) NOT NULL DEFAULT '';
