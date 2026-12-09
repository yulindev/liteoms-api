CREATE TABLE orders (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_no VARCHAR(64) NOT NULL UNIQUE,
 source_type VARCHAR(20) NOT NULL DEFAULT 'manual',
 warehouse_id BIGINT UNSIGNED NOT NULL,
 created_by BIGINT UNSIGNED NOT NULL,
 customer_reference VARCHAR(200) NOT NULL DEFAULT '',
 remark VARCHAR(1000) NOT NULL DEFAULT '',
 currency CHAR(3) NOT NULL DEFAULT 'CNY',
 total_amount BIGINT NOT NULL,
 status VARCHAR(20) NOT NULL DEFAULT 'pending',
 version BIGINT UNSIGNED NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 cancelled_at DATETIME(6) NULL, shipped_at DATETIME(6) NULL,
 FOREIGN KEY (warehouse_id) REFERENCES warehouses(id), FOREIGN KEY (created_by) REFERENCES users(id),
 CHECK (total_amount >= 0 AND total_amount <= 9007199254740991),
 CHECK (status IN ('pending','cancelled','shipped')),
 KEY orders_owner_id(created_by,id), KEY orders_warehouse_id(warehouse_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE order_items (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_id BIGINT UNSIGNED NOT NULL, sku_id BIGINT UNSIGNED NOT NULL,
 product_name VARCHAR(200) NOT NULL, sku_name VARCHAR(200) NOT NULL, sku_code VARCHAR(64) NOT NULL,
 price BIGINT NOT NULL, quantity BIGINT NOT NULL,
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(sku_id) REFERENCES product_skus(id),
 UNIQUE(order_id,sku_id), CHECK(price >= 0 AND price <= 100000000000), CHECK(quantity > 0 AND quantity <= 100000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE inventory_reservations (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_item_id BIGINT UNSIGNED NOT NULL, inventory_id BIGINT UNSIGNED NOT NULL,
 quantity BIGINT NOT NULL, released_quantity BIGINT NOT NULL DEFAULT 0, consumed_quantity BIGINT NOT NULL DEFAULT 0,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 UNIQUE(order_item_id,inventory_id), KEY reservations_inventory(inventory_id),
 FOREIGN KEY(order_item_id) REFERENCES order_items(id), FOREIGN KEY(inventory_id) REFERENCES inventory(id),
 CHECK(quantity > 0 AND released_quantity >= 0 AND consumed_quantity >= 0 AND released_quantity+consumed_quantity <= quantity)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE shipments (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_id BIGINT UNSIGNED NOT NULL, operator_id BIGINT UNSIGNED NOT NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(operator_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE shipment_items (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 shipment_id BIGINT UNSIGNED NOT NULL, order_item_id BIGINT UNSIGNED NOT NULL, reservation_id BIGINT UNSIGNED NOT NULL,
 quantity BIGINT NOT NULL,
 FOREIGN KEY(shipment_id) REFERENCES shipments(id), FOREIGN KEY(order_item_id) REFERENCES order_items(id),
 FOREIGN KEY(reservation_id) REFERENCES inventory_reservations(id), CHECK(quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
ALTER TABLE inventory_movements ADD CONSTRAINT movements_shipment_fk FOREIGN KEY(shipment_id) REFERENCES shipments(id);
CREATE TABLE reservation_events (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 reservation_id BIGINT UNSIGNED NOT NULL, type VARCHAR(20) NOT NULL, quantity_change BIGINT NOT NULL,
 operator_id BIGINT UNSIGNED NOT NULL, shipment_id BIGINT UNSIGNED NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(reservation_id) REFERENCES inventory_reservations(id),
 FOREIGN KEY(operator_id) REFERENCES users(id), FOREIGN KEY(shipment_id) REFERENCES shipments(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE order_events (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 order_id BIGINT UNSIGNED NOT NULL, type VARCHAR(20) NOT NULL, operator_id BIGINT UNSIGNED NOT NULL,
 reason VARCHAR(1000) NOT NULL DEFAULT '', created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(order_id) REFERENCES orders(id), FOREIGN KEY(operator_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE order_requests (
 request_id VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
 request_hash BINARY(32) NOT NULL, operator_id BIGINT UNSIGNED NOT NULL,
 order_id BIGINT UNSIGNED NULL, response_body JSON NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 FOREIGN KEY(operator_id) REFERENCES users(id), FOREIGN KEY(order_id) REFERENCES orders(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
