package database

import (
	"context"
	"database/sql"
	"fmt"
)

// ExpectedSchemaVersion 是当前程序理解的唯一结构基线；新增迁移须同步调整并由测试核对。
const ExpectedSchemaVersion = 7

// requiredColumns 描述启动依赖的关键结构，不校验业务数据，不执行修复或迁移。
var requiredColumns = map[string][]string{
	"roles": {"id", "code", "version"}, "permissions": {"code"}, "role_permissions": {"role_id", "permission_code", "data_scope"}, "user_roles": {"user_id", "role_id"}, "menus": {"id", "parent_id", "route_id", "version"}, "access_state": {"authorization_revision", "navigation_revision"}, "access_requests": {"request_hash", "response_body", "secret_hash"}, "access_audit_logs": {"operator_id", "after_body"},
	"dictionary_types": {"id", "code", "version"}, "dictionary_items": {"id", "type_id", "version"}, "dictionary_state": {"dataset_id", "revision"}, "dictionary_requests": {"request_hash", "response_body"}, "dictionary_audit_logs": {"operator_id", "after_body"},
	"users":                      {"id", "display_name", "is_super_admin", "version", "status"},
	"sessions":                   {"token_hash"},
	"products":                   {"id"},
	"product_skus":               {"id"},
	"warehouses":                 {"id"},
	"warehouse_settings":         {"id"},
	"inventory":                  {"id", "on_hand", "reserved", "version"},
	"inventory_movements":        {"id", "shipment_id", "reason_code", "reason_label_snapshot"},
	"inventory_requests":         {"request_id"},
	"orders":                     {"id", "source_type", "lifecycle", "closed_at"},
	"order_recipients":           {"order_id"},
	"order_items":                {"id"},
	"inventory_reservations":     {"id"},
	"order_cancellations":        {"id", "reason_code", "reason_label_snapshot"},
	"order_cancellation_items":   {"id"},
	"shipments":                  {"id"},
	"shipment_items":             {"id"},
	"reservation_events":         {"id"},
	"order_events":               {"id", "reason_code", "reason_label_snapshot"},
	"order_requests":             {"request_id"},
	"channel_stores":             {"id"},
	"channel_sku_mappings":       {"id"},
	"external_orders":            {"id", "current_resolution_id"},
	"external_order_resolutions": {"id"},
	"import_jobs":                {"id"},
	"import_job_items":           {"id", "claim_token", "external_order_no"},
	"import_attempts":            {"id"},
	"import_actions":             {"id"},
	"import_requests":            {"request_id"},
}

// CheckSchema 通过实际查询同时验证连接、版本、dirty 和关键列，错误仅包含安全的结构提示。
func CheckSchema(ctx context.Context, db *sql.DB) error {
	var version uint64
	var dirty bool
	if err := db.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations").Scan(&version, &dirty); err != nil {
		return fmt.Errorf("无法读取迁移状态，请先执行数据库迁移")
	}
	if dirty {
		return fmt.Errorf("数据库迁移处于 dirty 状态，请完成迁移处理")
	}
	if version != ExpectedSchemaVersion {
		return fmt.Errorf("数据库版本为 %d，程序要求 %d，请核对迁移基线", version, ExpectedSchemaVersion)
	}
	rows, err := db.QueryContext(ctx, "SELECT TABLE_NAME,COLUMN_NAME,COLLATION_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE()")
	if err != nil {
		return fmt.Errorf("无法检查数据库结构")
	}
	defer rows.Close()
	found := map[string]map[string]bool{}
	collations := map[string]string{}
	for rows.Next() {
		var table, column string
		var collation sql.NullString
		if err = rows.Scan(&table, &column, &collation); err != nil {
			return fmt.Errorf("读取数据库结构失败")
		}
		if found[table] == nil {
			found[table] = map[string]bool{}
		}
		found[table][column] = true
		if column == "external_order_no" {
			collations[table] = collation.String
		}
	}
	if rows.Err() != nil {
		return fmt.Errorf("读取数据库结构失败")
	}
	for table, columns := range requiredColumns {
		for _, column := range columns {
			if !found[table][column] {
				return fmt.Errorf("数据库缺少必要结构 %s.%s，请核对迁移", table, column)
			}
		}
	}
	for _, table := range []string{"external_orders", "import_job_items"} {
		if collations[table] != "utf8mb4_bin" {
			return fmt.Errorf("数据库外部单号比较规则不符合当前基线，请核对迁移")
		}
	}
	return nil
}
