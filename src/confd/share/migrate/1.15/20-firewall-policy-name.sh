#!/bin/sh
# A firewall policy can no longer have the same name as a zone.  Such a
# policy gets -policy appended to its name.

file=$1
temp=${file}.tmp

jq '
  if .["infix-firewall:firewall"]?.policy then
    [.["infix-firewall:firewall"].zone[]?.name] as $zones
    | .["infix-firewall:firewall"].policy |= map(
        .name as $n | if $zones | index($n) then .name += "-policy" else . end)
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
