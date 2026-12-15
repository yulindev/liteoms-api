-- 000005_inventory down：逆依赖顺序回滚本模块，同时删除对应数据。

DROP TABLE inventory_requests;
DROP TABLE inventory_movements;
DROP TABLE inventory;
