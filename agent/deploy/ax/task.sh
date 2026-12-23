#!/bin/sh
# Splits the agent: the pod watches, and two AX tasks of the same image do the reasoning.
# Needs GEMINI_API_KEY and GITHUB_TOKEN in the environment. With TEMPORAL_ADDRESS, they
# use Temporal.
set -eu
cd "$(dirname "$0")"
context=kind-${CLUSTER:-lab}
repo=localhost:5001/triage-agent
k() { kubectl --context "$context" "$@"; }
ax() { "$HOME/.ax/bin/ax" --context "$context" "$@"; }

# AX cannot change a task, so a change makes a new one. The digest of the image is no use
# for the name, as it is different after each build.
version=$({ cat ../../bin/agent ../../Dockerfile task.yaml; echo "${TEMPORAL_ADDRESS:-}"; } | shasum | cut -c1-8)

if ! k -n triage get secret jobs >/dev/null 2>&1; then
	openssl rand -hex 32 | tr -d '\n' | k -n triage create secret generic jobs --from-file=token=/dev/stdin
fi
{
	k -n triage get secret jobs -o json
	k -n xray get secret agent-triage -o json
} | jq -s '{apiVersion: "v1", kind: "Secret", metadata: {name: "triage-agent", namespace: "ax-system", labels: {"ax.io/credential": "true"}},
	data: {JOBS_TOKEN: .[0].data.token, XRAY_TOKEN: .[1].data.token, GEMINI_API_KEY: (env.GEMINI_API_KEY | @base64), GITHUB_TOKEN: (env.GITHUB_TOKEN | @base64)}}' |
	k apply --server-side -f -
k apply -f task-access.yaml

if ! ax get task "reflector-$version" >/dev/null 2>&1; then
	docker tag triage-agent:dev $repo
	docker push -q $repo
	image=$(docker inspect $repo --format '{{range .RepoDigests}}{{println .}}{{end}}' | grep "^$repo@") # AX wants the digest
	sed "s|VERSION|$version|; s|IMAGE|$image|; s|\"TEMPORAL\"|\"${TEMPORAL_ADDRESS:-}\"|" task.yaml | ax apply -f -
fi
sed "s|VERSION|$version|; s|\"TEMPORAL\"|\"${TEMPORAL_ADDRESS:-}\"|" watcher.yaml | k -n triage patch deployment triage-agent --patch-file /dev/stdin
k -n triage scale deployment triage-agent --replicas 1
k -n triage rollout status deployment/triage-agent --timeout 5m

# AX keeps tasks forever, and can neither filter by label nor delete a task with its gateway.
for kind in task gateway; do
	for old in $(ax get ${kind}s | awk 'NR > 1 {print $1}'); do
		if [ "${old#*-}" != "$version" ] && ax get $kind "$old" | grep -qx ' *app: triage-agent-reasoner'; then
			ax delete $kind "$old" || echo "$old was not deleted, the next deployment tries again"
		fi
	done
done
