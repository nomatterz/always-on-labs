#!/bin/sh
# Gives an agent its own tenant in x-ray and keeps its token in the Secret
# agent-<name>: sh xray-agent.sh <name>
set -eu
name=$1
k() { kubectl --context "kind-${CLUSTER:-lab}" -n xray "$@"; }
save() { k create secret generic "$1" --from-file=token=/dev/stdin; }
admin() { k get secret admin -o jsonpath='{.data.token}' | base64 -d | sh xray-mcp.sh admin "$@"; }

if k get secret "agent-$name" >/dev/null 2>&1; then exit; fi

# x-ray prints the token of its admin once, in the log of its first start.
if ! k get secret admin >/dev/null 2>&1; then
	token=$(k logs deploy/xray -c xray | grep -oE 'xat_[A-Za-z0-9_-]+' | head -1)
	[ -n "$token" ] || { echo "no admin token in the log of x-ray" >&2; exit 1; }
	printf %s "$token" | save admin
fi

admin tenant_create "{\"tenant\": \"$name\"}" || true # it may exist from a run that stopped here
token=$(admin agent_create "{\"agent\": \"$name\", \"tenants\": \"$name\"}" | jq -r .token)
[ -n "$token" ] || exit 1
printf %s "$token" | save "agent-$name"
