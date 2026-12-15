-- 000007_channels_imports down：逆依赖顺序回滚本模块，同时删除对应数据。

DROP TABLE import_actions;
DROP TABLE import_requests;
DROP TABLE import_attempts;
DROP TABLE import_job_items;
DROP TABLE import_jobs;
ALTER TABLE external_orders DROP FOREIGN KEY external_resolution_fk;
DROP TABLE external_order_resolutions;
DROP TABLE external_orders;
DROP TABLE channel_sku_mappings;
DROP TABLE channel_stores;
