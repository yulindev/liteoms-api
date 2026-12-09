CREATE TABLE warehouses (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 code VARCHAR(64) NOT NULL UNIQUE, name VARCHAR(200) NOT NULL,
 status VARCHAR(20) NOT NULL DEFAULT 'active',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 CHECK(status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE warehouse_settings (
 id TINYINT NOT NULL PRIMARY KEY, default_warehouse_id BIGINT UNSIGNED NULL,
 FOREIGN KEY(default_warehouse_id) REFERENCES warehouses(id), CHECK(id=1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
INSERT INTO warehouse_settings(id) VALUES(1);
CREATE TABLE inventory (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    warehouse_id BIGINT UNSIGNED NOT NULL,
    sku_id BIGINT UNSIGNED NOT NULL,
    UNIQUE(warehouse_id,sku_id),
    FOREIGN KEY(warehouse_id) REFERENCES warehouses(id),
    on_hand BIGINT NOT NULL DEFAULT 0,
    reserved BIGINT NOT NULL DEFAULT 0,
    version BIGINT UNSIGNED NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    CONSTRAINT inventory_sku_fk FOREIGN KEY (sku_id) REFERENCES product_skus(id),
    CONSTRAINT inventory_quantities_check CHECK (on_hand >= 0 AND on_hand <= 1000000 AND reserved >= 0 AND reserved <= on_hand)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE inventory_movements (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    inventory_id BIGINT UNSIGNED NOT NULL,
    type VARCHAR(20) NOT NULL,
    quantity_change BIGINT NOT NULL,
    before_on_hand BIGINT NOT NULL,
    after_on_hand BIGINT NOT NULL,
    operator_id BIGINT UNSIGNED NOT NULL,
    reason VARCHAR(1000) NOT NULL DEFAULT '',
    shipment_id BIGINT UNSIGNED NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    KEY inventory_movements_inventory_id_id (inventory_id, id),
    CONSTRAINT inventory_movements_sku_fk FOREIGN KEY (inventory_id) REFERENCES inventory(id),
    CONSTRAINT inventory_movements_operator_fk FOREIGN KEY (operator_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE inventory_requests (
    request_id VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL PRIMARY KEY,
    request_hash BINARY(32) NOT NULL,
    operator_id BIGINT UNSIGNED NOT NULL,
    operation_type VARCHAR(20) NOT NULL,
    inventory_id BIGINT UNSIGNED NULL,
    response_status SMALLINT UNSIGNED NULL,
    response_body JSON NULL,
    movement_id BIGINT UNSIGNED NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    CONSTRAINT inventory_requests_operator_fk FOREIGN KEY (operator_id) REFERENCES users(id),
    CONSTRAINT inventory_requests_sku_fk FOREIGN KEY (inventory_id) REFERENCES inventory(id),
    CONSTRAINT inventory_requests_movement_fk FOREIGN KEY (movement_id) REFERENCES inventory_movements(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
