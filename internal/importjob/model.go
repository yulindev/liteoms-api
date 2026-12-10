// Package importjob 编排导入接收、单笔处理和故障恢复，成功业务与任务结果在同一事务提交。
package importjob

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/identity"
	"io"
	"net"
	"unicode/utf8"
)

// 上传、执行与租约边界；自动尝试次数包括首次，人工操作会明确开启新轮次。
const (
	MaxUploadBytes = 2 * 1024 * 1024
	MaxOrders      = 100
	MaxAttempts    = 3
)

// SubmitInput 通过 JSON 接收文件内容；Filename 只供展示，从不作为服务器存储路径。
type SubmitInput struct {
	RequestID string            `json:"request_id"`
	StoreID   uint64            `json:"store_id"`
	Filename  string            `json:"filename"`
	Orders    []json.RawMessage `json:"orders"`
}

// ActionInput 用于有审计的人工重试与重新解析，不直接修改任务状态。
type ActionInput struct {
	RequestID            string  `json:"request_id"`
	Reason               string  `json:"reason"`
	ExpectedResolutionID *uint64 `json:"expected_resolution_id"`
	PreviewHash          string  `json:"preview_hash"`
}

// JobRef 是提交请求的不可变结果，实时进度通过查询接口读取。
type JobRef struct {
	ID uint64 `json:"id"`
}

// ActionResult 返回新的轮次和解析版本，重放不重新开启轮次。
type ActionResult struct {
	ItemID       uint64  `json:"item_id"`
	RoundNumber  uint64  `json:"round_number"`
	ResolutionID *uint64 `json:"resolution_id"`
	Status       string  `json:"status"`
}

// Failure 是可持久化的安全错误，不保存 SQL、驱动原文或收货信息。
type Failure struct {
	Code            string `json:"code"`
	Category        string `json:"category"`
	Message         string `json:"message"`
	Stage           string `json:"stage"`
	Retryable       bool   `json:"retryable"`
	NeedsResolution bool   `json:"needs_resolution"`
}

// Classify 根据稳定错误码决定调度，不解析中文错误文字。
func Classify(err error, stage string) Failure {
	out := Failure{Code: "internal_error", Category: "technical", Message: "处理暂时失败，可以安全重试", Stage: stage, Retryable: true}
	var business *apiutil.Error
	var dbError *mysql.MySQLError
	var network net.Error
	if errors.As(err, &business) {
		out.Code, out.Message = business.Code, business.Message
		switch business.Code {
		case "sku_mapping_missing", "mapping_collision", "resolution_stale":
			out.Category = "business"
			out.NeedsResolution = true
		case "insufficient_stock", "warehouse_inactive", "store_inactive", "product_inactive", "sku_inactive", "inventory_not_admitted":
			out.Category = "business"
		default:
			out.Category = "data"
			out.Retryable = false
		}
		return out
	}
	if errors.As(err, &dbError) {
		if dbError.Number == 1213 || dbError.Number == 1205 {
			out.Code = "database_busy"
		} else if dbError.Number == 1062 || dbError.Number == 1452 || dbError.Number == 3819 {
			out.Code = "data_constraint"
			out.Category = "data"
			out.Message = "数据关联或约束校验失败"
			out.Retryable = false
		}
		return out
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, driver.ErrBadConn) || errors.As(err, &network) {
		out.Code = "temporarily_unavailable"
	}
	return out
}

// admin 保护内部应用入口，防止仅靠前端和路由赋予导入权限。
func admin(actor identity.Actor) error {
	if !actor.Valid() || actor.Type != "user" || actor.Role != "admin" {
		return &apiutil.Error{Status: 403, Code: "forbidden", Message: "仅管理员可以处理渠道订单"}
	}
	return nil
}

// entry 保存本次观察原文与类型化事实，数据错误记录到任务项，不进入内部订单。
type entry struct {
	Raw     json.RawMessage
	Payload channel.Payload
	Failure *Failure
}

// prepare 在持锁前解析所有正文，未知字段、多段 JSON 视为整批结构错误。
func prepare(input SubmitInput) ([]entry, error) {
	if !apiutil.RequestPattern.MatchString(input.RequestID) || input.StoreID == 0 || input.StoreID > 9007199254740991 || !apiutil.Text(input.Filename, 200, false) || len(input.Orders) < 1 || len(input.Orders) > MaxOrders {
		return nil, apiutil.Invalid
	}
	encoded, _ := json.Marshal(input)
	if len(encoded) > MaxUploadBytes {
		return nil, apiutil.Invalid
	}
	entries := make([]entry, 0, len(input.Orders))
	for _, raw := range input.Orders {
		if !utf8.Valid(raw) {
			return nil, apiutil.Invalid
		}
		var payload channel.Payload
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			return nil, apiutil.Invalid
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return nil, apiutil.Invalid
		}
		normalized, err := payload.Normalize()
		item := entry{Raw: append(json.RawMessage(nil), raw...), Payload: normalized}
		if err != nil {
			failure := Classify(err, "validation")
			item.Failure = &failure
		}
		entries = append(entries, item)
	}
	return entries, nil
}
