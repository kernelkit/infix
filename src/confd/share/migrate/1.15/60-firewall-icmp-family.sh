#!/bin/sh
# A custom filter in a firewall policy can no longer be for an ICMP type
# that does not exist in its address family, e.g. an IPv4 filter for
# neighbour-solicitation.  Such a filter is removed, it never matched
# anything.

file=$1
temp=${file}.tmp

jq '
  ["address-unreachable", "bad-header", "beyond-scope", "failed-policy",
   "mld2-listener-report", "mld-listener-done", "mld-listener-query",
   "mld-listener-report", "neighbour-advertisement", "neighbour-solicitation",
   "no-route", "packet-too-big", "reject-route", "unknown-header-type",
   "unknown-option"] as $v6

  | ["fragmentation-needed", "host-precedence-violation", "host-prohibited",
     "host-redirect", "host-unknown", "host-unreachable", "ip-header-bad",
     "network-prohibited", "network-redirect", "network-unknown",
     "network-unreachable", "precedence-cutoff", "protocol-unreachable",
     "required-option-missing", "source-quench", "source-route-failed",
     "timestamp-reply", "timestamp-request", "tos-host-redirect",
     "tos-host-unreachable", "tos-network-redirect",
     "tos-network-unreachable"] as $v4

  | def wrong_family:
      .icmp.type as $t
      | $t != null and
        ((.family == "ipv4" and ($v6 | index($t) != null)) or
         (.family == "ipv6" and ($v4 | index($t) != null)));

  if .["infix-firewall:firewall"]?.policy then
    .["infix-firewall:firewall"].policy |= map(
      if .custom.filter then
        .custom.filter |= map(select(wrong_family | not))
        | if .custom.filter == [] then del(.custom) else . end
      else . end)
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
