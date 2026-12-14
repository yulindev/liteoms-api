package testutil

import "github.com/yulindev/liteoms-api/internal/access"

// Grants 构造测试能力集合；权限目录变化时全能力夹具同步扩展，业务员仅有本人手工订单能力。
func Grants(all bool) access.Grants {
	out := access.Grants{}
	if all {
		for _, p := range access.Catalog {
			scope := ""
			if p.Scoped {
				scope = "all"
			}
			out[p.Code] = scope
		}
	} else {
		out["order:read"] = "own"
		out["order:create"] = ""
		out["order:cancel"] = "own"
	}
	return out
}
