package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// writeInput 区分缺失的数量、目标数量和版本；价格与库存不混用。
// 数值用指针是为了区分“没有提交”与“提交了 0”；盘点目标和版本的 0 都可能合法。
type writeInput struct {
	RequestID  string  `json:"request_id"`
	Quantity   *int64  `json:"quantity"`
	Target     *int64  `json:"target_on_hand"`
	Version    *uint64 `json:"version"`
	Reason     string  `json:"reason"`
	ReasonCode string  `json:"reason_code"`
}

// write 为补货或盘点创建 HTTP 适配器，业务事务交给 execute。
// 入口由 Register 提前挂载认证与对应能力中间件；这里不接受客户端指定操作人。
func (h Handler) write(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		skuID, err := strconv.ParseUint(c.Param("inventoryId"), 10, 53)
		if err != nil || skuID == 0 {
			writeError(c, 400, "invalid_request", "库存 ID 无效")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
		// 限制正文体积，并拒绝拼错/未定义字段，避免用户以为无效字段已经生效。
		decoder := json.NewDecoder(c.Request.Body)
		decoder.DisallowUnknownFields()
		var input writeInput
		if err = decoder.Decode(&input); err != nil {
			writeError(c, 400, "invalid_request", "请求正文无效")
			return
		}
		var extra any
		// 只接受一个 JSON 对象，禁止在合法对象后再附加第二段 JSON 或其他内容。
		if decoder.Decode(&extra) != io.EOF {
			writeError(c, 400, "invalid_request", "请求正文无效")
			return
		}
		user, ok := auth.CurrentUser(c)
		if !ok {
			writeError(c, 401, "unauthenticated", "请先登录")
			return
		}
		cmd := command{RequestID: input.RequestID, InventoryID: skuID, OperatorID: user.ID, Kind: kind, Reason: input.Reason, ReasonCode: input.ReasonCode}
		// HTTP 层只区分字段存在性及形状；数量、原因和标识的业务规则统一由 command.validate 处理。
		if kind == "receipt" {
			if input.Quantity == nil || input.Target != nil || input.Version != nil {
				writeError(c, 400, "invalid_request", "补货数量必须为正整数")
				return
			}
			cmd.Quantity = *input.Quantity
		} else {
			if input.Target == nil || input.Version == nil || input.Quantity != nil {
				writeError(c, 400, "invalid_request", "盘点需要非负目标数量、版本和原因")
				return
			}
			cmd.Quantity = *input.Target
			cmd.Version = *input.Version
		}
		// 执行服务而不在处理器中写 SQL；请求取消信号随 Context 传入事务。
		out, err := execute(c.Request.Context(), h.DB, cmd)
		if err != nil {
			switch {
			case errors.Is(err, errConflict):
				writeError(c, 409, "idempotency_conflict", "请求标识已用于其他操作")
			case errors.Is(err, errVersion):
				writeError(c, 409, "inventory_version_conflict", "库存已变化，请刷新后重新确认")
			case errors.Is(err, errReserved):
				writeError(c, 409, "reserved_stock_conflict", "目标库存低于预留数量")
			case errors.Is(err, errInvalid):
				writeError(c, 400, "invalid_request", "库存数量无效")
			case errors.Is(err, sql.ErrNoRows):
				writeError(c, 404, "inventory_not_found", "库存不存在")
			default:
				var business *apiutil.Error
				if errors.As(err, &business) {
					apiutil.Fail(c, err)
					return
				}
				// 锁超时/死锁可用同一请求重试；其他异常也不能换新标识盲目重放，
				// 因为提交失败可能只是响应未知，服务会用原标识判断是否已成功。
				var dbErr *mysql.MySQLError
				if errors.As(err, &dbErr) && (dbErr.Number == 1213 || dbErr.Number == 1205) {
					writeError(c, 503, "inventory_busy", "库存繁忙，请使用相同请求标识和内容重试")
				} else {
					writeError(c, 500, "internal_error", "操作结果未确认，请使用相同请求标识和内容重试")
				}
			}
			return
		}
		c.JSON(200, out)
	}
}

// writeError 输出稳定错误码及安全提示，数据库细节不向客户端返回。
func writeError(c *gin.Context, status int, code, message string) {
	// 稳定业务码用于请求完成日志，不转储原因或底层错误。
	c.Set("safe_error_code", code)
	c.JSON(status, gin.H{"code": code, "error": message})
}
