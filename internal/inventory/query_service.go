package inventory

import (
	"context"
	"database/sql"
	"errors"
	"unicode/utf8"
)

// 查询错误由 HTTP 层映射状态码。
var (
	errQueryPage   = errors.New("分页参数无效")
	errQueryFilter = errors.New("筛选参数无效")
	errQuerySKU    = errors.New("SKU ID 无效")
)

// queryService 校验查询规则及组织结果，不依赖 Gin。
type queryService struct{ DB *sql.DB }

// validatePage 限制页码和每页数量。
func validatePage(q pageQuery) error {
	if q.Page < 1 || q.Page > 100000 || q.PageSize < 1 || q.PageSize > 100 {
		return errQueryPage
	}
	return nil
}

// list 验证筛选并计算可用库存；普通列表无需开启事务。
// Count 与页数据分别读取，并发变化时可能短暂不一致；列表不保证事务快照。
// 不向仓储层传递 Gin 上下文，未来可由其他内部入口复用相同校验。
func (s queryService) list(ctx context.Context, q stockQuery) (queryPage[stockItem], error) {
	if err := validatePage(q.pageQuery); err != nil {
		return queryPage[stockItem]{}, err
	}
	if utf8.RuneCountInString(q.Name) > 200 || utf8.RuneCountInString(q.SKUCode) > 64 {
		return queryPage[stockItem]{}, errQueryFilter
	}
	items, total, err := selectStocks(ctx, s.DB, q) // items 和 total 为当前页及总量。
	if err != nil {
		return queryPage[stockItem]{}, err
	}
	for i := range items {
		// 可用量是派生值；不单独存表，避免与实际/预留量不一致。
		items[i].Available = items[i].OnHand - items[i].Reserved
	}
	return queryPage[stockItem]{Items: items, Total: total, Page: q.Page, PageSize: q.PageSize}, nil
}

// movements 区分不存在的库存与没有流水的库存。
// 不存在返回 sql.ErrNoRows，由 HTTP 层转换 404；存在但无流水返回 items=[]、total=0。
func (s queryService) movements(ctx context.Context, id uint64, q pageQuery) (queryPage[movementItem], error) {
	if err := validatePage(q); err != nil {
		return queryPage[movementItem]{}, err
	}
	if id == 0 || id > 9007199254740991 {
		return queryPage[movementItem]{}, errQuerySKU
	}
	if err := stockExists(ctx, s.DB, id); err != nil {
		return queryPage[movementItem]{}, err
	}
	items, total, err := selectMovements(ctx, s.DB, id, q) // items 和 total 为流水分页。
	if err != nil {
		return queryPage[movementItem]{}, err
	}
	return queryPage[movementItem]{Items: items, Total: total, Page: q.Page, PageSize: q.PageSize}, nil
}
