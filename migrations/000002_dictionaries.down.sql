-- 000002_dictionaries down：逆依赖顺序回滚本模块，同时删除对应数据。

DROP TABLE dictionary_audit_logs;
DROP TABLE dictionary_requests;
DROP TABLE dictionary_items;
DROP TABLE dictionary_types;
DROP TABLE dictionary_state;
