// Package dictionary 管理通用业务选项、全量快照及事务内有效性校验，不承载状态机和权限定义。
package dictionary

import (
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"regexp"
)

// 容量与版本限制确保全量快照有界，记录版本可由前端安全表示。
const MaxTypes = 100
const MaxItems = 200
const MaxSnapshotBytes = 1024 * 1024
const maxVersion = 9007199254740991

// 编码在创建后不可变，二进制唯一索引与格式校验一致。
var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Capabilities 是服务端计算的可操作范围，当前内置类型只保护身份、不禁止资料维护及启停。
type Capabilities struct {
	CanEdit         bool `json:"can_edit"`
	CanChangeStatus bool `json:"can_change_status"`
}

// Record 同时表达管理类型和字典项，类型有 Name/Source，字典项有 Label/TypeID。
type Record struct {
	ID           uint64       `json:"id"`
	TypeID       uint64       `json:"type_id,omitempty"`
	Code         string       `json:"code"`
	Name         string       `json:"name,omitempty"`
	Label        string       `json:"label,omitempty"`
	Description  string       `json:"description"`
	Source       string       `json:"source,omitempty"`
	Status       string       `json:"status"`
	SortOrder    int          `json:"sort_order"`
	Version      uint64       `json:"version"`
	CreatedAt    string       `json:"created_at"`
	UpdatedAt    string       `json:"updated_at"`
	Capabilities Capabilities `json:"capabilities"`
}

// Input 指针区分字段缺失与显式空值，防止 PUT 静默保留旧值。
type Input struct {
	RequestID       string  `json:"request_id"`
	Code            *string `json:"code,omitempty"`
	Name            *string `json:"name,omitempty"`
	Label           *string `json:"label,omitempty"`
	Description     *string `json:"description,omitempty"`
	SortOrder       *int    `json:"sort_order,omitempty"`
	Status          *string `json:"status,omitempty"`
	ExpectedVersion *uint64 `json:"expected_version,omitempty"`
}

// validate 只校验协议形状，动态状态与版本在历史请求重放之后检查。
func (v Input) validate(parent, id uint64, state bool) error {
	if !apiutil.RequestPattern.MatchString(v.RequestID) || (id == 0 && v.ExpectedVersion != nil) || (id != 0 && (v.ExpectedVersion == nil || *v.ExpectedVersion > maxVersion)) {
		return apiutil.Invalid
	}
	if state {
		if id == 0 || v.Status == nil || (*v.Status != "active" && *v.Status != "inactive") || v.Code != nil || v.Name != nil || v.Label != nil || v.Description != nil || v.SortOrder != nil {
			return apiutil.Invalid
		}
		return nil
	}
	if v.Status != nil || v.Description == nil || !apiutil.Text(*v.Description, 1000, false) || v.SortOrder == nil || *v.SortOrder < 0 || *v.SortOrder > 1000000 {
		return apiutil.Invalid
	}
	if id == 0 {
		if v.Code == nil || !codePattern.MatchString(*v.Code) {
			return apiutil.Invalid
		}
	} else if v.Code != nil {
		return apiutil.Invalid
	}
	if parent == 0 {
		if v.Name == nil || !apiutil.Text(*v.Name, 100, true) || v.Label != nil {
			return apiutil.Invalid
		}
	} else if v.Label == nil || !apiutil.Text(*v.Label, 100, true) || v.Name != nil {
		return apiutil.Invalid
	}
	return nil
}

// Query 是管理列表的受限筛选，不从可用快照推导停用数据。
type Query struct {
	Page, PageSize          int
	Keyword, Status, Source string
}

// Page 是管理接口分页响应。
type Page struct {
	Items []Record `json:"items"`
	Total int      `json:"total"`
}

// MutationResult 返回最新记录与版本，调用方可独立执行快照同步。
type MutationResult struct {
	Type      *Record `json:"type,omitempty"`
	Item      *Record `json:"item,omitempty"`
	DatasetID string  `json:"dataset_id"`
	Revision  string  `json:"dictionary_revision"`
}
