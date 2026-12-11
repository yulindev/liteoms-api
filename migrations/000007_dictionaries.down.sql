ALTER TABLE order_events DROP COLUMN reason_code, DROP COLUMN reason_label_snapshot;
ALTER TABLE order_cancellations DROP COLUMN reason_code, DROP COLUMN reason_label_snapshot;
ALTER TABLE inventory_movements DROP COLUMN reason_code, DROP COLUMN reason_label_snapshot;
DROP TABLE dictionary_audit_logs;
DROP TABLE dictionary_requests;
DROP TABLE dictionary_items;
DROP TABLE dictionary_types;
DROP TABLE dictionary_state;
