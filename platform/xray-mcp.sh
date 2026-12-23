#!/bin/sh
# Calls one MCP tool of x-ray and prints its answer. The token comes on stdin,
# so it is in no command line:
#   ... | sh xray-mcp.sh t/triage recall '{"query": "broken"}'
set -eu
token=$(cat)

# post <JSON> [curl options]
post() {
	body=$1
	shift
	printf 'Authorization: Bearer %s' "$token" | curl -sS --fail --max-time 30 -H @- \
		-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
		-d "$body" "$@" "http://xray.localhost/mcp/$endpoint"
}

endpoint=$1
session=$(post '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"xray-mcp.sh","version":"1"}}}' \
	-o /dev/null -w '%header{mcp-session-id}')
answer=$(post "$(jq -cn --arg tool "$2" --argjson args "$3" \
	'{jsonrpc: "2.0", id: 2, method: "tools/call", params: {name: $tool, arguments: $args}}')" -H "Mcp-Session-Id: $session")
printf '%s\n' "$answer" | sed 's/^data: //' |
	jq -Rr 'fromjson? | if .error or .result.isError then tojson | halt_error else .result.content[].text end'
