// Package apiutil 提供新业务模块共用的严格输入、分页和安全错误输出。
package apiutil

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Error 是可以安全返回客户端的业务错误，Status 为 HTTP 状态码。
type Error struct {
	Status        int
	Code, Message string
}

// Error 实现标准错误接口。
func (e *Error) Error() string { return e.Message }

// Invalid 表示格式、长度或数量不合法。
var Invalid = &Error{400, "invalid_request", "请求参数无效"}

// Conflict 用于状态、库存不足等可识别的业务冲突。
func Conflict(code, message string) error { return &Error{409, code, message} }

// Fail 隐藏数据库细节；死锁和锁超时明确提示原请求重试。
func Fail(c *gin.Context, err error) {
	var business *Error
	var dbError *mysql.MySQLError
	// 日志仅接收稳定错误码与数据库编号，绝不接收错误原文。
	code := "internal_error"
	if errors.As(err, &business) {
		code = business.Code
	} else if errors.Is(err, sql.ErrNoRows) {
		code = "not_found"
	} else if errors.As(err, &dbError) {
		c.Set("safe_database_number", dbError.Number)
		if dbError.Number == 1062 {
			code = "duplicate"
		} else if dbError.Number == 1213 || dbError.Number == 1205 {
			code = "busy"
		}
	}
	c.Set("safe_error_code", code)
	switch {
	case errors.As(err, &business):
		c.JSON(business.Status, gin.H{"code": business.Code, "error": business.Message})
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(404, gin.H{"code": "not_found", "error": "记录不存在"})
	case errors.As(err, &dbError) && dbError.Number == 1062:
		c.JSON(409, gin.H{"code": "duplicate", "error": "编码或记录已存在"})
	case errors.As(err, &dbError) && (dbError.Number == 1213 || dbError.Number == 1205):
		c.JSON(503, gin.H{"code": "busy", "error": "操作繁忙，请使用原请求重试"})
	default:
		c.JSON(500, gin.H{"code": "internal_error", "error": "操作结果未确认，请使用原请求重试"})
	}
}

// Decode 限制正文大小，拒绝未知字段和额外 JSON。
func Decode(c *gin.Context, target any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return Invalid
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return Invalid
	}
	return nil
}

// ID 解析非零的 JavaScript 安全整数标识。
func ID(value string) (uint64, error) {
	id, err := strconv.ParseUint(value, 10, 53)
	if err != nil || id == 0 {
		return 0, Invalid
	}
	return id, nil
}

// Page 解析受限分页，页码和每页数量分别不超过十万和一百。
func Page(c *gin.Context) (int, int, error) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 100000 {
		return 0, 0, Invalid
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || size < 1 || size > 100 {
		return 0, 0, Invalid
	}
	return page, size, nil
}

// Text 校验 UTF-8 字符数和必填非空文本。
func Text(value string, max int, required bool) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= max && (!required || strings.TrimSpace(value) != "")
}

// Code 要求编码非空且没有首尾空白，避免肉眼相同但实际不同的业务编码。
func Code(value string, max int) bool {
	return Text(value, max, true) && strings.TrimSpace(value) == value
}

// RequestPattern 与幂等键数据库的 ASCII 二进制比较规则一致。
var RequestPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
