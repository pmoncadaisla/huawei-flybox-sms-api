package httpapi

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

// SMSClient is the subset of huawei.Client used by the HTTP layer.
type SMSClient interface {
	SendSMS(ctx context.Context, phone, message string) error
}

type sendSMSRequest struct {
	Phone   string `json:"phone" binding:"required"`
	Message string `json:"message" binding:"required"`
}

func sendSMSHandler(client SMSClient) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req sendSMSRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := client.SendSMS(c.Request.Context(), req.Phone, req.Message); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "sent"})
	}
}

func healthHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
