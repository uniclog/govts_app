package wailsui

import (
	"context"
	"time"
	"uniclog.io/sonoryx/sdk/modules"
)

func (s *Service) Modules(expected string, request *modules.Request) (modules.View, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return s.sdk.Admin().WithContext(expected).Modules(ctx, request)
}
