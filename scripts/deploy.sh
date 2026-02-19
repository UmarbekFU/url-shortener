#!/bin/bash
set -euo pipefail

NAMESPACE="url-shortener"
echo "==> Deploying URL Shortener to Kubernetes"

# Apply namespace and config
echo "--- Creating namespace and config..."
kubectl apply -f k8s/namespace.yaml
kubectl apply -f k8s/configmap.yaml

# Deploy infrastructure
echo "--- Deploying PostgreSQL..."
kubectl apply -f k8s/postgres/

echo "--- Deploying Redis..."
kubectl apply -f k8s/redis/

echo "--- Waiting for infrastructure pods..."
sleep 10
kubectl -n "$NAMESPACE" wait --for=condition=ready pod -l app=postgres --timeout=120s
kubectl -n "$NAMESPACE" wait --for=condition=ready pod -l app=redis --timeout=120s

# Deploy application services
echo "--- Deploying Shortener Service..."
kubectl apply -f k8s/shortener/

echo "--- Deploying Redirect Service..."
kubectl apply -f k8s/redirect/

echo "--- Deploying Analytics Service..."
kubectl apply -f k8s/analytics/

# Deploy ingress
echo "--- Deploying Ingress..."
kubectl apply -f k8s/ingress.yaml

# Wait for all pods
echo "--- Waiting for application pods..."
kubectl -n "$NAMESPACE" wait --for=condition=ready pod -l app=shortener --timeout=120s
kubectl -n "$NAMESPACE" wait --for=condition=ready pod -l app=redirect --timeout=120s
kubectl -n "$NAMESPACE" wait --for=condition=ready pod -l app=analytics --timeout=120s

echo ""
echo "==> Deployment complete!"
echo ""
kubectl -n "$NAMESPACE" get pods
echo ""
kubectl -n "$NAMESPACE" get services
echo ""
kubectl -n "$NAMESPACE" get ingress
echo ""
echo "Add to /etc/hosts:  127.0.0.1 url-shortener.local"
echo ""
echo "Test with:"
echo "  curl -X POST http://url-shortener.local/api/shorten -H 'Content-Type: application/json' -d '{\"url\":\"https://example.com\"}'"
