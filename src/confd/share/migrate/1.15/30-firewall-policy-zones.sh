#!/bin/sh
# The ingress and egress zones of a firewall policy are either regular
# zones, HOST or ANY, never a mix, so:
#  - zones listed together with ANY are dropped, ANY covers them
#  - a policy with HOST among other zones is split in two, the new one
#    for HOST only, with -host appended to its name
#  - a policy from HOST to HOST is removed, no traffic matches it
#  - masquerade is removed from a policy to or from HOST

file=$1
temp=${file}.tmp

jq '
  def only_any(side):
    if (.[side] // []) | (index("ANY") != null and length > 1) then .[side] = ["ANY"] else . end;

  def split_host(side):
    if (.[side] // []) | (index("HOST") != null and length > 1) then
      (.[side] -= ["HOST"]), (.name += "-host" | .[side] = ["HOST"])
    else . end;

  if .["infix-firewall:firewall"]?.policy then
    .["infix-firewall:firewall"].policy |= [
      .[]
      | only_any("ingress") | only_any("egress")
      | split_host("ingress") | split_host("egress")
      | select((.ingress == ["HOST"] and .egress == ["HOST"]) | not)
      | if .ingress == ["HOST"] or .egress == ["HOST"] then del(.masquerade) else . end ]
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
