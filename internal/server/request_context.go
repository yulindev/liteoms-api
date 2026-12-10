package server

import (
	"crypto/rand"
	"encoding/hex"
	"github.com/gin-gonic/gin"
)

// requestContext 为每次 HTTP 调用生成独立标识，不信任客户端传入值，也不复用业务幂等键。
func requestContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			c.AbortWithStatusJSON(500, gin.H{"code": "internal_error", "error": "服务暂不可用"})
			return
		}
		id := hex.EncodeToString(raw)
		c.Set("trace_id", id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}
