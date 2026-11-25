DHCP Server
===========

The DHCPv4 server provides automatic IP address assignment and network
configuration for clients.  It supports address pools, static host
assignments, and customizable DHCP options.  It also serves as a DNS
proxy for local subnets and can even forward queries to upstream DNS
servers[^1].

For an introduction to DHCP, its options, and its ancestor BOOTP, see
[How DHCP Works](ip.md#how-dhcp-works).

> [!NOTE]
> The first subnet added to the server also enables the default gateway
> and DNS server options, with the address of the system itself.  These
> options can be removed, changed or overridden, at any level: global,
> subnet, or per-host.
>
> A new /24 subnet gets an address pool, .100 to .250, unless it is
> added with a pool or static hosts of its own.  Change it with `set
> pool`, or remove it with `no pool` for a subnet that should only
> serve [static hosts](#static-host-assignment).


## Basic Configuration

The following example configures a DHCP server for subnet 192.168.2.0/24
with an address pool:

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit dhcp-server subnet 192.168.2.0/24</b>
admin@example:/config/dhcp-server/…/192.168.2.0/24/> <b>set pool start-address 192.168.2.100 end-address 192.168.2.200</b>
admin@example:/config/dhcp-server/…/192.168.2.0/24/> <b>leave</b>
</code></pre>

The default DHCP options sent to clients have been added: both DNS
server and default gateway use the system address on the matching
interface.

<pre class="cli"><code>admin@example:/> <b>show running-config</b>
  "infix-dhcp-server:dhcp-server": {
    "subnet": [
      {
        "subnet": "192.168.2.0/24",
        "option": [
          {
            "id": "dns-server",
            "address": "auto"
          },
          {
            "id": "router",
            "address": "auto"
          }
        ],
        "pool": {
          "start-address": "192.168.2.100",
          "end-address": "192.168.2.200"
        }
      }
    ]
  }
</code></pre>

> [!IMPORTANT]
> Remember to set up an interface in this subnet, avoid using addresses
> in the DHCP pool, or reserved for static hosts.  In Class C networks
> the router usually has address `.1`.  Depending on the use-case, you
> may also want to set up routing.


## Static Host Assignment

To reserve specific IP addresses for clients based on their MAC address,
hostname (option 12), or client ID (option 61):

<pre class="cli"><code>admin@example:/config/dhcp-server/…/192.168.2.0/24/> <b>edit host 192.168.2.10</b>
admin@example:/config/dhcp-server/…/192.168.2.10/> <b>set match mac-address 00:11:22:33:44:55</b>
admin@example:/config/dhcp-server/…/192.168.2.10/> <b>set hostname printer</b>
admin@example:/config/dhcp-server/…/192.168.2.10/> <b>leave</b>
</code></pre>

Match hosts using a client identifier instead of MAC address:

<pre class="cli"><code>admin@example:/config/dhcp-server/…/192.168.1.0/24/> <b>edit host 192.168.1.50</b>
admin@example:/config/dhcp-server/…/192.168.1.50/> <b>edit match</b>
admin@example:/config/dhcp-server/…/match/> <b>set client-id hex c0:ff:ee</b>
admin@example:/config/dhcp-server/…/match/> <b>leave</b>
admin@example:/config/dhcp-server/…/192.168.1.50/> <b>set lease-time infinite</b>
admin@example:/config/dhcp-server/…/192.168.1.50/> <b>leave</b>
</code></pre>

The `hex` prefix here ensures matching of client ID is done using the
hexadecimal octets `c0:ff:ee`, three bytes.  Without the prefix the
ASCII string "c0:ff:ee", eight bytes, is used.

A BOOTP client has neither hostname nor client ID.  Match it on its MAC
address, or on the port it is connected to, see below.

> [!NOTE]
> The DHCP server is fully RFC conformant, in the case of option 61 this
> means that using the `hex` prefix will require the client to set the
> `htype` field of the option to `00`.  See RFC 2132 for details.


## Address per Port

A [DHCP relay agent](dhcp-relay.md) can add the relay agent information
option, [option 82](dhcp-relay.md#option-82), to the requests it relays.
The option has two parts: the *circuit-id* identifies the port the
client is connected to and the *remote-id* the relay agent.

![An address per port with a DHCP relay agent and option 82](img/dhcp-relay.svg)

A host can be matched on these.  Whatever is connected to that port
then gets the address, without anyone having to know its MAC address:

<pre class="cli"><code>admin@example:/config/dhcp-server/…/192.168.1.0/24/> <b>edit host 192.168.1.42</b>
admin@example:/config/dhcp-server/…/192.168.1.42/> <b>set match option82 circuit-id str camera-18</b>
admin@example:/config/dhcp-server/…/192.168.1.42/> <b>set match option82 remote-id str switch-17</b>
admin@example:/config/dhcp-server/…/192.168.1.42/> <b>set preempt true</b>
admin@example:/config/dhcp-server/…/192.168.1.42/> <b>leave</b>
</code></pre>

Set the circuit-id, the remote-id, or both, in which case both must
match.  Use `hex` instead of `str` for binary values, e.g., a remote-id
that is a MAC address.

A lease is normally kept for the client that got it until it expires.
When a device is replaced, the new one would not get the address of
the port until then.  With `preempt` the new client takes over the
address at once.  Only one client at a time can have the address, so
use it for ports where a single device is connected.


## Custom DHCP Options

Configure additional DHCP options globally, per subnet, or per host:

<pre class="cli"><code>admin@example:/config/dhcp-server/> <b>edit subnet 192.168.2.0/24</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>edit option dns-server</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/option/dns-server/> <b>set address 8.8.8.8</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/option/dns-server/> <b>leave</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>edit option ntp-server</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/option/ntp-server/> <b>set address 192.168.2.1</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/option/ntp-server/> <b>leave</b>
</code></pre>

When configuring, e.g., `dns-server`, or `router` options with the value
`auto`, the system uses the IP address from the interface matching the
subnet.  For example:

<pre class="cli"><code>admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv4                   192.168.1.1/24 (static)
eth1            ethernet      UP          02:00:00:00:00:01
                ipv4                   192.168.2.1/24 (static)

admin@example:/config/dhcp-server/subnet/192.168.1.0/24/> <b>edit option dns-server</b>
admin@example:/config/dhcp-server/subnet/192.168.1.0/24/option/dns-server/> <b>set address auto</b>
admin@example:/config/dhcp-server/subnet/192.168.1.0/24/option/dns-server/> <b>leave</b>
</code></pre>

In this case, clients in subnet 192.168.1.0/24 will receive 192.168.1.1
as their DNS server address.


## Multiple Subnets

Configure DHCP for multiple networks:

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit dhcp-server</b>
admin@example:/config/dhcp-server/> <b>edit subnet 192.168.1.0/24</b>
admin@example:/config/dhcp-server/subnet/192.168.1.0/24/> <b>set pool start-address 192.168.1.100 end-address 192.168.1.200</b>
admin@example:/config/dhcp-server/subnet/192.168.1.0/24/> <b>leave</b>
admin@example:/config/dhcp-server/> <b>edit subnet 192.168.2.0/24</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>set pool start-address 192.168.2.100 end-address 192.168.2.200</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>leave</b>
</code></pre>


## Network Boot

Devices that boot over the network, or fall back to it when their own
firmware is damaged, learn the name of the boot file and the address of
the TFTP server from the DHCP server.  These are set with `boot`, which
can be given globally, per subnet, or per static host.  The most
specific scope wins.

<pre class="cli"><code>admin@example:/config/dhcp-server/> <b>edit subnet 192.168.2.0/24</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>set boot file fallback.itb</b>
admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>leave</b>
</code></pre>

By default the server address handed out is the system's own address
on the interface facing the client, matching the built-in
[TFTP server](tftp.md).  Set `boot server-address` to point clients at
another server instead.

The boot file and server address are sent both in the BOOTP header
fields, which BOOTP clients, bootloaders like U-Boot, and PXE ROMs read,
and as DHCP options 66 and 67 to clients that request them.  The two
options cannot be set in the `option` list when `boot` is used.

> [!CAUTION]
> Boot files are handed out over TFTP, which has no authentication.
> Anything below the server root can be read by any client, see
> [TFTP Server](tftp.md).

To hand a single device a different image, e.g., during a staged
rollout, set `boot` on its static host entry:

<pre class="cli"><code>admin@example:/config/dhcp-server/subnet/192.168.2.0/24/> <b>edit host 192.168.2.10</b>
admin@example:/config/dhcp-server/…/192.168.2.10/> <b>set match mac-address 00:11:22:33:44:55</b>
admin@example:/config/dhcp-server/…/192.168.2.10/> <b>set boot file staging.itb</b>
admin@example:/config/dhcp-server/…/192.168.2.10/> <b>leave</b>
</code></pre>


## Monitoring

View the server statistics and active leases, in address order:

<pre class="cli"><code>admin@example:/> <b>show dhcp-server</b>
DHCP offers sent                : 6
DHCP ACK messages sent          : 5
DHCP NAK messages sent          : 0
DHCP decline messages received  : 0
DHCP discover messages received : 6
DHCP request messages received  : 5
DHCP release messages received  : 6
DHCP inform messages received   : 6

<span class="header">IP ADDRESS       MAC                HOSTNAME             CLIENT ID                EXPIRES</span>
192.168.1.11     00:a0:85:00:04:06  foo                  01:00:a0:85:00:04:06      59m51s
192.168.2.22     00:a0:85:00:02:05                       00:c0:ff:ee               59m51s
</code></pre>

Use `show dhcp-server brief` for only the leases.


[^1]: This requires the system DNS resolver to be configured.
