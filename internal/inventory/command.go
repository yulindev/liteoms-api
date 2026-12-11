package inventory

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// requestIDPattern 与幂等标识的 ASCII 数据库比较规则一致。
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// reasonCodePattern 是盘点原因分类的稳定编码格式。
var reasonCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// validate 在访问数据库前验证固定协议；数量与预留的动态规则在库存锁内检查。
func (cmd command) validate() error {
	if !requestIDPattern.MatchString(cmd.RequestID) || cmd.InventoryID == 0 || cmd.InventoryID > 9007199254740991 || cmd.OperatorID == 0 || !utf8.ValidString(cmd.Reason) || utf8.RuneCountInString(cmd.Reason) > 1000 {
		return errInvalid
	}
	switch cmd.Kind {
	case "receipt":
		if cmd.Quantity <= 0 || cmd.Version != 0 || cmd.ReasonCode != "" {
			return errInvalid
		}
	case "adjustment":
		if cmd.Quantity < 0 || strings.TrimSpace(cmd.Reason) == "" || !reasonCodePattern.MatchString(cmd.ReasonCode) {
			return errInvalid
		}
	default:
		return errInvalid
	}
	return nil
}
