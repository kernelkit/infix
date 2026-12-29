#!/bin/sh
# Names the firewall cannot load are no longer accepted:
#  - a policy with the name of a zone, or of one of the built-in zones
#    block, drop and trusted, gets -policy appended to its name
#  - a zone named allow-host-ipv6, as the built-in policy, gets -zone
#    appended, and so do the references to it
#  - a zone named HOST or ANY gets -zone appended.  Policies are left
#    alone, in them the two names never meant the zone

file=$1
temp=${file}.tmp

jq '
  def rezone: if . == "allow-host-ipv6" then . + "-zone" else . end;

  if .["infix-firewall:firewall"] then
    .["infix-firewall:firewall"] |= (
      (if .default then .default |= (rezone | if . == "HOST" or . == "ANY" then . + "-zone" else . end) else . end)
      | (if .zone then
           .zone |= map(.name |= (rezone | if . == "HOST" or . == "ANY" then . + "-zone" else . end))
         else . end)
      | ([.zone[]?.name] + ["block", "drop", "trusted"]) as $taken
      | if .policy then
          .policy |= map(
            (.name as $n | if $taken | index($n) then .name += "-policy" else . end)
            | (if .ingress then .ingress |= map(rezone) else . end)
            | (if .egress then .egress |= map(rezone) else . end))
        else . end)
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
