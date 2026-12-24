#!/bin/sh
# Splits the agent: the pod watches, and makes sandboxes of the same image for the reasoning.
# Needs GEMINI_API_KEY and GITHUB_TOKEN in the environment. With TEMPORAL_ADDRESS, they use
# Temporal.
set -eu
cd "$(dirname "$0")"
context=kind-${CLUSTER:-lab}
repo=localhost:5001/triage-agent
k() { kubectl --context "$context" "$@"; }
ax() { "$HOME/.ax/bin/ax" --context "$context" "$@"; }

version=$({ docker image inspect triage-agent:dev --format "{{.Id}}"; cat gateways.yaml sandboxes/*; echo "${TEMPORAL_ADDRESS:-}"; } | shasum | cut -c1-8)
fill() { sed "s|VERSION|$version|g; s|IMAGE|$image|; s|\"TEMPORAL\"|\"${TEMPORAL_ADDRESS:-}\"|" "$1"; }

if ! k -n triage get secret jobs >/dev/null 2>&1; then
	openssl rand -hex 32 | tr -d '\n' | k -n triage create secret generic jobs --from-file=token=/dev/stdin
fi
{
	k -n triage get secret jobs -o json
	k -n xray get secret agent-triage -o json
} | jq -s '{apiVersion: "v1", kind: "Secret", metadata: {name: "triage-agent", namespace: "ax-system", labels: {"ax.io/credential": "true"}},
	data: {JOBS_TOKEN: .[0].data.token, XRAY_TOKEN: .[1].data.token, GEMINI_API_KEY: (env.GEMINI_API_KEY | @base64), GITHUB_TOKEN: (env.GITHUB_TOKEN | @base64)}}' |
	k apply --server-side -f -

docker tag triage-agent:dev $repo
docker push -q $repo
image=$(docker inspect $repo --format '{{range .RepoDigests}}{{println .}}{{end}}' | grep "^$repo@" | tail -1) # AX wants the digest
fill gateways.yaml | ax apply -f -
k -n triage create configmap sandboxes --from-literal=investigation.yaml="$(fill sandboxes/investigation.yaml)" \
	--from-literal=chat.yaml="$(fill sandboxes/investigation.yaml)" --from-literal=reflection.yaml="$(fill sandboxes/reflection.yaml)" \
	--dry-run=client -o yaml | k apply -f -
fill watcher.yaml | k -n triage patch deployment triage-agent --patch-file /dev/stdin

# Those of older versions. AX can neither filter by label nor delete a task with its gateway.
for kind in task gateway; do
	for old in $(ax get ${kind}s | awk 'NR > 1 {print $1}'); do
		text=$(ax get $kind "$old") || continue # deleted by now
		if echo "$text" | grep -q 'app: triage-agent-reasoner' && ! echo "$text" | grep -q "version: .*$version"; then
			ax delete $kind "$old" || echo "$old was not deleted, the next deployment tries again"
		fi
	done
done
