package errors

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func BadRequest(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, APIError{
		Code:    "BAD_REQUEST",
		Message: message,
	})
}

func Unauthorized(c *gin.Context, message string) {
	c.JSON(http.StatusUnauthorized, APIError{
		Code:    "UNAUTHORIZED",
		Message: message,
	})
}

func Forbidden(c *gin.Context, message string) {
	c.JSON(http.StatusForbidden, APIError{
		Code:    "FORBIDDEN",
		Message: message,
	})
}

func NotFound(c *gin.Context, message string) {
	c.JSON(http.StatusNotFound, APIError{
		Code:    "NOT_FOUND",
		Message: message,
	})
}

func InternalError(c *gin.Context, message string) {
	c.JSON(http.StatusInternalServerError, APIError{
		Code:    "INTERNAL_ERROR",
		Message: message,
	})
}

func NotImplemented(c *gin.Context, message string) {
	c.JSON(http.StatusNotImplemented, APIError{
		Code:    "NOT_IMPLEMENTED",
		Message: message,
	})
}

func ServiceUnavailable(c *gin.Context, message string) {
	c.JSON(http.StatusServiceUnavailable, APIError{
		Code:    "SERVICE_UNAVAILABLE",
		Message: message,
	})
}

func ValidationError(c *gin.Context, message string) {
	c.JSON(http.StatusUnprocessableEntity, APIError{
		Code:    "VALIDATION_ERROR",
		Message: message,
	})
}

func ConflictError(c *gin.Context, message string) {
	c.JSON(http.StatusConflict, APIError{
		Code:    "CONFLICT",
		Message: message,
	})
}