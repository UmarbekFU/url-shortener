# url-shortener

A distributed URL shortener built as microservices. Three services (Go, Rust, Python) communicate through Redis pub/sub, with PostgreSQL for persistence and Redis for caching.

## Architecture

```
Client → Shortener (Go:8080) → PostgreSQL + Redis
       → Redirect  (Rust:8081) → Redis cache → fallback to Shortener
       → Analytics  (Python:8082) ← Redis pub/sub (click events)
```

- **Shortener** — Go + Gorilla Mux. Creates short URLs (SHA-256 → Base62), stores in PostgreSQL, caches in Redis
- **Redirect** — Rust + Axum. Handles redirects with Redis-first caching, publishes click events
- **Analytics** — Python + FastAPI. Subscribes to click events via Redis pub/sub, serves analytics endpoints

## Quick Start

```bash
# Docker Compose (local dev)
make up          # start all services
make logs        # tail logs
make test-flow   # create a short URL and test redirect

# Kubernetes (Kind cluster)
make kind-setup  # create local cluster
make k8s-deploy  # deploy full stack
make k8s-status  # check pod status
```

## API

```bash
# Shorten a URL
curl -X POST http://localhost:8080/api/shorten \
  -H "Content-Type: application/json" \
  -d '{"url": "https://example.com"}'

# Redirect
curl -L http://localhost:8081/{code}

# Analytics
curl http://localhost:8082/api/analytics/{code}
curl http://localhost:8082/api/analytics
```

## Infrastructure

- **K8s manifests** with HPA (auto-scaling 2-5 pods per service), liveness/readiness probes, resource limits
- **Prometheus + Grafana** monitoring with pre-built dashboard
- **GitHub Actions CI** — lint, test, build images, integration test on Kind cluster

## Project Structure

```
services/
  shortener/   Go — URL creation + storage
  redirect/    Rust — fast redirects + caching
  analytics/   Python — event-driven click tracking
k8s/           Kubernetes deployments, services, HPAs, ingress
monitoring/    Prometheus config + Grafana dashboard
scripts/       Kind setup, deploy, teardown
```
