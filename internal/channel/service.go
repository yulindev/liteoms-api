package channel

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/warehouse"
	"time"
)

// Service 管理配置写事务；解析方法接收调用方事务，不独立提交。
type Service struct{ DB *sql.DB }

// SaveStore 固定编码并检查页面版本，停用配置允许关联已停用仓库，启用配置要求仓库有效。
func (s Service) SaveStore(ctx context.Context, id uint64, input StoreInput) (uint64, error) {
	if !apiutil.Code(input.Code, 64) || !apiutil.Text(input.Name, 200, true) || (input.Status != "active" && input.Status != "inactive") || input.WarehouseID == 0 || input.WarehouseID > 9007199254740991 {
		return 0, apiutil.Invalid
	}
	if (id == 0 && input.ExpectedVersion != nil) || (id != 0 && input.ExpectedVersion == nil) {
		return 0, apiutil.Invalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if id != 0 {
		var code string
		var version uint64
		if err = tx.QueryRowContext(ctx, "SELECT code,version FROM channel_stores WHERE id=? FOR UPDATE", id).Scan(&code, &version); err != nil {
			return 0, err
		}
		if code != input.Code {
			return 0, apiutil.Invalid
		}
		if version != *input.ExpectedVersion {
			return 0, apiutil.Conflict("configuration_version_conflict", "店铺配置已变化，请刷新")
		}
	}
	if input.Status == "active" {
		err = warehouse.LockActive(ctx, tx, input.WarehouseID)
	} else {
		var warehouseID uint64
		err = tx.QueryRowContext(ctx, "SELECT id FROM warehouses WHERE id=? FOR SHARE", input.WarehouseID).Scan(&warehouseID)
	}
	if err != nil {
		return 0, err
	}
	if id == 0 {
		entry, e := tx.ExecContext(ctx, "INSERT INTO channel_stores(code,name,status,warehouse_id) VALUES(?,?,?,?)", input.Code, input.Name, input.Status, input.WarehouseID)
		if e != nil {
			return 0, e
		}
		n, e := entry.LastInsertId()
		if e != nil {
			return 0, e
		}
		id = uint64(n)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE channel_stores SET name=?,status=?,warehouse_id=?,version=version+1 WHERE id=?", input.Name, input.Status, input.WarehouseID, id)
	}
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// SaveMapping 先锁店铺，再验证 SKU 和映射版本；映射变化也递增店铺配置版本。
func (s Service) SaveMapping(ctx context.Context, storeID, id uint64, input MappingInput) (uint64, error) {
	if !apiutil.Code(input.ExternalSKUCode, 128) || input.SKUID == 0 || input.SKUID > 9007199254740991 || (id == 0 && input.ExpectedVersion != nil) || (id != 0 && input.ExpectedVersion == nil) {
		return 0, apiutil.Invalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var locked uint64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM channel_stores WHERE id=? FOR UPDATE", storeID).Scan(&locked); err != nil {
		return 0, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT id FROM product_skus WHERE id=? FOR SHARE", input.SKUID).Scan(&locked); err != nil {
		return 0, err
	}
	if id == 0 {
		entry, e := tx.ExecContext(ctx, "INSERT INTO channel_sku_mappings(store_id,external_sku_code,sku_id) VALUES(?,?,?)", storeID, input.ExternalSKUCode, input.SKUID)
		if e != nil {
			return 0, e
		}
		n, e := entry.LastInsertId()
		if e != nil {
			return 0, e
		}
		id = uint64(n)
	} else {
		var code string
		var version uint64
		if err = tx.QueryRowContext(ctx, "SELECT external_sku_code,version FROM channel_sku_mappings WHERE id=? AND store_id=? FOR UPDATE", id, storeID).Scan(&code, &version); err != nil {
			return 0, err
		}
		if code != input.ExternalSKUCode {
			return 0, apiutil.Invalid
		}
		if version != *input.ExpectedVersion {
			return 0, apiutil.Conflict("configuration_version_conflict", "SKU 映射已变化，请刷新")
		}
		_, err = tx.ExecContext(ctx, "UPDATE channel_sku_mappings SET sku_id=?,version=version+1 WHERE id=?", input.SKUID, id)
	}
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE channel_stores SET version=version+1 WHERE id=?", storeID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ResolveInTx 调用方必须先锁外部订单；只有完整解析才保存新版本，已生成内部订单禁止替换。
func buildResolutionInTx(ctx context.Context, tx *sql.Tx, externalID uint64, actorKey, reason string) (Resolution, error) {
	var out Resolution
	var storeID uint64
	var body []byte
	var orderID sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT store_id,normalized_payload,order_id FROM external_orders WHERE id=?", externalID).Scan(&storeID, &body, &orderID); err != nil {
		return out, err
	}
	if orderID.Valid {
		return out, apiutil.Conflict("external_order_completed", "外部订单已生成内部订单，不能重新解析")
	}
	var payload Payload
	if err := json.Unmarshal(body, &payload); err != nil {
		return out, err
	}
	var state string
	if err := tx.QueryRowContext(ctx, "SELECT status,warehouse_id,version FROM channel_stores WHERE id=? FOR SHARE", storeID).Scan(&state, &out.WarehouseID, &out.StoreVersion); err != nil {
		return out, err
	}
	if state != "active" {
		return out, apiutil.Conflict("store_inactive", "店铺已停用")
	}
	out.ExternalOrderID = externalID
	out.ActorKey = actorKey
	out.Reason = reason
	out.Mappings = make([]ResolutionLine, 0, len(payload.Items))
	out.Plan = order.CreatePlan{Source: "channel", WarehouseID: out.WarehouseID, CustomerReference: payload.CustomerReference, Remark: payload.Remark, Recipient: payload.Recipient}
	seen := map[uint64]bool{}
	for _, line := range payload.Items {
		mapping := ResolutionLine{ExternalSKUCode: line.SKUCode}
		err := tx.QueryRowContext(ctx, "SELECT id,sku_id,version FROM channel_sku_mappings WHERE store_id=? AND external_sku_code=? FOR SHARE", storeID, line.SKUCode).Scan(&mapping.MappingID, &mapping.SKUID, &mapping.MappingVersion)
		if err == sql.ErrNoRows {
			return out, apiutil.Conflict("sku_mapping_missing", "外部 SKU 尚未配置映射")
		}
		if err != nil {
			return out, err
		}
		if seen[mapping.SKUID] {
			return out, apiutil.Conflict("mapping_collision", "多个外部 SKU 映射到同一内部 SKU，请修正映射")
		}
		seen[mapping.SKUID] = true
		out.Mappings = append(out.Mappings, mapping)
		out.Plan.Items = append(out.Plan.Items, order.PlanLine{SKUID: mapping.SKUID, Quantity: line.Quantity, Price: line.Price})
	}
	normalized, err := out.Plan.Normalize()
	if err != nil {
		return out, err
	}
	out.Plan = normalized
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(version),0)+1 FROM external_order_resolutions WHERE external_order_id=?", externalID).Scan(&out.Version); err != nil {
		return out, err
	}
	return out, nil
}

// ResolveInTx 用于首次自动解析，调用方已锁外部订单。
func ResolveInTx(ctx context.Context, tx *sql.Tx, externalID uint64, actorKey, reason string) (Resolution, error) {
	return ResolveCheckedInTx(ctx, tx, externalID, actorKey, reason, "")
}

// ResolveCheckedInTx 可验证管理员刚预览过的配置，防止确认期间配置变化。
func ResolveCheckedInTx(ctx context.Context, tx *sql.Tx, externalID uint64, actorKey, reason, expectedHash string) (Resolution, error) {
	out, err := buildResolutionInTx(ctx, tx, externalID, actorKey, reason)
	if err != nil {
		return out, err
	}
	if expectedHash != "" && ResolutionHash(out) != expectedHash {
		return out, apiutil.Conflict("resolution_preview_changed", "解析配置已变化，请重新预览后确认")
	}
	snapshot, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	entry, err := tx.ExecContext(ctx, "INSERT INTO external_order_resolutions(external_order_id,version,warehouse_id,store_version,snapshot,actor_key,reason) VALUES(?,?,?,?,?,?,?)", externalID, out.Version, out.WarehouseID, out.StoreVersion, snapshot, actorKey, reason)
	if err != nil {
		return out, err
	}
	id, err := entry.LastInsertId()
	if err != nil {
		return out, err
	}
	out.ID = uint64(id)
	if _, err = tx.ExecContext(ctx, "UPDATE external_orders SET current_resolution_id=? WHERE id=?", out.ID, externalID); err != nil {
		return out, err
	}
	return out, nil
}

// ResolutionHash 只绑定解析业务依据，不包含生成时间、操作者或备注。
func ResolutionHash(value Resolution) string {
	body, _ := json.Marshal(struct {
		Schema                            string
		ExternalID, Version, StoreVersion uint64
		Plan                              order.CreatePlan
		Mappings                          []ResolutionLine
	}{"liteoms.resolution.preview.v1", value.ExternalOrderID, value.Version, value.StoreVersion, value.Plan, value.Mappings})
	hash := sha256.Sum256(body)
	return hex.EncodeToString(hash[:])
}

// ReadResolution 只读取已保存的不可变版本，不根据当前映射重新解释旧请求。
func ReadResolution(ctx context.Context, tx *sql.Tx, id uint64) (Resolution, error) {
	var out Resolution
	var snapshot []byte
	var at time.Time
	err := tx.QueryRowContext(ctx, "SELECT id,external_order_id,version,snapshot,created_at FROM external_order_resolutions WHERE id=?", id).Scan(&out.ID, &out.ExternalOrderID, &out.Version, &snapshot, &at)
	if err != nil {
		return out, err
	}
	storedID, externalID, version := out.ID, out.ExternalOrderID, out.Version
	if err = json.Unmarshal(snapshot, &out); err != nil {
		return out, err
	}
	out.ID, out.ExternalOrderID, out.Version = storedID, externalID, version
	out.CreatedAt = at.UTC().Format(time.RFC3339Nano)
	return out, nil
}
