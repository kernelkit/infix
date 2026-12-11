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

Mirror interface `e1` to `e5`:

    admin@example:/> configure
    admin@example:/config/> edit interface e1 mirror
    admin@example:/config/interface/e1/mirror/> set destination e5
    admin@example:/config/interface/e1/mirror/> leave

Copy only the frames `e1` receives:

    admin@example:/config/interface/e1/mirror/> set direction ingress

The direction is `ingress`, `egress` or `both`.  Without one you get
`both`.  `show interface` lists the mirror while it is in effect:

    admin@example:/> show interface e1
    ...
    mirrored to        : e5 (both)
    ...

Remove the mirror when you are done:

    admin@example:/> configure
    admin@example:/config/> delete interface e1 mirror
    admin@example:/config/> leave

A mirror is part of the configuration.  Save it to `startup-config` only
if it should still be there after a reboot.

On a switch port the switch does the copying, so the analyzer also sees
the traffic that never reaches the CPU.  What a switch can mirror
depends on the hardware, for example how many destination ports it
allows.  A mirror the switch cannot do is refused when you leave
configure mode, with a message that says why.

A bridge or link aggregate made up of switch ports cannot be mirrored,
since the switch forwards most of its traffic without the CPU seeing
it.  Mirror its ports instead.

> [!TIP]
> Use a destination interface that carries no other traffic.  Take it
> out of any bridge first, otherwise the analyzer sees the copies mixed
> with the port's own traffic.

### Capturing on the Device

The destination does not have to be a port.  Mirror to a dummy interface
to run `tcpdump` on the device itself, without an external analyzer:

    admin@example:/> configure
    admin@example:/config/> edit interface dummy0
    admin@example:/config/interface/dummy0/> end
    admin@example:/config/> set interface e1 mirror destination dummy0
    admin@example:/config/> leave
    admin@example:/> tcpdump dummy0

On a switch port the switch then sends a copy of every frame to the
CPU.  This loads the CPU, and at high rates it drops frames before
`tcpdump` sees them, so use it for traffic the CPU can keep up with.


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

