package channel

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"time"
)

// Page 为配置查询的受限分页结果。
type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

// QueryService 供具有对应渠道读取能力的入口使用，原始快照按服务端能力检查。
type QueryService struct{ DB *sql.DB }

// Preview 是重新解析确认页的数据，Hash 绑定刚读取的配置而不保存新版本。
type Preview struct {
	CurrentResolutionID *uint64    `json:"current_resolution_id"`
	Resolution          Resolution `json:"resolution"`
	Hash                string     `json:"preview_hash"`
}

// Preview 在正常短事务中共享锁定来源和配置；不使用只读事务标记以支持 MySQL 锁定读取。
func (s QueryService) Preview(ctx context.Context, id uint64) (Preview, error) {
	var out Preview
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var current sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT current_resolution_id FROM external_orders WHERE id=? FOR SHARE", id).Scan(&current); err != nil {
		return out, err
	}
	if current.Valid {
		value := uint64(current.Int64)
		out.CurrentResolutionID = &value
	}
	out.Resolution, err = buildResolutionInTx(ctx, tx, id, "preview", "配置预览")
	if err != nil {
		return out, err
	}
	out.Hash = ResolutionHash(out.Resolution)
	return out, tx.Commit()
}

// ListStores 返回店铺配置，关键词按字面匹配。
func (s QueryService) ListStores(ctx context.Context, page, size int, keyword string) (Page[Store], error) {
	out := Page[Store]{Items: make([]Store, 0), Page: page, PageSize: size}
	if page < 1 || page > 100000 || size < 1 || size > 100 || !apiutil.Text(keyword, 200, false) {
		return out, apiutil.Invalid
	}
	where := " FROM channel_stores s JOIN warehouses w ON w.id=s.warehouse_id WHERE LOCATE(?,s.code)>0 OR LOCATE(?,s.name)>0"
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*)"+where, keyword, keyword).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT s.id,s.code,s.name,s.channel_type,s.status,s.warehouse_id,w.name,s.version"+where+" ORDER BY s.id DESC LIMIT ? OFFSET ?", keyword, keyword, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Store
		if err = rows.Scan(&item.ID, &item.Code, &item.Name, &item.ChannelType, &item.Status, &item.WarehouseID, &item.WarehouseName, &item.Version); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// ListMappings 保留外部编码、内部标识与可读规格的对应关系。
func (s QueryService) ListMappings(ctx context.Context, id uint64, page, size int, keyword string) (Page[Mapping], error) {
	out := Page[Mapping]{Items: make([]Mapping, 0), Page: page, PageSize: size}
	if page < 1 || page > 100000 || size < 1 || size > 100 || !apiutil.Text(keyword, 200, false) {
		return out, apiutil.Invalid
	}
	var exists uint64
	if err := s.DB.QueryRowContext(ctx, "SELECT id FROM channel_stores WHERE id=?", id).Scan(&exists); err != nil {
		return out, err
	}
	where := " FROM channel_sku_mappings m JOIN product_skus s ON s.id=m.sku_id WHERE m.store_id=? AND (LOCATE(?,m.external_sku_code)>0 OR LOCATE(?,s.sku_code)>0 OR LOCATE(?,s.name)>0)"
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*)"+where, id, keyword, keyword, keyword).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT m.id,m.store_id,m.external_sku_code,m.sku_id,s.sku_code,s.name,m.version"+where+" ORDER BY m.id DESC LIMIT ? OFFSET ?", id, keyword, keyword, keyword, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Mapping
		if err = rows.Scan(&item.ID, &item.StoreID, &item.ExternalSKUCode, &item.SKUID, &item.SKUCode, &item.SKUName, &item.Version); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// ExternalDetail 将原始、规范化、当前解析分别返回，收货内容仅向具备渠道读取能力的用户返回。
type ExternalDetail struct {
	ID                uint64          `json:"id"`
	StoreID           uint64          `json:"store_id"`
	ExternalOrderNo   string          `json:"external_order_no"`
	OrderID           *uint64         `json:"order_id"`
	Raw               json.RawMessage `json:"raw_payload"`
	Normalized        Payload         `json:"normalized_payload"`
	CurrentResolution *Resolution     `json:"current_resolution"`
	CreatedAt         string          `json:"created_at"`
}

// External 在一致性快照中组合当前关联和不可变解析版本。
func (s QueryService) External(ctx context.Context, id uint64) (ExternalDetail, error) {
	var out ExternalDetail
	var normalized []byte
	var orderID, resolutionID sql.NullInt64
	var at time.Time
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "SELECT id,store_id,external_order_no,order_id,raw_payload,normalized_payload,current_resolution_id,created_at FROM external_orders WHERE id=?", id).Scan(&out.ID, &out.StoreID, &out.ExternalOrderNo, &orderID, &out.Raw, &normalized, &resolutionID, &at)
	if err != nil {
		return out, err
	}
	if orderID.Valid {
		value := uint64(orderID.Int64)
		out.OrderID = &value
	}
	if err = json.Unmarshal(normalized, &out.Normalized); err != nil {
		return out, err
	}
	out.CreatedAt = at.UTC().Format(time.RFC3339Nano)
	if resolutionID.Valid {
		resolution, e := ReadResolution(ctx, tx, uint64(resolutionID.Int64))
		if e != nil {
			return out, e
		}
		out.CurrentResolution = &resolution
	}
	return out, tx.Commit()
}

// Resolutions 分页读取解析历史，旧版本不可编辑。
func (s QueryService) Resolutions(ctx context.Context, id uint64, page, size int) (Page[Resolution], error) {
	out := Page[Resolution]{Items: make([]Resolution, 0), Page: page, PageSize: size}
	if page < 1 || page > 100000 || size < 1 || size > 100 {
		return out, apiutil.Invalid
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var exists uint64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM external_orders WHERE id=?", id).Scan(&exists); err != nil {
		return out, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM external_order_resolutions WHERE external_order_id=?", id).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM external_order_resolutions WHERE external_order_id=? ORDER BY version DESC LIMIT ? OFFSET ?", id, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	ids := make([]uint64, 0)
	for rows.Next() {
		var value uint64
		if err = rows.Scan(&value); err != nil {
			break
		}
		ids = append(ids, value)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return out, err
	}
	for _, value := range ids {
		item, e := ReadResolution(ctx, tx, value)
		if e != nil {
			return out, e
		}
		out.Items = append(out.Items, item)
	}
	return out, tx.Commit()
}
