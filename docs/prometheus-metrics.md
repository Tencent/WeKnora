# Prometheus model limiter metrics

Set `WEKNORA_METRICS_ADDR` on the WeKnora server to enable a separate HTTP
listener. An unset or empty value disables it.

For a Prometheus instance on the same host, set:

```dotenv
WEKNORA_METRICS_ADDR=127.0.0.1:9091
```

Then add the listener as a scrape target:

```yaml
scrape_configs:
  - job_name: weknora
    metrics_path: /metrics
    static_configs:
      - targets: ["127.0.0.1:9091"]
```

In Docker Compose, add the variable to `.env` and set it to `:9091` so
Prometheus can scrape `app:9091` from the Compose network. In Kubernetes,
set the variable on the app container and scrape the listener on the pod's
private network. Keep access limited to trusted scrapers because the
metrics listener does not authenticate requests.

| Metric | Meaning |
| --- | --- |
| `weknora_model_limiter_active{model_id}` | Permits currently held for the model by background work subject to the limiter. |
| `weknora_model_limiter_limit{model_id}` | Concurrency limit last applied by the scraped process for the model. |

A model is reported after the scraped process applies its limit. A disabled
limiter or a process with no observed models returns a successful scrape
without model series. A failure reading the limiter returns HTTP 503.

With a Redis limiter, active permits are shared by all replicas backed by
the same Redis instance. Replicas may report the same count. To aggregate,
use the maximum per model within each WeKnora deployment, with a deployment
label on your targets if you scrape more than one. In Lite mode, the active
count is local to the process.
