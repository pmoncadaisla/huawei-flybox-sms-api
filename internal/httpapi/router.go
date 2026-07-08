package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func NewRouter(client SMSClient, openapiSpec []byte) *gin.Engine {
	r := gin.Default()
	r.GET("/health", healthHandler)
	r.POST("/sms", sendSMSHandler(client))
	r.GET("/openapi.yaml", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/yaml; charset=utf-8", openapiSpec)
	})
	r.GET("/docs", docsHandler)
	return r
}
