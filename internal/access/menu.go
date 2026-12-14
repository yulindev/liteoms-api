package access

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// MenuInput 不接受 protected 字段，保护标记仅由初始化数据设置。
type MenuInput struct {
	Change
	ParentID *uint64 `json:"parent_id"`
	Code     string  `json:"code"`
	Type     string  `json:"type"`
	NameZH   string  `json:"name_zh"`
	NameEN   string  `json:"name_en"`
	IconKey  string  `json:"icon_key"`
	RouteID  string  `json:"route_id"`
	Sort     int     `json:"sort"`
}

// SaveMenu 在结构锁下构建修改后的整棵树，验证后一次提交，移动不修改前端稳定路由。
func (s Service) SaveMenu(ctx context.Context, op Operator, id uint64, input MenuInput) (Result, error) {
	if !CodePattern.MatchString(input.Code) || !apiutil.Text(input.NameZH, 100, true) || !apiutil.Text(input.NameEN, 100, true) || input.Sort < -100000 || input.Sort > 100000 {
		return Result{}, apiutil.Invalid
	}
	return s.mutate(ctx, op, "menu:write", "menu.save", id, input.Change, input, "", false, true, func(tx *sql.Tx) (Result, any, any, error) {
		menus, err := LoadMenus(ctx, tx)
		if err != nil {
			return Result{}, nil, nil, err
		}
		var before Menu
		candidate := Menu{ID: id, ParentID: input.ParentID, Code: input.Code, Type: input.Type, NameZH: input.NameZH, NameEN: input.NameEN, IconKey: input.IconKey, RouteID: input.RouteID, Sort: input.Sort, Status: "active", Version: 1}
		found := false
		if id == 0 {
			for _, m := range menus {
				if m.ID >= candidate.ID {
					candidate.ID = m.ID + 1
				}
			}
			if candidate.ID == 0 {
				candidate.ID = 1
			}
			menus = append(menus, candidate)
		} else {
			for i, m := range menus {
				if m.ID == id {
					found = true
					before = m
					if err = checkVersion(m.Version, input.Version); err != nil {
						return Result{}, nil, nil, err
					}
					if m.Code != input.Code {
						return Result{}, nil, nil, apiutil.Invalid
					}
					if m.Protected && (m.Type != input.Type || m.RouteID != input.RouteID || (m.ParentID == nil) != (input.ParentID == nil) || (m.ParentID != nil && *m.ParentID != *input.ParentID)) {
						return Result{}, nil, nil, forbidden()
					}
					candidate.Status = m.Status
					candidate.Version = m.Version + 1
					candidate.Protected = m.Protected
					menus[i] = candidate
				}
			}
			if !found {
				return Result{}, nil, nil, sql.ErrNoRows
			}
		}
		depth := s.MaxDepth
		if depth == 0 {
			depth = 8
		}
		if err = ValidateTree(menus, depth); err != nil {
			return Result{}, nil, nil, &apiutil.Error{Status: 400, Code: "invalid_menu_tree", Message: err.Error()}
		}
		var route any
		if candidate.RouteID != "" {
			route = candidate.RouteID
		}
		if id == 0 {
			entry, err := tx.ExecContext(ctx, "INSERT INTO menus(parent_id,code,type,name_zh,name_en,icon_key,route_id,sort) VALUES(?,?,?,?,?,?,?,?)", candidate.ParentID, candidate.Code, candidate.Type, candidate.NameZH, candidate.NameEN, candidate.IconKey, route, candidate.Sort)
			if err != nil {
				return Result{}, nil, nil, err
			}
			created, err := entry.LastInsertId()
			return Result{uint64(created), 1}, nil, candidate, err
		}
		_, err = tx.ExecContext(ctx, "UPDATE menus SET parent_id=?,type=?,name_zh=?,name_en=?,icon_key=?,route_id=?,sort=?,version=version+1 WHERE id=?", candidate.ParentID, candidate.Type, candidate.NameZH, candidate.NameEN, candidate.IconKey, route, candidate.Sort, id)
		return Result{id, candidate.Version}, before, candidate, err
	})
}
