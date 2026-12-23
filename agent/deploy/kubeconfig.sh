#!/bin/sh
# Writes a kubeconfig that holds only the agent's read-only account, valid for 24h.
# Usage: kubeconfig.sh <context> <output file>
set -eu
umask 077
context=$1
out=$2

admin() { kubectl --context "$context" "$@"; }
cluster() { admin config view --raw --minify --flatten -o "jsonpath={.clusters[0].cluster.$1}"; }
set_config() { kubectl --kubeconfig "$out" config "$@" >/dev/null; }

token=$(admin -n triage create token triage-agent --duration 24h)
set_config set "clusters.$context.server" "$(cluster server)"
set_config set "clusters.$context.certificate-authority-data" "$(cluster certificate-authority-data)"
set_config set-credentials triage-agent --token "$token"
set_config set-context "$context" --cluster "$context" --user triage-agent
set_config use-context "$context"
