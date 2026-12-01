DHCP Relay
==========

A DHCP client finds its server with a broadcast, which reaches the
devices on its own LAN and no further, see [How DHCP
Works](ip.md#how-dhcp-works).  A DHCP relay agent on that LAN picks up
the clients' requests, sends them on to one or more servers as ordinary
unicast traffic, and relays the replies back to the clients.

![A DHCP relay agent with option 82, an address per port](img/dhcp-relay.svg)

There are two reasons to use one:

- the DHCP server is on another network than the clients
- the DHCP server should hand out an address per port instead of per
  device.  The relay agent then tells the server which port each
  request arrived on, using [option 82](#option-82).  The server can be
  on another network, on the same network, or on the device itself

Before a request is sent on, the relay agent writes its own address on
the clients' LAN into the request.  This is the *gateway address*,
`giaddr` in the protocol.  The server sends its replies to it and uses
it to select the subnet to hand out an address from.

Only DHCPv4 is supported.


## Basic Configuration

The clients are connected to the ports of bridge `br0`, which has the
address 192.168.1.1/24.  The DHCP server, 192.168.2.2, is on another
network that the device has a route to:

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit dhcp-relay</b>
admin@example:/config/dhcp-relay/> <b>set server 192.168.2.2</b>
admin@example:/config/dhcp-relay/> <b>set interface br0</b>
admin@example:/config/dhcp-relay/> <b>leave</b>
</code></pre>

Requests from all ports of the bridge are now relayed.  The address of
the interface, here 192.168.1.1, is the gateway address, so the server
needs a route back to it.

An interface with more than one address uses the first one.  Nothing is
relayed from an interface without an address, until it gets one.

Any other interface, or a VLAN interface, can be relayed from as well,
see [VLANs](#vlans) below.  When more than one server is set, requests
are sent to all of them.  A server set for an interface replaces the
global ones for that interface.

> [!NOTE]
> Requests on a bridge port that is relayed from are not forwarded by
> the bridge.  A DHCP server connected to another port of the same
> bridge only sees the relayed requests.


## Option 82

DHCP messages carry their settings as numbered
[options](ip.md#dhcp-options).  Most are sent by the client or the
server.  Option 82, the *relay agent information* option, is added by
the relay agent to each request it relays, and has two parts:

- the *circuit-id* tells the server which port the request arrived on
- the *remote-id* tells it which relay agent sent it

![A DHCP request before and after the relay agent](img/dhcp-relay-option82.svg)

The server can now tell the clients apart by where they are connected.
The camera on port `e2` always gets the same address, and so does the
camera that replaces it, see [Address per Port](dhcp.md#address-per-port)
for how to set that up in the DHCP server.  The server returns the
option in its reply, and the relay agent removes it before the reply
reaches the client, which never sees the option.

Enable option 82 for all interfaces:

<pre class="cli"><code>admin@example:/config/> <b>edit dhcp-relay</b>
admin@example:/config/dhcp-relay/> <b>set option82</b>
admin@example:/config/dhcp-relay/> <b>leave</b>
</code></pre>

The circuit-id is by default the name of the port, e.g., `e2`, and the
remote-id the base MAC address of the device.  Both can be set to a
string of printable ASCII, `str`, or to binary data, `hex`.  They share
option 82, so together they can be at most 245 bytes:

<pre class="cli"><code>admin@example:/config/dhcp-relay/> <b>set option82 remote-id str switch-17</b>
admin@example:/config/dhcp-relay/> <b>edit interface br0</b>
admin@example:/config/dhcp-relay/…/br0/> <b>set port e2 circuit-id str camera-18</b>
admin@example:/config/dhcp-relay/…/br0/> <b>leave</b>
</code></pre>

The remote-id can also be the gateway address or the hostname, with
`set option82 remote-id type gateway-address` or `hostname`.

A client should never send option 82 itself.  What happens to a request
that has it is set with `policy`:

| **Policy** | **Description**                                         |
|------------|---------------------------------------------------------|
| `replace`  | Replace it with the relay agent's own, the default      |
| `keep`     | Relay the request with the option it has                |
| `drop`     | Drop the request                                        |

To relay from one interface without adding option 82, while it is
enabled for the others:

<pre class="cli"><code>admin@example:/config/dhcp-relay/> <b>set interface e5 option82 false</b>
</code></pre>

The `policy` applies on such an interface too.  With `replace`, option
82 from a client is removed.


## Port Settings

All ports of a bridge are relayed from.  The `port` list of an
interface holds the exceptions.  It is only available for a bridge and
for a VLAN interface on top of a bridge.

| **Setting**  | **Description**                                               |
|--------------|---------------------------------------------------------------|
| `enabled`    | Set to false to not relay from the port.  DHCP on it is then forwarded by the bridge as any other traffic |
| `trusted`    | Set to true for a port where another relay agent, or a switch that adds option 82, is connected |
| `circuit-id` | Circuit-id of the port, default the port name                 |

Disable relaying on the port a DHCP server is connected to, if nothing
else on the port needs an address:

<pre class="cli"><code>admin@example:/config/dhcp-relay/…/br0/> <b>set port e8 enabled false</b>
</code></pre>


## Chains and Rings of Switches

When several switches in the same subnet relay to the same server, each
switch adds option 82 for its own access ports, and the ports between
the switches are set as trusted:

![A chain of switches that relay to the same DHCP server](img/dhcp-relay-chain.svg)

On switch 2 in the figure:

<pre class="cli"><code>admin@example:/config/dhcp-relay/…/br0/> <b>set port e7 trusted true</b>
admin@example:/config/dhcp-relay/…/br0/> <b>set port e8 trusted true</b>
</code></pre>

On a trusted port:

- option 82 in a request is kept, whatever the `policy`
- a request already relayed by another relay agent is accepted.  From
  other ports such requests are dropped, since a client could send them
  to pick its own circuit-id
- a request without option 82 gets the option of this switch.  A
  neighboring switch that gets its own address with DHCP is thereby
  identified by the port it is connected to

A switch that gets its own address with DHCP starts to relay as soon
as it has its address.

> [!NOTE]
> In a ring, a switch that gets its address with DHCP is connected to
> two neighbors, and both relay its request, with different circuit-ids.
> Match such a switch on something else in the server, e.g., its MAC
> address.


## VLANs

On a VLAN filtering bridge, relay from the VLAN interfaces on top of
the bridge.  The address of the VLAN interface is the gateway address,
so each VLAN gets its addresses from its own subnet:

<pre class="cli"><code>admin@example:/config/dhcp-relay/> <b>set interface vlan10</b>
admin@example:/config/dhcp-relay/> <b>set interface vlan20</b>
</code></pre>

![DHCP relay from VLAN interfaces on a bridge](img/dhcp-relay-vlan.svg)

The ports of a VLAN interface are the bridge ports with that VLAN as
PVID, and the tagged members of the VLAN.  A trunk port is relayed from
in each of its VLANs, `e3` in the figure.


## DHCP Server on the Same Device

The DHCP server can run on the device itself, so a single device hands
out an address per port.  Set up the subnet in the DHCP server first,
then the interface to relay from:

![DHCP relay agent and DHCP server on the same device](img/dhcp-relay-local.svg)

<pre class="cli"><code>admin@example:/config/> <b>edit dhcp-server subnet 192.168.1.0/24</b>
admin@example:/config/dhcp-server/…/192.168.1.0/24/> <b>set host 192.168.1.42 match option82 circuit-id str e2</b>
admin@example:/config/dhcp-server/…/192.168.1.0/24/> <b>set host 192.168.1.42 preempt true</b>
admin@example:/config/dhcp-server/…/192.168.1.0/24/> <b>end</b>
admin@example:/config/dhcp-server/> <b>end</b>
admin@example:/config/> <b>edit dhcp-relay</b>
admin@example:/config/dhcp-relay/> <b>set interface br0</b>
admin@example:/config/dhcp-relay/> <b>show</b>
server 127.0.0.1
option82
interface br0
admin@example:/config/dhcp-relay/> <b>leave</b>
</code></pre>

The server 127.0.0.1 is the DHCP server on the device.  It is added,
with option 82, when the first interface to relay from is set up, if no
other server is configured and the DHCP server has a subnet.

Whatever is connected to port `e2` now gets 192.168.1.42, and clients
on the other ports an address from the pool of the subnet.  Use `no
pool` in the subnet to only serve the ports with a static host.  See
[DHCP Server](dhcp.md#address-per-port) for the `match` and `preempt`
settings.

> [!IMPORTANT]
> Option 82 must be enabled with a server on the same device, and is
> enabled when 127.0.0.1 is added as server.  The clients then also
> renew their leases through the relay agent.


## Forcing Renewals Through the Relay Agent

A client renews its lease directly with the server, so a renewal does
not pass the relay agent and has no option 82.  A server that hands out
addresses by option 82 handles that, but some need the option in every
request:

<pre class="cli"><code>admin@example:/config/dhcp-relay/> <b>set force-server-identity true</b>
</code></pre>

The clients are then told that the relay agent is their server, and
send their renewals to it.  The server must support the server
identifier override sub-option, RFC 5107.  Option 82 must be enabled.


## Firewall

The relay agent works with the [firewall](firewall.md) enabled.  No
service has to be allowed for it, neither in the zone of the clients nor
in the zone of the servers.


## Status

The `show dhcp-relay` command lists what the relay agent has done since
it started: the requests received, relayed and dropped on each interface
and port, the replies relayed back, and the client a request was last
relayed for, with the address it got:

<pre class="cli"><code>admin@example:/> <b>show dhcp-relay</b>
br0              : gateway address 192.168.1.1

<span class="header">INTERFACE  PORT  REQUESTS  RELAYED  DROPPED  REPLIES  CLIENT             ADDRESS       LAST REQUEST       </span>
br0                     5        4        1        3
           e1           3        2        1        2  02:00:00:00:00:aa  192.168.1.42  2026-12-01 12:56:41
           e2           2        2        0        1  02:00:00:00:00:bb                2026-12-01 12:56:40

<span class="header">SERVER       INTERFACE  REQUESTS  REPLIES  LAST REPLY         </span>
192.168.2.2                    4        3  2026-12-01 12:56:41
</code></pre>

Here the client on `e2` has been relayed for, but has no address yet,
and one request on `e1` was dropped.  The same is available over NETCONF
and RESTCONF, in the operational datastore under `/dhcp-relay`.

What to look for when a client gets no address:

- no requests on the port: the client is not sending, or the port is
  not a port of the interface that is relayed from
- requests, but none relayed: they are dropped, the log says why
- requests to the server, but no replies from it: the server is not
  reachable, has no route back to the gateway address, or has no subnet
  for it
- `no address, not relaying` for the interface: it has no IPv4 address
  to use as gateway address

A dropped request is logged with the client, the port and the reason,
see `show log`:

| **Reason in the log**                        | **Cause**                                    |
|----------------------------------------------|----------------------------------------------|
| `has option 82, policy is drop`              | The client sent option 82, and `policy` is `drop` |
| `already relayed by ..., port is not trusted` | Another relay agent on a port that is not `trusted` |
| `sent by ..., port is not trusted`           | The request was not sent by the client itself, on a port that is not `trusted` |
| `not a configured server`                    | A reply from an address that is not in the server list |
