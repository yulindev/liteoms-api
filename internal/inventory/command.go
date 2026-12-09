package inventory

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// requestIDPattern 是服务层接受的幂等标识格式，与数据库 ASCII 字段一致。
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// validate 在访问数据库前验证命令；调用方必须已认证及授权，OperatorID 来源于可信身份。
// 数据相关约束（库存下限、溢出、版本冲突）仍在锁定库存后由 operation 校验。
func (cmd command) validate() error {
	// RequestID 采用 ASCII 格式，避免大小写/编码与数据库比较规则发生意外差异。
	// 库存 ID 限制在 JavaScript 安全整数范围；非零操作人仅检查存在性格式，不代替权限认证。
	if !requestIDPattern.MatchString(cmd.RequestID) || cmd.InventoryID == 0 || cmd.InventoryID > 9007199254740991 || cmd.OperatorID == 0 ||
		!utf8.ValidString(cmd.Reason) || utf8.RuneCountInString(cmd.Reason) > 1000 {
		return errInvalid
	}
	switch cmd.Kind {
	case "receipt":
		// 补货是增量操作，不使用页面旧版本；库存上限和加法溢出在持锁后判断。
		if cmd.Quantity <= 0 || cmd.Version != 0 {
			return errInvalid
		}
	case "adjustment":
		// 盘点允许将库存设为 0，但必须说明原因；是否低于预留需要读数据库后判断。
		if cmd.Quantity < 0 || strings.TrimSpace(cmd.Reason) == "" {
			return errInvalid
		}
	default:
		return errInvalid
	}
	return nil
}
