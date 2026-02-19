.PHONY: help up down build build-shortener build-redirect build-analytics load deploy undeploy cluster teardown monitor logs clean

CLUSTER_NAME := url-shortener
NAMESPACE := url-shortener

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'

# ─── Docker Compose ──────────────────────────────────────────

up: ## Start all services with Docker Compose
	docker compose up --build -d
	@echo ""
	@echo "Services running:"
	@echo "  Shortener:  http://localhost:8080"
	@echo "  Redirect:   http://localhost:8081"
	@echo "  Analytics:  http://localhost:8082"
	@echo "  Prometheus: http://localhost:9090"
	@echo "  Grafana:    http://localhost:3000 (admin/admin)"

down: ## Stop all Docker Compose services
	docker compose down

down-clean: ## Stop services and remove volumes
	docker compose down -v

# ─── Docker Build ────────────────────────────────────────────

build: build-shortener build-redirect build-analytics ## Build all Docker images

build-shortener: ## Build shortener service image
	docker build -t shortener:latest ./services/shortener

build-redirect: ## Build redirect service image
	docker build -t redirect:latest ./services/redirect

build-analytics: ## Build analytics service image
	docker build -t analytics:latest ./services/analytics

# ─── Kubernetes (Kind) ───────────────────────────────────────

cluster: ## Create Kind cluster with ingress
	bash scripts/setup-kind.sh

load: build ## Load Docker images into Kind cluster
	kind load docker-image shortener:latest --name $(CLUSTER_NAME)
	kind load docker-image redirect:latest --name $(CLUSTER_NAME)
	kind load docker-image analytics:latest --name $(CLUSTER_NAME)

deploy: ## Deploy all services to Kubernetes
	bash scripts/deploy.sh

undeploy: ## Remove all services from Kubernetes
	kubectl delete -f k8s/ingress.yaml --ignore-not-found
	kubectl delete -f k8s/analytics/ --ignore-not-found
	kubectl delete -f k8s/redirect/ --ignore-not-found
	kubectl delete -f k8s/shortener/ --ignore-not-found
	kubectl delete -f k8s/redis/ --ignore-not-found
	kubectl delete -f k8s/postgres/ --ignore-not-found
	kubectl delete -f k8s/configmap.yaml --ignore-not-found
	kubectl delete -f k8s/namespace.yaml --ignore-not-found

teardown: ## Delete Kind cluster
	bash scripts/teardown.sh

# ─── Monitoring ──────────────────────────────────────────────

monitor: ## Open monitoring dashboards
	@echo "Prometheus: http://localhost:9090"
	@echo "Grafana:    http://localhost:3000 (admin/admin)"

# ─── Utilities ───────────────────────────────────────────────

logs: ## Tail logs from all services (Docker Compose)
	docker compose logs -f --tail=50

logs-k8s: ## Tail logs from all pods in K8s
	kubectl -n $(NAMESPACE) logs -f --all-containers -l app=shortener &
	kubectl -n $(NAMESPACE) logs -f --all-containers -l app=redirect &
	kubectl -n $(NAMESPACE) logs -f --all-containers -l app=analytics

status: ## Show status of all services
	@echo "=== Docker Compose ==="
	docker compose ps 2>/dev/null || echo "Not running"
	@echo ""
	@echo "=== Kubernetes ==="
	kubectl -n $(NAMESPACE) get pods 2>/dev/null || echo "Not deployed"

test: ## Quick smoke test against local Docker Compose
	@echo "==> Health checks..."
	@curl -sf http://localhost:8080/health && echo " [OK] Shortener" || echo " [FAIL] Shortener"
	@curl -sf http://localhost:8081/health && echo " [OK] Redirect" || echo " [FAIL] Redirect"
	@curl -sf http://localhost:8082/health && echo " [OK] Analytics" || echo " [FAIL] Analytics"
	@echo ""
	@echo "==> Creating short URL..."
	@curl -sf -X POST http://localhost:8080/api/shorten \
		-H "Content-Type: application/json" \
		-d '{"url":"https://github.com"}' | python3 -m json.tool
	@echo ""
	@echo "==> Done! Try redirecting with: curl -Lv http://localhost:8080/{code}"

clean: down-clean ## Stop everything and clean up
	docker rmi shortener:latest redirect:latest analytics:latest 2>/dev/null || true
	@echo "Cleaned up!"
