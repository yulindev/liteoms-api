-- 000001_identity_access down：逆依赖顺序回滚本模块，同时删除对应数据。

-- 先回滚 3～7 号业务迁移，再按外键依赖顺序删除身份与权限表。
DROP TABLE access_audit_logs;
DROP TABLE access_requests;
DROP TABLE menus;
DROP TABLE user_roles;
DROP TABLE role_permissions;
DROP TABLE permissions;
DROP TABLE roles;
DROP TABLE access_state;
DROP TABLE sessions;
DROP TABLE users;
