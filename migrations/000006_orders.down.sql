-- 000006_orders down：逆依赖顺序回滚本模块，同时删除对应数据。

DROP TABLE order_requests;
DROP TABLE order_events;
DROP TABLE reservation_events;
DROP TABLE shipment_items;
DROP TABLE order_cancellation_items;
ALTER TABLE inventory_movements DROP FOREIGN KEY movements_shipment_fk;
DROP TABLE shipments;
DROP TABLE order_cancellations;
DROP TABLE inventory_reservations;
DROP TABLE order_items;
DROP TABLE order_recipients;
DROP TABLE orders;
