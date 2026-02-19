#!/bin/bash
set -euo pipefail

CLUSTER_NAME="url-shortener"
echo "==> Creating Kind cluster: $CLUSTER_NAME"

# Create Kind cluster with ingress-ready config
cat <<EOF | kind create cluster --name "$CLUSTER_NAME" --config=-
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    kubeadmConfigPatches:
      - |
        kind: InitConfiguration
        nodeRegistration:
          kubeletExtraArgs:
            node-labels: "ingress-ready=true"
    extraPortMappings:
      - containerPort: 80
        hostPort: 80
        protocol: TCP
      - containerPort: 443
        hostPort: 443
        protocol: TCP
EOF

echo "==> Installing Nginx Ingress Controller"
kubectl apply -f https://raw.githubusercontent.com/kubernetes/ingress-nginx/main/deploy/static/provider/kind/deploy.yaml

echo "==> Waiting for Ingress Controller to be ready..."
kubectl wait --namespace ingress-nginx \
  --for=condition=ready pod \
  --selector=app.kubernetes.io/component=controller \
  --timeout=120s

echo "==> Kind cluster '$CLUSTER_NAME' is ready!"
echo ""
echo "Next steps:"
echo "  1. Build images:  make build"
echo "  2. Load images:   make load"
echo "  3. Deploy:        make deploy"
