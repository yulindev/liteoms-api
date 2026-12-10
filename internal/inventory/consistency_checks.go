package inventory

// relationChecks 保留原有业务关联核对，每项返回异常资源标识。
var relationChecks = []struct{ code, name, query string }{
	{"reserved_balance", "库存预留不一致", "SELECT i.id FROM inventory i WHERE i.reserved<>(SELECT COALESCE(SUM(r.quantity-r.released_quantity-r.consumed_quantity),0) FROM inventory_reservations r WHERE r.inventory_id=i.id)"},
	{"reservation_consumed", "预留消耗不一致", "SELECT r.id FROM inventory_reservations r WHERE r.consumed_quantity<>(SELECT COALESCE(SUM(s.quantity),0) FROM shipment_items s WHERE s.reservation_id=r.id)"},
	{"closed_remaining", "终态存在剩余预留", "SELECT DISTINCT o.id FROM orders o JOIN order_items i ON i.order_id=o.id JOIN inventory_reservations r ON r.order_item_id=i.id WHERE o.lifecycle='closed' AND r.quantity-r.released_quantity-r.consumed_quantity<>0"},
	{"order_amount", "订单金额不一致", "SELECT o.id FROM orders o WHERE o.total_amount<>(SELECT COALESCE(SUM(i.price*i.quantity),0) FROM order_items i WHERE i.order_id=o.id)"},
	{"reservation_original", "明细预留原数量不一致", "SELECT i.id FROM order_items i WHERE i.quantity<>(SELECT COALESCE(SUM(r.quantity),0) FROM inventory_reservations r WHERE r.order_item_id=i.id)"},
	{"reservation_released", "取消释放不一致", "SELECT r.id FROM inventory_reservations r WHERE r.released_quantity<>(SELECT COALESCE(SUM(c.quantity),0) FROM order_cancellation_items c WHERE c.reservation_id=r.id)"},
	{"reservation_ownership", "预留归属不一致", "SELECT r.id FROM inventory_reservations r JOIN order_items i ON i.id=r.order_item_id JOIN orders o ON o.id=i.order_id JOIN inventory s ON s.id=r.inventory_id WHERE s.sku_id<>i.sku_id OR s.warehouse_id<>o.warehouse_id"},
	{"cancellation_ownership", "取消明细归属不一致", "SELECT c.id FROM order_cancellation_items c JOIN order_cancellations d ON d.id=c.cancellation_id JOIN inventory_reservations r ON r.id=c.reservation_id JOIN order_items i ON i.id=c.order_item_id WHERE r.order_item_id<>i.id OR i.order_id<>d.order_id"},
	{"shipment_ownership", "发货明细归属不一致", "SELECT c.id FROM shipment_items c JOIN shipments d ON d.id=c.shipment_id JOIN inventory_reservations r ON r.id=c.reservation_id JOIN order_items i ON i.id=c.order_item_id WHERE r.order_item_id<>i.id OR i.order_id<>d.order_id"},
	{"order_empty", "空订单", "SELECT o.id FROM orders o WHERE NOT EXISTS(SELECT 1 FROM order_items i WHERE i.order_id=o.id) OR NOT EXISTS(SELECT 1 FROM order_recipients r WHERE r.order_id=o.id)"},
	{"open_without_remaining", "未结束订单没有剩余量", "SELECT o.id FROM orders o WHERE o.lifecycle='open' AND 0=(SELECT COALESCE(SUM(r.quantity-r.released_quantity-r.consumed_quantity),0) FROM inventory_reservations r JOIN order_items i ON i.id=r.order_item_id WHERE i.order_id=o.id)"},
	{"channel_source", "渠道订单来源缺失", "SELECT o.id FROM orders o WHERE o.source_type='channel' AND NOT EXISTS(SELECT 1 FROM external_orders e WHERE e.order_id=o.id)"},
	{"external_source", "外部关联非渠道订单", "SELECT e.id FROM external_orders e JOIN orders o ON o.id=e.order_id WHERE o.source_type<>'channel'"},
	{"resolution_ownership", "解析版本归属不一致", "SELECT e.id FROM external_orders e JOIN external_order_resolutions r ON r.id=e.current_resolution_id WHERE r.external_order_id<>e.id"},
	{"item_resolution_ownership", "任务解析归属不一致", "SELECT i.id FROM import_job_items i JOIN external_order_resolutions r ON r.id=i.resolution_id WHERE i.external_order_id IS NULL OR r.external_order_id<>i.external_order_id"},
	{"succeeded_without_order", "成功任务缺少订单关联", "SELECT i.id FROM import_job_items i LEFT JOIN external_orders e ON e.id=i.external_order_id WHERE i.status='succeeded' AND (e.id IS NULL OR e.order_id IS NULL)"},
	{"order_request_incomplete", "订单请求结果不完整", "SELECT request_id FROM order_requests WHERE order_id IS NULL OR response_body IS NULL OR JSON_TYPE(response_body)<>'OBJECT'"},
	{"import_request_incomplete", "导入请求结果不完整", "SELECT request_id FROM import_requests WHERE response_body IS NULL OR JSON_TYPE(response_body)<>'OBJECT'"},
	{"inventory_request_incomplete", "库存请求结果不完整", "SELECT request_id FROM inventory_requests WHERE inventory_id IS NULL OR response_status<>200 OR response_body IS NULL"},
	{"inventory_bounds", "库存数量非法", "SELECT id FROM inventory WHERE on_hand<0 OR on_hand>1000000 OR reserved<0 OR reserved>on_hand"},
	{"reservation_bounds", "预留数量非法", "SELECT id FROM inventory_reservations WHERE quantity<=0 OR released_quantity<0 OR consumed_quantity<0 OR released_quantity+consumed_quantity>quantity"},
}
