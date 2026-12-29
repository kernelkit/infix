#!/bin/sh
# A network or an address set can only be assigned to one firewall zone.
# The first zone that lists it keeps it, it is removed from the others.

file=$1
temp=${file}.tmp

jq '
  def uniq_across(leaf):
    reduce range(length) as $i ({seen: [], zones: .};
      (.zones[$i][leaf] // []) as $mine
      | .seen as $seen
      | if $mine == [] then .
        else
          ($mine | map(select(. as $e | $seen | index($e) | not))) as $keep
          | .seen += $keep
          | if $keep == [] then del(.zones[$i][leaf]) else .zones[$i][leaf] = $keep end
        end)
    | .zones;

  if .["infix-firewall:firewall"]?.zone then
    .["infix-firewall:firewall"].zone |= (uniq_across("network") | uniq_across("address-set"))
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
