#!/bin/sh
# Every rule-list that denies exec for all modules, e.g. the factory
# guest-acl, gets to ping, look up names, follow and stop what it started.
# The rules go right before that deny, after any other rule in the list.
# Every rule-list for the operator group gets all of infix-diagnostics.

file=$1
temp=${file}.tmp

jq '
  def denies_exec:
    .action == "deny"
    and ((.["module-name"] // "*") == "*")
    and (has("path") or has("rpc-name") or has("notification-name") | not)
    and ((.["access-operations"] // "*") | . == "*" or (split(" ") | index("exec") != null));

  def missing($rules; $rule):
    if $rules | any(.name == $rule.name) then [] else [$rule] end;

  if .["ietf-netconf-acm:nacm"]?["rule-list"]? then
    .["ietf-netconf-acm:nacm"]["rule-list"] |= map(
      (.rule // []) as $rules |
      ($rules | map(denies_exec) | index(true)) as $deny |
      if $deny != null then
        .rule = $rules[:$deny] + missing($rules; {
          "name": "permit-ping",
          "module-name": "infix-diagnostics",
          "rpc-name": "start-reachability",
          "access-operations": "exec",
          "action": "permit",
          "comment": "Guests can ping."
        }) + missing($rules; {
          "name": "permit-lookup",
          "module-name": "infix-diagnostics",
          "rpc-name": "start-lookup",
          "access-operations": "exec",
          "action": "permit",
          "comment": "Guests can look up names."
        }) + missing($rules; {
          "name": "permit-stop",
          "module-name": "infix-diagnostics",
          "rpc-name": "stop",
          "access-operations": "exec",
          "action": "permit",
          "comment": "Guests can stop what they started."
        }) + missing($rules; {
          "name": "permit-follow",
          "module-name": "ietf-subscribed-notifications",
          "rpc-name": "establish-subscription",
          "access-operations": "exec",
          "action": "permit",
          "comment": "Guests can follow what they started."
        }) + $rules[$deny:]
      elif (.group // []) | index("operator") then
        .rule = $rules + missing($rules; {
          "name": "permit-diagnostics",
          "module-name": "infix-diagnostics",
          "access-operations": "*",
          "action": "permit",
          "comment": "Operators can run every diagnostics tool and see the running sessions."
        })
      else . end)
  else . end
' "$file" > "$temp" && mv "$temp" "$file"
