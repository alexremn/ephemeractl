#!/usr/bin/env bash
# Runs TestRealOpenCost against a real OpenCost in a throwaway k3s container.
# Needs only Docker. OpenCost ignores query parameters it does not know, so a
# stub cannot prove that a query selects the right workloads.
set -euo pipefail
cd "$(dirname "$0")/../.."

name=ephemeractl-e2e
go=$(sed -n 's/^FROM golang:\([0-9.]*\)-alpine.*/\1/p' Dockerfile)

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    docker exec "$name" kubectl get pods -A || true
    docker exec "$name" kubectl logs -n opencost deploy/opencost -c opencost --tail=30 || true
  fi
  docker rm -fv "$name" >/dev/null
  exit "$status"
}
docker run -d --name "$name" --privileged rancher/k3s:v1.37.4-k3s1 server \
  --disable=coredns,local-storage,metrics-server,servicelb,traefik --disable-helm-controller >/dev/null
trap cleanup EXIT

for _ in $(seq 60); do
  docker exec "$name" kubectl get serviceaccount default >/dev/null 2>&1 && break
  sleep 2
done
docker exec -i "$name" kubectl apply -f - < test/e2e/cluster.yaml >/dev/null

docker run --rm --network "container:$name" -v "$PWD":/src:ro -w /src \
  -e E2E_OPENCOST_URL=http://127.0.0.1:9003 "golang:$go" \
  go test ./cmd/ephemeractl -run '^TestRealOpenCost$' -count=1 -v -timeout 15m
