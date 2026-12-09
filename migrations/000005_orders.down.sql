DROP TABLE order_requests;
DROP TABLE order_events;
DROP TABLE reservation_events;
DROP TABLE shipment_items;
ALTER TABLE inventory_movements DROP FOREIGN KEY movements_shipment_fk;
DROP TABLE shipments;
DROP TABLE inventory_reservations;
DROP TABLE order_items;
DROP TABLE orders;
