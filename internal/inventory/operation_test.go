package inventory

import (
	"math"
	"testing"
)

// TestCalculate 验证补货与盘点的核心数量规则。
func TestCalculate(t *testing.T) {
	cases := []struct {
		name             string
		op               operation
		onHand, reserved int64
		version          uint64
		want             int64
		fail             bool
	}{
		{"补货", operation{kind: "receipt", quantity: 5}, 10, 0, 0, 15, false},
		{"溢出", operation{kind: "receipt", quantity: 1}, math.MaxInt64, 0, 0, 0, true},
		{"盘点", operation{kind: "adjustment", quantity: 12, version: 3, reason: "盘点"}, 15, 0, 3, 12, false},
		{"版本冲突", operation{kind: "adjustment", quantity: 12, version: 2, reason: "盘点"}, 15, 0, 3, 0, true},
		{"低于预留", operation{kind: "adjustment", quantity: 2, version: 3, reason: "盘点"}, 15, 3, 3, 0, true},
		{"缺少原因", operation{kind: "adjustment", quantity: 12, version: 3}, 15, 0, 3, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.op.calculate(tc.onHand, tc.reserved, tc.version)
			if (err != nil) != tc.fail || (!tc.fail && got != tc.want) {
				t.Fatalf("数量=%d 错误=%v", got, err)
			}
		})
	}
}
