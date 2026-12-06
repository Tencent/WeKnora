// Package metrics exposes operations data in the Prometheus exposition format.
package metrics

import (
	"context"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Tencent/WeKnora/internal/models/limiter"
)

// ModelLimiterHandler serves the background model limiter's current semaphore
// statistics on /metrics. Each scrape uses its own snapshot and registry so
// concurrent requests and disappearing series do not affect each other.
func ModelLimiterHandler() http.Handler {
	return modelLimiterHandler(limiter.RuntimeStats)
}

func modelLimiterHandler(runtimeStats func(context.Context) ([]limiter.RuntimeStat, bool, error)) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		stats, _, err := runtimeStats(ctx)
		if err != nil {
			http.Error(w, "model limiter statistics unavailable", http.StatusServiceUnavailable)
			return
		}

		active := prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "weknora_model_limiter_active",
			Help: "Number of active background model limiter permits for the model.",
		}, []string{"model_id"})
		limit := prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "weknora_model_limiter_limit",
			Help: "Concurrency limit last applied by this instance for the model.",
		}, []string{"model_id"})
		for _, stat := range stats {
			// The Redis limiter can record a model name before its first acquire.
			if stat.Limit <= 0 {
				continue
			}
			active.WithLabelValues(stat.ModelID).Set(float64(stat.Active))
			limit.WithLabelValues(stat.ModelID).Set(float64(stat.Limit))
		}

		registry := prometheus.NewRegistry()
		registry.MustRegister(active, limit)
		promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(w, r)
	})
	return mux
}
