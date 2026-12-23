#!/bin/sh
# Saves which service calls which in x-ray, as a map named <cluster>-services. The
# calls are those that the agent measured in the last 24 hours. Run it again after
# the services changed: it replaces the map.
set -eu
cluster=kind-${CLUSTER:-lab}
map=$cluster-services
image=ghcr.io/triageagent-dev/xray:v2.20.2 # the version of the chart in the Makefile

catalog=$(curl -sS --fail --max-time 30 http://triage.localhost/api/issues | jq --arg cluster "$cluster" '
	def name: "\(.Namespace)/\(.Name)";
	[.Connections[] | select(.Client.Cluster == $cluster) | {from: (.Client | name), to: (.Server | name)}] as $calls
	| [$calls[] | .from, .to] | unique
	| map(. as $service | {
		name: $service,
		calls: [$calls[] | select(.from == $service) | .to],
		called_by: [$calls[] | select(.to == $service) | .from]})')
[ "$(printf %s "$catalog" | jq length)" -gt 0 ] || { echo "the agent has not measured any calls yet" >&2; exit 1; }

# x-ray needs its embedder to build a map, and has no shell in its pod, so both run here.
embedder=$(docker run --rm -d xray-embedder:v1 --host 0.0.0.0 --port 8090 --embeddings --ctx-size 16384 --ubatch-size 2048 --model /models/model.gguf)
trap 'docker stop -t 1 "$embedder" >/dev/null' EXIT
docker exec "$embedder" curl -sS --fail --retry 60 --retry-delay 1 --retry-all-errors -o /dev/null http://localhost:8090/health
builder=$(docker create -i --network "container:$embedder" "$image" graph servicemap -in /dev/stdin \
	-label "$map" -snapshot-dir /tmp -summary "The services of the cluster $cluster and which calls which, measured from real traffic")
trap 'docker rm "$builder" >/dev/null; docker stop -t 1 "$embedder" >/dev/null' EXIT
printf %s "$catalog" | docker start -ai "$builder"

docker cp "$builder:/tmp/$map.graph.gob.gz" - | tar -xO | base64 | tr -d '\n' | jq -R --arg map "$map" --arg now "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '{
	apiVersion: "xray.triageagent.dev/v1", kind: "MemoryCell",
	metadata: {name: $map, namespace: "xray"},
	spec: {
		id: $map, kind: "mental_map", scope: "public", subject: $map, status: "active", confidence: "high",
		title: "Services of \($map | rtrimstr("-services"))", content: "Which service calls which, measured from real traffic.",
		createdAt: $now, updatedAt: $now,
		data: {graph: {mime: "application/gzip", bytes: .}}}}' |
	kubectl --context "$cluster" apply --server-side -f -
