-- 000004_warehouses down：逆依赖顺序回滚本模块，同时删除对应数据。

DROP TABLE warehouse_settings;
DROP TABLE warehouses;
