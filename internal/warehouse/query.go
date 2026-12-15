package warehouse

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"strings"
)

// Query 是仓库分页及字面搜索条件，不限制停用仓库的历史查询。
type Query struct {
	Page, PageSize int    // 页码从一开始，每页最多一百条。
	Keyword        string // Keyword 匹配仓库名称或编码。
	Status         string // Status 为空表示全部状态。
}

// Page 保持已有列表响应协议，空列表返回空数组。
type Page struct {
	Items    []Item `json:"items"`
	Total    int64  `json:"total"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

// QueryService 管理仓库查询边界，不依赖 HTTP 框架。
type QueryService struct{ DB *sql.DB }

// List 校验查询条件，普通分页允许计数与数据在并发写入时短暂变化。
func (s QueryService) List(ctx context.Context, q Query) (Page, error) {
	out := Page{Items: []Item{}, Page: q.Page, PageSize: q.PageSize}
	q.Keyword = strings.TrimSpace(q.Keyword)
	if q.Page < 1 || q.Page > 100000 || q.PageSize < 1 || q.PageSize > 100 || !apiutil.Text(q.Keyword, 200, false) || (q.Status != "" && q.Status != "active" && q.Status != "inactive") {
		return out, apiutil.Invalid
	}
	var err error
	out.Items, out.Total, err = selectWarehouses(ctx, s.DB, q)
	return out, err
}

// Get 使用稳定 ID 查询已选项，不存在返回 sql.ErrNoRows；权限由入口验证。
func (s QueryService) Get(ctx context.Context, id uint64) (Item, error) {
	if id == 0 || id > 9007199254740991 {
		return Item{}, apiutil.Invalid
	}
	return selectWarehouse(ctx, s.DB, id)
}
