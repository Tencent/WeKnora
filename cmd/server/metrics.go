package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/metrics"
)

func startMetricsServer(addr string) (func(), error) {
	if addr == "" {
		return func() {}, nil
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("start Prometheus listener: %w", err)
	}
	server := &http.Server{
		Handler:           metrics.ModelLimiterHandler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	ctx := context.Background()
	logger.Infof(ctx, "Prometheus metrics are available at %s/metrics", listener.Addr())
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Errorf(ctx, "Prometheus listener stopped: %v", err)
		}
	}()

	return func() { _ = server.Close() }, nil
}
