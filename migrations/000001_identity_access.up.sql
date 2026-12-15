-- 000001_identity_access up：按依赖顺序建立本模块结构。

-- 身份与权限初始基线：用户、会话、角色、能力、菜单、幂等和审计。
-- 空库初始化账号结构和能力目录，管理员凭据由独立初始化命令提供。
-- 账号身份与安全状态。
CREATE TABLE users (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    username VARCHAR(64) NOT NULL,
    display_name VARCHAR(100) NOT NULL DEFAULT '',
    password_hash VARCHAR(255) NOT NULL,
    status VARCHAR(20) NOT NULL,
    is_super_admin BOOLEAN NOT NULL DEFAULT FALSE,
    version BIGINT UNSIGNED NOT NULL DEFAULT 1,
    super_admin_slot TINYINT GENERATED ALWAYS AS (CASE WHEN is_super_admin THEN 1 ELSE NULL END) STORED,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    UNIQUE KEY users_username_unique (username),
    UNIQUE KEY users_super_admin_slot_unique (super_admin_slot)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 服务端会话及账号撤销关联。
CREATE TABLE sessions (
    token_hash BINARY(32) NOT NULL PRIMARY KEY,
    user_id BIGINT UNSIGNED NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    KEY sessions_user_id (user_id),
    CONSTRAINT sessions_user_fk FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 授权关系、菜单及管理操作记录。
-- 授权与导航修订号。
CREATE TABLE access_state (
    id TINYINT NOT NULL PRIMARY KEY,
    authorization_revision BIGINT UNSIGNED NOT NULL DEFAULT 1,
    navigation_revision BIGINT UNSIGNED NOT NULL DEFAULT 1
) ENGINE=InnoDB;
INSERT INTO access_state(id) VALUES(1);
-- 角色资料。
CREATE TABLE roles (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
    name VARCHAR(100) NOT NULL,
    description VARCHAR(1000) NOT NULL DEFAULT '',
    status VARCHAR(20) NOT NULL DEFAULT 'active',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    CONSTRAINT roles_status CHECK(status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 代码能力目录。
CREATE TABLE permissions (
    code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL PRIMARY KEY,
    name VARCHAR(100) NOT NULL,
    route_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    scoped BOOLEAN NOT NULL DEFAULT FALSE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 角色能力及逐能力数据范围。
CREATE TABLE role_permissions (
    role_id BIGINT UNSIGNED NOT NULL,
    permission_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    data_scope VARCHAR(10) NOT NULL DEFAULT '',
    PRIMARY KEY(role_id,permission_code),
    FOREIGN KEY(role_id) REFERENCES roles(id),
    FOREIGN KEY(permission_code) REFERENCES permissions(code),
    CONSTRAINT role_permissions_scope CHECK(data_scope IN ('','own','all'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 用户多角色分配。
CREATE TABLE user_roles (
    user_id BIGINT UNSIGNED NOT NULL,
    role_id BIGINT UNSIGNED NOT NULL,
    PRIMARY KEY(user_id,role_id),
    KEY user_roles_role(role_id,user_id),
    FOREIGN KEY(user_id) REFERENCES users(id),
    FOREIGN KEY(role_id) REFERENCES roles(id)
) ENGINE=InnoDB;
-- 导航树与稳定 route_id。
CREATE TABLE menus (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    parent_id BIGINT UNSIGNED NULL,
    code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL UNIQUE,
    type VARCHAR(20) NOT NULL,
    name_zh VARCHAR(100) NOT NULL,
    name_en VARCHAR(100) NOT NULL,
    icon_key VARCHAR(32) NOT NULL DEFAULT '',
    route_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL UNIQUE,
    sort INT NOT NULL DEFAULT 0,
    status VARCHAR(20) NOT NULL DEFAULT 'active',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1,
    is_protected BOOLEAN NOT NULL DEFAULT FALSE,
    FOREIGN KEY(parent_id) REFERENCES menus(id),
    CONSTRAINT menus_type CHECK(type IN ('module','directory','page')),
    CONSTRAINT menus_status CHECK(status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 管理写幂等结果及摘要。
CREATE TABLE access_requests (
    user_id BIGINT UNSIGNED NOT NULL,
    request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    request_hash BINARY(32) NOT NULL,
    response_body JSON NOT NULL,
    secret_hash VARCHAR(255) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY(user_id,request_id),
    FOREIGN KEY(user_id) REFERENCES users(id)
) ENGINE=InnoDB;
-- 管理变更前后审计。
CREATE TABLE access_audit_logs (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    operator_id BIGINT UNSIGNED NOT NULL,
    action VARCHAR(100) NOT NULL,
    resource_id BIGINT UNSIGNED NOT NULL,
    request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    before_body JSON NOT NULL,
    after_body JSON NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    FOREIGN KEY(operator_id) REFERENCES users(id)
) ENGINE=InnoDB;

-- 内置角色仅是初始化数据，业务授权不依据角色代码分支。
INSERT INTO roles(id,code,name,description) VALUES(1,'business-staff','业务员','本人手工订单查询、创建和取消'),(2,'warehouse-operator','仓库作业员','库存作业、订单查询和出库');

INSERT INTO permissions(code,name,route_id,scoped) VALUES
('product:read','查询商品','products',false),
('product:create','创建商品','products',false),
('product:update','编辑商品','products',false),
('product:status','商品状态','products',false),
('sku:read','查询规格','products',false),
('sku:write','维护规格','products',false),
('warehouse:read','查询仓库','warehouses',false),
('warehouse:write','维护仓库','warehouses',false),
('warehouse:status','仓库状态','warehouses',false),
('warehouse:default','设置默认仓库','warehouses',false),
('inventory:read','查询库存','inventory',false),
('inventory:admit','商品入仓','inventory',false),
('inventory:receipt','补货','inventory',false),
('inventory:adjust','盘点调整','inventory',false),
('order:read','查询订单','orders',true),
('order:create','创建订单','orders',false),
('order:cancel','取消订单','orders',true),
('order:ship','出库发货','orders',false),
('channel:read','查询渠道','channels',false),
('channel:store-write','维护店铺','channels',false),
('channel:mapping-write','维护映射','channels',false),
('import:read','查询导入任务','imports',false),
('import:submit','提交导入','imports',false),
('import:retry','重试导入','imports',false),
('import:reparse','重新解析','imports',false),
('dictionary:read','查询字典管理','dictionaries',false),
('dictionary:write','维护字典','dictionaries',false),
('dictionary:status','字典状态','dictionaries',false),
('user:read','查询用户','users',false),
('user:create','创建用户','users',false),
('user:update','编辑用户','users',false),
('user:status','用户状态','users',false),
('user:delete','删除用户','users',false),
('user:reset-password','重置密码','users',false),
('role:read','查询角色','roles',false),
('role:write','维护角色','roles',false),
('role:status','角色状态','roles',false),
('menu:read','查询菜单','menus',false),
('menu:write','维护菜单','menus',false),
('menu:status','菜单状态','menus',false);
INSERT INTO role_permissions(role_id,permission_code,data_scope) SELECT 1,code,IF(scoped,'own','') FROM permissions WHERE code IN ('order:read','order:create','order:cancel');
INSERT INTO role_permissions(role_id,permission_code,data_scope) SELECT 2,code,IF(scoped,'all','') FROM permissions WHERE code IN ('inventory:read','inventory:admit','inventory:receipt','inventory:adjust','order:read','order:ship');
INSERT INTO menus(id,code,type,name_zh,name_en,sort,is_protected) VALUES(1,'module-home','module','工作台','Workspace',1,true);
INSERT INTO menus(id,code,type,name_zh,name_en,sort,is_protected) VALUES(2,'module-orders','module','订单履约','Orders',2,false);
INSERT INTO menus(id,code,type,name_zh,name_en,sort,is_protected) VALUES(3,'module-inventory','module','库存管理','Inventory',3,false);
INSERT INTO menus(id,code,type,name_zh,name_en,sort,is_protected) VALUES(4,'module-catalog','module','商品渠道','Catalog',4,false);
INSERT INTO menus(id,code,type,name_zh,name_en,sort,is_protected) VALUES(5,'module-system','module','系统管理','System',5,true);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(6,1,'page-home','page','首页','Home','home','home',6,true);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(7,4,'page-products','page','商品管理','Products','product','products',7,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(8,3,'page-inventory','page','库存管理','Inventory','stock','inventory',8,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(9,3,'page-warehouses','page','仓库管理','Warehouses','warehouse','warehouses',9,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(10,2,'page-orders','page','订单管理','Orders','order','orders',10,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(11,4,'page-channels','page','渠道管理','Channels','channel','channels',11,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(12,2,'page-imports','page','导入与异常','Imports','import','imports',12,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(13,5,'page-dictionaries','page','字典管理','Dictionaries','dictionary','dictionaries',13,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(14,5,'page-users','page','用户管理','Users','user','users',14,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(15,5,'page-roles','page','角色管理','Roles','role','roles',15,false);
INSERT INTO menus(id,parent_id,code,type,name_zh,name_en,icon_key,route_id,sort,is_protected) VALUES(16,5,'page-menus','page','菜单管理','Menus','menu','menus',16,true);
