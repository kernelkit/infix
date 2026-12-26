reachd
======

Probes the targets of each connectivity check and raises the alarm
`connectivity-lost` when none of them answers.  confd writes
`/etc/reachd.conf` from `/system/connectivity-check`, and starts the
daemon when there is a check to run:

```
check "internet" {
    target    = { "192.0.2.1", "default-gateway" }
    interface = "eth0"
    interval  = 10000
    timeout   = 2000
    down      = 3
    up        = 3
}
```

Every `interval` milliseconds reachd sends one ICMP echo request to each
target, this is a probe.  The probe succeeds on the first reply, and
fails if none arrives within `timeout` milliseconds.  With `port = N` in
the check it opens a TCP connection to that port of each target instead,
and the probe succeeds when one is established.  A refused connection is
not a reply.  Failing to send,
because there is no route or no such interface, counts as no reply.  The
alarm is raised after `down` failed probes in a row, and cleared after
`up` successful ones.

An alarm is a marker file, see *Alarms* in `src/yangerd/README.md`.
reachd owns `/run/alarm/active/connectivity-lost`.  The markers survive
a restart of the daemon.  On start, SIGHUP and SIGTERM it removes the
markers of checks that are no longer in the file.

netd reads the markers to withdraw the static routes that follow a
check.  A marker that is purged while its check is down is written again
at the next failed probe.

`default-gateway` is looked up every probe.  It is the gateway of the
default route with the lowest metric, IPv4 before IPv6, on the interface
of the check if it has one.  On a point-to-point link without a gateway
it is the peer address.

Run `reachd -d` in the foreground to follow each probe.
