#!/bin/sh
# A port forward in a firewall zone needs an address or a port to
# forward to.  One with neither is removed, it never forwarded anything.

file=$1
temp=${file}.tmp

jq '
  if .["infix-firewall:firewall"]?.zone then
    .["infix-firewall:firewall"].zone |= map(
      if .["port-forward"] then
        .["port-forward"] |= map(select(.to.addr or .to.port))
        | if .["port-forward"] == [] then del(.["port-forward"]) else . end
      else . end)
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
