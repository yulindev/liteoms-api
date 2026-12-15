-- 000006_orders up：按依赖顺序建立本模块结构。

-- 订单主记录与生命周期。
CREATE TABLE orders (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_no VARCHAR(64) NOT NULL UNIQUE,
 source_type VARCHAR(20) NOT NULL,
 warehouse_id BIGINT UNSIGNED NOT NULL,
 created_by BIGINT UNSIGNED NULL,
 customer_reference VARCHAR(200) NOT NULL DEFAULT '',
 remark VARCHAR(1000) NOT NULL DEFAULT '',
 currency CHAR(3) NOT NULL DEFAULT 'CNY',
 total_amount BIGINT NOT NULL,
 lifecycle VARCHAR(10) NOT NULL DEFAULT 'open',
 version BIGINT UNSIGNED NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 closed_at DATETIME(6) NULL,
 FOREIGN KEY(warehouse_id) REFERENCES warehouses(id), FOREIGN KEY(created_by) REFERENCES users(id),
 CHECK(total_amount>=0 AND total_amount<=9007199254740991),
 CHECK(lifecycle IN ('open','closed')), CHECK(version<=9007199254740991),
 CHECK((source_type='manual' AND created_by IS NOT NULL) OR (source_type='channel' AND created_by IS NULL)),
 CHECK((lifecycle='open' AND closed_at IS NULL) OR (lifecycle='closed' AND closed_at IS NOT NULL)),
 KEY orders_owner(created_by,id), KEY orders_warehouse(warehouse_id,id),
 KEY orders_created(created_at,id), KEY orders_lifecycle(lifecycle,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 收件信息快照。
CREATE TABLE order_recipients (
 order_id BIGINT UNSIGNED PRIMARY KEY,
 name VARCHAR(100) NOT NULL, phone VARCHAR(40) NOT NULL,
 province VARCHAR(100) NOT NULL DEFAULT '', city VARCHAR(100) NOT NULL DEFAULT '', district VARCHAR(100) NOT NULL DEFAULT '',
 address_line VARCHAR(500) NOT NULL, postal_code VARCHAR(20) NOT NULL DEFAULT '',
 FOREIGN KEY(order_id) REFERENCES orders(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 订单 SKU 及数量事实。
CREATE TABLE order_items (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_id BIGINT UNSIGNED NOT NULL, sku_id BIGINT UNSIGNED NOT NULL,
 product_name VARCHAR(200) NOT NULL, sku_name VARCHAR(200) NOT NULL, sku_code VARCHAR(64) NOT NULL,
 price BIGINT NOT NULL, quantity BIGINT NOT NULL,
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(sku_id) REFERENCES product_skus(id),
 UNIQUE(order_id,sku_id), CHECK(price>=0 AND price<=100000000000), CHECK(quantity>0 AND quantity<=100000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 订单明细对应的预留，归属履约流程。
CREATE TABLE inventory_reservations (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_item_id BIGINT UNSIGNED NOT NULL, inventory_id BIGINT UNSIGNED NOT NULL,
 quantity BIGINT NOT NULL, released_quantity BIGINT NOT NULL DEFAULT 0, consumed_quantity BIGINT NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 UNIQUE(order_item_id,inventory_id), KEY reservations_inventory(inventory_id,id),
 FOREIGN KEY(order_item_id) REFERENCES order_items(id), FOREIGN KEY(inventory_id) REFERENCES inventory(id),
 CHECK(quantity>0 AND released_quantity>=0 AND consumed_quantity>=0 AND released_quantity+consumed_quantity<=quantity)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 取消单及原因快照。
CREATE TABLE order_cancellations (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 cancellation_no VARCHAR(64) NOT NULL UNIQUE, order_id BIGINT UNSIGNED NOT NULL,
 operator_id BIGINT UNSIGNED NOT NULL, reason VARCHAR(1000) NOT NULL,
 reason_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
 reason_label_snapshot VARCHAR(100) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(operator_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 按预留明细记录取消数量。
CREATE TABLE order_cancellation_items (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 cancellation_id BIGINT UNSIGNED NOT NULL, order_item_id BIGINT UNSIGNED NOT NULL, reservation_id BIGINT UNSIGNED NOT NULL,
 quantity BIGINT NOT NULL,
 FOREIGN KEY(cancellation_id) REFERENCES order_cancellations(id), FOREIGN KEY(order_item_id) REFERENCES order_items(id),
 FOREIGN KEY(reservation_id) REFERENCES inventory_reservations(id), UNIQUE(cancellation_id,reservation_id), CHECK(quantity>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 发货单及物流信息。
CREATE TABLE shipments (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 shipment_no VARCHAR(64) NOT NULL UNIQUE, order_id BIGINT UNSIGNED NOT NULL, operator_id BIGINT UNSIGNED NOT NULL,
 carrier_name VARCHAR(100) NOT NULL DEFAULT '', tracking_no VARCHAR(100) NOT NULL DEFAULT '', remark VARCHAR(1000) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(operator_id) REFERENCES users(id), KEY shipments_tracking(tracking_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 发货预留明细及数量。
CREATE TABLE shipment_items (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 shipment_id BIGINT UNSIGNED NOT NULL, order_item_id BIGINT UNSIGNED NOT NULL, reservation_id BIGINT UNSIGNED NOT NULL, quantity BIGINT NOT NULL,
 FOREIGN KEY(shipment_id) REFERENCES shipments(id), FOREIGN KEY(order_item_id) REFERENCES order_items(id),
 FOREIGN KEY(reservation_id) REFERENCES inventory_reservations(id), UNIQUE(shipment_id,reservation_id), CHECK(quantity>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 发货表建立后再补充流水外键，避免建表顺序上的循环依赖。
ALTER TABLE inventory_movements ADD CONSTRAINT movements_shipment_fk FOREIGN KEY(shipment_id) REFERENCES shipments(id);
-- 预留、释放与出库事件。
CREATE TABLE reservation_events (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 reservation_id BIGINT UNSIGNED NOT NULL, type VARCHAR(20) NOT NULL, quantity_change BIGINT NOT NULL,
 actor_type VARCHAR(10) NOT NULL, actor_key VARCHAR(64) NOT NULL, operator_id BIGINT UNSIGNED NULL,
 shipment_id BIGINT UNSIGNED NULL, cancellation_id BIGINT UNSIGNED NULL, request_id VARCHAR(128) NOT NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(reservation_id) REFERENCES inventory_reservations(id), FOREIGN KEY(operator_id) REFERENCES users(id),
 FOREIGN KEY(shipment_id) REFERENCES shipments(id), FOREIGN KEY(cancellation_id) REFERENCES order_cancellations(id),
 CHECK((actor_type='user' AND operator_id IS NOT NULL) OR (actor_type='system' AND operator_id IS NULL)),
 CHECK((type='reserve' AND quantity_change>0 AND shipment_id IS NULL AND cancellation_id IS NULL) OR
 (type='release' AND quantity_change<0 AND cancellation_id IS NOT NULL AND shipment_id IS NULL) OR
 (type='consume' AND quantity_change<0 AND shipment_id IS NOT NULL AND cancellation_id IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 订单业务事件及原因快照。
CREATE TABLE order_events (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_id BIGINT UNSIGNED NOT NULL, type VARCHAR(20) NOT NULL,
 actor_type VARCHAR(10) NOT NULL, actor_key VARCHAR(64) NOT NULL, operator_id BIGINT UNSIGNED NULL,
 reason VARCHAR(1000) NOT NULL DEFAULT '', request_id VARCHAR(128) NOT NULL,
 shipment_id BIGINT UNSIGNED NULL, cancellation_id BIGINT UNSIGNED NULL,
 reason_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '',
 reason_label_snapshot VARCHAR(100) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(operator_id) REFERENCES users(id),
 FOREIGN KEY(shipment_id) REFERENCES shipments(id), FOREIGN KEY(cancellation_id) REFERENCES order_cancellations(id),
 CHECK((actor_type='user' AND operator_id IS NOT NULL) OR (actor_type='system' AND operator_id IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 订单写入幂等结果。
CREATE TABLE order_requests (
 request_id VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
 request_hash BINARY(32) NOT NULL, actor_key VARCHAR(64) NOT NULL, operation VARCHAR(20) NOT NULL,
 order_id BIGINT UNSIGNED NULL, response_body JSON NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), FOREIGN KEY(order_id) REFERENCES orders(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
