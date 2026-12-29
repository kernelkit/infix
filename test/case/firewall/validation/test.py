#!/usr/bin/env python3
"""
Firewall Configuration Validation

Verify that firewall configurations the device cannot load are rejected
at commit time:

 - a policy with the name of a zone, or of a built-in zone, and a
   zone with the name of a policy
 - a zone with a reserved name
 - a policy that mixes HOST or ANY with other zones, has HOST on both
   sides, or masquerades traffic to HOST
 - a network or an address set assigned to two zones
 - a port forward without a destination
 - a custom filter for an ICMP type of the other address family

A valid policy must still be accepted afterwards.
"""
import infamy
import infamy.qos as qos


def firewall(config):
    return {"infix-firewall": {"firewall": config}}


def policy(name, ingress, egress, **kwargs):
    return firewall({"policy": [{"name": name, "ingress": ingress,
                                 "egress": egress, **kwargs}]})


def icmp_filter(family, icmp_type):
    return policy("icmp", ["ANY"], ["HOST"], action="continue", custom={
        "filter": [{"name": "icmp", "family": family,
                    "icmp": {"type": icmp_type}}]
    })


def must_reject(target, what, config, reason):
    qos.must_reject(what, target, config, reason, "Validation failed")


with infamy.Test() as test:
    with test.step("Set up topology and attach to target DUT"):
        env = infamy.Env()
        target = env.attach("target", "mgmt")

    with test.step("Configure firewall with zones lan and wan"):
        target.put_config_dicts(firewall({
            "default": "lan",
            "address-set": [{"name": "allowed"}],
            "zone": [
                {"name": "lan", "action": "accept"},
                {"name": "wan", "action": "drop",
                 "network": ["192.0.2.0/24"]}
            ]
        }))

    with test.step("Reject policy named lan, as the zone"):
        must_reject(target, "policy named lan",
                    policy("lan", ["lan"], ["wan"]),
                    "cannot have the same name as a zone")

    with test.step("Reject policy named trusted, as a built-in zone"):
        must_reject(target, "policy named trusted",
                    policy("trusted", ["lan"], ["wan"]),
                    "cannot be used as the name of a policy")

    with test.step("Reject zone named HOST"):
        must_reject(target, "zone named HOST",
                    firewall({"zone": [{"name": "HOST"}]}),
                    "cannot be used as the name of a zone")

    with test.step("Reject zone named allow-host-ipv6, as the built-in policy"):
        must_reject(target, "zone named allow-host-ipv6",
                    firewall({"zone": [{"name": "allow-host-ipv6"}]}),
                    "cannot be used as the name of a zone")

    with test.step("Reject policy with ingress lan and ANY"):
        must_reject(target, "ingress lan and ANY",
                    policy("mixed", ["lan", "ANY"], ["wan"]),
                    "cannot be combined with other ingress zones")

    with test.step("Reject policy with egress wan and HOST"):
        must_reject(target, "egress wan and HOST",
                    policy("mixed", ["lan"], ["wan", "HOST"]),
                    "cannot be combined with other egress zones")

    with test.step("Reject policy from HOST to HOST"):
        must_reject(target, "HOST to HOST",
                    policy("loop", ["HOST"], ["HOST"]),
                    "cannot be both the ingress and the egress zone")

    with test.step("Reject masquerade in policy from lan to HOST"):
        must_reject(target, "masquerade to HOST",
                    policy("nat", ["lan"], ["HOST"], masquerade=True),
                    "Masquerading only applies to forwarded traffic")

    with test.step("Reject network 198.51.100.0/24 in zones dmz and guest"):
        must_reject(target, "network in two zones", firewall({"zone": [
            {"name": "dmz", "network": ["198.51.100.0/24"]},
            {"name": "guest", "network": ["198.51.100.0/24"]}
        ]}), "A network can only be assigned to one firewall zone")

    with test.step("Reject address set allowed in zones dmz and guest"):
        must_reject(target, "address set in two zones", firewall({"zone": [
            {"name": "dmz", "address-set": ["allowed"]},
            {"name": "guest", "address-set": ["allowed"]}
        ]}), "An address set can only be assigned to one firewall zone")

    with test.step("Reject port forward of tcp port 80 without destination"):
        must_reject(target, "port forward without destination", firewall({
            "zone": [{"name": "wan",
                      "port-forward": [{"lower": 80, "proto": "tcp"}]}]
        }), "needs an address or a port to forward to")

    with test.step("Reject IPv4 filter for ICMP type neighbour-solicitation"):
        must_reject(target, "IPv4 filter for an IPv6 type",
                    icmp_filter("ipv4", "neighbour-solicitation"),
                    "only exists in IPv6")

    with test.step("Reject IPv6 filter for ICMP type timestamp-request"):
        must_reject(target, "IPv6 filter for an IPv4 type",
                    icmp_filter("ipv6", "timestamp-request"),
                    "only exists in IPv4")

    with test.step("Accept policy lan-to-wan with masquerade"):
        target.put_config_dicts(policy("lan-to-wan", ["lan"], ["wan"],
                                       action="accept", masquerade=True))

    with test.step("Verify policy lan-to-wan in operational"):
        infamy.util.until(lambda: any(
            p["name"] == "lan-to-wan" for p in
            target.get_data("/infix-firewall:firewall")["firewall"].get("policy", [])),
            attempts=90)

    with test.step("Reject zone named lan-to-wan, as the policy"):
        must_reject(target, "zone named lan-to-wan",
                    firewall({"zone": [{"name": "lan-to-wan"}]}),
                    "cannot have the same name as a zone")

    test.succeed()
