-- 000004_warehouses up：按依赖顺序建立本模块结构。

-- 仓库基础资料，不保存库存数量。
CREATE TABLE warehouses (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
 code VARCHAR(64) NOT NULL UNIQUE, name VARCHAR(200) NOT NULL,
 status VARCHAR(20) NOT NULL DEFAULT 'active',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 CHECK(status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 默认仓库配置。
CREATE TABLE warehouse_settings (
 id TINYINT NOT NULL PRIMARY KEY, default_warehouse_id BIGINT UNSIGNED NULL,
 FOREIGN KEY(default_warehouse_id) REFERENCES warehouses(id), CHECK(id=1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
INSERT INTO warehouse_settings(id) VALUES(1);
