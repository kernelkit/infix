# Network Monitoring

`tcpdump` is useful tool for analyzing and diagnosing network problems.
This document presents the limited feature set that exposed is in the
CLI.  Administrator level users with shell access can use the full
feature set, and is not described here.

The following section is useful for understanding how to use the tool.
A section called [Examples](#examples) follows that, which may be what
you want to scroll down to.


## Hardware Overview

Using `tcpdump` effectively requires an understanding of how the
underlying hardware works.  For a standard PC, or common single-board
computers (SBC), the network cards (NICs) are usually connected directly
to the CPU.

                          .---------.
                          |         +-- eth0
                          |   CPU   |
                          |         +-- eth1
                          '---------'

In this setup it is evident that traffic coming in on either eth0 or
eth1 reach the CPU, i.e., running `tcpdump eth0` captures all traffic.

However, on other types of networking hardware, e.g., dedicated switch
core setups depicted below, the flow of network traffic will likely
*not* pass through the CPU.  This depends of course on how the switch is
set up, for instance if routing between all ports is enabled, each flow
will reach the CPU, but in a plain switching setup it will not.

                          .---------.
                          |         |
                          |   CPU   |
                          |         |
                          '----+----'
                               |
                               |
                    .----------+---------.
                    |                    |
                 ---+                    +---
                E1  |         SC         |  E3
                 ---+                    +---
                E2  |                    |  E4
                    '--+--+--+--+--+--+--'
                       |  |  |  |  |  |
                      E5 E6 E7 E8 E9 E10

So, running `tcpdump e1` in a switching setup, inside the CPU, the only
traffic that will be captured is traffic ingressing port E1 destined for
the CPU itself.  To analyze traffic going through the switch, you need
something called *port mirroring*, or *port monitoring*, i.e., setting
up the switch core to mirror traffic ingressing and/or egressing a set
of ports to another port.  On this *monitor port* you can then run your
tcpdump, which means you need an external device (laptop).  See [Port
Mirroring](#port-mirroring) below.

If only "proof of life" is required, then sometimes port counters, also
called *RMON counters*, can be very useful too.  Seeing counters of a
particular type increment means traffic is ingressing or egressing.


## Port Mirroring

A mirror copies the frames an interface receives, sends, or both, to
another interface.  Connect the analyzer, e.g., a laptop running
Wireshark, to that interface.

Start mirroring interface `e1` to `e5`:

    admin@example:/> mirror start e1 e5

Copy only the frames `e1` receives:

    admin@example:/> mirror start e1 e5 ingress

The direction is `ingress`, `egress` or `both`.  Without one you get
`both`.  Starting a mirror on an interface that already has one replaces
it.  `show interface` lists an active mirror:

    admin@example:/> show interface e1
    ...
    mirrored to        : e5 (both)
    ...

Stop the mirror:

    admin@example:/> mirror stop e1

A mirror is not part of the configuration, so it is not saved and a
reboot removes it.  Only an administrator can start and stop one.

On a switch port the switch does the copying, so the analyzer also sees
the traffic that never reaches the CPU.  What a switch can mirror
depends on the hardware, for example how many destination ports it
allows.  When the switch cannot do what you ask, the command fails and
says why.

> [!TIP]
> Use a destination interface that carries no other traffic.  Take it
> out of any bridge first, otherwise the analyzer sees the copies mixed
> with the port's own traffic.

### Capturing on the Device

The destination does not have to be a port.  Mirror to a dummy interface
to run `tcpdump` on the device itself, without an external analyzer.
Create the interface first:

    admin@example:/> configure
    admin@example:/config/> edit interface dummy0
    admin@example:/config/interface/dummy0/> leave

Then mirror to it and capture:

    admin@example:/> mirror start e1 dummy0
    admin@example:/> tcpdump dummy0

On a switch port the switch then sends a copy of every frame to the
CPU.  This loads the CPU, and at high rates it drops frames before
`tcpdump` sees them, so use it for traffic the CPU can keep up with.

Over NETCONF and RESTCONF, use the `start` and `stop` actions in the
`mirror` container of the interface, see the *infix-interfaces* YANG
model.


## Examples

Listen to all traffic on an interface:

    admin@example:/> tcpdump e1

Listen to only ping traffic:

    admin@example:/> tcpdump e1 expression icmp

Listen to traffic on a given port:

    admin@example:/> tcpdump e1 expression "port 80"

Wait for one ping only:

    admin@example:/> tcpdump e1 count 1 expression icmp

Very verbose output:

    admin@example:/> tcpdump e1 verbose

