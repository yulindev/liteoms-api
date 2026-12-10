package server

import (
	"github.com/gin-gonic/gin"
)

// safeRecovery 不调用 Gin 的请求转储；异常值可能包含凭据和业务正文，故不输出原值。
func safeRecovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recover() != nil {
				c.Set("safe_error_code", "panic_recovered")
				c.AbortWithStatusJSON(500, gin.H{"code": "internal_error", "error": "服务暂不可用"})
			}
		}()
		c.Next()
	}
}
