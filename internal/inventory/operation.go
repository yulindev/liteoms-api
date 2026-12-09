package inventory

import (
	"errors"

	"strings"
	"unicode/utf8"
)

// errInvalid 表示输入不满足库存规则。
var errInvalid = errors.New("库存参数无效")

// errVersion 表示盘点所见版本已过期。
var errVersion = errors.New("库存版本已变化")

// errReserved 表示盘点目标低于已预留数量。
var errReserved = errors.New("目标库存低于预留数量")

// operation 描述一次库存操作；quantity 为补货增量或盘点目标，version 为盘点时读取的版本。
type operation struct {
	kind     string // kind 选择补货加法或盘点覆盖规则。
	quantity int64  // quantity 根据 kind 表示增量或目标，单位均为件。
	version  uint64 // version 是盘点提交的旧版本。
	reason   string // reason 为操作原因原文。
}

// calculate 验证库存约束并计算目标数量；无变化盘点返回原数量，不视为错误。
func (op operation) calculate(onHand, reserved int64, version uint64) (int64, error) {
	// 先确认现有库存自身满足约束，避免基于异常数据继续产生写入。
	if onHand < 0 || reserved < 0 || reserved > onHand || utf8.RuneCountInString(op.reason) > 1000 {
		return 0, errInvalid
	}
	switch op.kind {
	case "receipt":
		// 使用“最大值减当前库存”的比较，避免先做加法时已经溢出。
		if op.quantity <= 0 || op.quantity > MaxStock-onHand {
			return 0, errInvalid
		}
		return onHand + op.quantity, nil
	case "adjustment":
		if strings.TrimSpace(op.reason) == "" || op.quantity < 0 || op.quantity > MaxStock {
			return 0, errInvalid
		}
		// 先检查版本，要求用户刷新后再决定实际目标，防止覆盖别人刚完成的补货。
		if op.version != version {
			return 0, errVersion
		}
		// 已预留数量代表不能直接抹掉的承诺；盘亏不足时需要未来专门的异常流程。
		if op.quantity < reserved {
			return 0, errReserved
		}
		return op.quantity, nil
	default:
		return 0, errInvalid
	}
}
