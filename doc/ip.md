# IP Address Configuration

This section details IP Addresses And Other Per-Interface IP settings.

Infix support several network interface types, each can be assigned one
or more IP addresses, both IPv4 and IPv6 are supported.  (There is no
concept of a "primary" address.)

![IP on top of network interface examples](img/ip-iface-examples.svg)

## IPv4 Address Assignment

Multiple address assignment methods are available:

| **Type**   | **Yang Model**    | **Description**                                                |
|:---------- |:----------------- |:-------------------------------------------------------------- |
| static     | ietf-ip           | Static assignment of IPv4 address, e.g., *10.0.1.1/24*         |
| link-local | infix-ip          | Auto-assignment of IPv4 address in 169.254.x.x/16 range        |
| dhcp       | infix-dhcp-client | Assignment of IPv4 address by DHCP server, e.g., *10.0.1.1/24* |

> [!NOTE]
> The DHCP address method is only available for *LAN* interfaces
> (Ethernet, virtual Ethernet (veth), bridge, link aggregates, etc.)

### How DHCP Works

With DHCP, the Dynamic Host Configuration Protocol, a device gets its
address and other network settings from a server.  The device is the
DHCP *client*.

![A DHCP client gets an address and renews it](img/dhcp-exchange.svg)

A client that starts up has no address and does not know where the
server is, so it sends a DISCOVER as a broadcast to everyone on its
LAN.  A server that hears it answers with an OFFER of an address.  The
client sends a REQUEST for the offered address, again as a broadcast so
that any other server that made an offer sees which one was taken, and
the server confirms with an ACK.

The client now has a *lease*: the address is its to use for the lease
time.  When half of that time has passed, the client asks the server to
renew the lease.  It knows the server by now and sends that request
directly to it.

A broadcast is not forwarded by routers.  A server on another network
never hears the clients, unless there is a [DHCP relay
agent](dhcp-relay.md) on the clients' LAN that passes their requests on
to it.

#### BOOTP

DHCP builds on the older Bootstrap Protocol, BOOTP.  They share message
format and UDP ports, 67 for the server and 68 for the client: a DHCP
message is a BOOTP message that carries DHCP options.  Some of BOOTP is
therefore still visible:

- the header has a *gateway address* field, `giaddr`, which a relay
  agent sets to its own address, see [DHCP Relay](dhcp-relay.md)
- the header has fields for a boot file and the server to fetch it
  from, see [Network Boot](dhcp.md#network-boot)
- plain BOOTP clients still exist, mostly in bootloaders.  They send a
  single request, get a single reply, and keep the address forever,
  there is no lease.  The [DHCP server](dhcp.md) answers a BOOTP client
  that has a [static host](dhcp.md#static-host-assignment) entry

#### DHCP Options

Everything except the address itself travels as *options*.  An option
is a number, 1-254, followed by a value, and both the name and the
number are used when talking about one: the `router` option is option 3.
Options are sent in both directions, and one of them is added on the
way:

| **Opt** | **Name**                  | **Sent by**  | **Description**                              |
|---------|---------------------------|--------------|----------------------------------------------|
| 53      | message type              | Both         | DISCOVER, OFFER, REQUEST, ACK, etc.          |
| 12      | `hostname`                | Client       | The name the client would like to have       |
| 55      | parameter request list    | Client       | The options the client wants from the server |
| 61      | `client-id`               | Client       | Identifies the client instead of its MAC address |
| 1       | `netmask`                 | Server       | Netmask of the offered address               |
| 3       | `router`                  | Server       | Default gateway                              |
| 6       | `dns-server`              | Server       | DNS server(s)                                |
| 51      | lease time                | Server       | How long the client may use the address      |
| 82      | relay agent information   | Relay agent  | Where the client is connected, see [Option 82](dhcp-relay.md#option-82) |

A server normally only sends the options the client asks for in its
parameter request list.  Which ones the DHCP client asks for is listed below, and
what the DHCP server sends is set up in [Custom DHCP
Options](dhcp.md#custom-dhcp-options).

### DHCP Client Options

Supported DHCP (request) options, configurability (Cfg) and defaults,
are listed below.  Configurable options can be disabled on a per client
interface basis, some options, like `clientid` and option 81, are
possible to set the value of as well.

| **Opt** | **Name**                    | **Cfg** | **Description**                                     |
|---------|-----------------------------|---------|-----------------------------------------------------|
| 1       | `netmask`                   | No      | Request IP address and netmask                      |
| 3       | `router`                    | Yes     | Default route(s), see also option 121 and 249       |
| 6       | `dns-server`                | Yes     | DNS server(s), static ones take precedence          |
| 12      | `hostname`                  | Yes     | DHCP cannot set hostname, only for informing server |
| 15      | `domain`                    | Yes     | Default domain name, for name resolution            |
| 28      | `broadcast`                 | Yes     | Broadcast address, calculated if disabled           |
| 42      | `ntp-server`                | Yes     | NTP server(s), static ones take precedence          |
| 50      | `address`                   | Yes     | Request (previously cached) address                 |
| 61      | `client-id`                 | Yes     | Default MAC address (and option 12)                 |
| 81      | `fqdn`                      | Yes     | Similar to option 12, request FQDN update in DNS    |
| 119     | `search`                    | Yes     | Request domain search list                          |
| 121     | `classless-static-route`    | Yes     | Classless static routes                             |
| 249     | `ms-classless-static-route` | Yes     | Microsoft static route, same as option 121          |
|         |                             |         |                                                     |

**Default:** `router`, `dns-server`, `domain`, `broadcast`, `ntp-server`, `search`,
             `address`, `classless-static-route`, `ms-classless-static-route`

When configuring a DHCP client, ensure that the NTP client is enabled
for the `ntp-server` DHCP option to be processed correctly.  If the NTP
client is not enabled, any NTP servers provided by the DHCP server will
be ignored. For details on how to enable the NTP client, see the [NTP
Client Configuration](system.md#ntp-client-configuration) section.

> [!IMPORTANT]
> Per [RFC3442][1], if the DHCP server returns both a Classless Static
> Routes option (121) and Router option (3), the DHCP client *must*
> ignore the latter.


### DHCP Client Status

The lease of a DHCP client is shown with the interface it runs on, in
a group of its own with the state of the client in the heading:

<pre class="cli"><code>admin@example:/> <b>show interface e2</b>
<b>e2</b>: ethernet, up, 1000 Mbps full duplex
────
<b>Link</b>
physical address   : 00:a0:85:00:03:02
mtu                : 1500
auto-negotiation   : off
index              : 3
─────────
<b>Addresses</b>
ipv4               : 10.0.0.42/24 (dhcp)
ipv6               : fe80::2a0:85ff:fe00:302/64 (link-layer)
ip forwarding      : disabled
──────────────────────────────────────────────────
<b>DHCP client: bound, expires in 9 days and 23 hours</b>
server             : 10.0.0.1
lease time         : 864000 s
acquired           : 2026-12-10 22:08:38 (1 second ago)
expires            : 2026-12-20 22:08:38 (in 9 days and 23 hours)
router             : 10.0.0.1
dns server         : 10.0.0.1
search             : example.com
ntp server         : 10.0.0.1
───────
<b>Traffic</b>
in-octets          : 814
out-octets         : 48011
</code></pre>

A client in state `no-lease` is still looking for a server, or its
interface is down.  The lease of a DHCPv6 client is shown the same way,
in a group titled `DHCPv6 client`, including any prefix delegated to it.
A DHCPv6 client in state `informed` has options from a server but no
address, see [Use of DHCPv6](#use-of-dhcpv6-for-ipv6-address-assignment).

Of the options from the server, the ones listed are those the client
asked for, see [DHCP Client Options](#dhcp-client-options), and the
system uses.  Times are in UTC.  The same information is in the operational data of
the interface, in the `lease` container of `ipv4/dhcp` and `ipv6/dhcp`,
and on the page of the interface in the web interface.

## IPv6 Address Assignment

Multiple address assignment methods are available:

| **Type**         | **Yang Model**       | **Description**                                                                                                                                   |
|:---------------- |:-------------------- |:------------------------------------------------------------------------------------------------------------------------------------------------- |
| static           | ietf-ip              | Static assignment of IPv6 address, e.g., *2001:db8:0:1::1/64*                                                                                     |
| link-local       | ietf-ip[^1]          | (RFC4862) Auto-configured link-local IPv6 address (*fe80::0* prefix + interface identifier, e.g., *fe80::ccd2:82ff:fe52:728b/64*)                 |
| global auto-conf | ietf-ip              | (RFC4862) Auto-configured (stateless) global IPv6 address (prefix from router + interface identifier, e.g., *2001:db8:0:1:ccd2:82ff:fe52:728b/64* |
| dhcp             | infix-dhcpv6-client  | Assignment of IPv6 address by DHCPv6 server, e.g., *2001:db8::42/128*                                                                             |

Both for *link-local* and *global auto-configuration*, it is possible
to auto-configure using a random suffix instead of the interface
identifier.

> [!NOTE]
> The DHCPv6 address method is only available for *LAN* interfaces
> (Ethernet, virtual Ethernet (veth), bridge, link aggregates, etc.)

Supported DHCPv6 (request) options, configurability (Cfg) and defaults,
are listed below.  Configurable options can be disabled on a per client
interface basis, some options, like `client-id` and `client-fqdn`, are
possible to set the value of as well.

| **Opt** | **Name**                   | **Cfg** | **Description**                                        |
|---------|----------------------------|---------|--------------------------------------------------------|
| 1       | `client-id`                | Yes     | Client identifier (DUID), auto-generated by default    |
| 2       | `server-id`                | Yes     | Server identifier (DUID)                               |
| 23      | `dns-server`               | Yes     | DNS recursive name servers, static ones take precedence|
| 24      | `domain-search`            | Yes     | Domain search list                                     |
| 25      | `ia-pd`                    | Yes     | Prefix delegation for downstream networks              |
| 31      | `sntp-server`              | Yes     | Simple Network Time Protocol servers                   |
| 32      | `information-refresh-time` | Yes     | Refresh time for stateless DHCPv6                      |
| 39      | `client-fqdn`              | Yes     | Client FQDN, request DNS update from server            |
| 56      | `ntp-server`               | Yes     | NTP time servers, static ones take precedence          |
|         |                            |         |                                                        |

**Default:** `dns-server`, `domain-search`, `ntp-server`

DHCPv6 supports both **stateful** (address assignment) and **stateless**
(information-only) modes:

- **Stateful DHCPv6**: The server assigns IPv6 addresses to clients. This is
  the default mode when enabling the DHCPv6 client.
- **Stateless DHCPv6**: Used with SLAAC (Stateless Address Autoconfiguration)
  when only configuration information (DNS, NTP, etc.) is needed. Enable with
  the `information-only` setting.

When configuring a DHCPv6 client, ensure that the NTP client is enabled
for the `ntp-server` DHCPv6 option to be processed correctly.  If the
NTP client is not enabled, any NTP servers provided by the DHCPv6 server
will be ignored. For details on how to enable the NTP client, see the
[NTP Client Configuration](system.md#ntp-client-configuration) section.

## Examples

![Switch example (eth0 and lo)](img/ip-address-example-switch.svg)

<pre class="cli"><code>admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

To illustrate IP address configuration, the examples below uses a
switch with a single Ethernet interface (eth0) and a loopback
interface (lo). As shown above, these examples assume *eth0* has an
IPv6 link-local address and *lo* has static IPv4 and IPv6 addresses by
default.

### Static and link-local IPv4 addresses

![Setting static IPv4 (and link-local IPv4)](img/ip-address-example-ipv4-static.svg)

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv4</b>
admin@example:/config/interface/eth0/ipv4/> <b>set address 10.0.1.1 prefix-length 24</b>
admin@example:/config/interface/eth0/ipv4/> <b>set autoconf</b>
admin@example:/config/interface/eth0/ipv4/> <b>diff</b>
+interfaces {
+  interface eth0 {
+    ipv4 {
+      address 10.0.1.1 {
+        prefix-length 24;
+      }
+      autoconf;
+    }
+  }
+}
admin@example:/config/interface/eth0/ipv4/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv4                   169.254.1.3/16 (random)
                ipv4                   10.0.1.1/24 (static)
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

As shown, the link-local IPv4 address is configured with `set autoconf`.
The presence of the `autoconf` container enables IPv4 link-local address
assignment. The resulting address (169.254.1.3/16) is of type *random*
([ietf-ip.yang][2]).

The IPv4LL client also supports a `request-address` setting which can be
used to "seed" the client's starting address.  If the address is free it
will be used, otherwise it falls back to the default algorithm.

<pre class="cli"><code>admin@example:/config/interface/eth0/ipv4/> <b>edit autoconf</b>
admin@example:/config/interface/eth0/ipv4/autoconf/> <b>set request-address 169.254.1.2</b>
admin@example:/config/interface/eth0/ipv4/autoconf/> <b>leave</b>
</code></pre>


### Use of DHCP for IPv4 address assignment

![Using DHCP for IPv4 address assignment](img/ip-address-example-ipv4-dhcp.svg)

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv4</b>
admin@example:/config/interface/eth0/ipv4/> <b>set dhcp</b>
admin@example:/config/interface/eth0/ipv4/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv4                   10.1.2.100/24 (dhcp)
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

The resulting address (10.1.2.100/24) is of type *dhcp*.

To configure DHCP client options, such as sending a specific hostname to the
server, you can specify options with values:

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv4 dhcp</b>
admin@example:/config/interface/eth0/ipv4/dhcp/> <b>set option hostname value myhost</b>
admin@example:/config/interface/eth0/ipv4/dhcp/> <b>show</b>
option hostname {
  value myhost;
}
admin@example:/config/interface/eth0/ipv4/dhcp/> <b>leave</b>
admin@example:/>
</code></pre>

> [!TIP]
> The special value `auto` can be used with the hostname option to
> automatically use the configured system hostname.

Other useful DHCP options include:

- `client-id` - Send a specific client identifier to the server
- `route-preference` - Set the administrative distance for DHCP-learned routes (default: 5)

For advanced usage with vendor-specific options, see the YANG model.

### Use of DHCPv6 for IPv6 address assignment

![Using DHCPv6 for IPv6 address assignment](img/ip-address-example-ipv6-dhcp.svg)

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6</b>
admin@example:/config/interface/eth0/ipv6/> <b>set dhcp</b>
admin@example:/config/interface/eth0/ipv6/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   2001:db8::42/128 (dhcp)
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

The resulting address (2001:db8::42/128) is of type *dhcp*.

To configure DHCPv6 client options, such as requesting prefix delegation
for downstream networks, you can specify options:

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6 dhcp</b>
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>set option ia-pd</b>
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>set option dns-server</b>
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>show</b>
option dns-server;
option ia-pd;
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>leave</b>
admin@example:/>
</code></pre>

For stateless DHCPv6 (used with SLAAC to get only configuration information):

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6 dhcp</b>
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>set information-only true</b>
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>show</b>
information-only true;
option dns-server;
option domain-search;
admin@example:/config/interface/eth0/ipv6/dhcp/> <b>leave</b>
admin@example:/>
</code></pre>

Other useful DHCPv6 options include:

- `duid` - Set a specific DHCPv6 Unique Identifier (auto-generated by default)
- `client-fqdn` - Request the server to update DNS records with client's FQDN
- `route-preference` - Set the administrative distance for DHCPv6-learned routes (default: 5)

For advanced usage with vendor-specific options, see the YANG model.

### Disabling IPv6 link-local address(es)

The (only) way to disable IPv6 link-local addresses is by disabling IPv6
on the interface.

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6</b>
admin@example:/config/interface/eth0/ipv6/> <b>set enabled false</b>
admin@example:/config/interface/eth0/ipv6/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

The address and prefix length can also be given in CIDR notation, e.g.,
`set address 10.0.1.1/24`.  This works for IPv6 addresses as well, and
with the `edit` and `delete` commands.

An IPv4 address set without a prefix length gets the default length of
its address class:

| **Class** | **First octet** | **Prefix length** |
|-----------|-----------------|-------------------|
| A         | 0-127           | 8                 |
| B         | 128-191         | 16                |
| C         | 192-223         | 24                |

Multicast and reserved addresses (class D and E) have no default and
need an explicit prefix length.

### Static IPv6 address

![Setting static IPv6](img/ip-address-example-ipv6-static.svg)

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6</b>
admin@example:/config/interface/eth0/ipv6/> <b>set address 2001:db8::1 prefix-length 64</b>
admin@example:/config/interface/eth0/ipv6/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   2001:db8::1/64 (static)
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>


### Stateless Auto-configuration of Global IPv6 Address

![Auto-configuration of global IPv6](img/ip-address-example-ipv6-auto-global.svg)

Stateless address auto-configuration of global addresses is enabled by
default. The address is formed by concatenating the network prefix
advertised by the router (here 2001:db8:0:1::0/64) and the interface
identifier.  The resulting address is of type *link-layer*, as it is
formed based on the interface identifier ([ietf-ip.yang][2]).

<pre class="cli"><code>admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   2001:db8:0:1:0:ff:fe00:0/64 (link-layer)
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

Disabling auto-configuration of global IPv6 addresses can be done as shown
below.

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6</b>
admin@example:/config/interface/eth0/ipv6/> <b>set autoconf create-global-addresses false</b>
admin@example:/config/interface/eth0/ipv6/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>


### Random Link Identifiers for IPv6 Stateless Autoconfiguration

![Auto-configuration of global IPv6](img/ip-address-example-ipv6-auto-global.svg)

By default, the auto-configured link-local and global IPv6 addresses
are formed from a link-identifier based on the MAC address.

<pre class="cli"><code>admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   2001:db8:0:1:0:ff:fe00:0/64 (link-layer)
                ipv6                   fe80::ff:fe00:0/64 (link-layer)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

To avoid revealing identity information in the IPv6 address, it is
possible to specify use of a random identifier ([ietf-ip.yang][2] and
[RFC8981][3]).

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6</b>
admin@example:/config/interface/eth0/ipv6/> <b>set autoconf create-temporary-addresses true</b>
admin@example:/config/interface/eth0/ipv6/> <b>leave</b>
admin@example:/> <b>show interface</b>
<span class="header">INTERFACE       PROTOCOL      STATE       DATA                                    </span>
eth0            ethernet      UP          02:00:00:00:00:00
                ipv6                   2001:db8:0:1:b705:8374:638e:74a8/64 (random)
                ipv6                   fe80::ad3d:b274:885a:9ffb/64 (random)
lo              ethernet      UP          00:00:00:00:00:00
                ipv4                   127.0.0.1/8 (static)
                ipv6                   ::1/128 (static)
admin@example:/>
</code></pre>

Both the link-local address (fe80::) and the global address (2001:)
have changed type to *random*.


## IPv4 forwarding

To be able to route (static or dynamic) on the interface it is
required to enable forwarding. This setting controls if packets
received on this interface can be forwarded.

<pre class="cli"><code>admin@example:/config/> <b>edit interface eth0</b>
admin@example:/config/interface/eth0/> <b>set ipv4 forwarding</b>
admin@example:/config/interface/eth0/> <b>leave</b>
admin@example:/>
</code></pre>


## IPv6 forwarding

Forwarding must be enabled on an interface for it to route IPv6
traffic (static or dynamic).  The setting is per-interface and works
the same way as IPv4 forwarding.

The following table shows the IPv6 features that the `forwarding`
setting controls when it is *Enabled* or *Disabled*:

| **IPv6 Feature**                         | **Enabled** | **Disabled** |
|:-----------------------------------------|:------------|:-------------|
| IsRouter set in Neighbour Advertisements | Yes         | No           |
| Transmit Router Solicitations            | No          | Yes          |
| Router Advertisements are ignored        | Yes         | Yes          |
| Accept Redirects                         | No          | Yes          |

<pre class="cli"><code>admin@example:/config/> <b>edit interface eth0</b>
admin@example:/config/interface/eth0/> <b>set ipv6 forwarding</b>
admin@example:/config/interface/eth0/> <b>leave</b>
admin@example:/>
</code></pre>

## ARP and Neighbor Cache

Static ARP entries (IPv4) and neighbor cache entries (IPv6) can be
configured per interface.  The most common reasons to do so are:

- **Security** — prevent ARP/NDP spoofing by locking critical hosts
  (e.g., a default gateway) to their known MAC addresses
- **Reliability** — ensure reachability of a host even when ARP/NDP
  traffic is suppressed or filtered (e.g., across a strict firewall)

Dynamic entries are learned automatically by the kernel using ARP and
Neighbor Discovery Protocol (NDP), and are visible as read-only
operational state alongside the static ones.

### Static IPv4 ARP Entry

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv4</b>
admin@example:/config/interface/eth0/ipv4/> <b>set neighbor 192.168.1.100 link-layer-address 00:11:22:33:44:55</b>
admin@example:/config/interface/eth0/ipv4/> <b>diff</b>
+interfaces {
+  interface eth0 {
+    ipv4 {
+      neighbor 192.168.1.100 {
+        link-layer-address 00:11:22:33:44:55;
+      }
+    }
+  }
+}
admin@example:/config/interface/eth0/ipv4/> <b>leave</b>
admin@example:/>
</code></pre>

### Static IPv6 Neighbor Entry

<pre class="cli"><code>admin@example:/> <b>configure</b>
admin@example:/config/> <b>edit interface eth0 ipv6</b>
admin@example:/config/interface/eth0/ipv6/> <b>set neighbor 2001:db8::100 link-layer-address 00:11:22:33:44:55</b>
admin@example:/config/interface/eth0/ipv6/> <b>diff</b>
+interfaces {
+  interface eth0 {
+    ipv6 {
+      neighbor 2001:db8::100 {
+        link-layer-address 00:11:22:33:44:55;
+      }
+    }
+  }
+}
admin@example:/config/interface/eth0/ipv6/> <b>leave</b>
admin@example:/>
</code></pre>

The full neighbor table — including dynamically learned entries (origin:
*dynamic*) — is available as operational state via NETCONF or RESTCONF.

> [!NOTE]
> Static neighbor entries take effect immediately on `leave` (commit).
> They are installed as *permanent* entries in the kernel neighbor table,
> which means they are never evicted by the normal ARP/NDP aging process.

[1]: https://www.rfc-editor.org/rfc/rfc3442
[2]: https://www.rfc-editor.org/rfc/rfc8344
[3]: https://www.rfc-editor.org/rfc/rfc8981

[^1]: Link-local IPv6 addresses are implicitly enabled when enabling
    IPv6.  IPv6 can be enabled/disabled per interface in the
    [ietf-ip][2] YANG model.
