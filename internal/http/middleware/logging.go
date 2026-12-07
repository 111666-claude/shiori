package middleware

import (
	"time"

	"github.com/go-shiori/shiori/internal/http/webcontext"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/sirupsen/logrus"
)

var _ model.HttpMiddleware = &LoggingMiddleware{}

// LoggingMiddleware is a middleware that logs the request and response.
// It is stateless: the request start time is stored in the request context so
// concurrent requests never share mutable timing data.
type LoggingMiddleware struct{}

func (m *LoggingMiddleware) OnRequest(deps model.Dependencies, c model.WebContext) error {
	if wc, ok := c.(*webcontext.WebContext); ok {
		wc.SetStartTime(time.Now())
	}
	return nil
}

func (m *LoggingMiddleware) OnResponse(deps model.Dependencies, c model.WebContext) error {
	duration := time.Duration(0)
	if wc, ok := c.(*webcontext.WebContext); ok {
		if start, ok := wc.StartTime(); ok {
			duration = time.Since(start)
		}
	}

	deps.Logger().WithFields(logrus.Fields{
		"path":       c.Request().URL.Path,
		"duration":   duration,
		"request_id": c.GetRequestID(),
	}).Info("request completed")
	return nil
}

func NewLoggingMiddleware() *LoggingMiddleware {
	return &LoggingMiddleware{}
}
