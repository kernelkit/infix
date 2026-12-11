<b>Quality of Service</b>
==================

On occasion, most networks will experience congestion due to some
extraordinary load being placed upon it.  If the load is transient,
switches and routers may be able to absorb such bursts of traffic by
queuing packets in internal memories.  However, if the load is sustained
over long periods of time, queues will fill up and packets will start to
be dropped.  When such situations arise, it is the job of the network's
Quality of Service (QoS) policy to define _which_ packets to drop and
which ones to prioritize, such that critical services remain operational.

QoS is configured per interface, under `/interfaces/interface[name='eth0']/qos/`.
Every interface type is accepted; what the hardware can offload varies
and is reported back in the operational datastore, see [Hardware
Offload](#hardware-offload).

Most of this only matters when a port has more to send than it can
carry.  The settings on this page, and the two shapers on the
[TSN](tsn.md) page, each answer a different need:

| Need                                                   | Mechanism             | Described in                                 |
|--------------------------------------------------------|-----------------------|----------------------------------------------|
| Important traffic goes first on a busy port            | Strict priority       | [Traffic Classes](#traffic-classes-and-transmission-selection) |
| Kinds of traffic share a busy port, none is starved    | Weighted sharing      | [Traffic Classes](#traffic-classes-and-transmission-selection) |
| A port sends no more than the link beyond it can take  | Egress shaper         | [Egress Shaper](#egress-shaper)              |
| A stream gets its bandwidth, and no more               | Credit-based shaper   | [TSN](tsn.md#credit-based-shaper)            |
| Traffic gets the port at set times, in every cycle     | Time-aware shaper     | [TSN](tsn.md#time-aware-shaper)              |
/// table-caption
What each QoS mechanism is for.
///

The terms used are explained in [Terminology](#terminology), at the end
of the page.


## Getting Started

Four common tasks, each a few lines.  The sections after this one
describe every setting.  In the WebUI the same settings are on
*Configure > QoS*, per port or in a profile shared by several ports.

**Give voice priority on a port facing hosts.**  Hosts mark their
traffic with a DSCP, e.g. EF for voice.  Trusting the DSCP on the port
gives voice priority 5, and writing the priority into the VLAN tag lets
the switches beyond keep it.  Nothing more is needed: every port
serves higher priorities first by default.

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1 qos</b>
admin@example:/config/interface/…/qos/> <b>set ingress trust dscp</b>
admin@example:/config/interface/…/qos/> <b>set egress remark pcp from-priority</b>
admin@example:/config/interface/…/qos/> <b>leave</b>
</code></pre>

**Let ordinary and background traffic share an uplink.**  Background
traffic, priority 1, is meant to yield to ordinary traffic, priority 0,
so on a port with eight traffic classes it waits in the lowest class, 0,
and ordinary traffic in class 1, see [Defaults](#defaults).  With
weights of 80 and 20 percent, background traffic keeps a fifth of a busy
port and ordinary traffic the rest.  The classes above stay strict:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e10 qos egress</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 1 algorithm enhanced-transmission-selection</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 1 bandwidth 80</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 0 algorithm enhanced-transmission-selection</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 0 bandwidth 20</b>
admin@example:/config/interface/…/egress/> <b>leave</b>
</code></pre>

**Hold a port to the rate of the link beyond it.**  A port on a
1 Gbps link toward a 10 Mbps radio or leased line fills the far end's
queue, where nothing knows what is important.  Shaping the port keeps
the queue, and the decision, here:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e10 qos</b>
admin@example:/config/interface/…/qos/> <b>set egress-shaper rate 10M</b>
admin@example:/config/interface/…/qos/> <b>leave</b>
</code></pre>

**Reserve bandwidth for a stream, or give traffic the port at set
times.**  These are the shapers of Time-Sensitive Networking, see
[TSN](tsn.md).


## The Pipeline

![QoS pipeline](img/qos-pipeline.svg){ width=460 }
/// figure-caption
The QoS pipeline: ingress climbs to forwarding, egress descends to the wire.
///

A frame passes six stages, three on the port it arrives on and three on
the port it leaves by:

1. **Classify** assigns the priority from the PCP of the VLAN tag or the
   DSCP of the IP header, depending on what the port trusts.  Frames
   matching neither get the port's default priority.
2. **Match flows** may override the classification for traffic picked out
   by, e.g., source address and port.
3. **Police and gate** limits the rate of a port, of broadcast and
   multicast, or of an individual stream.
4. **Map to traffic class** on the egress port binds the eight priorities
   to the port's traffic classes.
5. **Transmission selection** decides which class transmits next.
6. **Egress processing** rewrites PCP and DSCP from the priority and caps
   the port rate.

Stages 1, 4, 5 and 6 are configurable and described below.  Stages 2
and 3 have no settings under `qos`.


## Ingress Classification

Configured under `qos ingress`:

| Setting            | Description                                    |
|--------------------|------------------------------------------------|
| `trust`            | Fields to classify by, in order, default `pcp` |
| `default-priority` | Priority when no trusted field matches         |
| `pcp-map`          | PCP to priority, preset or custom table        |
| `dscp-map`         | DSCP to priority, preset or custom table       |
/// table-caption
Ingress classification settings.
///

The first trusted field that yields a result wins, and a field only
yields a result for frames that carry it.  So the five `trust` values
differ on frames that have one field but not the other:

| Frame \ trust   | `pcp`   | `pcp-dscp` | `dscp`  | `dscp-pcp` | `none`  |
|-----------------|---------|------------|---------|------------|---------|
| Tagged IP       | PCP     | PCP        | DSCP    | DSCP       | default |
| Tagged, not IP  | PCP     | PCP        | default | PCP        | default |
| Untagged IP     | default | DSCP       | DSCP    | DSCP       | default |
| Untagged, other | default | default    | default | default    | default |
/// table-caption
Which field sets the priority, per frame type and trust setting.
///

"default" is `default-priority`, 0 unless set.  The default `trust` is
`pcp`: a bridge trusts the tag, as IEEE 802.1Q has it, and classification
is on out of the box for tagged traffic.

The usual arrangement classifies once, where traffic enters the network:
edge ports are set to `dscp-pcp` or `dscp` and remark both fields from
the result, see [Egress Remarking](#egress-remarking).  Every switch
behind them keeps the default and carries the edge's decision through.

A custom `pcp-map` is keyed by PCP and DEI.  A custom `dscp-map` is keyed
by DSCP with a `trusted` flag per entry, so individual codepoints can be
trusted while the rest fall through to the default priority.

### Presets

| Preset | Map  | Mapping                                          |
|--------|------|--------------------------------------------------|
| `ieee` | PCP  | 802.1Q default decoding, PCP _n_ to priority _n_ |
| `ietf` | DSCP | RFC 4594 service classes                         |
| `msb`  | DSCP | Top three bits of the DSCP, CS_n_ to _n_         |
/// table-caption
Classification presets.
///

Both maps default to their first preset.  The `ietf` preset follows the
RFC 4594 service classes[^5]; codepoints not listed fall through to the
default priority:

| Service class                   | DSCP       | ⇒ | Priority |
|---------------------------------|------------|---|---------:|
| Network control                 | CS6, CS7   | ⇒ | 6, 7     |
| Telephony, signaling            | EF, CS5    | ⇒ | 5        |
| Real-time and conferencing      | CS4, AF4x  | ⇒ | 4        |
| Streaming and broadcast video   | CS3, AF3x  | ⇒ | 3        |
| Low-latency data, OAM           | CS2, AF2x  | ⇒ | 2        |
| High-throughput, low-priority   | CS1, AF1x  | ⇒ | 1        |
| Standard                        | CS0        | ⇒ | 0        |
/// table-caption
The `ietf` DSCP preset.
///

### Examples

A trunk port trusting DSCP first, then PCP, with the standard maps:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1 qos ingress</b>
admin@example:/config/interface/…/ingress/> <b>set trust dscp-pcp</b>
admin@example:/config/interface/…/ingress/> <b>set default-priority 0</b>
admin@example:/config/interface/…/ingress/> <b>set dscp-map preset ietf</b>
admin@example:/config/interface/…/ingress/> <b>set pcp-map preset ieee</b>
admin@example:/config/interface/…/ingress/> <b>leave</b>
</code></pre>

An access port that trusts only EF (46) and AF31 (26) and gives
everything else the port default:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e2 qos ingress</b>
admin@example:/config/interface/…/ingress/> <b>set trust dscp</b>
admin@example:/config/interface/…/ingress/> <b>set default-priority 0</b>
admin@example:/config/interface/…/ingress/> <b>set dscp-map entry 46 priority 5</b>
admin@example:/config/interface/…/ingress/> <b>set dscp-map entry 26 priority 3</b>
admin@example:/config/interface/…/ingress/> <b>leave</b>
</code></pre>

Which trust orders a port accepts is hardware dependent and listed in
`qos capabilities supported-trust-order`.  An order the port cannot
honour is rejected.  On ports whose driver has no ingress classification
support the same rules are applied by the kernel to the traffic it
forwards, see [Hardware Offload](#hardware-offload).


## Traffic Classes and Transmission Selection

Configured under `qos egress`:

| Setting                      | Description                          |
|------------------------------|--------------------------------------|
| `preset`                     | `ieee` (default) or `ieee-sr`        |
| `priority0` .. `priority7`   | Custom traffic class per priority    |
| `traffic-class ID algorithm` | Transmission selection algorithm     |
| `traffic-class ID bandwidth` | Share of a weighted class, percent   |
/// table-caption
Traffic class settings.
///

A traffic class is a queue on the port a frame leaves by.  The
`traffic-class-table` says which class a frame of each priority waits
in, and the `traffic-class` list how the port chooses the class to send
from next.  The table only decides the queue: the frame keeps its
priority, and with it the PCP and DSCP it leaves with.

The first two settings live under `traffic-class-table`.  The number of
classes is not configuration: a port has one class per transmit queue,
at most eight, and a single-queue port has no queue structure to respect
and gets all eight.  The count is reported as `max-traffic-classes` and
picks the column of the preset.  The mapping is a preset, `ieee` for an
ordinary bridge or `ieee-sr` for ports carrying reserved streams, both
described below, or a custom table where an unset priority falls back to
the `ieee` value.  With eight classes the `ieee` preset puts every
priority in the class of its own number, except that priorities 0 and 1
trade places.

The table is set per port, but most switches hold one for all their
ports, see [Hardware Offload](#hardware-offload).  Give the ports of a
switch the same table, e.g. with a [profile](#profiles).

The algorithm is `strict-priority` (default) or
`enhanced-transmission-selection`, the latter sharing what the strict
classes leave in proportion to `bandwidth`, a percentage the weighted
classes of a port sum to 100 with.  The scheduler is work-conserving, so
the shares are relative and a class that has nothing to send lends its
share to the others.

Strict-priority classes must be the highest-numbered ones, with the
weighted classes below them; other layouts are rejected.

The algorithms only make a difference when a port has more to send than
it can carry:

- Strict-priority classes are served highest first.  A class with
  enough traffic takes the whole port and starves every class below
  it, so strict priority suits traffic of bounded volume, e.g. network
  control and voice.
- Weighted classes divide what the strict classes leave.  With shares
  of 67 and 33 percent and both classes loaded, one gets two thirds and
  the other one third, however much either offers.
- Frames of one class share one queue and leave in the order they
  came.  When the queue is full the port drops what arrives, whichever
  flow it belongs to, so flows that must not crowd each other out need
  classes of their own.

Two flows that each offer 80 percent of what the port can send, first
at one priority and then with one above the other:

![Strict priority on a full port](img/qos-strict-priority.svg){ width=600 }
/// figure-caption
Strict priority: the higher class is served first, whatever that leaves.
///

The same two flows in two weighted classes:

![Weighted sharing on a full port](img/qos-weighted-sharing.svg){ width=600 }
/// figure-caption
Weighted sharing: the split follows the weights.
///

And a strict class above two weighted ones, the usual combination:

![Strict priority above weighted sharing](img/qos-mixed-selection.svg){ width=600 }
/// figure-caption
The strict class is served first, the weighted classes divide the rest 2:1.
///

A port with four queues, the top two classes strict, the bottom two
sharing what is left in a 2:1 ratio.  No map is set, so the `ieee`
preset supplies Table 8-5's four-class column, `0 0 1 1 2 2 3 3`:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1 qos egress</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 3 algorithm strict-priority</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 2 algorithm strict-priority</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 1 algorithm enhanced-transmission-selection</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 1 bandwidth 67</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 0 algorithm enhanced-transmission-selection</b>
admin@example:/config/interface/…/egress/> <b>set traffic-class 0 bandwidth 33</b>
admin@example:/config/interface/…/egress/> <b>leave</b>
</code></pre>


### Egress Shaper

A port can be held below its link speed with one token bucket on the
whole port, configured under `qos egress-shaper`.  `rate` is the
sustained rate in bits per second, here 10M for 10000000, and `burst` how many bytes may leave
at once from a full bucket; left unset, the burst covers ten
milliseconds at the configured rate, never less than one maximum-size
frame.  The bucket sits above the traffic classes: it bounds what the
port sends in total, and transmission selection decides which class
gets the bounded rate.

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1 qos</b>
admin@example:/config/interface/…/qos/> <b>set egress-shaper rate 10M</b>
admin@example:/config/interface/…/qos/> <b>leave</b>
</code></pre>

On a port without offload the shaper applies to the frames the CPU
sends.  Where the driver takes the bucket it applies to the frames the
fabric forwards as well, and `offload` under `capabilities` then lists
`egress-shaper`.


### Egress Remarking

Configured under `qos egress remark`, both leaves default to `none`:

| Setting | Description                                      |
|---------|--------------------------------------------------|
| `pcp`   | `from-priority` writes PCP on transmit           |
| `dscp`  | `from-priority` writes DSCP on transmit          |
/// table-caption
Remarking settings.
///

PCP is set to the priority with DEI cleared, DSCP to the class selector
with the same number, CS0 to CS7.  Together with a trust order on the
receiving port, a downstream device then sees this device's
classification rather than the sender's marking.  With `none` nothing is
rewritten by configuration, and what a tagged frame leaves with depends
on the path it took: frames the kernel forwards keep the PCP they
arrived with, while a switch fabric encodes the PCP from the frame's
priority, as an IEEE 802.1Q bridge does[^12].  With the default
`pcp-map` the two are the same.  To remark both fields from the
priority:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1 qos egress remark</b>
admin@example:/config/interface/…/remark/> <b>set pcp from-priority</b>
admin@example:/config/interface/…/remark/> <b>set dscp from-priority</b>
admin@example:/config/interface/…/remark/> <b>leave</b>
</code></pre>

Remarking uses the same driver support as ingress classification, see
[Hardware Offload](#hardware-offload).  Without it, DSCP is rewritten by
the kernel for the traffic it forwards.  PCP is not: the kernel cannot
change a tag's priority without also setting its VLAN ID, so on a port
without driver support, PCP follows priority only where the tag is
created, on VLAN interfaces with `egress-qos pcp from-priority`, see
[VLAN Interfaces](#vlan-interfaces).


### Defaults

An interface without `qos` configuration is fully specified by the
defaults, and every physical port runs them from boot: trust PCP with
the `ieee` preset, default priority 0 for untagged frames, one traffic
class per queue with the `ieee` preset, IEEE 802.1Q-2022 Table 8-5, the
standard's recommendation for ordinary bridges, and strict priority
throughout.  Columns are the number of traffic classes on the port:

| Priority \ #TC | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|:---------------|--:|--:|--:|--:|--:|--:|--:|
| 0              | 0 | 0 | 0 | 0 | 1 | 1 | 1 |
| 1              | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| 2              | 0 | 0 | 1 | 1 | 2 | 2 | 2 |
| 3              | 0 | 0 | 1 | 1 | 2 | 3 | 3 |
| 4              | 1 | 1 | 2 | 2 | 3 | 4 | 4 |
| 5              | 1 | 1 | 2 | 2 | 3 | 4 | 5 |
| 6              | 1 | 2 | 3 | 3 | 4 | 5 | 6 |
| 7              | 1 | 2 | 3 | 4 | 5 | 6 | 7 |
/// table-caption
IEEE 802.1Q-2022 Table 8-5, recommended priority to traffic class mappings.
///

The factory configuration carries no `qos` settings; removing a port's
`qos` container returns it to these defaults.  Virtual interfaces,
bridges, VLANs and the like, get a pipeline only when configured.


### Stream Reservation Layout

The `ieee-sr` preset is IEEE 802.1Q-2022 Table 34-1, the recommended
mapping for ports carrying reserved streams.  The SR classes, priority 3
(class A) and priority 2 (class B), map to the _highest_ traffic classes
so they outrank everything else at transmission selection, with best
effort below:

| Priority \ #TC | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|:---------------|--:|--:|--:|--:|--:|--:|--:|
| 0              | 0 | 0 | 0 | 0 | 0 | 0 | 1 |
| 1              | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| 2 (SR B)       | 1 | 1 | 2 | 3 | 4 | 5 | 6 |
| 3 (SR A)       | 1 | 2 | 3 | 4 | 5 | 6 | 7 |
| 4              | 0 | 0 | 1 | 1 | 1 | 1 | 2 |
| 5              | 0 | 0 | 1 | 1 | 1 | 2 | 3 |
| 6              | 0 | 0 | 1 | 2 | 2 | 3 | 4 |
| 7              | 0 | 0 | 1 | 2 | 3 | 4 | 5 |
/// table-caption
IEEE 802.1Q-2022 Table 34-1, priority to traffic class mappings with SR classes.
///

Apply it on ports where reserved streams are expected:

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1 qos egress traffic-class-table</b>
admin@example:/config/interface/…/traffic-class-table/> <b>set preset ieee-sr</b>
admin@example:/config/interface/…/traffic-class-table/> <b>leave</b>
</code></pre>


### Shapers for Time-Sensitive Traffic

A traffic class can also reserve bandwidth with a credit-based shaper,
and a port can open each class's gate by a timetable with the
time-aware shaper.  Both are described on the [TSN](tsn.md) page.


## Profiles

Ports in the same role share their classification and traffic class
settings, and a switch with many such ports would repeat them per
port.  A profile holds one port's `ingress` and `egress` settings under
a name, defined once as a `qos-profile` under `system`, and a port
references it instead of carrying the settings inline:

<pre class="cli"><code>admin@example:/config/> <b>edit system qos-profile access</b>
admin@example:/config/system/…/access/> <b>set ingress trust dscp-pcp</b>
admin@example:/config/system/…/access/> <b>set egress remark dscp from-priority</b>
admin@example:/config/system/…/access/> <b>leave</b>
admin@example:/> <b>configure</b>
admin@example:/config/> <b>set interface e3 qos profile access</b>
admin@example:/config/> <b>set interface e4 qos profile access</b>
admin@example:/config/> <b>leave</b>
</code></pre>

A port holds either a profile reference or inline settings, never
both: setting one replaces the other.  A profile has no effect until a
port references it, and a profile that ports still reference cannot be
deleted.  Changing a profile applies the change on every port that
references it.  The profile is validated against each port it is
applied to, so a class table that reaches beyond a port's traffic
classes is rejected with the port and the profile named.

What stays on the port is what follows the link rather than the role:
the `egress-shaper`, the credit-based shaper reservations and the gate
control list.  The operational datastore shows the profile a port
runs as `qos active-profile`, and `show qos` lists it for every port,
see [Checking the Result](#checking-the-result).

### Profiles for Common Port Roles

Three profiles cover the common port roles, each setting only what the
role changes from the defaults.  The WebUI offers the first two as
templates when adding a profile, and sets up ports for reserved
streams with *Reserve bandwidth* on its TSN page; either way the
result is an ordinary profile, to be changed as the network needs.

A *trunk* port between switches classifies by the PCP of tagged frames and
uses the IEEE 802.1Q traffic classes, which are the defaults.  The
profile names the role, so its ports can be changed together later:

<pre class="cli"><code>admin@example:/config/> <b>edit system qos-profile trunk</b>
admin@example:/config/system/…/trunk/> <b>set description "Port between switches."</b>
admin@example:/config/system/…/trunk/> <b>leave</b>
</code></pre>

An *edge* port facing hosts classifies by DSCP, which survives
routing, and writes the resulting priority into the PCP so the tagged
links beyond keep it:

<pre class="cli"><code>admin@example:/config/> <b>edit system qos-profile edge</b>
admin@example:/config/system/…/edge/> <b>set ingress trust dscp</b>
admin@example:/config/system/…/edge/> <b>set egress remark pcp from-priority</b>
admin@example:/config/system/…/edge/> <b>leave</b>
</code></pre>

A *stream reservation* port puts SR classes A and B on the two highest
traffic classes, the layout of [Stream Reservation
Layout](#stream-reservation-layout).  This profile carries the layout
only.  To shape the SR classes, set their `algorithm` to
`credit-based-shaper` in the profile, see [TSN](tsn.md#credit-based-shaper), and give every port that uses it
a reservation per shaped class; a shaped class without one is
rejected.

<pre class="cli"><code>admin@example:/config/> <b>edit system qos-profile stream-reservation</b>
admin@example:/config/system/…/stream-reservation/> <b>set egress traffic-class-table preset ieee-sr</b>
admin@example:/config/system/…/stream-reservation/> <b>leave</b>
</code></pre>


## Checking the Result

`show qos` lists every port with the profile it runs, what it
classifies on, its shaper, reservations and gate schedule, and the
stages its switch hardware runs.  A glance down the `PROFILE` column
tells whether all ports of a role got the profile they should have:

<pre class="cli"><code>admin@example:/> <b>show qos</b>
<span class="header">PORT  PROFILE  TRUST       SHAPER  RESERVED  SCHEDULE  HARDWARE OFFLOAD      </span>
e1             pcp                                     classify select
e2             pcp       100 Mbps                      classify shaper select
e3    access   dscp-pcp                                classify remark select
e4    access   dscp-pcp                                classify remark select
</code></pre>

The details of one port are part of `show interface`:

<pre class="cli"><code>admin@example:/> <b>show interface e3</b>
…
<b>Quality of Service</b>
profile            : access
trust              : dscp-pcp
default priority   : 0
remark             : dscp from-priority
hardware offload   : classification, remarking, transmission-selection
available offload  : egress-shaper, credit-based-shaper, time-aware-shaper

<span class="header">CLASS  PRIORITIES  ALGORITHM        SHARE  RESERVED</span>
    7  7           strict-priority
    6  6           strict-priority
    5  5           strict-priority
    4  4           strict-priority
    3  3           strict-priority
    2  2           strict-priority
    1  0           strict-priority
    0  1           strict-priority
</code></pre>

On a port that keeps counters per traffic class the table has a `SENT`
column as well, the frames each class has sent, and a `DROPPED` column
where the port counts those.  They are read from the port when the
command runs.  The `get-statistics` action under the port's `qos`
returns the same counters over [RESTCONF](scripting-restconf.md) and
NETCONF.

Everything shown is read back from the port, from the switch hardware
where it does the work and from the kernel elsewhere.  It is what the
port runs, which for a port on a profile is the profile's settings.
`hardware offload` lists the stages the switch hardware runs with the
current configuration, and `available offload` those it could run but
that are not configured.  A stage that is configured but in neither
list runs in the kernel instead, and then only for the traffic the CPU
handles, see [Hardware Offload](#hardware-offload).  A port with
reservations or a gate schedule shows those too.

The same data is in the operational datastore, under
`/interfaces/interface[name='e3']/qos/`, for
[RESTCONF](scripting-restconf.md) and NETCONF, and the WebUI shows it
per port on its QoS page.  From the shell, `copy` prints it as JSON:

<pre class="cli"><code>admin@example:~$ <b>copy operational -x "/interfaces/interface[name='e3']/qos"</b>
</code></pre>


## VLAN Interfaces

For VLAN interfaces, the system supports mapping the PCP to internal
priority on ingress, and the reverse on egress.  This is separate from
the `qos` settings above, which on a VLAN interface govern only its
traffic classes.

![VLAN priority mapping](img/qos-vlan-iface.svg){ width=600 }
/// figure-caption
Ingress and egress priority mapping for VLAN interfaces.
///

These `ingress-qos` and `egress-qos` settings are done per VLAN, both
defaulting to '0'.  The example below shows how to keep the PCP priority
for packets being routed between two VLAN interfaces.

<pre class="cli"><code>admin@example:/config/> <b>edit interface e1.10</b>
admin@example:/config/interface/e1.10/> <b>set vlan ingress-qos priority from-pcp</b>
admin@example:/config/interface/e1.10/> <b>up</b>
admin@example:/config/> <b>edit interface e1.20</b>
admin@example:/config/interface/e1.20/> <b>set vlan egress-qos pcp from-priority</b>
admin@example:/config/interface/e1.20/> <b>leave</b>
admin@example:/>
</code></pre>


## Software Forwarded Traffic

For packets which are processed by a CPU, i.e. typically routed traffic,
and bridged traffic between interfaces that do not belong to the same
hardware switching domain, the traffic class table and transmission
selection above apply in software.  For classification and marking
beyond what the `qos` settings offer, an [nftables container][nft] can
be used to define a QoS policy.

The picture below shows a packet flow subject to both: classified and
queued by the switch fabric on the way in and out, and carrying its
priority through the VLAN interfaces and a container with a traffic
control policy in between.

![Hardware and software QoS](img/qos-complex.svg){ width=600 }
/// figure-caption
Hardware and software QoS handling.
///


## Hardware Offload

The system runs on a wide range of hardware, and offload is best effort.
The same configuration is accepted everywhere; where it ends up differs.
On a switch, frames forwarded between ports never pass the CPU, so a
stage has to run in the switch hardware to apply to them:

| Stage                  | Marvell LinkStreet | Microchip LAN966x | Microchip LAN969x | MediaTek MT7531 | Other ports |
|------------------------|:------------------:|:-----------------:|:-----------------:|:---------------:|:-----------:|
| Classification         | hardware           | hardware          | hardware          | hardware        | kernel      |
| Remarking              | hardware           | hardware          | hardware          | hardware        | kernel, DSCP only |
| Transmission selection | hardware           | hardware          | hardware          | hardware        | kernel      |
| Egress shaper          | hardware           | hardware          | hardware          | hardware        | kernel      |
| Credit-based shaper    | refused            | refused           | hardware          | refused         | kernel      |
| Time-aware shaper      | refused            | refused           | hardware          | refused         | kernel      |
/// table-caption
Where each QoS stage runs.  "Kernel" covers the traffic the CPU handles.
///

The two shapers are refused on a switch port that cannot run them in
hardware, since the kernel would only shape the few frames the CPU
sends.

A port without a switch behind it, e.g. on a router board, runs every
stage in the kernel, which there is all of its traffic.  The details
per switch family follow below.  Each port reports where it stands
under `qos capabilities`:

| Capability              | Description                                     |
|-------------------------|-------------------------------------------------|
| `max-traffic-classes`   | Traffic classes on the port, eight unless shown |
| `supported-trust-order` | `trust` values the driver accepts               |
| `supported-offload`     | Stages the port's switch fabric can run         |
| `offload`               | Stages the driver runs in hardware right now    |
/// table-caption
QoS capabilities a port reports.
///

`supported-trust-order` and `supported-offload` describe the switch
the port belongs to and are absent on a port without one.
`supported-offload` and `offload` both list from `classification`,
`remarking`, `transmission-selection`, `egress-shaper`,
`credit-based-shaper` and `time-aware-shaper`:
`supported-offload` what the fabric can run, `offload` what the driver
has taken with the current configuration.  A supported stage missing
from `offload` fell back to the kernel, e.g. a traffic class table the
fabric cannot carry; a stage not supported always runs there.

A switch chooses the queue of a frame when the frame arrives, from the
priority it has just classified, before the frame reaches the port it
leaves by.  Most switches therefore keep one traffic class table for
all their ports, and a port whose own table differs from it is not
offloaded.  Only a switch that looks the queue up again per egress port,
like the LAN969x below, honours a table of its own on each port.

Each feature maps to one Linux mechanism, and whether it reaches the
hardware depends on the driver implementing the matching hook:

| Feature                | Linux tool     | Driver hook             | Fallback              |
|------------------------|----------------|-------------------------|-----------------------|
| Ingress classification | `dcb app`      | `dcbnl` app ops         | `tc flower`, software |
| Trust order            | `dcb apptrust` | `dcbnl_setapptrust`     | Rule order, software  |
| Egress remarking       | `dcb rewr`     | `dcbnl_setrewr`         | DSCP only, software   |
| Transmission selection | `tc ets`       | `TC_SETUP_QDISC_ETS`    | software              |
| Port egress shaper     | `tc tbf`       | `TC_SETUP_QDISC_TBF`    | software              |
| Credit-based shaper    | `tc cbs`       | `TC_SETUP_QDISC_CBS`    | software              |
| Time-aware shaper      | `tc taprio`    | `TC_SETUP_QDISC_TAPRIO` | software              |
/// table-caption
QoS features and their Linux backends.
///

"Software" means the kernel does the work for every frame the CPU
handles on the port: `tc flower` rules classify what arrives, the `ets`
qdisc schedules what leaves and `pedit` rewrites its DSCP, for locally
originated, routed, and software-bridged traffic alike.  On a NIC-based
device that is all traffic.  On a switch it excludes frames the fabric
forwards port to port without the CPU, so there it covers routed
traffic, traffic to and from the device itself, and bridging between
ports in different switch domains.

On a switch whose driver lacks DCB the fabric keeps classifying
port-to-port traffic by its own defaults while the kernel classifies the
CPU path per configuration.  PCP remarking has no software counterpart;
where the driver lacks it the setting is accepted and noted in the system
log.

### Marvell LinkStreet

This family of switch chips is managed by the `mv88e6xxx` driver in the
Linux kernel.  The system carries patches that expose the per-port
classification and remarking tables of the 88E6390 and 88E6393X
generations through DCB, so ingress classification, remarking and the
traffic class table are all offloaded on these chips.  This section is
_only_ valid for generations with 8 output queues per port.

![Marvell LinkStreet offloading](img/qos-hw-mvls.svg){ width=600 }
/// figure-caption
Hardware offloading for Marvell LinkStreet.
///

The picture illustrates packets having their priority determined at
ingress, here interface _e1_ and _e3_.  In this example, both packets
are forwarded to the same outgoing interface (_e2_), subject to output
queueing.

Each port has its own PCP and DSCP tables, so the `pcp-map`, `dscp-map`
and `default-priority` settings apply as configured, and all four trust
orders are accepted.  Three hardware details show through:

- A frame that is both VLAN-tagged and IP always takes its _frame_
  priority, the value written back as PCP on egress, from the tag.  The
  trust order `dscp-pcp` decides only which field selects the output
  queue.
- The PCP of every tagged frame encodes the frame's priority, on one
  chip as across a cascade of chips, which only carry the priority
  between them.  The `remark pcp` setting therefore changes nothing on
  these switches; the DEI comes from the frame's color, never from a
  table.
- Frames the CPU itself sends, routed or locally originated, are injected
  past the tables, so their DSCP is remarked by the kernel instead and
  their PCP comes from the VLAN interface settings described below.
  An untagged frame waits in the traffic class of its priority.  A
  tagged frame waits in the queue with the number of its PCP, whatever
  the `traffic-class-table` says.

The `traffic-class-table` and the `traffic-class` list apply to hardware
forwarded frames as well: each priority is queued in its traffic class,
the strict classes are served first, and the weighted classes share the
rest by Weighted Round Robin (WRR)[^11] with the `bandwidth` shares as
weights.  The `egress-shaper` is the port's own shaper.  Four
hardware details show through:

- The `traffic-class-table` is one per switch chip.  The port
  configured most recently defines it, and every port whose own table
  differs is no longer offloaded: its `offload` list under
  `capabilities` leaves out `transmission-selection`.
- The WRR weights are one set per switch chip as well, defined the
  same way by the port configured most recently for each weighted
  class.  Give every port with weighted classes the same shares.
- A frame crossing from one chip to another inside a device carries its
  priority between them, as it would between two switches in a network,
  and the far chip queues it by its own `traffic-class-table`.  This is
  the general rule of QoS in a network: classification at the first
  ingress decides the priority, and every hop after it trusts that
  priority and queues by its own table.
- The WRR counts frames where `bandwidth` speaks of bytes, so the shares
  hold for traffic of similar frame sizes.

Without any `qos` configuration the class table is IEEE 802.1Q-2022
Table 8-5 with every class strict, as on any other port.

### Microchip LAN969x

The Laguna family of switch chips, in the Tactical 1000 and the
EV23X71A, is managed by the `sparx5` driver.  The classification and
remarking tables are reached through DCB as on Marvell, and every stage
runs in the fabric, the credit-based and time-aware shapers included.

| Stage                   | On LAN969x                                              |
|-------------------------|---------------------------------------------------------|
| Trust orders            | `pcp`, `dscp` and `dscp-pcp`                            |
| `pcp-map`               | Per port, as is `default-priority`                      |
| `dscp-map`              | One table for the chip, written by the ports that trust DSCP; the port configured last defines it |
| `remark pcp`            | Per port, from the priority                             |
| `remark dscp`           | One table for the chip, defined the same way by the ports that remark DSCP |
| Traffic classes         | Eight per port, each port's own `traffic-class-table`   |
| Transmission selection  | Strict priority and Deficit Weighted Round Robin (DWRR) with the `bandwidth` shares as weights, in 31 steps relative to the smallest share |
| `egress-shaper`         | The port's own shaper, rate in steps of 40 kbps, burst in steps of 4 KiB up to 508 KiB |
| Credit-based shaper     | One per queue, idle slope in steps of 4 kbps.  A port with a shaped class queues its classes one to one and serves them strictly, so it refuses weighted classes |
| Time-aware shaper       | One gate control list per port, limits in the next table |
/// table-caption
QoS offload on LAN969x.
///

Give the ports that trust DSCP one `dscp-map`, and the ports that remark
DSCP one `remark dscp` setting, since the chip holds one table of each.

| Gate control list     | On LAN969x                                              |
|-----------------------|---------------------------------------------------------|
| Entries               | Up to 3000, from a memory shared by all ports            |
| Cycle time            | 1 µs to 999 999 999 ns                                   |
| Interval              | 1 µs to 999 999 999 ns, and the intervals may not exceed the cycle |
| Tick granularity      | 1 ns, reported as 10 tenths of a nanosecond              |
| Cycle time extension  | Not supported                                            |
| Base time             | From the switch clock; one in the past is moved forward by whole cycles |
| Gate closing          | A frame that cannot finish before its gate closes waits for the next opening.  The guard band fits a 1500-byte frame with two VLAN tags: 13.8 µs at 1 Gbps |
| `queue-max-sdu`       | Longer frames are dropped, and the class's guard band is its largest frame rounded down to 64 bytes |
| Classes under gates   | Served strictly; weighted classes and an `egress-shaper` are refused |
/// table-caption
Time-aware shaper limits on LAN969x.  Each port reports them under
`gate-parameter-table` as `supported-list-max`, `supported-cycle-max`,
`supported-interval-max` and `tick-granularity`.
///


### MediaTek MT7531

The MT7531 switch chip, in the BananaPi BPI-R3, BPI-R64 and BPI-R2 Pro,
and the switch built into the MT7988 of the BPI-R4, are managed by the
`mt7530` driver.  The system carries a patch that reaches their
classification, remarking and queue tables through DCB.

| Stage                   | On MT7531 and MT7988                                    |
|-------------------------|---------------------------------------------------------|
| Trust orders            | `pcp`, `dscp`, `pcp-dscp` and `dscp-pcp`                |
| `pcp-map`               | None: a trusted tag gives its PCP as the priority, for either DEI.  A map that changes a PCP is not offloaded |
| `dscp-map`              | One table for the chip; the port configured last defines it |
| `default-priority`      | Per port                                                |
| `remark pcp`            | Per port, from the priority                             |
| `remark dscp`           | Per port, from the priority                             |
| Traffic classes         | Eight per port, each port's own `traffic-class-table`   |
| Transmission selection  | Strict priority and weighted fair queuing with the `bandwidth` shares as weights, in 16 steps relative to the largest share |

A port with a `pcp-map` that changes a PCP falls back to classification
in the kernel, which only sees the frames the CPU handles.  Keep the
map one to one on these ports, and use the `traffic-class-table` to
choose the queue of a priority.

## Terminology

QoS vocabulary comes from two families of standards.  IEEE 802.1Q[^1]
defines priorities and traffic classes for bridged Ethernet, the IETF
Differentiated Services (DiffServ) RFCs define how IP packets are marked.

**Priority** is the internal value, 0 to 7, that every frame carries
through the system from classification to transmission.  IEEE 802.1Q
Annex I names a traffic type for each priority.  Higher is better,
except that priority 1 is meant for traffic that may yield to best
effort:

|    Priority | Acronym | Traffic type          |
|------------:|--------:|-----------------------|
|           7 |      NC | Network Control       |
|           6 |      IC | Internetwork Control  |
|           5 |      VO | Voice                 |
|           4 |      VI | Video                 |
|           3 |      CA | Critical Applications |
|           2 |      EE | Excellent Effort      |
| 0 (default) |      BE | Best Effort           |
|           1 |      BK | Background            |
/// table-caption
IEEE 802.1Q-2022 Table I-2, traffic types.
///

**PCP and DEI** are the Priority Code Point and Drop Eligible Indicator,
the three-bit priority and one-bit drop flag in a VLAN tag[^2].  A frame
without a VLAN tag has neither.

**DSCP** is the six-bit Differentiated Services Code Point in the IP
header[^3].  Named codepoints group into _per-hop behaviours_ (PHB), the
forwarding treatment a router or switch gives them[^4]:

| Name                     | Codepoints                     | Reference      |
|--------------------------|--------------------------------|----------------|
| Expedited Forwarding, EF | 46                             | RFC 4594 1.5.3 |
| Assured Forwarding, AFxy | 10..14, 18..22, 26..30, 34..38 | RFC 4594 1.5.2 |
| Class Selector, CS1..7   | 8, 16, 24, 32, 40, 48, 56      | RFC 4594 1.5.4 |
| Default Forwarding, DF   | 0, also written CS0            | RFC 4594 1.5.1 |
/// table-caption
DiffServ per-hop behaviours and their codepoints.
///

The class selectors carry the old IP precedence in the top three bits,
so CS_n_ maps naturally to priority _n_.  Assured forwarding has four
classes, AF1 to AF4, each with three drop precedences, e.g. AF11, AF12,
AF13.  RFC 4594 groups the codepoints into service classes, telephony,
signaling, multimedia and so on, with a recommended treatment for
each[^5].

**Traffic class** is a transmit queue on the egress port.  A port has 1
to 8 of them, numbered so that the highest class is served first, and a
table binds each of the eight priorities to one class[^6].

**Transmission selection** is how the port picks the next class to send
from[^7].  _Strict priority_ always serves the highest non-empty class.
_Enhanced Transmission Selection_ (ETS)[^8] shares bandwidth between
classes in proportion to a bandwidth share.

**Stream Reservation (SR) classes** are the two priorities reserved for
time-sensitive audio and video streams in AVB and TSN networks[^9]:
SR class A on priority 3 and SR class B on priority 2.

**DCB**, Data Center Bridging[^10], is the Linux kernel interface through
which per-port priority tables are programmed into switch hardware.


[nft]: container.md#application-container-nftables

[^1]: IEEE Std 802.1Q-2022, Bridges and Bridged Networks,
      <https://ieeexplore.ieee.org/document/10004498>, also
      <https://en.wikipedia.org/wiki/IEEE_802.1Q>
[^2]: <https://en.wikipedia.org/wiki/IEEE_802.1Q#Frame_format>
[^3]: RFC 2474, Definition of the Differentiated Services Field,
      <https://www.rfc-editor.org/rfc/rfc2474>
[^4]: RFC 4594, Configuration Guidelines for DiffServ Service Classes,
      sections 1.4.5 and 1.5, <https://www.rfc-editor.org/rfc/rfc4594#section-1.5>
[^5]: RFC 4594, section 2.3, Service Class Characteristics,
      <https://www.rfc-editor.org/rfc/rfc4594#section-2.3>
[^6]: IEEE Std 802.1Q-2022, clause 8.6.6, Queuing frames
[^7]: IEEE Std 802.1Q-2022, clause 8.6.8, Transmission selection
[^8]: <https://en.wikipedia.org/wiki/Data_center_bridging#Enhanced_Transmission_Selection>
[^9]: <https://en.wikipedia.org/wiki/Audio_Video_Bridging>
[^10]: <https://en.wikipedia.org/wiki/Data_center_bridging>, and
       the `dcb(8)` manual page
[^11]: <https://en.wikipedia.org/wiki/Weighted_round_robin>
[^12]: Clause 6.9.3 of IEEE Std 802.1Q-2022, the PCP encoding table.
       The received PCP is only kept because the default tables decode
       and encode it to itself; once classification changes the
       priority, the transmitted PCP follows.
