#!/bin/sh
# Runs the image triage-agent:dev as an AX task instead of the pod: sh task.sh <name>
# Needs GEMINI_API_KEY and GITHUB_TOKEN in the environment.
set -eu
name=$1
context=kind-${CLUSTER:-lab}
k() { kubectl --context "$context" "$@"; }
ax() { "$HOME/.ax/bin/ax" --context "$context" "$@"; }

if ax get task "$name" >/dev/null 2>&1; then
	echo "the task $name exists, and AX cannot change a task: see the README to replace it" >&2
	exit 1
fi

repo=localhost:5001/triage-agent
docker tag triage-agent:dev $repo
docker push -q $repo
image=$(docker inspect $repo --format '{{range .RepoDigests}}{{println .}}{{end}}' | grep "^$repo@") # AX wants the digest

(cd ../platform && sh xray-agent.sh triage-ax) # a memory of its own
k -n xray get secret agent-triage-ax -o json |
	jq '{apiVersion, kind, metadata: {name: "triage-agent", namespace: "ax-system", labels: {"ax.io/credential": "true"}},
		data: {XRAY_TOKEN: .data.token, GEMINI_API_KEY: (env.GEMINI_API_KEY | @base64), GITHUB_TOKEN: (env.GITHUB_TOKEN | @base64)}}' |
	k apply --server-side -f -
k apply -f task-access.yaml
k -n triage scale deployment triage-agent --replicas 0 # both would do the same work

token=$(k -n triage create token triage-agent --duration 24h) # read-only
ca=$(k config view --raw --minify --flatten -o 'jsonpath={.clusters[0].cluster.certificate-authority-data}')
sed "s|name: NAME|name: $name|;s|IMAGE|$image|; s|CONTEXT|$context|g; s|CA_DATA|$ca|; s|KUBE_TOKEN|$token|" task.yaml | ax apply -f -
ax resume task "$name"
