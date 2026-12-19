Change Log
==========

All notable changes to the project are documented in this file.

[v26.12.0][UNRELEASED]
-------------------------

> [!IMPORTANT]
> This release includes **breaking changes** for containers.  A
> container network of type `bridge`, i.e., the bridge interface itself
> with its subnets, and the published ports of a container are removed
> from the configuration on upgrade.  The containers that used the
> bridge come up without that connection until it is set up again, see
> [Container Behind a Bridge][ctrbridge].  Containers using an interface
> of their own, e.g., one end of a VETH pair, are not affected.

### Changes

- Upgrade Linux kernel to 6.18.71 (LTS)
- Upgrade Buildroot to 2025.02.21 (LTS)
- WebUI: the listen port, private key and peers of a WireGuard interface
  can now be changed on the interface page
- WebUI: the timezone list is now sorted and searchable
- QoS: classification, remarking, the traffic class table and
  transmission selection are now offloaded to the MediaTek MT7531 switch
  and the switch in the MT7988, i.e., on the BananaPi BPI-R3, BPI-R64,
  BPI-R2 Pro and BPI-R4.  Before, they applied only to frames handled
  by the CPU, see the [QoS guide][qos-mt7531]
- Issue #500: the `get-statistics` action of an Ethernet port now also
  lists every counter the port keeps of its own, under the port's names.
  See them in the CLI with `show interface NAME counters`
- WebUI: an interface of type modem now has its modem, SIM, APN and
  the other bearer settings on the Configure Interfaces page, and in
  the Add Interface dialog
- WebUI: settings on the Configure pages are staged as soon as they
  change, without a Save button.  Apply in the changes panel still
  activates them
- RESTCONF: a change that fails validation is now answered with the
  reason, not only "Validation failed"
- A loopback interface other than `lo` is now refused when configured
- New `infix-diagnostics` YANG model with operations that test the
  network from the device: `start-reachability` (ping),
  `start-path-discovery` (traceroute), `start-lookup` (DNS),
  `start-port-scan` and `start-capture` (tcpdump).  A started test
  reports every result in a notification.  The CLI `ping` and `tcpdump`
  commands and the WebUI Diagnostics page now use them, so NACM decides
  who may run a test
- Operators can run every diagnostics tool, guests can ping and look up
  names, see [NACM][nacm].  The rules for that are added to existing
  configurations on upgrade
- New CLI command `traceroute`, with `rounds` it shows loss and
  round-trip time per hop
- New CLI command `show diagnostics`, lists the running ping,
  traceroute and capture sessions.  A session that nobody follows is
  stopped after a minute
- CLI: the `ping` option `flood` is gone
- CLI: new `tcpdump` option `duration` stops a capture after a number
  of seconds, see [tcpdump][cli-tcpdump]
- A capture can report the raw packets, with `format raw`.  Use it to
  follow the traffic on the device live in Wireshark on your own
  computer, see [tcpdump][cli-tcpdump]
- WebUI: MTR is now the Rounds setting of Traceroute, and Nmap is
  called Port scan
- WebUI: new Capture tab on the Diagnostics page, lists the packets on
  an interface
- Upgrade from a bundle uploaded to the device over HTTPS, with a token
  from the new `infix-system:request-upload` RPC, see [Upgrading][upgrade-upload]
- An upgrade is now refused if the new software cannot load the startup
  configuration.  Nothing is written, and the error names the setting
  at fault, see [Upgrading][upgrade-check]
- CLI: the `force` option of `upgrade` is removed
- The `update-install-failed` alarm now says why the install failed
- New `get-statistics` action on the `qos` container of a port, reads the
  frames each traffic class has sent.  `show interface NAME` lists them
- New `get-mesh-paths` action on the `mesh-point` container of a Wi-Fi
  interface, lists the mesh nodes the device has a path to and the peer
  each is reached through.  `show interface NAME` and the interface
  page in the WebUI list them, see [Mesh Paths][mesh-paths]
- `show interface NAME` now starts with a line that sums up the
  interface, its type, status and link speed, followed by titled groups:
  link, addresses, DHCP client, traffic, and so on.  Rows without a value
  are left out, and the description of the interface is shown
- DHCP changes:
  - New DHCP relay agent, with support for option 82, the relay agent
    information option.  It relays per bridge port, to a server in the
    network or on the device itself.  The new `show dhcp-relay` command
    lists counters and the last client of each port, see [DHCP
    Relay][dhcp-relay], issue #438
  - DHCP server: a static host can match on option 82, circuit-id and
    remote-id, for an address per port, and has a `preempt` setting that
    lets a replacement device take over the address at once, see
    [DHCP Server][dhcp-port], issue #705
  - DHCP server: every new /24 subnet gets an address pool, .100 to
    .250, not only the first one.  Removing the server no longer leaves
    its default options behind
  - DHCP client: the state of the client and its lease, i.e., server,
    lease time, when it expires, the options in use, and with DHCPv6 the
    delegated prefixes, can now be read from the interface.  It is shown
    by `show interface IFNAME` and on the page of the interface in the
    WebUI, see [DHCP Client Status][dhcp-client]
- SNMP: the agent now also serves BRIDGE-MIB, Q-BRIDGE-MIB, ENTITY-MIB and
  ENTITY-SENSOR-MIB, read-only like the rest, see [SNMP][snmp], issue #496
- A bridge port now shows its `port-number` in the operational datastore,
  the number that identifies it in spanning tree and in the BRIDGE-MIB
- A bridge with spanning tree now shows its root path cost, and the
  forward delay and max age set by the root bridge, in the operational
  datastore.  Each port shows the root bridge and root path cost of its
  designated bridge
- A modem now shows its manufacturer, model, revisions and serial number
  in the standard leaves of its hardware component, as other hardware does.
  The same leaves in `modem-state` are deprecated
- WebUI: new DHCP Services page under Configuration.  For the DHCP
  server it has the subnets with their pool, options and static hosts.
  For the DHCP relay agent it has the interfaces to relay from, the
  ports of a bridge to leave out or trust, and option 82.  A setup
  wizard asks what the device should do, e.g., give the device on each
  port a fixed address, and sets up the server, the relay agent, or
  both.  The DHCP status page shows the counters of the relay agent and
  the last client of each port
- Containers are now run directly by the `crun` OCI runtime, supervised
  by the system's service manager, instead of podman.  A container runs
  from a single read-only image file in the Singularity Image Format
  (SIF), which is never unpacked: an image embedded in the Infix image,
  `/lib/oci/NAME.sif`, a SIF image fetched from a URL, or a Docker (OCI)
  image from a registry or an archive, which is converted to a SIF
  image when fetched.  A container with a large image no longer slows
  down booting, and a container removed from the configuration leaves
  nothing behind on disk except its named volumes.  An image
  configuration naming an archive in `/lib/oci` keeps working.  Named
  volumes are carried over when upgrading, the images podman stored
  are removed.
- A container can run without an image.  It then runs the software of
  Infix itself, from the system image, e.g., a second web server or DNS
  and DHCP server with a configuration of its own as a content mount,
  see [Containers Without an Image][ctrsystem]
  The `container` tool replaces `podman` in the shell.  The admin-exec
  commands `container remove` and `container save`, and the port,
  detach and checksum options of `container run` and `container load`
  are gone, see [Containers][containers]
- The network outside a container is set up like for any other
  interface.  An interface declared a `container-network` is moved into
  the container that lists it, with its addresses and the container's
  routes, and that is all.  The container bridge that created VETH
  pairs, handed out addresses and masqueraded on its own is gone, as
  are published ports: use a regular bridge with VETH pairs, IP
  forwarding on the interfaces, and port forwarding and masquerading in
  the firewall, see [Container Behind a Bridge][ctrbridge].  The `type`
  of a `container-network` is deprecated: `host` is still accepted,
  also in a factory-config, `bridge` is refused

### Fixes

- The routing table could be missing from the operational data until
  the next route change, if the device was heavily loaded at boot
- CLI: a command still running when its SSH session was lost is now
  stopped, before it ran on with nobody able to stop it
- CLI: the last lines a command prints after Ctrl-C, like the statistics
  of a ping, were sometimes cut off
- WebUI: "Reboot after successful upgrade" had no effect when the
  bundle was uploaded from the browser, and the progress of the
  installation was not shown
- Firewall: a change to a bridge port or LAG member, with nothing changed
  in the firewall, left the firewall without zones and policies.  All
  traffic to the device was then rejected until the firewall was
  reconfigured or the device rebooted
- Spanning tree: some valid changes of `forward-delay` and `max-age` were
  refused, e.g., 10 and 18 seconds from the defaults, and left the
  interfaces unconfigured.  A `max-age` above 2 × (`forward-delay` - 1)
  is now refused when the configuration is validated
- Spanning tree on Microchip SparX-5 and LAN969x switches: after a
  topology change, traffic to an address learned before the change was
  still sent out the old port and lost, until the owner of the address
  sent a frame of its own
- The operational data could show the link state, speed and addresses
  of an interface up to 15 seconds late after a configuration change,
  and a `link-down` alarm could be raised for a link that was already up
- Fix #1611: background traffic prioritized above best effort on devices
  with more than one switch chip
- Fix #1855: member ports of a LAG in LACP mode were missing from
  `show interface` and the operational data
- Fix #1880: Python error in `show bridge stp` during a topology change
- Fix Wi-Fi station roaming on Raspberry Pi
- IGMP/MLD snooping: when one of several receivers behind a bridge port
  left a group, a single lost query or report cut the multicast for the
  others on that port for up to a second
- DHCP client: an interface could keep its fallback link-local address,
  169.254.x.y, after the DHCP client was removed from it
- Banana Pi BPI-R3: no button rebooted the device.  The WPS button now
  does, the RST button is not used, see the [board README][bpi-r3-buttons]
- LACP: the operational data of a link aggregate and its member ports
  could show an old LACP state, e.g., a partner that was not yet
  collecting and distributing, long after the link was in full use
- Every address or link change on an interface made the system read
  the state of all interfaces again, a heavy load on small systems when
  many interfaces change at once
- BPi-R3: the system crashed and rebooted in a loop when the Wi-Fi
  firmware failed to start, e.g., with some serial adapters attached
- A Wi-Fi mesh point stayed down after a radio channel change, until it
  was restarted by hand
- A Wi-Fi repeater on a WDS backhaul could reconnect without getting any
  traffic through, until it was reconnected again
- Mesh points no longer show up in the Wi-Fi network scan
- Wi-Fi: an access point with security mode `wpa2-personal` and band
  steering stopped all access points of the device
- WireGuard: a tunnel to a peer with an IPv6 endpoint could stay down
  after the configuration was applied, until the interface was
  reconfigured or the device rebooted
- WebUI: an RSA or EC private key in PKCS#8 format, the default of
  OpenSSL 3, could not be added to the keystore
- WebUI: the automatic logout never happened while the dashboard was open
- WebUI: the backup downloaded from the Backup page could not be picked
  for restore
- WebUI: bridge STP and multicast settings could not be saved on a
  bridge that did not have them, and switching a LAG to LACP failed
- WebUI: names with a colon, plus or equals sign, e.g., an IPv6 NTP
  server, gave a URI syntax error when changed or removed
- WebUI: a page under Configure that could not get the YANG models of
  the device waited for them forever.  It now says what went wrong and
  tries again by itself
- WebUI: moving, removing or deleting the last user with full access is
  now refused, and a deleted user is also removed from its group
- WebUI: the reboot page waits for a slow device, and a newly installed
  version is shown as pending until the reboot
- WebUI: saving in Edit all only writes the settings that were changed,
  and adding the first entry of a list no longer fails
- WebUI: a DHCP client ID, DUID or route preference could not be
  cleared, and ARP check and information-only could not be turned off
- WebUI: picking a service for a firewall zone dropped the ones already
  picked, unless Ctrl or Shift was held.  Fields that take several
  values now have a checkbox per value, and long lists a search field
- WebUI: resetting the advertised speeds of an interface left the old
  choice on the page until it was reloaded
- WebUI: saving the Ethernet settings of an interface, or resetting its
  advertised speeds, stored auto-negotiation as enabled and listed it
  as a pending change, although nobody had changed it
- WebUI: saving the radio settings on the Hardware page removed the
  channel width of the radio
- WebUI: the security mode of an access point showed as
  `wpa2-wpa3-personal` when it was not set, and was saved as that.  The
  default is `auto`
- WebUI: the bridge port and bridge multicast settings stored default
  values that nobody had set, as pending changes
- WebUI: MDI-X is only offered with auto-negotiation off.  With it on
  the choice was dropped, yet reported as staged
- WebUI: the Users & Groups page showed NACM as disabled and gave every
  group the same permissions
- WebUI: the NTP page showed the poll interval as a power of two, now in
  seconds.  It also lists a server the client cannot reach, with the
  state of each server
- WebUI: an LLDP neighbor's management address was shown in hex
- WebUI: a bridge port without link was shown as `disabled` on the
  Interfaces page, now `lower-layer-down` as in the CLI
- WebUI: after acknowledging, closing or clearing an alarm, the Alarms
  page showed the list as it was before.  The count in its header now
  leaves out closed alarms
- WebUI: View all showed a setting the device does not report as `false`
- WebUI: a ping count out of range, and a bad pattern in the log filter,
  were taken without a word
- WebUI: deleting one NTP server removed all of them
- WebUI: a firewall policy could not be added, its zone fields stayed
  disabled
- WebUI: adding an interface with the name of an existing one changed
  the type of that interface.  The name is now refused
- WebUI: an error from the Add Interface dialog, or from the WiFi
  settings of an interface, was not shown
- WebUI: a new WiFi secret created from the interface page was not put
  to use on the interface
- WebUI: enabling spanning tree on a bridge, a port's own QoS settings
  and 802.11r stored default values that nobody had set
- WebUI: the names of users, QoS profiles and files on the Advanced page
  were not checked before they were sent
- WebUI: the DNS client page offered a port setting the device lacks
- WebUI: a PPPoE or modem interface could not be added, the OK button
  of the Add Interface dialog was disabled for them.  The type `other`,
  which the device cannot create, is no longer offered
- WebUI: a symmetric key could be stored without a value
- QoS: a port classified in software logged `Invalid traffic class`
  errors in the kernel log at boot, seen on the `wan` port of the
  BananaPi BPI-R2 Pro.  Classification was not affected
- Tab completion of `show` in the shell did not offer `alarm`,
  `dhcp-relay`, `fdb`, `modem`, `ospf6`, `ripng` and `snmp`.  An unknown
  command now lists the ones that exist
- WiFi: a scan on a radio that cannot scan while it runs an access point
  failed with `Operation not supported (-95)`, now with the reason
- A bridge with, e.g., LLDP in `ieee-group-forward` did not forward it
  between switch ports on LAN969x

[upgrade-upload]: https://www.kernelkit.org/infix/latest/upgrade/#uploading-a-bundle
[upgrade-check]: https://www.kernelkit.org/infix/latest/upgrade/#startup-configuration-check
[cli-tcpdump]: https://www.kernelkit.org/infix/latest/cli/tcpdump/
[dhcp-relay]: https://www.kernelkit.org/infix/latest/dhcp-relay/
[mesh-paths]: https://www.kernelkit.org/infix/latest/wifi/#mesh-paths
[dhcp-port]: https://www.kernelkit.org/infix/latest/dhcp/#address-per-port
[dhcp-client]: https://www.kernelkit.org/infix/latest/ip/#dhcp-client-status
[bpi-r3-buttons]: https://github.com/kernelkit/infix/tree/main/board/aarch64/bananapi-bpi-r3#buttons

[containers]: https://www.kernelkit.org/infix/latest/container/
[ctrbridge]: https://www.kernelkit.org/infix/latest/container/#container-behind-a-bridge
[ctrsystem]: https://www.kernelkit.org/infix/latest/container/#containers-without-an-image

[v26.11.0][] - 2026-11-30
-------------------------

### Changes

- Upgrade Buildroot to 2025.02.20 (LTS)
- Upgrade Linux kernel to 6.18.66 (LTS)
- Upgrade firewalld to 2.3.4
- Add support for `ietf-alarms` ([RFC 8632][ietf-alarms]), a complete alarm
  system.  For details see the [Alarms][alarms] section in the User's Guide
- NETCONF and RESTCONF changes:
  - RESTCONF clients can now subscribe to notifications and read them
    as an event stream, see [Notifications][restconf-notif]
  - New `infix-system:whoami` RPC, returns the calling user and its NACM
    groups, see [NACM][nacm]
  - Requests now get 120 seconds to complete, up from 60
- Operational data changes:
  - The OSPF and RIP routing tables are no longer operational data.
    They are read on request with the new `get-routes` action on the
    OSPF and RIP instances
  - The Ethernet frame counters of a port are no longer operational
    data.  They are read on request with the new `get-statistics` action
    on the Ethernet container of the interface
  - Interfaces now also report their multicast, discard and error counters
  - The CPU model, number of cores and current clock frequency have been
    added.  See the CLI `show hardware` and `show system` commands, or the
    WebUI Overview and Hardware pages
- Board and build changes:
  - [New board][saline] support, [Packet Architects][parc] based 4 x 10
	Gbps TSN switch on an FPGA PCIe card
  - Banana Pi BPI-R64: the board identity, base MAC address included,
    can be stored in `/mnt/aux/vpd.bin`, see [VPD][vpd].  Requires a
    bootloader from v26.11.0 or later
  - Banana Pi BPI-R2 Pro: the CPU now runs at up to 2 GHz
  - NanoPi R2S Plus: support for eMMC, locking of both USB ports, and
    the optional RTL8822CS Wi-Fi module
- CLI changes:
  - Numeric settings now accept SI and IEC unit suffixes, e.g., `set rate
    200M`, for more information, see [CLI Configure Context][cli-numbers]
  - `show dhcp-server` now includes the server statistics, use `show
    dhcp-server brief` to only show the leases.  The `statistics` and
    `detailed` keywords are removed
- The software update service is only started when needed, otherwise it
  is listed as stopped in `show services`
- LLDP changes, see [Discovery][lldp-mgmt]:
  - All addresses of the device are advertised as management addresses,
    not only the first IPv4 and IPv6 address.  The new
    `management-interface` setting limits them to selected interfaces
  - A new neighbor is answered at once, see the `message-fast-tx`
    setting, issue #181
  - Neighbor system name and management addresses are added to the
    operational data
- QoS changes, see [QoS][qos]:
  - IEEE 802.1Qav credit-based and IEEE 802.1Qbv time-aware shapers, on
    products built with the TSN feature
  - QoS profiles, port settings defined once as a `system qos-profile`
    and shared by any number of ports
  - Hardware offloading support for traffic classes and shapers on Microchip
    LAN969x (Laguna) based products, like the Novarq Tactical-100
  - New CLI command `show qos`, and QoS state in `show interface NAME`
  - The operational datastore reports the QoS settings each port runs,
    and what the port can offload
  - The `algorithm` of a traffic class is now an `infix-qos` identity, limited
    to what is actually supported.  Configuration files migrated on upgrade
  - The port's `qos egress rate-limit` is renamed `qos egress-shaper`.
    Saved configurations are migrated
  - New shell tool `ptping`, measures one-way latency and gate schedules
    with hardware-timestamped PTP probes
- Wi-Fi changes, see [Wi-Fi][wifi]:
  - Support for Qualcomm WCN6855 cards, e.g., the QCNFA765
  - Radio settings the hardware does not support are now refused: band,
    channel, channel width, interface mode and number of access points
  - A radio without a band no longer accepts a channel, channel width
    or legacy rates.  Saved configurations are migrated
  - New `client-isolation` setting for access points, e.g., for a guest
    network
  - Radio operational data: the supported interface modes and channels
    of each band are added, as are the band, channel, channel width,
    frequency and TX power in use.  The unused `noise` leaf is removed
  - Station operational data: the 802.11 standard of the connection and
    the `tx-retries` and `tx-failed` counters are added.  Signal, rates
    and counters are now current when read
- WebUI changes:
  - New QoS and TSN configuration and status pages
  - New PTP pages, under Configuration and Status
  - New pane to the right of every page, showing staged changes as a
    diff against the running configuration, and unsaved changes as a
    diff against the startup configuration, both in the format of the
    CLI `diff` command.  The Apply and Abort
    buttons have moved there, next to the diff they act on, as has
    saving to the startup configuration.  Apply & Save is gone, it is
    now two steps.  Staged changes are kept when a page is reloaded
  - Status, Configure and Maintenance are now tabs in the top bar, with
    Configure renamed to Configuration.  The menu to the left lists only
    the pages of the selected tab.  Switching tab from a page that
    exists in both, e.g., PTP, opens the same page in the other tab.
    The hostname has moved to the right of the top bar

### Fixes

- Fix #1393: allow more than one Wi-Fi station interface on a radio, as
  long as only one of them is enabled
- A user named like a built-in account or group, e.g., `wheel`, replaced
  it.  Such names are now rejected
- The factory password hash in the VPD was readable by all users, not
  only administrators
- A disabled Ethernet interface in the startup configuration made the
  Raspberry Pi and other boards of the same kind boot into Fail Secure
  mode
- Raspberry Pi 4: the console on the Raspberry Pi touch display was
  shown upside down.  The display is now rotated 180 degrees, which is
  how it sits in the standard Raspberry Pi cases
- Fixes contributed by Dave Seddon:
  - A container `command` with `$(...)` or `$VAR` in it was expanded on
    the host
  - An interface could be renamed from inside a container to a string
    the host then ran as a command
  - An interface description with a `#`, a quote or a line break in it
    broke the setup of that interface, and could add `ip` commands to it
  - A host name starting with `-` was taken as an option by `copy` with
    an `scp://` URL, and by the CLI `ssh` command
  - `copy` with an `scp://` URL accepted a server whose host key had
    changed
  - The CLI kept its supplementary groups when adding a host to a
    user's known SSH hosts
  - The SSH host private key was briefly visible in the process list
    when it was installed
  - An mDNS host name with a quote in it hid that neighbor from the
    mDNS neighbor list
  - A fault reading one kind of operational data took all operational
    data offline
  - Changes to the access control rules leaked memory
  - The network browser at network.local kept slow and idle connections
    open forever
  - WebUI: any user could read all logs and run diagnostics.  The Logs
    and Diagnostics pages are now only offered to users who may read
    the access control rules, the same as Users & Groups
  - WebUI: a link on another site could make a logged-in browser start
    a ping, trace or scan from the device
  - WebUI: the check against requests from other sites trusted an
    `X-Forwarded-Host` header sent by the browser
  - WebUI: a percent-encoded `..` in a request path was not caught by
    the RESTCONF path check
  - WebUI: MD5 is no longer offered as a password hash
- A configuration change that could not be applied was reported as successful
- Adding several interfaces in one change could time out on a small device
- Removing interfaces used by containers could time out on a small device
- Failed Wi-Fi and PPP connections from extra characters in decoded passwords
- A rejected host name is now explained in human-readable form
- RESTCONF: a request that timed out got the WebUI startup page as its
  reply, not a plain 504
- Bridge fixes:
  - A change to a VLAN filtering bridge with spanning tree enabled was
    not applied
  - Disabling spanning tree on a bridge left its ports disabled
- Routing fixes:
  - A route learned from OSPF or RIP could stay inactive after its
    address was removed from a local interface
  - OSPF: after a restart, a device could keep a stale copy of its own
    routes from a neighbor.  Also, routes marked never to age could
    still age out
- Operational data fixes:
  - `show interface` was slow, in particular on devices with a modem
  - The octet counters of an interface stopped counting after a while
  - The DHCP server counters were always zero, and the lease list was
    not updated when clients came and went
  - LLDP: a device with a Wi-Fi interface announced its WLAN access
    point capability as disabled
- Hardware fixes:
  - NanoPi R2S: the LAN port got a random MAC address on every boot
  - Locking a USB port left a hub plugged into it authorized
  - Microchip LAN969x (Laguna): PTP did not run on bridge ports
  - x86_64: the `.qcow2` disk image had no free space, so a virtual
    machine lost its configuration on reboot.  The image now grows to
    8 GiB on first boot
  - x86_64: upgrade failed when the new system image differed in size
    from the installed one
- Wi-Fi fixes:
  - Wi-Fi interfaces could be renamed at boot, e.g., to `wlan123`, and
    were then not configured
  - Changing the mode of a Wi-Fi interface, e.g., from station to mesh
    point, failed
  - A mesh point could start on the channel next to the configured one
    and never find its peers
  - The supported channels of a radio listed only the last channel of
    each band, and the 6 GHz band could be missing
- WebUI fixes:
  - The Wi-Fi status page did not show the interfaces of a radio, or
    their stations
  - The DHCP page did not show that the server was enabled
  - The live log view, running diagnostics and the upgrade progress
    were cut off after 15 seconds
  - A rejected value is now reported with the name of the field and
    the reason
  - A confirmation dismissed with Esc could run along with the next
    confirmed action.  All confirmations now use the same in-page dialog
  - Deleting an interface left references to it, and the next apply
    failed
  - A WireGuard key generated on the keystore page was rejected
  - Changes were refused as Forbidden when the WebUI was reached through
    a port forward or tunnel

[ietf-alarms]: https://www.rfc-editor.org/rfc/rfc8632.html
[parc]:  https://www.packetarc.com/
[saline]: https://github.com/kernelkit/infix/blob/main/board/x86_64/sailfish-saline/README.md
[webui-home]: https://github.com/kernelkit/infix/blob/main/src/webui/README.md
[alarms]: https://www.kernelkit.org/infix/latest/alarms/
[restconf-notif]: https://www.kernelkit.org/infix/latest/scripting-restconf/#notifications
[nacm]: https://www.kernelkit.org/infix/latest/nacm/#example-factory-configuration
[cli-numbers]: https://www.kernelkit.org/infix/latest/cli/configure/#large-numbers
[lldp-mgmt]: https://www.kernelkit.org/infix/latest/discovery/#lldp-management-addresses

[v26.10.0][] - 2026-10-30
-------------------------

> [!IMPORTANT]
> This release includes **breaking changes** for x86_64 systems.  The
> bootloader and disk layout are new, see [Boot Procedure][boot], so an
> existing x86_64 installation cannot be upgraded with a bundle:
>
> - Back up your `startup-config.cfg`
> - Reinstall from the new disk image, `infix-x86_64.disk`, or replace
>   the disk of a virtual machine with `infix-x86_64.qcow2`
> - Restore your `startup-config.cfg`
>
> Other architectures are not affected.

### Changes

- Upgrade Linux kernel to 6.18.60 (LTS)
- Upgrade libyang to 6.4.13, sysrepo to 5.2.27, libnetconf2 to 4.6.4,
  netopeer2 to 2.8.21, and rousette to the latest development version
- Operational data is returned much faster, from the CLI, NETCONF,
  RESTCONF and the WebUI, also on devices with many interfaces
- Add cellular modem (WWAN) support, not part of the default builds, see
  the [Modem User's Guide][modem]
- PPPoE client support, issue #1569, for more information, see [PPPoE
  Client][pppoe] in the User's Guide
- x86_64: GRUB is replaced by Barebox, and the system image is a signed
  Discoverable Disk Image (DDI), verified at boot with UEFI Secure Boot,
  see [Boot Procedure][boot]
- Changing an interface setting that does not need it, e.g., an IP
  address or a bridge port's STP cost, no longer takes the link down
- New boards:
  - [Banana Pi BPI-M1][bpi-m1] (Allwinner A20), 32-bit Arm
  - [Banana Pi BPI-R2 Pro][bpi-r2-pro] (Rockchip RK3568), Aarch64
  - [Banana Pi BPI-F3][bpi-f3] (SpacemiT K1), RISC-V
- New bootloader defconfig for the StarFive VisionFive2
- Board and factory configuration changes:
  - Boards without a VPD EEPROM can store their identity, base MAC
    included, in `/mnt/aux/vpd.bin`, see [VPD][vpd]
  - Banana Pi BPI-R3, R4, Vero W6m, Tactical 1000 and EV23X71A ports
    get permanent addresses derived from the chassis MAC
  - Banana Pi BPI-R4: EEPROM image for Wi-Fi cards without one, e.g.,
    the BPI-MT7615, similar to `/mnt/aux/vpd.bin` (above)
  - Support for Intel AX210 Wi-Fi cards
  - The router factory configs enable IPv6 on the LAN bridge, and
    install new releases unattended every Sunday at 03:00.  To stay on a
    release, remove `unattended-update` from the software settings
  - LAN969x boards: `symreg` switch register tool for debugging, see
    the [board README][lan969x]
- Hardware changes:
  - USB ports are named `usb`, `usb1`, `usb2` ..., lowercase like every
    other component.  Existing configurations are migrated
  - `show hardware` lists the devices plugged into each USB port, see
    [USB Ports][usb] in the User's Guide for more details
  - A GPS receiver can be anchored to its USB port, see [GPS receivers][gps]
  - New `locate` command and RPC, blinks the board's LEDs to identify the
    chassis, see [Locate][locate]
- Routing changes:
  - Add IPv6 dynamic routing: [RIPng][ripng] and [OSPFv3][ospfv3]
  - Configurable OSPF auto-cost reference bandwidth, issue #1576
  - The OSPF and RIP augments moved to the new YANG modules `infix-ospf`
    and `infix-rip`.  NETCONF and RESTCONF clients must use the new names
  - Support building without FRR, static routing only, issue #1670.  The
    minimal defconfigs and the 32-bit Arm build are built this way
- QoS changes, see [QoS][qos]:
  - Per-port Quality of Service: trusted PCP or DSCP, priority maps,
    traffic classes with strict-priority or weighted transmission
    selection, and PCP and DSCP remarking.  Every port gets IEEE 802.1Q
    defaults, replacing the fixed boot-time queue setup
  - Per-port egress rate limit
  - Marvell LinkStreet 88E6390 and 88E6393X offload QoS to the switch
- Bridge changes:
  - Unicast forwarding database (FDB), with static entries, a
    configurable aging time, and `show bridge fdb`, see [FDB][fdb]
  - MLD querier for IPv6 next to the IGMP querier, and the active querier
    in operational status, see [Multicast Filtering and Snooping][mcast]
  - CLI: `check`, `commit`, and `leave` warn about bridge ports with a
    missing or mismatched PVID, issue #354
- Wi-Fi changes:
  - 4-address (WDS) links for wireless bridges and repeaters, see [WDS
    Backhaul and Repeaters][wds]
  - Configurable station roaming, see [Station Roaming][roaming]
  - Clients are moved to another access point before theirs stops, and
    access points on different devices share keys ahead of a roam
  - Band steering also moves clients already connected on 2.4 GHz
  - 802.11r `key-holder-secret`, see [Fast Roaming][fastroam]
  - Lower latency for power-saving clients
  - The country code is one system-wide setting, `hardware wifi
    country-code`.  Existing configurations are migrated
  - Wi-Fi interfaces get unique addresses derived from the chassis MAC
  - Channel survey and network scan are actions run on request, which
    replace the `survey` and `scan-results` containers, see [Channel
    Survey][survey]
  - An open access point on 6 GHz is refused, the band requires WPA3
- Check for a new software release on demand, see [Unattended Software
  Updates][unattended]
- RESTCONF requests are rate limited per client, see [RESTCONF Rate
  Limit][ratelimit]
- Switch boards advertise one of their port addresses as LLDP chassis ID
- WebUI changes:
  - New Routing configuration page for OSPF and RIP
  - Ports and Health cards on the Overview page
  - Cellular modems and SIM cards on the Hardware page
  - Status pages refresh themselves, the interval is set in the user menu
  - A login lasts at most 24 hours, also with Auto-logout set to Off

### Fixes

- Fix #1423: the route preference setting was ignored for the DHCPv6
  default route
- The safe character set introduced in v26.09.0 was too strict for DHCP
  client options, syslog `pattern-match` and `property-filter`, and DHCP
  server `client-id`
- LAN clients could not reach the Internet with the factory config of
  the Banana Pi R3, R3 mini, R4, R64, NanoPi R2S and Vero W6m
- A bridge port recreated with a new address lost its tagged VLANs
- Removing the DHCPv6 client from an interface could leave its routes
- LLDP neighbors were listed without system name, descriptions, and
  capabilities
- Operational data journal snapshots held secrets and were readable by
  any local user
- Web server logs could fill up the disk, they now go to syslog and the
  rotated `/var/log/web` log file
- Firewall: dynamic address-set entries were lost on a reload, and the
  hosts they allow were blocked until the reload was done
- PTP fixes:
  - Ports with PHY timestamping, e.g., LAN969x copper ports, kept
    dropping to the faulty state
  - The IEEE 802.1AS link delay threshold defaults to 10 us with hardware
    timestamping, and can be set per port with `mean-link-delay-thresh`
  - Transparent clocks, and boundary clocks with the IEEE 802.1AS profile
    or a domain other than 0, logged "Waiting for ptp4l..." every second
  - The operational `delay-mechanism` of a `common-p2p` port, or of one
    with no mechanism, read `e2e`
- LAN969x fixes, e.g., Tactical 1000 and EV23X71A:
  - Ports outside a bridge could stop receiving multicast, e.g., IPv6
    neighbor discovery and mDNS
  - The IP address of a bridge was unreachable from its ports, a bridge
    without VLANs forwarded nothing, and OSPF, IGMP and other link-local
    multicast did not reach the bridge
  - VLAN interfaces on bridge ports received nothing, or sent with an
    extra VLAN 0 tag
  - STP did not converge, and link aggregates in a bridge did not
    forward.  Link aggregates are now offloaded to the switch
  - PTP could stop on every port until reboot
  - Traffic between 10 Gbps ports was limited to about 940 Mbps on the
    TSN and RED variants of the switch
  - Copper ports could stay down, or come up with one direction dead.
    PTP never worked on the Tactical 1000 copper ports
- Hardware fixes:
  - The VPD manufacturer was missing from operational status
  - Hardware status was missing when a sensor label had characters not
    allowed in a sensor name, e.g., on the Allwinner A20
  - Banana Pi BPI-R4: no PCIe card was detected
  - Banana Pi BPI-R3 and R64: switch ports could get stuck without link,
    and STP did not work on a VLAN-aware bridge
- USB fixes:
  - On boards with a USB 3 port every port was listed twice, and locking
    one left it usable by USB 3 devices
  - Locking a USB port, or removing it from the configuration, left an
    already plugged-in device usable
- Wi-Fi fixes:
  - Fix #1679: a station added to a scan-only interface did not connect
    until a reboot
  - Stations could not connect to WPA3-only access points, e.g., all on
    6 GHz, and scan results listed them as WPA2-Personal
  - Fast roaming (802.11r) between devices failed for WPA3 clients
  - Changing the MAC address of an access point could leave the access
    points on that radio down
  - Moving an access point to another radio did not work
- WebUI fixes:
  - RIP and OSPF could not be set up in the advanced editor
  - Uploading a software bundle failed on slow storage
  - The Overview page showed the hostname template and never the boot
    partition
  - A damaged schema cache crashed the WebUI at every start

[bpi-m1]: https://github.com/kernelkit/infix/blob/main/board/arm/bananapi-bpi-m1/README.md
[bpi-r2-pro]: https://github.com/kernelkit/infix/blob/main/board/aarch64/bananapi-bpi-r2-pro/README.md
[bpi-f3]: https://github.com/kernelkit/infix/blob/main/board/riscv64/bananapi-bpi-f3/README.md
[lan969x]: https://github.com/kernelkit/infix/blob/main/board/aarch64/microchip-lan969x/README.md
[pppoe]: https://www.kernelkit.org/infix/latest/pppoe/
[modem]: https://www.kernelkit.org/infix/latest/modem/
[qos-mt7531]: https://www.kernelkit.org/infix/latest/qos/#mediatek-mt7531
[vpd]: https://www.kernelkit.org/infix/latest/vpd/#vpd-file-on-the-aux-partition
[usb]: https://www.kernelkit.org/infix/latest/hardware/#usb-ports
[gps]: https://www.kernelkit.org/infix/latest/hardware/#anchor-a-gps-receiver-to-a-usb-port
[locate]: https://www.kernelkit.org/infix/latest/hardware/#locate
[ripng]: https://www.kernelkit.org/infix/latest/routing/#ripng-routing
[ospfv3]: https://www.kernelkit.org/infix/latest/routing/#ospfv3-routing
[fdb]: https://www.kernelkit.org/infix/latest/bridging/#unicast-forwarding-database
[qos]: https://www.kernelkit.org/infix/latest/qos/
[mcast]: https://www.kernelkit.org/infix/latest/bridging/#multicast-filtering-and-snooping
[wds]: https://www.kernelkit.org/infix/latest/wifi/#wds-backhaul-and-repeaters
[roaming]: https://www.kernelkit.org/infix/latest/wifi/#station-roaming
[fastroam]: https://www.kernelkit.org/infix/latest/wifi/#fast-roaming-between-access-points
[survey]: https://www.kernelkit.org/infix/latest/wifi/#channel-survey
[boot]: https://www.kernelkit.org/infix/latest/boot/
[ratelimit]: https://www.kernelkit.org/infix/latest/management/#restconf-rate-limit

[v26.09.0][] - 2026-09-30
-------------------------

> [!IMPORTANT]
> This release includes **breaking changes**.  Several configuration
> strings are now limited to a safe character set, and a `startup-config`
> with a value outside these limits fails validation on boot, leaving the
> system in `failure-config`.  Read [Limitations][limits] before upgrading.

### Changes

- Upgrade Linux kernel to 6.18.54 (LTS)
- Upgrade Buildroot to 2025.02.18 (LTS)
- Upgrade FRR to 10.5.5
- Support bundle changes:
  - The shell command `support collect` now redacts private keys, password
    hashes and other secrets from configuration files in the archive by
    default, use `--no-redact` to keep them.
  - The environment dump is no longer collected
  - A new `/infix-system:support-collect` RPC, for collecting support data
    over NETCONF or RESTCONF.  The archive is returned base64 encoded, up to
    16 MiB, larger ones are left on the device for out-of-band fetching.
    Access is limited to users in the NACM `admin` group
  - WebUI: the support bundle is collected with the new RPC, as the
    logged-in user
- Add support for unattended software updates, letting a unit track an RSS/Atom
  release feed on a schedule and install a newer release to the inactive
  partition on its own, then either reboot to activate it or leave it staged for
  the next reboot, see [Unattended Software Updates][unattended]
- The factory configuration now provides two schedules, `nightly` and `weekly`,
  ready to be referenced by any scheduled feature
- Features that run on a schedule are now active as soon as they reference
  one, see [Scheduling][schedule] for details
- Add Novarq Tactical-1000 support: LAN9696 (Laguna) switch with 24 GbE copper
  ports, four SFP+ cages, and a management port, booting Infix from eMMC with
  the usual A/B slots, see the [board README][tactical] for details
- CLI changes:
  - The `configure` command takes an optional path to start in a sub-context
    directly, e.g., `configure system authentication`
  - Partial commands can now be entered as long as they are unambiguous, e.g.,
    `sh int` for `show interface`
  - CIDR notation for IP addresses, e.g. `set ipv4 address 192.168.1.1/24`.
    An address without prefix length gets a classful default: /8, /16, or /24
  - The `dir` command lists directories as the logged-in user, so it shows
    only what that user may read
  - The `edit` command now also edits settings interactively: passwords
    and keys are prompted for, `binary` settings open in the text editor, and
    `string` settings are edited on a line prefilled with the current value
  - The `text-editor` and `change` commands are removed, see `edit` above
  - Add `edit` and `clear` verbs to admin-exec: `edit datetime` and
    `edit boot-order` prompt with the current value, `clear dhcp-server
    statistics` replaces `dhcp-server clear-statistics`.  `set datetime` now
    also accepts free-form input, e.g., `14:05`, and echoes the ISO-8601
    value it sets, see <https://xkcd.com/1179/> for details
  - Add `log` command to admin-exec, for logging a message to the system
    log, e.g., `log severity warning Kilroy was here`
  - The `remove` command now offers the startup-config as a possible
    alternative, and warns about the consequences (factory reset)
  - Add `rename` command, for renaming or moving a file without copying it,
    e.g. `rename startup-config backup`
  - File system completion with Tab, for `copy`, `rename`, `remove`, and
    `dir`, limited to the directories those commands accept
  - The `copy` and `remove` commands now also accept files in `/var/lib`,
    `/var/tmp`, and `/tmp`.  Files written there are world-readable, and
    the `.cfg` extension is only added for files in `/cfg`
- Add an `/infix-syslog:log` RPC, for injecting messages in the system log
  over NETCONF/RESTCONF, issue #1639.  The operation is restricted to users in
  the `admin` group by default
- Add `/system/advanced` for low-level system customization, available in
  the WebUI from the Configure > Advanced page, issue #463:

  - `rc.d`: user scripts stored in the configuration, run once at boot
    after the startup configuration has been applied, in the order listed
  - `default`: daemon environment files written to `/etc/default`, e.g.,
    extra `ptp4l` command line options

  Note: these settings are restricted to `admin` group users by default
- `/bin/sh` is now provided by Busybox ash instead of Bash, speeding up
  boot and configuration changes, issue #961.  Same rationale as Debian's
  dash-as-/bin/sh.  Bash remains available for interactive use and for
  scripts using `#!/bin/bash`
- Add per-server `minpoll` and `maxpoll` options to the NTP client
- Add an SNMP v1/v2c agent for read-only monitoring from existing management
  systems.  Disabled by default, see [SNMP][snmp] for details
- Add support for network boot and device provisioning, issue #1542:
  - Add TFTP server, read-only, serving `/var/lib/tftpboot` or a directory
    on USB media, with optional per-client subdirectories, see [TFTP][tftp]
  - Add network boot parameters to the DHCP server: `boot file`,
    `server-address`, and `server-name` at global, subnet, or host scope,
    sent in the BOOTP header fields and as options 66/67
- Document the release and maintenance policy: which versions receive
  updates, what may go into a patch release, and the levels of long-term
  maintenance available, see [Releases & Support][relsup]
- WebUI changes:
  - Add 802.11s WiFi mesh point support and access point roaming (802.11k/r/v,
    band steering, OKC), both configuration (incl. wizard) and status
  - Key Vitals on the Overview page are named by the component they measure
- Interface operational status additions, issue #514:
  - `higher-layer-if` and `lower-layer-if`, the interfaces stacked directly
    on top of or beneath each one, e.g., a VLAN interface and its parent
  - `last-change`, the time the interface entered its current state
- Optional `boot.itb` image, a FIT with kernel, rootfs, and device trees
  that a vendor U-Boot can start during board bring-up, see [Netboot
  HowTo][netboot] for details
- Add `make migrate-configs` to bring static configurations, e.g., the
  per-product `factory-config.cfg` in Infix and in spins, up to date with
  the current confd version
- NETCONF management is now served by the OpenSSH daemon, meaning the standard
  `ietf-netconf-server.yang` model is no longer used.  NETCONF is enabled with
  `ssh netconf enabled`, existing configurations are migrated.  NETCONF
  call-home, NETCONF over TLS, and the on-device `netopeer2-cli` tool require
  the built-in SSH server of netopeer2 and are therefore no longer available
  in default builds

### Fixes

- Restrict several configuration strings to a safe character set, issues
  #1655 and #1657, see [Limitations][limits] for the affected settings
- Fix #1637: a startup-config migrated on upgrade was saved to disk at
  boot, so the image on the other partition could no longer read it.
  The migrated configuration now stays in running-config until saved,
  see [Configuration Migration][migrate]
- A startup-config that fails to load, or hangs, now resets the unit
  and the next boot goes straight to failure-config, see
  [Broken startup-config][brokencfg]
- Fix Wi-Fi access point failing to start on radios without 802.11ax or
  802.11ac, e.g. the BPi-R64, the hostapd modes now follow what the radio
  supports
- First boot after a factory reset:
  - Fix status LED still blinking after the first boot
  - Fix resize looping forever on a disk with a `var` partition but no
    `aux` filesystem, the system now boots without `/var` instead
- Give `/var` 120 MiB in the 512 MiB QEMU image, room for a support archive
- Apply syslog configuration changes at runtime, not only after reboot
- Fix removing an `enumeration` or `boolean` leaf in a RESTCONF YANG Patch
- Fix OSPF sometimes learning no routes over a link that flapped while a
  routing change was being applied
- Wi-Fi fixes:
  - Fix #1619: Raspberry Pi kernel panic when configuring Wi-Fi
  - Mesh point interfaces showed an empty `mesh-id` in operational status
  - Radio hardware components showed up as `radio0-1` in operational
    status, the temperature sensor is now a child of the radio, `radio0-temp`
- WebUI fixes:
  - Saving a Wi-Fi or WireGuard interface did nothing, a hidden "+ New"
    form blocked the submit
  - The mode of a Wi-Fi interface, station, access point, or mesh point,
    can now be changed after it has been created
  - Reject malformed RESTCONF paths, link only `http` and `https` URLs
    from mDNS records, and send `Cache-Control: no-store`

[brokencfg]: https://www.kernelkit.org/infix/latest/boot/#broken-startup-config
[limits]: https://www.kernelkit.org/infix/latest/limitations/
[migrate]: https://www.kernelkit.org/infix/latest/upgrade/#configuration-migration
[relsup]: https://github.com/kernelkit/infix/blob/main/doc/releases.md
[snmp]: https://www.kernelkit.org/infix/latest/snmp/
[tftp]: https://www.kernelkit.org/infix/latest/tftp/
[tactical]: https://github.com/kernelkit/infix/blob/main/board/aarch64/novarq-tactical-1000/README.md
[netboot]: https://www.kernelkit.org/infix/latest/netboot/
[unattended]: https://www.kernelkit.org/infix/latest/upgrade/#unattended-software-updates
[schedule]: https://www.kernelkit.org/infix/latest/schedule/

[v26.08.0][] - 2026-09-01
-------------------------

### Changes

- Upgrade Linux kernel to 6.18.48 (LTS)
- Upgrade Buildroot to 2025.02.17 (LTS)
- Upgrade mdns-alias to [v1.3][ma13]: fixes crash on hostname change while
  disconnected from Avahi, treats entry group failures and CNAME collisions
  as transient (retried instead of exiting), and quieter logs by default
- Add support for firewall address-set (ipset): named sets of IP addresses and
  networks, usable as zone sources for per-IP access control, issue #1189
- Build RPi64 SD card images in release builds
- Include .pkg files in release builds
- The `statd` service now logs at `notice` level by default, like other
  services, and supports `-v <level>` to adjust verbosity at runtime
- Hardware sensors are now children of the component they measure, so the
  CPU temperature belongs to the CPU component, and VPD components are
  named after the board they sit on, `vpd-cpu`, `vpd-product`
- Services can now bind to addresses not yet assigned to an interface,
  e.g., a floating virtual IP address managed by a routing daemon,
  issue #1022
- Wi-Fi interfaces in station mode now show the BSSID of the connected
  access point in their operational status
- All Infix build options have been renamed to use a common `IX_` prefix,
  e.g., `INFIX_IMAGE_ID` is now `IX_IMAGE_ID`.  External trees and saved
  defconfigs referencing the old names must be updated, issue #1305
- Add LED support to Acer Connect Vero W6M

### Added

- Add NanoPi R2S Plus support (on-board 32 GB eMMC), including U-Boot
  device tree selection so the eMMC is enabled when present
- Add Microchip EV23X71A (Laguna) support: LAN969x switch with 24 GbE
  copper ports, four SFP+ cages, and a management port, booting Infix
  from eMMC with the usual A/B slots

### Fixes

- Fix OSPF losing its configuration when changed after a factory reset,
  regression in v26.03.0
- Fix annoying "cannot deselect all services" or reset to YANG default in the
  web interface's firewall configuration page
- Fix sporadic slow response, or timeouts, when reading device status while
  mDNS neighbors are being discovered, e.g., after an mDNS restart.  Updates
  to the neighbor table are now batched, and politely retried when other users
  or services keep the system busy, logged as:

        statd[3558]: mdns: operational datastore busy, retrying ...
- Fix missing CPU temperature in `show system` and the web interface on
  SparX-5, LAN969x, and x86 boards
- Fix status LED never leaving the boot-in-progress blink pattern: the
  conditions driving it were never signaled.  The console now also shows a
  critical error banner when the system falls back to the failure config
- Fix port LEDs on systems with multiple switch chips
- Fix web interface not starting on fresh installs on several boards: the
  factory config was missing the entry for the self-signed HTTPS
  certificate generated on first boot
- Fix invalid LLDP operational data when a remote device is heard on more
  than one of its ports, causing NETCONF/RESTCONF clients to reject the
  entire neighbor list
- Fix Wi-Fi radios advertising unsupported bands, only 2.4/5/6 GHz are
  supported, and a race at radio setup that could remove the wrong
  interface

[ma13]: https://github.com/troglobit/mdns-alias/releases/tag/v1.3

[v26.06.0][] - 2026-07-01
-------------------------

> [!NOTE]
> Noteworthy changes and additions in this release:
>
> **🌐 Web Interface:** Infix gets its first-ever web interface!  Browse live
> status and a full operational tree, handle common tasks from curated
> configuration pages, and drop into a YANG tree editor for everything else.
> A maintenance section covers firmware upgrade, backup & restore, and more.
>
> **📶 Wi-Fi Roaming & Mesh:** Access points sharing an SSID can hand clients
> off seamlessly with 802.11k/v/r, form a cable-free 802.11s mesh backhaul,
> and steer dual-band clients onto the faster 5/6 GHz band.
>
> **🗓️ System Scheduling:** Reusable time schedules based on ietf-schedule
> (RFC 9922) let features like scheduled reboot and software update checks
> run on a recurring, cron-style calendar.

### Changes

- Upgrade Linux kernel to 6.18.37 (LTS)
- Upgrade Buildroot to 2025.02.15 (LTS)
- Add basic web interface: static status pages and a tree view of operational
  status.  Curated configuration pages for some common tasks and a YANG tree
  editor for the rest.  Also includes a maintenance section for firmware
  upgrade, backup & restore, and more
- Add Wi-Fi roaming for fast, seamless handoff between access points that
  share an SSID: 802.11k, 802.11v and 802.11r (over-the-air FT).  See the
  [Wi-Fi][wifi] guide for details
- Add Wi-Fi 802.11s mesh support, letting access points form a wireless
  backhaul between each other without cabling
- Add band steering for dual-band access points, nudging dual-band
  clients onto the faster 5/6 GHz band
- Add `legacy-rates` option to re-enable 802.11b rates on 2.4 GHz for
  old IoT devices (disabled by default)
- Add system scheduling based on ietf-schedule (RFC 9922), using the
  iCalendar recurrence grouping pruned to cron-expressible rules.  Schedules
  are reusable time-specs; features (`scheduled-reboot`,
  `software/check-update`) trigger off them via a schedule reference
- Configuring multiple BSS (more than one SSID) on a single Wi-Fi radio now
  requires an explicitly configured MAC address per BSS
- New operational `advertised-pmd-types` leaf-list on each Ethernet interface,
  exposing the link modes currently advertised, to compare against the
  `supported-pmd-types` introduced in v26.05.0
- Release assets no longer ship separate `.sha256` checksum files; the
  download page now publishes a SHA-256 checksum for each asset directly

### Fixes

- Fix #941: a VETH pair can now connect two containers directly, with both
  ends assigned to containers.
- Enabling IP masquerading in the firewall no longer enables IP forwarding on
  all interfaces.  This has been an issue ever since the firewall support was
  introduced in v25.10.0
- Fix file permission regression in `/cfg/startup-config.cfg`, causing the
  default `admin` user no permission to read or write the file from shell
- Fix admin url shown for HTTP/HTTPS links in <https://network.local> browser,
  used pre-conflict resolution hostname.local, instead of hostname-2.local
- Fix unreadable per-port temperature sensor names in `show hardware` on
  Marvell based switches: each sensor is now named after the front-panel port
  it serves (e.g. `e1`, `e2`) instead of a raw device-tree path.  `show
  system` also reports a representative SoC temperature on CN913x platforms
- Fix missing `contact` and `location` settings in operational status; the
  values were configurable but never returned on RESTCONF/NETCONF reads
- Fix spurious YANG validation warnings, for NTP and WireGuard configuration,
  emitted on every NETCONF session and schema load

[wifi]: https://www.kernelkit.org/infix/latest/wifi/

[v26.05.0][] - 2026-05-29
-------------------------

### Changes

- Upgrade Linux kernel to 6.18.33 (LTS)
- Upgrade Buildroot to 2025.02.14 (LTS)
- Upgrade FRR to 10.5.4
- Add support for [Acer Connect Vero W6m][AcerConnectVero], a low-cost COTS
  home router, based on the same hardware as [Banana Pi BPI-R3][BPI-R3], but
  with a Wi-Fi 6E (6 GHz band) chip.
- Add configurable channel-width in Wi-Fi configuration.
- Upgrade `ieee802-ethernet-interface` YANG model to revision 2025-09-10 (IEEE
  Std 802.3.2-2025), adding the standard `phy-type` and `pmd-type` operational
  leaves.  Speed is now exposed via `ietf-interfaces:speed` (bps, RFC 8343);
  the now obsolete `eth:speed` is no longer returned
- Rework `show interface` summary output as layered protocol rows.  When a
  port has link, a physical-medium row (e.g. `1000baseT`, `10GbaseLR`) appears
  above the `ethernet` row.  VLAN, GRE, VXLAN and WiFi interfaces likewise get
  one row per protocol layer, with type-specific data on each (`vid:`,
  `remote:`, `vni:`, `station ssid:`, etc.), issue #530
- Add support for configurable auto-negotiation for Ethernet ports.  A new
  `advertised-pmd-types` leaf-list replaces the fixed speed idiom for pinned
  link modes, issue #805.  See the [Ethernet Interfaces][ethernet] section in
  the User Guide for details. Existing configurations using fixed speed are
  migrated automatically on upgrade
- Add support for configurable MDI/MDI-X pinout on Ethernet ports.  Needed on
  some PHYs where Auto-MDIX stops working once auto-negotiation is disabled
- New operational `supported-pmd-types` leaf-list on each Ethernet interface,
  exposing the set of PMD types currently supported
- New CLI command `show operational`, and optional XPath filtering for this
  and any of the other datastores, using `[path /path/to/subtree]`
- CLI `show` commands now surface human-friendly error messages instead of a
  raw Python exceptions, e.g., `Interface "w" not found`

### Fixes

- Fix #1493: container with a physical interface not properly removed when
  switching to a configuration without containers
- Fix #1506: add documentation on how to configure VLAN interfaces, including
  stacked (Q-in-Q) VLAN interfaces, in a dedicated `vlan.md`
- Handle unclean daemon exits better, e.g., `dbus-daemon` crashing and leaving
  a stale pidfile behind, causing it to refuse to be restarted
- Fix occasional blank or garbled `[ OK ]` lines at startup
- Disallow multicast MAC addresses in custom MAC address configuration
- Fix broken Wi-Fi 6 GHz band configuration.
- Fix operational read of `/containers` failing and thereby aborting all
  operational get-data, including RESTCONF/NETCONF reads — for containers
  whose command contains shell metacharacters, e.g. `sh -c "... && ..."`
- WireGuard interfaces are now regenerated when a referenced keystore key
  changes: the asymmetric `private-key`, and the symmetric `preshared-key` at
  both peer-group and per-peer level
- Fix crash in operational data when a bridge has VLAN ranges configured: the
  kernel may report ranges (e.g. `vlan 1 vlanEnd 3`) from `bridge vlan global
  show`, which were not expanded, so `show interface` and other operational
  reads failed.  Ranges are now expanded and listed correctly

[ethernet]: https://www.kernelkit.org/infix/latest/ethernet/#restricting-advertised-link-modes
[BPI-R3]:   https://docs.banana-pi.org/en/BPI-R3/BananaPi_BPI-R3
[AcerConnectVero]: https://github.com/kernelkit/infix/tree/main/board/aarch64/acer-connect-vero-w6m

[v26.04.0][] - 2026-04-30
-------------------------

### Changes

- Upgrade Linux kernel to 6.18.25 (LTS)
- Upgrade Buildroot to 2025.02.13 (LTS)
- Add support for per-bridge multicast router port in operational, issue #395
- Add support for static ARP (IPv4) and neighbor cache (IPv6) entries per
  interface, issue #819.  Static entries are installed as permanent kernel
  neighbor table entries that are never evicted by normal ARP/NDP aging
- Add support for PTP/gPTP (IEEE 1588-2019 / 802.1AS) clock synchronization.
  Supported clock types: Ordinary Clock, Boundary Clock, and Transparent Clock.
  See the User Guide for configuration details
- Add support for [Banana Pi BPI-R4][BPI-R4], quad-core Cortex-A73 router with
  4x 2.5 GbE switching, dual 10 GbE SFP+.  Variants BPI-R4-2g5 and BPI-R4P have
  one SFP+ replaced by a 2.5 GbE RJ45, with optional PoE on the R4P
- Update [Marvell ESPRESSObin][ESPRESSObin] board support.  Allow booting with
  stock U-Boot, which only supports ext4 rootfs partitions; to use, apply the
  `ext4` developer snippet before building (`make apply-ext4 all`)
- Fix onboard WiFi support on the Banana Pi BPi-R64

### Fixes

- Fix #520: warn in syslog if multicast flooding is disabled
- Fix #769: document dummy interfaces in user guide
- Fix #790: document static multicast filters in user guide
- Fix #1439: changing hostname does not regenerate DHCP client conf until restart
- Fix #1458: `show ntp tracking` displaying a truncated Reference ID, e.g.,
  `92.2` instead of `92.246.137.39`
- Fix #1466: `show container` showing no output for containers whose command
  line includes environment variables
- Fix issue with IGMP queries sent with all-zeroes source MAC address
- Fix missing IGMP query startup burst when assuming IGMP querier role, as
  defined in RFC3376 §8.6/§8.7
- Fix Raspberry Pi 4 and Pi 400 display instability after soft reboot.
  Previously the touchscreen/DSI display required a full power cycle to
  reinitialise correctly; it now works reliably after `reboot`.  Please note,
  you need a fairly up-to-date EEPROM version as well
- Fix [BPI-R4][] board README showing inverted DIP switch values for eMMC and
  SPI NAND boot modes, which would prevent the board from booting correctly
- Fix [SAMA7G54][] U-Boot build system selection that caused build failures
- Fix [BPI-R3][] PCIe devices failing to initialize on boot due to a missing
  clock definition in the device tree

[BPI-R4]: https://docs.banana-pi.org/en/BPI-R4/BananaPi_BPI-R4
[ESPRESSObin]: https://espressobin.net/
[SAMA7G54]: https://www.microchip.com/en-us/development-tool/ev21h18a

[v26.03.0][] - 2026-03-31
-------------------------

### Changes

- Upgrade Linux kernel to 6.18.20 (LTS)
- Upgrade Buildroot to 2025.02.12 (LTS)
- Upgrade FRR to 10.5.3
- Add support for [Banana Pi R64 Mini][BPI-R64], 5 port router with WiFi 5
- Add support for [Raspberry Pi 400][RPI-400], an RPi 4B built into a keyboard
- Significant boot time improvements, issue #1284.  The [InitViz][] boot
  profiling tool is now included for users who want to visualize and measure
  the boot process on their own hardware
- Add OSPF point-to-multipoint (P2MP) and hybrid interface type support.  This
  also includes support for setting static neighbors, issue #1426
- **Revamped <http://network.local> device browser**.  Device cards now
  show the IP address, product name, and firmware version from mDNS TXT
  records.  the mDNS browser is now also available over plain HTTP
- mDNS service records now embed the per-device hostname (using avahi's `%h`
  wildcard), so devices avoid the `#2`, `#3` suffix collisions on service names
  when multiple Infix devices share the same LAN
- Add configurable mDNS hostname: set `services mdns hostname` to override the
  mDNS name advertised in A/AAAA records.  Supports `%h` (default hostname),
  `%i` (hardware ID), and `%m` (MAC address) format specifiers
- cli: new `show mdns` command to list  mDNS-discovered devices on the LAN,
  with addresses and product model
- Add SSH client commands to the CLI:
   - `ssh [user <name>] [port <num>] <host>` — connect to a remote device
   - `set ssh known-hosts <host> <keytype> <pubkey>` — pre-enroll a host key
     received out-of-band, e.g. after a factory reset
   - `no ssh known-hosts <host>` — remove a stale or changed host key entry
- Add support for user-configurable HTTPS certificate: select any certificate
  stored in the keystore via `services web certificate <name>`.  The default
  auto-generated self-signed certificate is now stored in the keystore rather
  than in `/cfg/ssl` and existing certificates are auto-migrated on upgrade
- Add NTP `stratum-weight` setting to fine-tune server selection when multiple
  NTP sources are available with different stratum levels
- Enable HDMI console output on Raspberry Pi 4 and Pi 400.  Previously the
  display was suppressed; a login prompt now appears on the HDMI monitor

### Fixes

- Fix #892: suppress rousette RESTCONF server warnings from syslog
- Fix #1122: add missing migration script for the YANG validation introduced
  in v25.10.0 that disallows IP addresses on bridge member ports.  Without
  this script, upgrading with such a `startup-config` would prevent the device
  from booting.  The migration removes all IP addresses from bridge member
  ports; any addresses that should be kept must be re-added to the bridge
  interface itself after upgrade
- Fix #1387: `infix.local` now resolves to exactly one device per LAN.  Previously
  all Infix devices claimed both `hostname.local` and `infix.local`, causing avahi
  to append `#2`, `#3` suffixes to the shared alias on busy networks.  Assignment
  is now first-come-first-served using standard mDNS conflict resolution
- Fix #1389: firewall policies with names longer than 17 characters were
  silently rejected
- Fix #1416: `show firewall` command show an error when the firewall is disabled
- Fix #1438: default route from DHCP client not set at boot, regression in v26.02.0
- Fix #1446: suppress netopeer2-server NETCONF server warnings from syslog
- Fix #1456: update project links in SUPPORT.md and README.md to point to
  the home page and blog at <https://www.kernelkit.org>, and update the
  release link to always resolve to the latest stable release
- Fix regression in MVEBU SafeXcel Crypto Engine for Marvell Armada SOCs (37xx,
  7k, 8k, and CN913x series).  Firmware package lost in v26.01.0
- Fix DHCP client not sending hostname to server (e.g. for `dnsmasq` lease
  registration).  All board factory configs had the hostname option without
  `value: auto`, so `udhcpc` only requested the option instead of sending it.
  Setting up a DHCP client manually was not affected.  Also, the hostname
  format string (e.g. `rpi-%m`) was not expanded to the actual system hostname
  before being passed to `udhcpc`
- Fix dnsmasq logging spurious "Ignoring duplicate dhcp-option" warnings for
  options 3 (router) and 6 (dns-server) on every DHCP transaction.  Add
  `dhcp-authoritative` so clients with unexpired leases are not NAKed after
  a router crash or factory reset that clears the lease database

[BPI-R64]:  https://docs.banana-pi.org/en/BPI-R64/BananaPi_BPI-R64
[RPI-400]:  https://www.raspberrypi.com/products/raspberry-pi-400/
[InitViz]:  https://github.com/finit-project/InitViz

[v26.02.0][] - 2026-03-01
-------------------------

> [!NOTE]
> The blog and User Guide have a new address: <https://www.kernelkit.org>

### Changes

- Upgrade Linux kernel to 6.18.15 (LTS)
- Upgrade Buildroot to 2025.02.11 (LTS)
- Upgrade FRR to 10.5.1
- Add support for [Microchip SAMA7G54][SAMA7G54-EK] Evaluation Kit, Arm Cortex-A7
- Add support for [Banana Pi R3 Mini][BPI-R3-MINI], a 2 port router with 2 WiFi chip,
  uses the same bootloader as BPI-R3 (eMMC-version)
- Add GPS/GNSS receiver support with NTP reference clock integration
- Add `reset-volumes` option to `container upgrade foo` command

### Fixes

- Fix CLI `copy` command problem to copy to scp/sftp destinations

[BPI-R3-MINI]: https://docs.banana-pi.org/en/BPI-R3_Mini/BananaPi_BPI-R3_Mini
[SAMA7G54-EK]: https://www.microchip.com/en-us/development-tool/ev21h18a

[v26.01.0][] - 2026-02-03
-------------------------

> [!IMPORTANT]
> This release includes **breaking changes** to WiFi configuration that will
> result in existing configuration being disabled:
>
> - WiFi station/client configuration has been restructured. The `wifi` container
>   now requires a `radio` reference, and station configuration has moved under a
>   `wifi/station` container. Existing WiFi configurations must be manually updated
> - WiFi radios are now configured via `ietf-hardware` instead of the interfaces module
>
> Also, **Raspberry Pi users must upgrade the bootloader** before upgrading to
> this release.  We recommend backing up your `startup-config.cfg` and reflash
> the SD card with a new [sd card image][].

### Changes

Noteworthy changes and additions in this release are marked below in bold text.

- **Upgrade Linux kernel from 6.12.65 to 6.18.8 (LTS)**
- Upgrade Buildroot to 2025.02.10 (LTS)
- Upgrade libyang to 4.2.2
- Upgrade sysrepo to 4.2.10
- Upgrade netopeer2 (NETCONF) to 2.7.0
- Add **RIPv2 routing support**, issue #582
- Add **NTP server support**, issue #904
- Migrate DHCPv6 client to odhcp6c for improved Router Advertisement
  integration.  Adds support for hybrid RA+DHCPv6 deployments where SLAAC
  assigns addresses and DHCPv6 provides DNS (common ISP scenario)
- Add support for configurable OSPF debug logging, issue #1281. Debug options
  can now be enabled per category (bfd, packet, ism, nsm, default-information,
  nssa). All debug options are disabled by default to prevent log flooding in
  production environments. See the documentation for usage examples
- Add support for configurable container resource limits, memory and CPU.
  Resource usage is available through the operational datastore, where the
  currently active resource limits in the container runtime are also available
- Add support for "routing interfaces", issue #647.  Lists interfaces with IP
  forwarding.  Inspect from CLI using `show interface`, look for `⇅` flag
- Add operational data journal to statd with hierarchical time-based retention
  policy, keeping snapshots from every 5 minutes (recent) to yearly (historical)
- Add support data collection script, useful when troubleshooting issues on
  deployed systems. Gathers system information, logs, and more.  Issue #1287
- Add **WiFi Access Point (AP) mode with multi-SSID support and WPA2/WPA3**
  security.  **BREAKING:** WiFi architecture refactored with radios configured
  via `ietf-hardware` and interfaces requiring `radio` reference. Station
  config moved to `wifi/station` container.  Existing Wi-Fi interfaces will be
  removed during upgrade (for the rest of the configuration to apply) and you
  need to reconfigure them again.  See the [WiFi][] documentation for details
- Add support for **WireGuard VPN tunnels**.
- Updated CLI change command to support `cleartext-symmetric-key` (type binary).
  Used by both WireGuard and WiFi, with application-specific `key-format` for
  keys and passphrases
- New default NACM privilege levels (user levels) in `factory-config`:
  `operator` (network & container manager) and `guest` (read-only).  For
  details, see the updated system configuration documentation, as well as a
  new dedicated NACM configuration guide
- New `show nacm` admin-exec command to inspect access control rules
- CLI now supports Ctrl-@ and Ctrl-w/Meta-w to mark and copy test regions
- CLI now uses `copy` and `rpc` tools instead of deprecated `sysrepocfg`.  The
  latter now also require the use of `sudo` for `admin` level users
- Enhanced `copy` command with XPath filtering support
- Kernel now announces details of new USB devices
- New `show keystore` admin-exec command to inspect stored keys and
  certificates without entering configure context
- `show system` now displays CPU/SoC temperature on all supported platforms,
  including those that report it under the `soc` or `core` sensor name
- CN913x (Marvell Octeon) platforms now use the hardware SBSA watchdog,
  ensuring the device recovers automatically from software lockups

### Fixes

- Fix #515: add per-interface IPv6 forwarding control using the Linux 6.17+
  `force_forwarding` sysctl.  This provides true per-interface IPv6 forwarding
  similar to IPv4, correctly mapping to the ietf-ip.yang model semantics
- Fix #1082: Wi-Fi interfaces always scanned, introduce a `scan-mode` to the
  Wi-Fi concept in Infix
- Fix #1292: watchdog not working on NanoPi R2S due to a broken DesignWare
  WDT on the RK3328 SoC; the hardware watchdog is now disabled on this board
- Fix #1313: Container is not restarted if environment variable is changed
- Fix #1314: Raspberry Pi 4B with 1 or 8 GiB RAM does not boot.  This was due
  newer EEPROM firmware in newer boards require a newer rpi-firmware package
- Fix #1345: firewall not updating when interfaces become bridge/lag ports
- Fix #1346: firewall complains in syslog, missing `/etc/firewalld/firewalld.conf`
- Fix Raspberry Pi 2B build, among other things, the `aarch32_defconfig` did
  not include a dtb.  Please note, the platform has now been renamed to `arm`
- Fix default password hash in `do password encrypt` command.  New hash is the
  same as the more commonly used `change password` command, *yescrypt*
- Fix BPI-R3 hardware watchdog, wrong kernel config option used — the device
  would not recover automatically from a software lockup
- Fix WiFi signal strength display showing inverted quality labels (`excellent`
  shown for weak signals, `bad` for strong)
- Fix `follow` command (both shell and CLI) not properly handling log rotation;
  it now shows the full log and tails it correctly across rotations
- Prevent MOTD from showing on non-shell user login attempts
- Fix mDNS reflector never actually enabling — the avahi config was written
  with `on`/`off` instead of the correct `yes`/`no` values, so enabling the
  reflector in the configuration had no effect

[wifi]: https://www.kernelkit.org/infix/latest/wifi/
[sd card image]: https://github.com/kernelkit/infix/releases/download/latest-boot/infix-rpi64-sdcard.img


[v25.11.0][] - 2025-12-02
-------------------------

> [!NOTE]
> Noteworthy changes and additions in this release:
>
> - DHCPv6 client support
> - Configurable support for TTL in GRE/VXLAN tunnels
> - Extensive filtering support for syslog messages

### Changes

- Upgrade Buildroot to 2025.02.8 (LTS)
- Upgrade Linux kernel to 6.12.60 (LTS)
- Initial support for 32-bit ARM systems, reference board: Raspberry Pi 2B
- Enable MVEBU SafeXcel Crypto Engine firmware for Marvell Armada SOCs (37xx,
  7k, 8k, and CN913x series). Fixes kernel warnings about firmware load failures
  and crypto-safexcel probe errors on affected boards
- Major improvements to OSPF and BFD operational data and CLI commands:
   - CLI commands now use data from the operational datastore instead of
     calling vtysh directly, providing better integration and consistency
   - New `show ip ospf` command family (neighbor, interface, route) to align
     with industry standard CLI conventions. Legacy `show ospf` commands are
     deprecated but still work with warnings
   - The `show ip ospf database` subcommand has been dropped for now, the
     advanced user can still use `vtysh` from Bash if necessary, issue #1253
   - Extended BFD commands: `show bfd` (status), `show bfd peers` (detailed),
     `show bfd peers brief` (table format), and `show bfd peer <address>`
   - All command names now use singular form (interface, route, neighbor)
     matching Cisco/FRR conventions, as well as configure context naming
   - New support for configuring OSPF interface priority for DR/BDR election
- The DHCP client configuration has moved from `/infix-dhcp-client:dhcp-client`
  to `/interfaces/interface[name]/ipv4/infix-dhcp-client:dhcp`, issue #1109.
  The configuration is automatically migrated on upgrade.  The DHCP client is
  now enabled using a presence container instead of a separate `enabled` leaf
- The `enabled` node for IPv4 autoconf (ZeroConf) has been dropped, `autoconf`
  is now a presence container.  Configuration automatically migrated on upgrade
- Add DHCPv6 client support for per-interface IPv6 configuration, augmenting
  `/interfaces/interface[name]/ipv6/infix-dhcpv6-client:dhcp`, issue #1110
- Fix namespace for DHCPv4 client YANG module from `urn:ietf:params:xml:ns:yang`
  to `urn:infix:params:xml:ns:yang` to properly reflect custom implementation
- Improvements to `sdcard.img` generation, useful for developers mostly:
   - The NanoPi R2S bootloader is now automatically built and uploaded to
     the [`latest-boot` release][latest-boot] tag
   - The `utils/mkimage.sh` script now supports fetching the bootloader
   - The raspberrypi-rpi64 board's bootloader is now aptly named rpi64
- Add support for configuring TTL, ToS/DSCP, and Path MTU Discovery on GRE and
  VXLAN tunnels.  This also changes the default TTL of tunnels to 64, from the
  kernel default (*inherit*), which in turn fixes reported issues with dropped
  OSPF Hello frames in GRE tunnels
- [Document][bpi-r3-emmc-documentation] how to go from SD card to eMMC on BPi-R3
- Add CLI commands for managing boot partition order: `show boot-order` and
  `set boot-order` allow viewing and changing the boot order from the CLI,
  complementing the existing YANG RPC support, issue #1032
- Extended syslog filtering capabilities, issue #1091:
   - Add support for pattern matching using POSIX extended regular expressions
     on message content (IETF `select-match` feature)
   - Add support for advanced severity comparison: exact match (`equals`) and
     exclusion (`block`/`stop`) in addition to the default equals-or-higher
     (IETF `select-adv-compare` feature)
   - Add support for hostname-based filtering, useful when acting as a log
     server to route messages from different devices to separate log files
   - Add support for property-based filtering with operators (contains, isequal,
     startswith, regex, ereregex) on message properties (msg, msgid, programname,
     hostname, source, data), with optional case-insensitive and negate modifiers
- Update factory configuration for BPi-R3 and NanoPi R2S boards to enable
  DHCPv6 client on WAN interface and allow traffic forwarding from LAN to WAN
  zone in the firewall (this is what most users expect)
- New `support` command for collecting system diagnostics to aid in both
  troubleshooting and support.  Run `support collect > data.tar.gz`
  locally or remotely via SSH to gather configuration, logs, network state,
  and system information (encryption using `gpg` available too)

### Fixes

- Fix #855: User admin sometimes fails to be added to `wheel` group
- Fix #1112: setting hostname via DHCP client sometimes gets overridden by the
  configured system hostname
- Fix #1247: Prevent invalid configuration of OSPF backbone area (0.0.0.0) as
  stub or NSSA. The backbone must always be a normal area per RFC 2328. Any
  existing invalid configurations are automatically corrected during upgrade
- Fix #1255: serious regression in boot time, introduced in v25.10, delays the
  boot step "Mounting filesystems ...", from 30 seconds up to five minutes!
- Fix #1289: SSH host key generation warning at boot after factory reset
- Fix broken intra-document links in container and tunnel documentation
- Fix `show dhcp-server` command crashing with invalid timestamp format.
  DHCP lease expiry timestamps had double timezone suffix causing libyang
  validation errors
- Fix `show dhcp-server` output alignment. The EXPIRES column was misaligned
  when CLIENT ID field was empty, and CLIENT ID column was too narrow for
  typical 20-character client IDs

[latest-boot]: https://github.com/kernelkit/infix/releases/latest-boot
[bpi-r3-emmc-documentation]: https://github.com/kernelkit/infix/blob/main/board/aarch64/bananapi-bpi-r3/README.md

[v25.10.0][] - 2025-10-31
-------------------------

> [!NOTE]
> Noteworthy changes and additions in this release:
>
> **🛡️ Zone-Based Firewall (ZBF):** Protect your network with our zone-based
> firewall powered by [firewalld][].  Define security zones, set policies
> between them, and enable masquerading.
>
> **📊 System & Hardware Monitoring:** CLI `show system`, `show services`, and
> `show hardware` now give you instant visibility into CPU temperature, fan
> speeds, memory, running services, and sensor data from SFP modules, WiFi radios,
> and more.  All operational data also available over NETCONF and RESTCONF.
>
> **🚀 Expanded Hardware Support:** The NanoPi R2S is now included in the
> default Aarch64 build, which also adds support for Raspberry Pi 3B, and
> Raspberry Pi CM4 variants.  All boards now benefit from automatic `/var`
> partition expansion on first boot.

[firewalld]: https://firewalld.org

### Changes

- Upgrade Buildroot to 2025.02.7 (LTS)
- Upgrade Linux kernel to 6.12.56 (LTS)
- Extend NETCONF and RESTCONF scripting documentation with operational data
  examples, discovery patterns, and common workflow examples, issue #1156
- Initial support for a zone-based firewall, based on `firewalld`, issue #448
- Add `validate` option to CLI `copy` command.  This can be used before doing a
  restore of a backup, or when having edited configuration files manually. With
  the validate flag (`-n` from the shell) the file is only loaded and validated
  against the YANG models, it is *not* rolled in if validation is successful.
  Example: `copy /media/backup/old.cfg running-config validate`, issue #373
- Automatically expand `/var` partition at first boot on all MMC-based devices
- New `upgrade` RPC (action) for containers using images with mutable tags
- Optimize startup of preexisting containers by adding metadata to track all
  OCI archives loaded into container store, and all container configurations
  used to create container instances.  Instances are now only recreated when
  metadata from an existing instance does not match either the configuration
  or the image — because of configuration changes or image upgrades
- Updated container documentation on volumes, image tags, and image upgrade
- Add new `show services` command to display running system services
- Add new `show system` command with comprehensive system overview including
  hostname, uptime, load average, CPU/fan temperatures, memory, disk usage
- Add hardware sensor monitoring support in `show hardware` with hierarchical
  display of temperature, fan, voltage, current, and power sensors
- Add support for NanoPi R2S router platform to the default Aarch64 build,
  bumping it to Tier 2 support (SD-card images built separately)
- Add support for Raspberry Pi 3B (BCM2837)
- Add support for Raspberry Pi Compute Module 4 IoT Router Board Mini
- Add support for Raspberry Pi Compute Module 4 NVME NAS box
- Add `reboot` option to CLI `upgrade` command for automatic system restart

### Fixes

- Fix #981: copying any file, including `running-config`, to the persistent
  back-end store for `startup-config`, does not take
- Fix #1121: Ensure DHCP server does not crash if no address pool is set.  This
  change infers a pool range (only) for /24 networks, and only when a pool is
  enabled.  YANG validation for this and other use-cases is also included.  As
  an unforeseen bonus, Infix now also support non-pool (static lease) setups
- Fix #1122: Add YANG validation for consistency, IP addresses are not allowed
  on bridge port (interfaces).  Even though Infix previously allowed this, but
  disregarded it operationally, it is no longer supported in the configuration
- Fix #1146: Possible to set longer containers names than the system supports.
  Root cause, a limit of 15 characters implicitly imposed by the service mgmt
  daemon, Finit.  The length has not been increased to 64 characters (min: 2)
  and the YANG model now properly warns if the name is outside of these limits
- Fix #1147: Use container metadata to clean up lingering old container images
  instead of using the too broad `podman image prune -af` command
- Fix #1148: Only retry container instance create on remote images
- Fix #1149: Increase `podman stop` timeout, from 10 to 30 seconds, needed with
  bigger containers on heavily loaded systems
- Fix #1194: CLI `text-editor` command does not do proper input sanitation
- Fix #1197: RPi4 no longer boots after BPi-R3 merge, introduced in v25.09
- Upgrade fixes for containers with mutable images, e.g., `:latest`.  Infix now
  always tries to fetch a new version of the OCI archive, for remote images,
  regardless of the transport.  After upgrade the old image is pruned
- Fix #1203: copying any file, including `startup-config`, to `running-config`
  does not take

[v25.09.0][] - 2025-09-30
-------------------------

### Changes

- Upgrade Buildroot to 2025.02.6 (LTS)
- Upgrade Linux kernel to 6.12.49 (LTS)
- Upgrade libyang to 3.13.5
- Upgrade sysrepo to 3.7.11
- Upgrade netopeer2 (NETCONF) to 2.4.5
- Upgrade rousette (RESTCONF) to v2
- Add support for [Banana Pi R3][BPI-R3], a 7 port switch with 2 WiFi chip
- Add neofetch system information tool for system introspection, issue #1143
- Add mtr and iperf3 network diagnostic tools, issue #1144
- Improve default bash settings with better history handling and tab completion
- cli: new `terminal reset` and `terminal resize` convenience commands

### Fixes

- Fix #1080: Error message in log from rauc, deprecated 'Install' D-Bus method
- Fix #1100: Reduce DHCP client logging verbosity by 70% and include interface
  names in log messages for easier troubleshooting
- Fix #1119: CLI UX regression, restore proper behavior for `no enabled` command
- Fix #1155: `show ospf` commands regression
- Fix #1150: `show-legacy` wrapper permissions
- Fix #1161: error in log during boot about unsupported command
- Fix #1169: Expected neighbors not shown in sysrepocfg
- Fixes for unicode translation in log and pager outputs as well as `syslogd`

[BPI-R3]: https://docs.banana-pi.org/en/BPI-R3/BananaPi_BPI-R3

[v25.08.0][] - 2025-09-01
-------------------------

### Changes
- Upgrade Buildroot to 2025.02.5 (LTS)
- Upgrade Linux kernel to 6.12.44 (LTS)
- Raspberry Pi 4 is now a part of the aarch64 image.
- Add support for [Raspberry Pi touch display][RPI-TOUCH] on Raspberry Pi 4

### Fixes
- Fix #1098: Prune dangling container images to reclaim disk space
- Fix #1123: Disabling or removing a container may cause podman to hang
- Fix #1124: Container setup with unreachable remote image spawns
  excessive `ip monitor` processes
- Fix #1127: Silence libyang Obsolete schema node warnings in log

[RPI-TOUCH]: https://www.raspberrypi.com/products/raspberry-pi-touch-display/

[v25.06.0][] - 2025-07-01
-------------------------

### Changes
- Upgrade Buildroot to 2025.02.4 (LTS)
- Upgrade Linux kernel to 6.12.35 (LTS)
- Upgrade curiOS built-in containers to v25.06.0
- Add support for setting mode of a container content mount, issue #1070
- Add Wi-Fi client support and add support for some USB-Wi-Fi cards
- New slogan: Infix OS — Immutable.Friendly.Secure

### Fixes
- cli: fix by-word movement, detect word barrier using non-alphanum chars
- cli: fix delete word left/right, make sure to save word in kill buffer


[v25.05.1][] - 2025-06-12
-------------------------

### Changes
- Upgrade Linux kernel to 6.12.32 (LTS)

### Fixes
- Fix #1060: Restore of missing CLI commands, regression in Infix v25.05.0

[v25.05.0][] - 2025-05-27
-------------------------

### Changes
- Upgrade Buildroot to 2025.02.3 (LTS)
- Upgrade Linux kernel to 6.12.30 (LTS)
- Upgrade libyang to 3.12.2
- Upgrade sysrepo to 3.6.11
- Upgrade netopeer2 (NETCONF) to 2.4.1
- New hardware support: Raspberry Pi 4B (aarch64)
- Add documentation on Infix upgrading and downgrading, issue #1009
- Add HDMI and USB support for iMX8MP-evk
- Enforced strict format for LLDP destination MAC address:
  - Only accepts colon-separated format: `01:80:C2:00:00:0E`
- Add `show lldp` command to show discovered neighbors per interface.
- Add configuration support for per-interface LLDP administrative status

### Fixes
- Fix containers with multiple mounts
- Correct description for LAG LACP modes
- Fix #1040: Add `mount` constraint for container config


[v25.04.0][] - 2025-04-30
-------------------------

### Changes
 - Upgrade Linux kernel to 6.12.25 (LTS)
 - Upgrade Buildroot to 2025.02.1 (LTS)
 - Format for disk image (for QEMU) has changed to `qcow2`

### Fixes
 - Fix #1002: Broken symlink in release package
 - Fix #1006: NanoPi R2S corrupt startup, regression in Infix v25.02.0
   - Bump R2S kernel, now same as tier one boards
 - Fix #1015: Not possible to save custom SSH settings in startup-config
 - Fix group owner and permissions of `/cfg/backup` directory
 - Fix extraction of old version for `/cfg/backup/` files
 - Fix configuration migration issues when upgrading

[v25.03.0][] - 2025-03-31
-------------------------

> [!IMPORTANT]
> This release is the first with the new Buildroot 2025.02 (LTS)

### Changes
 - Upgrade Linux kernel to 6.12.21 (LTS)
 - Upgrade Buildroot to 2025.02.0 (LTS)

### Fixes
 - Fix #964: YANG schema warning in syslog: missing 'monitor' node for lag
 - Fix #980: the system fails to reboot when a container is (stuck), for
   whatever reason, in its 'setup' state
 - Fix #990: web console, ttyd service, stopped working after upgrade to
   Buildroot 2025.02, caused by new (missing) option `--writable`
 - Fix TCAM memory corruption in `mvpp2` Ethernet controller
 - Fix annoying (but harmless) usage message from the logger tool when
   `startup-config` fails to load and the system reverts to failure mode
 - Fix harmless log warning for product specific init when no product
   specific init scripts are found
 - Backport fixes for sysklogd, affecting hostname filtering and periods
   in TAG names, pending official backport in Buildroot


[v25.02.0][] - 2025-03-04
-------------------------

### Changes
 - Upgrade Linux kernel to 6.12.18 (LTS)
 - Upgrade Buildroot to 2024.02.11 (LTS)
 - Add support for link aggregation (lag), static (balance-xor) and LACP
 - Add support for the [i.MX 8M Plus EVK][EVK]
 - YANG type change for SSH private/public keys, from ietf-crypto-types
   to infix-crypto-types
 - Disable global IPv6 forwarding by default, enable by per-interface
   setting.  Note, route advertisements are always accepted.  Issue #785
 - Drop automatic default route (interface route) for IPv4 autoconf, not
   necessary and causes more confusion than good.  Issue #923
 - Update scripting with new RESTCONF examples

### Fixes
 - Fix #896: `/etc/resolv.conf` not properly generated when system runs
   in fail secure mode (failing to load `startup-config`)
 - Fix #902: containers "linger" in the system (state 'exited') after
   having removed them from the configuration
 - Fix #930: container configuration changes does not apply at runtime
   only when saved to `startup-config` and system is rebooted
 - Fix #936: DHCP server reconfiguration does not always take effect.
 - Fix #956: CLI `copy` command complains it cannot change owner when
   copying `factory-config` to `running-config`.  Bogus error, the
   latter is not really a file
 - Fix #977: "Operation not permitted" when saving `running-config` to
   `startup-config` (harmless warning but annoying and concerning)

[EVK]: https://www.nxp.com/design/design-center/development-boards-and-designs/8MPLUSLPD4-EVK


[v25.01.0][] - 2025-01-31
-------------------------

> [!NOTE]
> This release contains breaking changes in the configuration file
> syntax for DHCP clients.  Specifically DHCP options *with value*,
> i.e., the syntax for sending a hexadecimal value now require `hex`
> prefix before a string of colon-separated pairs of hex values.

### Changes

 - Upgrade Linux kernel to 6.12.11 (LTS)
 - Upgrade Buildroot to 2024.02.10 (LTS)
 - Upgrade FRR from 9.1.2 to 9.1.3
 - Add support for configuring SSH server, issue #441.  As a result,
   both SSH and NETCONF now use the same host key in `factory-config`
 - Add operational support for reading DNS resolver info, issue #510
 - Add operational support for NTP client, issue #510
 - Add support for more mDNS settings: allow/deny interfaces, acting
   as "reflector" and filtering of reflected services.  Issue #678
 - Add DHCPv4 server support, multiple subnets with static hosts and
   DHCP options on global, subnet, or host level, issue #703.
   Contributed by [MINEx Networks](https://minexn.com/)
   - DHCP client options aligned with DHCP server, `startup-config`
     files with old syntax are automatically migrated
 - Breaking change in DHCP client options *with value*.  Hexadecimal
   values must now be formatted as `{ "hex": "c0:ff:ee" }` (JSON)
 - Add documentation on management via SSH, Web (RESTCONF, Web
   Console), and Console Port, issue #787
 - Add documentation of DNS client use and configuration, issue #798
 - Add support for changing boot order for the system with an RPC,
   including support for reading boot order from operational datastore
 - Add support for GRE/GRETAP tunnels
 - Add support for STP/RSTP on bridges
 - Add support for VXLAN tunnels
 - Add support for configuring global LLDP `message-tx-interval`

### Fixes

 - Fix #777: Authorized SSH key not applied to `startup-config`
 - Fix #829: Avahi (mDNS responder) not starting properly on switches
   with *many* ports (>10).  This led to a review of `sysctl`:
   - New for IPv4:
	 - Adjust IGMP max memberships: 20 -> 1000
	 - Use neighbor information on nexthop selection
	 - Use inbound interface address on ICMP errors
	 - Ignore routes with link down
	 - Disable `rp_filter`
     - ARP settings have been changed to better fit routers, i.e.,
       systems with multiple interfaces:
	   - Always use best local address when sending ARP
	   - Only reply to ARP if target IP is on the inbound interface
	   - Generate ARP requests when device is brought up or HW address changes
   - New for IPv6:
	 - Keep static global addresses on link down
	 - Ignore routes with link down
 - Fix #861: Fix error when running 251+ reconfigurations in test-mode
 - Fix #869: Setup of bridges is now more robust
 - Fix #899: DHCP client with client-id does not work
 - Minor cleanup of Networking Guide
 - Fix memory leaks in `confd`


[v24.11.1][] - 2024-11-29
-------------------------

### Changes

 - Upgrade Frr to 9.1.2, fixes an OSPF issue where *Zebra* lost netlink
   messages and drifted out of sync with the kernel's view of addresses
   and interfaces available in the system
 - Allow setting IP address directly on VLAN filtering bridges.  This
   only works when the bridge is an untagged member of a (single) VLAN.
 - cli: usability -- showing log files now automatically jump to the end
   of the file, where the latest events are
 - cli: usability -- showing container status, or other status that
   overflows the terminal horizontally, now wrap the lines and exit the
   pager immediately if the contents fit on the first screen
 - The default log level of the mDNS responder, `avahi-daemon`, has been
   adjusted to make it less verbose.  Now only `LOG_NOTICE` and higher
   severity is logged -- making it very quiet

### Fixes

 - Fix #685: DSA conduit interface not always detected.  Previous
   attempt at a fix (v24.10.2) mitigated the issue, but did not
   completely solve it.
 - Fix #835: redesign how the system creates/deletes containers from the
   `running-config`.  Prior to this change, all removal and creation was
   handled by a separate queue that ran asynchronously from the `confd`
   process.  This could lead to situations where new configurations are
   applied before the queue had been fully processed.  After this change
   containers are deleted synchronously and new containers are created
   in the same flow as during normal runtime operation (start/upgrade)
 - Fix start of containers with `manual=True` option should now work
   again, regression in v24.11.0
 - Fix loss of writable volumes when temporarily disabling a container
   in the configuration, now the container remains dormant with all its
   volumes still available
 - Fix presentation bug in CLI `show interfaces` where all line-drawing
   characters showed up as hexadecimal values.  Regression in v24.11.0
 - Fix missing log messages from Frr Zebra daemon
 - Stop the zeroconf (IPv4LL) agent, `avahi-autoipd`, when removing an
   interface, e.g., `br0`
 - Creating more than one container trigger restarts of previously set
   up containers.  Which in some cases may cause these earlier ones to
   end up in an inconsistent state
 - Prevent traffic assigned to locally terminated VLANs from being
   forwarded, when the underlying ports are simultaneously attached to
   a VLAN filtering bridge.


[v24.11.0][] - 2024-11-20
-------------------------

> [!CAUTION]
> This release contains breaking changes for container users!  As of
> v24.11.0, all persistent[^1] containers always run in `read-only` mode
> and the setting itself is deprecated (kept only for compatibility
> reasons).  The main reason for this change is to better serve users
> with embedded container images in their builds of Infix.  I.e., they
> can now upgrade the OCI image in their build and rely on the container
> being automatically upgraded when Infix is upgraded, issue #823.  For
> other users, the benefit is that *all* container configuration changes
> take when activated, issue #822, without having to perform any tricks.

### Changes

 - Add validation of interface name lengths, (1..15), Linux limit
 - Add support for ftp/http/https URI:s in container image, with a new
   `checksum` setting for MD5/SHA256/SHA512 verification, issue #801
 - Add a retry timer to the background container create service.  This
   will ensure failing `docker pull` operations from remote images are
   retrying after 60 seconds, or quicker
 - CLI base component, `klish`, has been updated with better support for
   raw terminal mode and alternate quotes (' in addition to ")
 - Log silenced from container activation messages, only the very bare
   necessities are now logged, e.g., `podman create` command + status
 - Factory reset no longer calls `shred` to "securely erase" any files
   from writable data partitions.  This will speed up the next boot
   considerably

### Fixes

 - Fix #659: paged output in CLI accessed via console port sometimes
   causes lost lines, e.g. missing interfaces.  With updated `klish`
   and the terminal in raw mode, the pager (less) can now control both
   the horizontal and vertical
 - Fix #822: adding, or changing, an environment variable to a running
   container does not take without the `container upgrade NAME` trick
 - Fix #823: with an OCI image embedded in the Infix image, an existing
   container in the configuration is not upgraded to the new OCI image
   with the Infix upgrade.
 - Frr leaves log files in `/var/tmp/frr` on unclean shutdowns.  This
   has now been fixed with a "tmpfiles" cleanup of that path at boot

[^1]: I.e., set up in the configuration, as opposed to temporary ones
    started with `container run` from the CLI admin-exec context.


[v24.10.2][] - 2024-11-08
-------------------------

### Changes

- Support for showing interfaces owned by running containers in the CLI
  command `show interfaces`.  This also adds support for showing the
  peer interface of VETH pairs.  Issue #626
- Reboot system on kernel "oops", on "oops" the kernel now panics and
  reboots after 20 seconds.  Issue #740
- Update static factory-config for NanoPi R2S: enable NACM, securing all
  passwords, and enabling `iburst` for the NTP client.  Issue #750
- Updated QoS documentation with pictures and more information on VLAN
  interface ingress/egress priority handling, issue #759
- Disable RTC device in Styx device tree, issue #794
- Support for saving and restoring system clock from a disk file.  This
  allows restoring the system clock to a sane date in case the RTC is
  disabled or does not have a valid time, issue #794
- Update device discovery chapter with information on `infix.local` mDNS
  alias, `netbrowse` support to discover *all* local units, and command
  examples for disabling LLDP and mDNS services, issue #786
- Updated OSPF documentation to include information on *global OSPF
  settings* (`redistribution`, `explicit-router-id`, etc.), issue #812
- Added information on *forwarding of IEEE reserved group addresses*
  to bridge section of networking documentation, issue #788
- Add support for bootstrap conditions and early init product overrides
- Styx: enable second Ethernet port LED in device tree, again, rename
  it: yellow -> aux, and make sure it is turned off at boot
- Styx: disable second port LED for the 4xSFP slots, does not work
- Styx: override iitod (LED daemon) with a product specific LED script

### Fixes

- Fix #685: DSA conduit interface not always detected, randomly causing
  major issues configuring systems with multiple switch cores
- Fix #778: reactivate OpenSSL backend for libssh/libssh2 for NanoPI R2S.
  This fixes a regression in v24.10.0 causing loss of NETCONF support
- Fix #809: enable syslog logging for RAUC
- Fix harmless bootstrap log error message on systems without USB ports:
  `jq: error (at <stdin>:0): Cannot iterate over null (null)`
- Change confusing `tc` log error message: `Error: does not support
  hardware offload` to `Skipping $iface, hardware offload not supported.`



[v24.10.1][] - 2024-10-18
-------------------------

### Changes

 - Add support for interface description, sometimes referred to as
   "ifAlias".  Saved as an Linux interface alias (not `altname`), e.g.,
   `/sys/class/interfaces/veth0a/ifalias`, includes operational support

### Fixes

 - Fix #735: `copy` and `erase` commands missing from CLI, regression
   in Infix v24.10.0 defconfigs, now added as dep. in klish package


[v24.10.0][] - 2024-10-18
-------------------------

**News:** this release contains *breaking YANG changes* in custom MAC
addresses for interfaces!  For details, see below issue #680.

Also, heads-up to all downstream users of Infix.  YANG models have been
renamed to ease maintenance, more info below.

### Changes

- Software control of port LEDs on the Styx platform has been disabled.

  Default driver behavior, green link and green traffic blink, is kept
  as-is, which should mitigate issues reported in #670
- Correcting documentation on QoS. For packets containing both a VLAN
  tag and an IP header, PCP priority takes precedence over DSCP
  priority (not vice versa).
- Update CONTRIBUTING.md for scaling core team and helping external
  contributors understand the development process, issue #672
- Updated branding documentation with more information on how dynamic
  and static factory-config work, including examples
- Updated container documentation, improved images, detail how to set
  interface name inside the container, and some syntax fixes
- Updated networking documentation, new General settings section, and
  more details added to initial section on network building blocks
- As of this release, all Infix YANG models have dropped the `@DATE`
  suffix from the name, this type of versioning is not handled using
  symlinks instead.
- Update Infix `provision` script, used to install Infix on eMMC, add
  example of how to erase partition table to be able to re-run the
  script on already provisioned devices, issue #671
- OSPF: Add limitation to allow an interface to be in one area only
- Add support for "dummy" interfaces, mostly useful for testing
- Add support for container hostname format specifiers, just like it
  already works for the host's hostname setting
- Hide all `status obsolete` YANG nodes in CLI
- Add YANG `units`, if available, to CLI help text (default value)
- The CLI commands `copy` and `erase` are now available also from Bash
- Greatly reduced size of bundled curiOS httpd OCI container image,
  reduced from 1.8 MiB to 281 KiB
- Add deviation to ietf-interfaces.yang, `link-up-down-trap-enable` is
  not supported (yet) in Infix, issue #709
- The default builds now include the curiOS nftables container image,
  which can be used for advanced firewall setups.  For an introduction
  see <https://www.kernelkit.org/posts/firewall-container/>

### Fixes

- Fix #499: add an NACM rule to factory-config, which by default deny
  everyone to read user password hash(es)
- Fix #663: internal Ethernet interfaces shown in CLI tab completion
- Fix #674: CLI `show interfaces` display internal Ethernet interfaces,
  regression introduced late in v24.09 release cycle
- Fix #676: port dropped from bridge when changing its VLAN membership
  from tagged to untagged
- Fix #680: replace deviation for `phys-address` in ietf-interfaces.yang
  with `custom-phys-address` to allow for constructing more free-form
  MAC addresses based on the chassis MAC (a.k.a., base MAC) address.
  For more information, see the YANG model, a few examples are listed in
  the updated documentation.
  The syntax will be automatically updated in the `startup-config` and
  `factory-config` -- make sure to verify the changes and update any
  static `factory-config` used for your products
- Fix #690: CLI `show ip route` command stops working after 24 hours,
  this includes all operational data in ietf-routing:/routing/ribs.
- Fix #697: password is not always set for new users, bug introduced
  in v24.06.0 when replacing Augeas with native user handling
- Fix #700: add missing `admin-status` to interface operational data
- Fix #701: make sure CLI (and Bash) `copy` command use same sysrepo
  timeout as other operations that load sysrepo.  Was 10 second timeout,
  which caused some (really big) configurations not to apply from the
  CLI, but worked at boot, for instance.  New timeout is 60 seconds
- Fix #708: allow all container networks to set interface name inside
  container, not just auto-generated veth-pair ends for `docker0` bridge
- Fix `show interfaces` on platforms like the NanoPi R2S, which does not
  support reading RMON counters in JSON format using `ethtool`
- Fix #730: CLI command `show ntp [sources]` stopped working in v24.08.
  Missing access rights after massive CLI lock-down
- Fix BFD in OSPF, previously you could not enable BFD on a single
  interface without enabling it on all interfaces


[v24.09.0][] - 2024-09-30
-------------------------

**News:** this release enhances the integration of all types of static
routes with FRRouting ([Frr][]), including all routes that can be set by
DHCP and IPvLL (ZeroConf) clients.  Due to this fundamental change, the
system routing table is now primarily read from Frr, which increases the
amount of relevant routing information available to the user.  E.g., in
the CLI exec command `show ip route` and `show ipv6 route`.  Support for
adjusting the administrative distance of all types of static routes has
also been added to facilitate site specific adaptations.  Please see the
documentation for details.

### Known Issues

- The CLI command `show interfaces` may for some terminal resolutions
  not display all interfaces (on systems with >20 interfaces).  This
  problem is limited to the console port and only occurs for smaller
  terminals (30-50 rows height).  Calling `show ifaces` from the shell,
  dumping `/ietf-interfaces:interfaces` XPath using `sysrepocfg`, or
  using the CLI from an SSH session, is not affected.  Issue #659

### Changes

- Upgrade Buildroot to 2024.02.6 (LTS)
- Upgrade Linux kernel to 6.6.52 (LTS)
- Upgrade libyang to 3.4.2
- Upgrade sysrepo to 2.11.7
- Upgrade netopeer2 (NETCONF) to 2.2.31
- Updated `infix-routing.yang` to declare deviations for unsupported
  OSPF RPCs and Notifications in `ietf-ospf.yang`
- The CLI admin-exec command `show dns` now also shows any configured
  name servers, not just ones acquired via DHCP.  Issue #510
- Add support for IPv4 (autoconf) `request-address`.  This instructs the
  ZeroConf client to start with the requested address.  If this is not
  successful the client falls back to its default behavior.  Issue #628
- Major speedup (10x) in operational data, in particular when querying
  interface status.  Very noticeable in the CLI `show interfaces`
  command on devices with large port counts.  Issue #651
- Silence `yanger` log warnings for failing `mctl` command.  Caused
  by `mctl` reporting no multicast filtering enabled on bridge

### Fixes

- Fix #357: EUI-64 based IPv6 autoconf address on bridges seem to be
  randomized.  Problem caused by kernel setting a random MAC before any
  bridge port is added.  Fixed by using the device's base MAC address on
  bridge interfaces.  Possible to override using `phys-address` option
- Fix #601: CLI regression in `show ospf` family of commands causing
  authorized users, like `admin`, to not being able to query status
  of OSPF or BFD.  Workaround by using the UNIX shell `sudo vtysh`.
  Regression introduced in v24.08.0
- Fix #603: regression in GNS3 image, starts in test mode by default.
  Introduced in v24.08.
- Fix #613: CLI regression in tab completion of container commands,
  e.g., `container shell <TAB>`.  Regression introduced in v24.08.0
- Fix #616: Silent failure when selecting bash as login shell for
  non-admin user, this silent lock has been removed
- Fix #618: CLI command `show interfaces` does not show bridges and
  bridge ports, regression introduced in v24.08.0 -- only affects
  bridges without multicast snooping
- Fix #623: CLI command `container upgrade NAME` does not work,
  regression introduced in v24.06.0
- Fix #625: initialize sysrepo startup datastore at boot.  Improves
  usability when working directly against the sysrepo datastores from
  the shell with `sysrepocfg` and `sysrepoctl` tools
- Fix #635: OSPF: all router neighbors reported as neighbor on every
  interface
- Fix #638: Disabling IPv4LL (autoconf) on an interface does not clean
  up 169.254/16 addresses
- Fix #640: unable to set static default route due to priority inversion
  from DHCP or IPv4LL (ZeroConf) clients setting their routes directly
  in the kernel.  This has resulted in a complete overhaul of route
  management, using FRRouting for all routes, including DHCP and IPv4LL
  routes, presentation in the CLI, and also support for custom route
  preference for static routes
- Fix #658: deleting VETH pairs does not work unless rebooting first.
  Creating a VETH pair, followed by at least one other reconfiguration
  before removing the pair, causes `confd` to fail when applying the
  interface changes (tries to delete both ends of the pair)
- Spellcheck path to `/var/lib/containers` when unpacking OCI archives
  on container upgrade
- cli: restore `tcpdump` permissions for administrator level users,
  regression introduced in v24.08.0
- The timeout before giving up on loading the `startup-config` at boot
  is now 1 minute, just like operations via other front-ends (NETCONF
  and RESTCONF). This was previously (incorrectly) set to 10 seconds

[Frr]: https://frrouting.org/


[v24.08.0][] - 2024-08-30
-------------------------

**News:** this release adds full configuration support for syslog, with
logging to local files, external media, remote log server, as well as
support for acting as a log sink/server.  External media can now be
mounted automatically, very useful, not only for logging, but also for
upgrading and container images.

Finally, the following consumer boards are now fully supported:

 - NanoPi R2S (ARM)
 - StarFive VisionFive2 (RISC-V)

### Changes

- Upgrade Buildroot to 2024.02.5 (LTS)
- Upgrade Linux kernel to 6.6.46 (LTS)
- Issue #158: enhance security of factory reset.  All file content
  is now overwritten x3, the last time with zeroes, then removed.
  Example, on the NanoPi R2S this process takes ~30 seconds, but may
  take longer in setups with bigger configurations, e.g., containers
- Issue #497: support for auto-mounting USB media.  Useful for logging,
  upgrade, and container images.  Mounted under `/media/<LABEL>`, where
  `<LABEL>` is the partition label(s) available on the USB media
- Issue #503: configurable syslog support, based on IETF Syslog config
  [draft model][syslog.yang], includes file based logging (built-in or
  external media) and remote logging, as well as acting as a log sink
  (remote server) for syslog clients (Infix extension).  Documentation
  available in [Syslog Support][syslog.md]
- Issue #521: audit trail support.  Logs changes to configuration, both
  `running-config` and `startup-config`, as well as RPCs, e.g., setting
  system date-time.  Logs contain name of user and the action taken.
  Supported for CLI, NETCONF, and RESTCONF
- Issue #545: sort loopback interface first in CLI `show interfaces`
- New documentation for Ethernet interfaces: how to set speed, duplex,
  query status and statistics
- Issue #587: add YANG must expressions for bridge multicast filters
- Initial RISC-V (riscv64) support: StarFive VisionFive2
- Massive updates to the NanoPi R2S:
  - Update Linux kernel to v6.10.3 and sync defconfig with aarch64
  - Workaround `reboot` command "hang" on NanoPi R2S (failure to reboot)
	by replacing the Rockchip watchdog driver with "softdog"
  - Update U-Boot to v2024.07, enable secure boot loading of images
  - Rename interfaces to LAN + WAN to match case and LEDs
  - Rename images to `infix-r2s$ver.ext`, not same as other aarch64
  - Change rootfs to squashfs for enhanced security
  - Add RAUC support to simplify device maintenance/upgrade
  - Add support for saving unique interface MAC addresses in U-Boot
  - Add support for system LEDs, see product's README
  - Add support for reset button from U-Boot, to trigger factory reset,
    and from Linux, to trigger `reboot`
  - Add static `factory-config` as an example
  - Full LED control, including WAN LED (link up and DHCP lease)
- Password login can now be disabled by removing the password.  Before
  this change only empty password disabled password login (in favor of
  SSH key login), removing the password locked the user completely out
- Add LED indication on factory reset, *all* LEDs available in Linux
  `/sys/class/leds` are turned on while clearing writable partitions
- CLI: improve `dir` and `show log` command user experience.  List files
  also in user's home directory and allow displaying gzipped log files
- Lock down CLI admin-exec to prevent unprivileged users from managing
  system configuration or state.
- The local log file `/var/log/syslog` no longer contains debug level
  log messages.  See `/var/log/debug` for *all* log messages

### Fixes

- Fix #274: add missing link/traffic LEDs on NanoPi R2S LAN port
- Fix #489: ensure all patches are versioned, including Linux kernel
- Fix #531: creating a new VLAN interface named `vlanN` should not set
  `lower-layer-if` to `vlanN`.  With the `vlanN` pattern, only C-VLAN
  and VID can be inferred
- Fix #541: make sure Frr OSPF logs are sent to `syslogd` and filtered
  to `/var/log/routing` for easy access from the CLI
- Fix #542: warning message from `login`, cannot find `pam_lastlog.so`
- Fix #570: the CLI `change password` command does not work
- Fix #576: the CLI tab completion for `startup-config` does not work
- Fix #585: on internal configuration database error, restart internal
  service `sysrepo-plugind` to attempt to get remote access over NETCONF
  and RESTCONF back to the user
- Silence bogus `sysctl` warnings at boot (syslog)
- Silence output from user group member check (sys-cli in syslog)
- Fix annoying CLI freeze if pressing any key before initial prompt

[syslog.yang]: https://datatracker.ietf.org/doc/draft-ietf-netmod-syslog-model/
[syslog.md]: https://github.com/kernelkit/infix/blob/main/doc/syslog.md


[v24.06.0][] - 2024-06-28
-------------------------

> **Note:** this release contains **breaking changes** in YANG models
> that are incompatible with existing configuration files.  So, after
> upgrade, but before reboot, a factory reset is required!

### Changes

- Upgrade Buildroot to 2024.02.3 (LTS)
- Upgrade Linux kernel to 6.6.34 (LTS)
- Upgrade bundled curiOS httpd container to v24.05.0
- Default web landing page refactored into a Buildroot package to make
  it possible to overload from customer repos.
- Enable DCB support in aarch64 kernel (for EtherType prio override)
- Topology mapper improvements, including option for deterministic
  reproduction of logical to physical mappings
- New version of `gencert` tool, for self signed HTTPS certificates.
  This allows dropping dependency on building a host rust toolchain
- Issue #374: add timestamps to dagger .log files
- Add small delay in U-Boot to allow stopping boot on reference boards
- Document how to provision the bootloader and Infix on a blank board
- Use initial hostname from `/etc/os-release` as configuration fallback
- Update documentation for use of VETH pairs in containers
- Issue #454: create bridges in `factory-config` with IGMP/MLD snooping
  enabled by default
- The following YANG models have been updated to newer draft versions:
  `ietf-crypto-types`, `ietf-keystore`, `ietf-netconf-server`, `ietf-ssh-common`,
  `ietf-ssh-server`, `ietf-tcp-client`, `ietf-tcp-common`, `ietf-tcp-server`,
  `ietf-tcp-server`, `ietf-tcp-server`, `ietf-tcp-server`.
  In these there are a lot of breaking changes, most likely
  you will need to redo your configuration from `factory-config`.
- The Augeas package has been dropped, so `augtool` is no longer available
- VLAN interfaces can now map the incoming PCP value to the
  kernel-internal priority on ingress, and perform the reverse mapping
  on egress.
- `mv88e6xxx` ports can now use Linux's priority information to select
  the appropriate egress queue, via the `mqprio` queuing discipline.
- Add logging of output from container start/stop action
- Clean up stale directories after OCI container archive import
- Add support for `show leaf-node` in CLI configure context
- Allow non-admin users to use the CLI.  NACM rules still apply
- Ensure filesystem is sync'ed properly after a CLI `copy` command
- Issue #178: add early boot script to migrate configuration files of
  older version to new syntax.  Initial, rudimentary support, for the
  change in shell types
- Issue #308: add `version` field to configuration file using a new
  model, infix-meta.yang.  Used to trigger migration from older formats
  to newer on future breaking changes
- Issue #432: extract YANG documentation at build time.  Part of the
  release tarballs is now `yangdoc.html` for the complete tree of all
  YANG configuration, operational data, RPCs, and notification nodes
- Issue #435: add support for `$factory$` password hash.  This allows
  backing up configuration files with device specific passwords.  Upon
  restore to another device this ensures the replacement's password is
  used instead of the originals'
- Issue #435: add support for hostname format specifiers.  The default
  hostname configuration is now `%h-%m` to encode, `infix-c0-ff-ee`
- Issue #435: support for "empty" NETCONF host keys.  Primarily used in
  static factory-config setups.  When a configuration is detected with
  this, the automatically generated, device specific 2048 bit RSA host
  key pair is used.  With this, vendor/product specific factory-config
  is now fully supported.  See `src/confd/README.md`
- Issue #447: add support for [yescrypt][], `$y$` hashes.  This also
  adds support for `$0$cleartext` password according to ietf-system.yang
- Issue #455: split CLI tutorial into multiple files for easy access
  from the CLI admin-exec context using the `help` command
- Issue #478: add operational support for ietf-system.yang, reading
  actual hostname and passwords after issue #435
- Merge infix-shell-types.yang with infix-system.yang
- cli: improved error/warning message on missing or incomplete command

[yescrypt]: https://en.wikipedia.org/wiki/Yescrypt

### Fixes

- Fix #424: regression, root user can log in without password
- Fix build regressions in `cn9130_crb_boot_defconfig` caused by upgrade
  to Buildroot v2024.02 and recent multi-key support in RAUC and U-Boot
- Fix provisioning script after changes to make GRUB loading more robust
- Fix missing `/etc/resolv.conf`, as noticed by `avahi-daemon`, when a
  user calls `no system` from the CLI
- Fix #428: loss of admin account after upgrade to v24.04
- Fix #429: failing to load `startup-config` does not trigger the fail
  secure mode, causing the system to end up in an undefined state
- Fix #453: fix inconsistent behavior of custom MAC address (interface
  `phys-address` for VETH pairs.  Allows fixed MAC in containers
- Fix #462: increase port column width for CLI `show bridge mdb`
- Fix #468: non-admin users can get a POSIX shell as login shell, root
  cause was buggy Augeas library, replaced with plain C API.
- Fix #469: non-admin users added to *any* group get administrator
  privileges (added to UNIX `wheel` group)
- Fix #473: bridge interface with IPv6 SLAAC never get global prefix
- Fix #476: Custom command for containers not working
- Fix #479: timeout from underlying datastore when disabling containers
  in configuration.  Only disabling (stopping) container now done in the
  configuration change, removal of container done in the background
- Fix locking issue with standard counter groups on `mv88e6xxx`
- Add missing LICENSE hash for factory reset tool
- Fix timeout handling in container restart command
- Fix MDB/ATU synchronization issue from IGMPv3/MLDv2 reports on
  `mv88e6xxx` systems

[v24.04.2][] - 2024-05-15
-------------------------

### Changes

- Add small delay in U-Boot to allow stopping boot on reference boards
- Document how to provision the bootloader and Infix on a blank board
- Use initial hostname from `/etc/os-release` as configuration fallback

### Fixes

- Fix build regressions in `cn9130_crb_boot_defconfig` caused by upgrade
  to Buildroot v2024.02 and recent multi-key support in RAUC and U-Boot
- Fix provisioning script after changes to make GRUB loading more robust
- Fix missing `/etc/resolv.conf`, as noticed by `avahi-daemon`, when a
  user calls `no system` from the CLI
- Fix #428: loss of admin account after upgrade to v24.04
- Fix #429: failing to load `startup-config` does not trigger the fail
  secure mode, causing the system to end up in an undefined state


[v24.04.1][] - 2024-05-03
-------------------------

### Changes

- Default web landing page refactored into a Buildroot package to make
  it possible to overload from customer repos.
- Enable DCB support in aarch64 kernel (for EtherType prio override)
- Topology mapper improvements, including option for deterministic
  reproduction of logical to physical mappings
- New version of `gencert` tool, for self signed HTTPS certificates.
  This allows dropping dependency on building a host rust toolchain
- Issue #374: add timestamps to dagger .log files

### Fixes

- Add missing LICENSE hash for factory reset tool
- Fix #424: regression, root user can log in without password


[v24.04.0][] - 2024-04-30
-------------------------

**News:** this release marks the first major upgrade of the underlying
Buildroot to the latest LTS release, v2024.02.  This caused a few small
regressions in the release cycle, all known issues have been addressed.

Also worth highlighting, as of this release the Infix Classic variant
has been dropped.  It was the legacy Infix with manual configuration of
the system using a persistent `/etc`.  May be resurrected later as a
separate project.  Going forward Infix' focus is entirely on NETCONF.

Finally, the YANG Status section has been dropped for this release, the
idea is to generate supported features from the models and include in
future releases.

### Changes

- Bump the base Buildroot version to v2024.02 LTS
- Bump the base Linux kernel version to 6.6 LTS
- Drop Classic variant to reduce overhead, simplify build & release
  processes, and focus on NETCONF for Arm64 and Amd64 platforms
- Add hostname restrictions to ietf-system, and infix-dhcp-client
  models.  Max 64 characters on Linux systems
- Add mDNS CNAME (alias) advertisement, e.g., infix.local in addition to
  the default infix-c0-ff-ee.local.  Note: this is build-specific and
  does not change if system hostname is changed
- Add mDNS browser web application, https://network.local that shows all
  mDNS devices on the LAN.  The network.local mDNS name is also a CNAME,
  so with multiple Infix devices, only one will act as the mDNS browser
- Add temporary landing page to web server for https://infix.local
- Add web console using ttyd, https://infix.local:7681
- Add support for disabling web services using CLI
- The bridge model now has built-in validation of port memberships,
  i.e., a port must be a bridge member to be used in VLAN filtering
- The bridge model only permits the bridge itself to be a tagged
  member of VLANs -- meaning, the only way to set an IP address on
  such bridges is to use a VLAN interface on top
- A VLAN filtering bridge now validates that no IP address has been
  set.  Use a VLAN interface on top for that (see above)
- Restructure documentation, let first page in doc/ be table of contents
- Scripting Infix, new document on how to script Infix from remote,
  e.g., for production or from a container
- Introduction, update documentation now that the `admin` user's default
  login shell is `/bin/bash`
- System documentation, first outline of how to change hostname, add
  users, add system administrator users, changing login banner, change
  the system default editor, and more
- Network documentation, add section on VETH pairs
- Container documentation:
  - CLI prompts have been updated to match the examples used in other
    parts of the User Guide
  - Default route example for static container interfaces
  - How to upgrade a container image
- As a follow-up to port speed/duplex/autoneg support added in v24.02,
  this release ensures flow-control is always disabled on all Ethernet
  ports, as described in the IEEE Ethernet interfaces YANG model
- Add support for core dumps, saving them in `/var/crash`, max one dump
  per process, for use with future support tarballs
- Add support for multicast snooping, both IPv4 (IGMP) and IPv6 (MLD) in
  bridge setups, including offloading to switchdev
- Add support for acting as passive (proxy) or active IGMP querier
- Add support for static multicast filters, MAC, IPv4 and IPv6 groups
  are supported -- multicast snooping must be enabled
- Include Buildroot `legal-info` in releases, i.e., licenses, sources
  with patches, as well as csv files for packages and toolchain
- Drop `shell` command from CLI to allow confining users
- The CLI `copy` command now allows absolute paths
- Local resolver, `dnsmasq`, had port 53 visible from external `nmap`
  scans, even though it dropped non-local requests, it now only binds to
  the loopback interface reduce number of externally visible ports
- Kernel log messages, of severity error or higher, now log directly to
  the console.  This may cause some annoyance but has been enabled to
  ease debugging, in particular issues where the system crashes before
  the syslog daemon has flushed logs to disk.  (Logs are still saved to
  log files as well.)
- Issue #325: Add support for multiple administrator users by opening
  up basic NETCONF ACM support.  See documentation for details
  - Any user can be added to the `admin` NACM group
  - Any user *not* in the `admin` group is not allowed to have a login
    shell other than the CLI (or disabled).  POSIX shell, e.g., Bash is
	reserved for system administrators
- Issue #327: Remove IPv6LL from bridge port interfaces
- Issue #358: translate YANG model's LOWER-LAYER-DOWN -> LINK-DOWN in
  CLI `show interfaces` command
- Issue #360: document factory-config, startup-config, and the various
  failure modes in the system
- Issue #361: document how a privileged container can break out of its
  confinement and run host commands, e.g., call `sysrepocfg`
- Issue #365: add limited support for container capabilities, e.g., to
  enable `CAP_NET_RAW` to allow containers to use `ping`.  This allows
  users to avoid enabling privileged mode
- Issue #367: setting date/time over NETCONF now saves system time also
  to the RTC, which otherwise is only saved on reboot or power-down
- Issue #369: Remove limitation that the routing instance must be
  named 'default'

### Fixes

- confd: Fix memory leak when operating on candidate configuration
- probe: Fix crash on systems without USB
- Reduced syslog errors for accesses no non-existing xpaths
- Fix bogus warning about not properly updating `/etc/motd` in new
  `motd-banner` setting, introduced in v24.02.0
- infix-routing model: the `enable` configuration setting for OSPF, in
  `default-route-advertise` has been obsoleted and replaced by `enabled`
- Fix #328: when setting up a VLAN filtering bridge, the PVID for bridge
  ports defaulted to 1, making it impossible to set up "tagged-only"
  ports which drop ingressing untagged traffic
- Fix #329: VLAN inference for interfaces named `eth0.1`, i.e., VID 1 on
  lower-layer-if `eth0`.  Only affects automatic inference in the CLI,
  entering the values manually (CLI/NETCONF) not affected by this bug
- Fix #331: inconsistent naming of 'enabled' in infix-routing.yang
- Fix #349: minor changes to `bridge-port` settings, like setting `pvid`
  when you forget it, did not take without a reboot
- Fix #353: impossible to remove bridge port with `no bridge-port`
- Fix #358: MAC address no longer shown for bridge interfaces in CLI
  `show interfaces` command
- Fix #365: not possible to run `ping` from container
- Fix #366: static routes from container host interfaces do not work.
  Documentation updated with an example
- Fix #368: upgrading `oci-archive:/` images fail because system thinks
  the image can be pulled from a localhost registry.  Documentation has
  also been updated, describing various methods and how to upgrade them
- Fix #370: despite the documentation stating containers must explicitly
  declare `network` settings, Infix v23.02 had a late regression that
  reverted back to the podman default: network behind a CNI bridge
  (firewalled and NAT:ed, hidden from the rest of the network)
- Fix #375: k8s-logger, used for containers, does not exit properly and
  causes 100% CPU load when container stop or are restarted.  Also in
  this issue: handle ip/route additions to container networks at runtime
- Fix #384: segfault in helper function when disabling the DHCP client
  using `no dhcp-client` from the CLI
- Fix #391 Creating VLAN interface in the CLI with "edit interface vlanN"
  does not set VLAN id to N.
- Fix #404: `lldpd` should be disabled on internal interface `dsa0`
- Fix #406: an overly restrictive `when` expression in the bridge YANG
  model prevented users from adding VLAN interfaces as bridge ports.
  E.g., creating interface `eth0.10` and adding that to `br0`
- Fix #412: after starting up with DHCP client enabled on any interface
  `set dhcp-client enabled false` does not bite at runtime
- Fix #414: spelling error in `infix-hardware.yang`, leaf node `coutry`
- Fix #415: `startup-config` owned by `root` user and group instead of
  `admin`.  The file ownership is now adjusted on every boot
- Fix #416: `admin` user cannot perform a factory reset with RPC using
  `sysrepocfg` tool over SSH
- Fix bogus syslog warning about not updating `/etc/motd` properly


[v24.02.0][] - 2024-03-01
-------------------------

> **Note:** the `root` account is disabled in official builds.  Only the
> `admin` user can log in to the system.  This can be changed, but only
> in developer builds: `make menuconfig` -> System configuration ->
> `[*]Enable root login with password`

### YANG Status

Infix devices support downloading all YANG models over NETCONF, including
models with submodules.  As a rule, standard models are used as long as
they map to underlying Linux concepts and services.  All exceptions are
listed in Infix specific models, detailing deviations and augmentations.

Currently supported models:

 - [ieee802-ethernet-interface][]:
   - Toggle port speed & duplex auto-negotiation on/off
   - Set port speed and duplex when auto-negotiation is off
   - Query port speed/duplex and auto-negotiation status (operational)
   - **Frame counters:**

    | **YANG**                    | **Linux / Ethtool**               |
    |-----------------------------|-----------------------------------|
    | `out-frames`                | `FramesTransmittedOK`             |
    | `out-multicast-frames`      | `MulticastFramesXmittedOK`        |
    | `out-broadcast-frames`      | `BroadcastFramesXmittedOK`        |
    | `in-total-octets`           | `FramesReceivedOK`                |
    |                             | + `FrameCheckSequenceErrors`      |
    |                             | + `FramesLostDueToIntMACRcvError` |
    |                             | + `AlignmentErrors`               |
    |                             | + `etherStatsOversizePkts`        |
    |                             | + `etherStatsJabbers`             |
    | `in-frames`                 | `FramesReceivedOK`                |
    | `in-multicast-frames`       | `MulticastFramesReceivedOK`       |
    | `in-broadcast-frames`       | `BroadcastFramesReceivedOK`       |
    | `in-error-undersize-frames` | `undersize_pkts`                  |
    | `in-error-fcs-frames`       | `FrameCheckSequenceErrors`        |
    | `in-good-octets`            | `OctetsReceivedOK`                |
    | `out-good-octets`           | `OctetsTransmittedOK`             |

 - [ietf-hardware][]:
   - Populates standard hardware model from corresponding data in device EEPROMs
   - **augments:**
     - Initial support for USB ports
     - Vital Product Data (VPD) from device EEPROMs ([ONIE][] structure)
   - [infix-hardware][]: Deviations and augments
 - [ietf-system][]:
   - **augments:**
     - Message of the Day (MotD) banner, shown after SSH or console login.
	   Please note: the legacy `motd` has been replaced with `motd-banner` os
	   of v24.02.  Use CLI `text-editor` to modify the latter
	 - User login shell, default: `/bin/false` (no SSH or console login)
	 - State information for remotely querying firmware version information
   - **deviations:**
     - timezone-name, using IANA timezones instead of plain string
	 - UTC offset, only support per-hour offsets with [tzdata][]
	 - Usernames, clarifying Linux restrictions
     - Unsupported features marked as deviations, e.g. RADIUS
   - [infix-system-software][]: firmware upgrade with `install-bundle` RPC
 - [ietf-interfaces][]:
   - deviation to allow read-write `if:phys-address` for custom MAC address
   - [ietf-ip][]: augments
     - IPv4LL similar to standardized IPv6LL
   - [ietf-ip][]: deviations (`not-supported`) added for IPv4 and IPv6:
     - `/if:interfaces/if:interface/ip:ipv4/ip:address/ip:subnet/ip:netmask`
	 - `/if:interfaces/if:interface/ip:ipv6/ip:address/ip:status`
	 - `/if:interfaces/if:interface/ip:ipv4/ip:neighbor`
     - `/if:interfaces/if:interface/ip:ipv6/ip:neighbor`
   - [ietf-routing][]: Base model for routing
   - [ietf-ipv4-unicast-routing][]: Static unicast routing, incl. operational
     data, i.e., setting static IPv4 routes and reading IPv4 routing table
   - [ietf-ipv6-unicast-routing][]: Static unicast routing, incl. operational
     data, i.e., setting static IPv6 routes and reading IPv6 routing table
   - [ietf-ospf][]: Limited support for OSPFv2, with additional support for
     injecting default route, and route redistribution.  Underlying routing
     engine in use is Frr.  Includes operational status + data (routes).
	 See [infix-routing][] model for detailed list of deviations
   - [infix-ethernet-interface][]: deviations for ieee802-ethernet-interface
   - [infix-routing][]: Limit ietf-routing to one instance `default` per
     routing protocol, also details unsupported features (deviations) to both
     ietf-routing and ietf-ospf models, as well as augments made to support
     injecting default route in OSPFv2
   - [infix-if-bridge][]: Linux bridge interfaces with native VLAN support
   - [infix-if-type][]: deviation for interface types, limiting number to
     supported types only.  New identities are derived from default IANA
     interface types, ensuring compatibility with other standard models, e.g.,
     `ieee802-ethernet-interface.yang`
   - [infix-if-veth][]: Linux VETH pairs
   - [infix-if-vlan][]: Linux VLAN interfaces, e.g. `eth0.10`
 - [infix-containers][]: Support for Docker containers, incl. operational data
   to query status and remotely stop/start containers
 - [infix-dhcp-client][]: DHCPv4 client, including supported options
 - **Configurable services:**
   - [ieee802-dot1ab-lldp][]: stripped down to an `enabled` setting
   - [infix-services][]: support for enabling mDNS service/device discovery

[tzdata]:          https://www.iana.org/time-zones
[ietf-system]:     https://www.rfc-editor.org/rfc/rfc7317.html
[ietf-interfaces]: https://www.rfc-editor.org/rfc/rfc7223.html
[ietf-ip]:         https://www.rfc-editor.org/rfc/rfc8344.html
[ietf-if-vlan-encapsulation]: https://datatracker.ietf.org/doc/draft-ietf-netmod-sub-intf-vlan-model/08/
[ietf-routing]:     https://www.rfc-editor.org/rfc/rfc8349
[ietf-ipv4-unicast-routing]: https://www.rfc-editor.org/rfc/rfc8349#page-29
[ietf-ipv6-unicast-routing]: https://www.rfc-editor.org/rfc/rfc8349#page-37
[ietf-hardware]:    https://www.rfc-editor.org/rfc/rfc8348
[ietf-ospf]:        https://www.rfc-editor.org/rfc/rfc9129
[ieee802-dot1ab-lldp]: https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/ieee802-dot1ab-lldp%402022-03-15.yang
[ieee802-ethernet-interface]: https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/ieee802-ethernet-interface%402019-06-21.yang
[infix-ethernet-interface]: https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-ethernet-interface%402024-02-27.yang
[infix-containers]: https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-containers%402024-02-01.yang
[infix-dhcp-client]: https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-dhcp-client%402024-01-30.yang
[infix-hardware]:  https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-hardware%402024-01-18.yang
[infix-if-bridge]: https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-if-bridge%402024-02-19.yang
[infix-if-type]:   https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-if-type%402024-01-29.yang
[infix-if-veth]:   https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-if-veth%402023-06-05.yang
[infix-if-vlan]:   https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-if-vlan%402023-10-25.yang
[infix-ip]:        https://github.com/kernelkit/infix/tree/f0c23ca/src/confd/yang/infix-ip%402023-09-14.yang
[infix-routing]:   https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-routing%402024-01-09.yang
[infix-services]:  https://github.com/kernelkit/infix/blob/f0c23ca/src/confd/yang/infix-services%402023-10-16.yang
[infix-system-software]: https://github.com/kernelkit/infix/tree/f0c23ca/src/confd/yang/infix-system-software%402023-06-27.yang
[ONIE]: https://opencomputeproject.github.io/onie/design-spec/hw_requirements.html

### Changes

- New hardware support: NanoPi R2S from FriendlyELEC, a simple two-port router
- Static routing support, now also for IPv6
- Dynamic routing support with OSPFv2, limited (see `infix-routing.yang` for
  deviations), but still usable in most relevant use-cases.  If you are using
  this and are interested in more features, please let us know!
  - Multiple area support, including different area types
  - Route redistribution
  - Default route injection
  - Full integration with Bidirectional Forward Detection (BFD)
  - Operational status, including but not limited to:
    * OSPF Router ID
    * Neighbor status
    * OSPF routing table
	* Interface type, incl. passive status
  - For more information, see `doc/networking.md`
- Support for disabling USB ports in `startup-config` (no auto-mount yet!)
- Initial support for Docker containers, see documentation for details:
  - Custom Infix model, see `infix-containers.yang` for details
  - Add image URL/location and volumes/mounts/interfaces to configuration,
    the system ensures the image is downloaded and container created in the
	background before launching it.  If now networking is available the job
	is queued and retried every time a new network route is learned
  - Status and actions (stop/start/restart) available in operational datastore
  - Possible to move physical switch ports inside container, see docs
  - Possible to bundle OCI archives in Infix image, as well as storing any
    file content in `factory-config` to override container image defaults
- IEEE Ethernet interface:
  - Support for setting port speed/duplex or auto-negotiating
  - New per-port counters, augments to IEEE model added in infix-ethernet.yang:
    `in-good-octets`, `out-good-octets`
- Many updates to DHCPv4 client YANG model:
  - new options, see `infix-dhcp-client.yang` for details:
    - Default options: subnet, router, dns+domain, hostname, broadcast, ntpsrv
    - Set NTP servers, require NTP client in ietf-system to be enabled, will
	  be treated as non-preferred sources, configured `prefer` servers wins
    - Learn DNS servers, statically configured servers always takes precedence
    - Install routes, not only from option 3, but also options 121 and 249
  - Support for ARP:ing for client lease (default enabled)
  - Configurable route metrics, by default metric 100 to allow static routes
    to win over DHCP routes, useful for backup DHCP connections
- IETF Hardware data: added YANG model for vital product data representation,
  and augments for initial USB support (enable/disable)
- IETF System:
  - the `motd` augment in `infix-system.yang` for *Message of the Day* has
    been marked as obsolete and replaced with `motd-banner`.  The new setting
    is of type *binary* and allows control codes and multi-line content to be
    stored.  The legacy `motd` will remain for the foreseeable future and
    takes precedence over the new `motd-banner` setting
  - new `text-editor` augment in `infix-system.yang` to select the backend for
    the new `text-editor` command: `emacs`, `nano`, or `vi`
- Many updates to the test system, *Infamy*, incl. new Quick Start Guide in
  updated `doc/testing.md` to help new developers get started
- Add `htop` to default builds, useful for observing and attaching (strace)
- Change the default shell of the `admin` user from `clish` to `bash`.  Change
  required for factory production and provisioning reasons.  Only affects the
  built-in default, customer specific `factory-config`'s are not affected!
- CLI: the `set` command on a boolean can now be used without an argument,
  `set boolean` sets the boolean option to true
- CLI: new command `change`, for use with ietf-system user passwords, starts
  an interactive password dialog, including confirmation entry.  The resulting
  password is by default salted and hashed using sha512crypt
- CLI: new command `text-editor`, for use with binary fields, e.g., `content`
  for file mounts in containers, or the new `motd-banner`:

        admin@infix-c0-ff-ee:/config/system/> text-editor motd-banner
        ... exit with Ctrl-x Ctrl-c ...
        admin@infix-c0-ff-ee:/config/system/> show
        motd-banner VGhpcyByZWxlYXNlIHdhcyBzcG9uc29yZWQgYnkgQWRkaXZhIEVsZWt0cm9uaWsK;

- CLI: new admin-exec command `show ntp [sources]`
- CLI: new admin-exec command `show dns` to display DNS client status
- CLI: new admin-exec command `show ospf [subcommand]`
- CLI: new admin-exec command `show container [subcommand]`
- CLI: new admin-exec command `show hardware` only USB port status for now
- CLI: updates to the `show interfaces` command to better list bridge VLANs

### Fixes

- Fix #177: ensure bridge is not bridge port to itself
- Fix #259: failure to `copy factory-config startup-config` in CLI
- Fix #278: allow DHCP client to set system hostname (be careful)
- Fix #283: hostname in DHCP request adds quotation marks
- Fix #294: drop stray `v` from version suffix in release artifacts
- Fix #298: drop privileges properly before launching user `shell` in CLI
- Fix #312: race condition in `ipv4_autoconf.py`, causes test to block forever
- Backport upstream fix to netopeer2-server for fetching YANG models that
  refer to submodules over NETCONF
- CLI: drop developer debug in `set` command
- Fix out-of-place `[OK]` messages at shutdown/reboot
- Fix garbled syslog messages due to unicode in Infix tagline, drop unicode


[v23.11.0][] - 2023-11-30
-------------------------

> **Note:** this is the first release where the `root` account is disabled in
> default builds.  Only the `admin` user, generated from `factory-config`, can
> log in to the system.  This can be changed only in developer builds: `make
> menuconfig` -> System configuration -> `[*]Enable root login with password`

### YANG Status

 - [ieee802-ethernet-interface][]: Currently supported (read-only) features:
   - Status of auto-negotiation, and if enabled.
   - Current speed and duplex
   - Frame counters:

    | **YANG**                    | **Linux / Ethtool**               |
    |-----------------------------|-----------------------------------|
    | `out-frames`                | `FramesTransmittedOK`             |
    | `out-multicast-frames`      | `MulticastFramesXmittedOK`        |
    | `out-broadcast-frames`      | `BroadcastFramesXmittedOK`        |
    | `in-total-octets`           | `FramesReceivedOK`                |
    |                             | + `FrameCheckSequenceErrors`      |
    |                             | + `FramesLostDueToIntMACRcvError` |
    |                             | + `AlignmentErrors`               |
    |                             | + `etherStatsOversizePkts`        |
    |                             | + `etherStatsJabbers`             |
    | `in-frames`                 | `FramesReceivedOK`                |
    | `in-multicast-frames`       | `MulticastFramesReceivedOK`       |
    | `in-broadcast-frames`       | `BroadcastFramesReceivedOK`       |
    | `in-error-undersize-frames` | `undersize_pkts`                  |
    | `in-error-fcs-frames`       | `FrameCheckSequenceErrors`        |

 - [ietf-system][]:
   - **augments:**
     - MotD (Message of the Day)
	 - User login shell, default: `/bin/false` (no SSH or console login)
	 - State information for remotely querying firmware version information
   - **deviations:**
     - timezone-name, using IANA timezones instead of plain string
	 - UTC offset, only support per-hour offsets with [tzdata][]
	 - Usernames, clarifying Linux restrictions
     - Unsupported features marked as deviations, e.g. RADIUS
   - [infix-system-software][]: firmware upgrade with `install-bundle` RPC
 - [ietf-interfaces][]:
   - deviation to allow read-write `if:phys-address` for custom MAC address
   - [ietf-ip][]: augments
     - IPv4LL similar to standardized IPv6LL
   - [ietf-ip][]: deviations (`not-supported`) added for IPv4 and IPv6:
     - `/if:interfaces/if:interface/ip:ipv4/ip:address/ip:subnet/ip:netmask`
	 - `/if:interfaces/if:interface/ip:ipv6/ip:address/ip:status`
	 - `/if:interfaces/if:interface/ip:ipv4/ip:neighbor`
     - `/if:interfaces/if:interface/ip:ipv6/ip:neighbor`
   - [ietf-routing][]: Base model for routing
   - [ietf-ipv4-unicast-routing][]: Static unicast routing, incl. operational
     data, i.e., setting static IPv4 routes and reading IPv4 routing table
   - [infix-ethernet-interface][]: deviations for ieee802-ethernet-interface
   - [infix-routing][]: Limit ietf-routing to one instance `default` per
     routing protocol, also details unsupported features (deviations)
   - [infix-if-bridge][]: Linux bridge interfaces with native VLAN support
   - [infix-if-type][]: deviation for interface types, limiting number
     to supported types only.  New identities are derived from default
     IANA interface types, ensuring compatibility with other standard
     models, e.g., `ieee802-ethernet-interface.yang`
   - [infix-if-veth][]: Linux VETH pairs
   - [infix-if-vlan][]: Linux VLAN interfaces, e.g. `eth0.10`
 - **Configurable services:**
   - [ieee802-dot1ab-lldp][]: stripped down to an `enabled` setting
   - [infix-services][]: support for enabling mDNS service/device discovery

[tzdata]:          https://www.iana.org/time-zones
[ietf-system]:     https://www.rfc-editor.org/rfc/rfc7317.html
[ietf-interfaces]: https://www.rfc-editor.org/rfc/rfc7223.html
[ietf-ip]:         https://www.rfc-editor.org/rfc/rfc8344.html
[ietf-if-vlan-encapsulation]: https://datatracker.ietf.org/doc/draft-ietf-netmod-sub-intf-vlan-model/08/
[ietf-routing]:     https://www.rfc-editor.org/rfc/rfc8349
[ietf-ipv4-unicast-routing]: https://www.rfc-editor.org/rfc/rfc8349#page-29
[ieee802-dot1ab-lldp]: https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/ieee802-dot1ab-lldp%402022-03-15.yang
[ieee802-ethernet-interface]: https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/ieee802-ethernet-interface%402019-06-21.yang
[infix-ethernet-interface]: https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-ethernet-interface%402023-11-22.yang
[infix-if-bridge]: https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-if-bridge%402023-11-08.yang
[infix-if-type]:   https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-if-type%402023-08-21.yang
[infix-if-veth]:   https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-if-veth%402023-06-05.yang
[infix-if-vlan]:   https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-if-vlan%402023-10-25.yang
[infix-ip]:        https://github.com/kernelkit/infix/tree/985c2fd/src/confd/yang/infix-ip%402023-09-14.yang
[infix-routing]:   https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-routing%402023-11-23.yang
[infix-services]:  https://github.com/kernelkit/infix/blob/985c2fd/src/confd/yang/infix-services%402023-10-16.yang
[infix-system-software]: https://github.com/kernelkit/infix/tree/985c2fd/src/confd/yang/infix-system-software%402023-06-27.yang

### Changes

- The CLI built-in command `password generate` has been changed to use the
  secure mode of the `pwgen` tool, and 13 chars for increased entropy
- The `qemu.sh -c` command, available in developer builds and the release zip,
  can now be used to modify the RAM size and enable VPD emulation
- Add support for overriding generated factory defaults in derivatives
  using a `/etc/confdrc.lcocal` file -- incl. updated branding docs.
- Add support for detecting factory reset condition from a bootloader
- Ensure `/var` is also cleared (properly) during factory reset
- Add support for port auto-negotiation status in operational datastore
- Add CLI support for showing veth pairs in `show interfaces`
- Speedups to CLI detailed view of a single interface
- Updated documentation of VLAN interfaces and VLAN filtering bridge
- Updated documentation for how to customize services in *Hybrid Mode*
- In RMA mode (runlevel 9), the system no longer has any login services
- Disable `root` login in all NETCONF builds, only `admin` available
- Add support for VPD data in ONIE EEPROM format
- Add `iito`, the intelligent input/output daemon for LED control
- Add port autoneg and speed/duplex status to operational data
- Upgrade Linux to v6.5.11, with kkit extensions
- Add support for static IPv4 routing using `ietf-routing@2018-03-13.yang` and
  `ietf-ipv4-unicast-routing@2018-03-13.yang`, one `default` instance only
- Add support for partitioning and self-provisioning of new devices
- Add support for reading `admin` user's default password from VPD.  Devices
  that do not have a VPD can set a password hash in the device tree
- Add support for upgrading software bundles (images) from the CLI.
  Supported remote servers: ftp, tftp, and http/https.
- Traversing the CLI configure context has been simplified by collapsing all
  YANG containers that only contain a single list element.  Example:
  `edit interfaces interface eth0` becomes `edit interface eth0`
- Add CLI support for creating configuration backups and transferring files
  to/from remote servers: tftp, ftp, http/https (download only). Issue #155
- Add `_netconf-ssh._tcp` record to mDNS-SD

### Fixes

- Fix #111: fix auto-inference of dynamic interface types (bridge, veth)
- Fix #125: improved feedback on invalid input in configure context
- Fix #198: drop bridge default PVID setting, for VLAN filtering bridge.
  All bridge ports must have explicit VLAN assignment (security)
- Fix #215: impossible to enable NTP client, regression from v23.06.0
- Fix regression in CLI `show factory-config` command
- Fix missing version in `/etc/os-release` variable `PRETTY_NAME`
- Fix failure to start `podman` in GNS3 (missing Ext4 filesystem feature)
- Fix initial terminal size probing in CLI when logging in from console port
- Fix CLI `show running-config`, use proper JSON format like other files
- Fix caching of libyang module references in confd.  Loading other plugins to
  sysrepo-plugind modifies these references, which may can cause corruption
- Fix missing `v` in `VERSION`, `VERSION_ID`, and `IMAGE_VERSION` in
  `/etc/os-release` and other generated files for release builds.


[v23.10.0][] - 2023-10-31
-------------------------

> **Note:** upcoming releases will lock the `root` user for system-only
> services.  Instead an `admin` user will be the only default user with
> the CLI as its login shell.  This user is already available, so please
> consider updating any guidelines or documentation you may have.

### YANG Status

 - [ietf-system][]:
   - **augments:**
     - MotD (Message of the Day)
	 - User login shell, default: `/bin/false`
	 - State information for remotely querying firmware version information
   - **deviations:**
     - timezone-name, using IANA timezones instead of plain string
	 - UTC offset, only support per-hour offsets with [tzdata][]
	 - Usernames, clarifying Linux restrictions
     - Unsupported features marked as deviations, e.g. RADIUS
   - [infix-system-software][]: firmware upgrade with `install-bundle` RPC
 - [ietf-interfaces][]:
   - deviation to allow read-write `if:phys-address` for custom MAC address
   - [ietf-ip][]: augments
     - IPv4LL similar to standardized IPv6LL
   - [ietf-ip][]: deviations (`not-supported`) added for IPv4 and IPv6:
     - `/if:interfaces/if:interface/ip:ipv4/ip:address/ip:subnet/ip:netmask`
	 - `/if:interfaces/if:interface/ip:ipv6/ip:address/ip:status`
	 - `/if:interfaces/if:interface/ip:ipv4/ip:neighbor`
     - `/if:interfaces/if:interface/ip:ipv6/ip:neighbor`
   - ~~[ietf-if-vlan-encapsulation][]:~~ Removed in favor of a native model.
   - [infix-if-bridge][]: Linux bridge interfaces with native VLAN support
   - [infix-if-type][]: deviation for interface types, limiting number
     to supported types only.  New identities are derived from default
     IANA interface types, ensuring compatibility with other standard
     models, e.g., `ieee802-ethernet-interface.yang`
   - [infix-if-veth][]: Linux VETH pairs
   - [infix-if-vlan][]: Linux VLAN interfaces, e.g. `eth0.10` (New model!)
 - **Configurable services:**
   - [ieee802-dot1ab-lldp][]: stripped down to an `enabled` setting
   - [infix-services][]: support for enabling mDNS service/device discovery

[tzdata]:          https://www.iana.org/time-zones
[ieee802-dot1ab-lldp]: https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/ieee802-dot1ab-lldp%402022-03-15.yang
[ietf-system]:     https://www.rfc-editor.org/rfc/rfc7317.html
[ietf-interfaces]: https://www.rfc-editor.org/rfc/rfc7223.html
[ietf-ip]:         https://www.rfc-editor.org/rfc/rfc8344.html
[ietf-if-vlan-encapsulation]: https://datatracker.ietf.org/doc/draft-ietf-netmod-sub-intf-vlan-model/08/
[infix-if-bridge]: https://github.com/kernelkit/infix/blob/fc5310b/src/confd/yang/infix-if-bridge%402023-08-21.yang
[infix-if-type]:   https://github.com/kernelkit/infix/tree/fc5310b/src/confd/yang/infix-if-type%402023-08-21.yang
[infix-if-veth]:   https://github.com/kernelkit/infix/tree/fc5310b/src/confd/yang/infix-if-veth%402023-06-05.yang
[infix-if-vlan]:   https://github.com/kernelkit/infix/blob/fc5310b/src/confd/yang/infix-if-vlan%402023-10-25.yang

[infix-ip]:        https://github.com/kernelkit/infix/tree/fc5310b/src/confd/yang/infix-ip%402023-09-14.yang
[infix-services]:  https://github.com/kernelkit/infix/blob/fc5310b/src/confd/yang/infix-services%402023-10-16.yang
[infix-system-software]: https://github.com/kernelkit/infix/tree/fc5310b/src/confd/yang/infix-system-software%402023-06-27.yang

### Changes

- Add support for setting/querying IPv4/IPv6 MTU, see #152 for details.
- Add support for *Fail Secure Mode*: if loading `startup-config` fails,
  e.g. YANG model validation failure after upgrade, the system now falls back
  to load `failure-config` instead of just crashing.  This config, along with
  `factory-config`, is generated on every boot to match the active image's
  YANG models.  In case neither config can be loaded, or even bootstrapping
  YANG models fail, the system will go into an RMA state -- Return to
  Manufacturer, clearly signaled on the console and, on devices that support
  it, angry LED signaling.  See #154 for more.
- Add support for generating GNS3 appliance file for NETCONF Aarch64.
- Add support for UTC offset (+/- HH:00) in `ietf-system`, PR #174
- Add support for `ietf-factory-default` RPC, PR #175
- Add support for performing factory reset (using #175 RPC) from CLI
- Replace `ietf-if-vlan-encapsulation` YANG model with the native
  `infix-if-vlan` model.  This fits better with Linux VLAN interfaces and
  simplifies the syntax greatly.  For details, see PR #179

        admin@example:/config/interfaces/interface/eth0.10/> set vlan id 10 lower-layer-if eth0

- The following new NETCONF interface operational counters have been added:

| **YANG**                    | **Linux / Ethtool**               |
|-----------------------------|-----------------------------------|
| `out-frames`                | `FramesTransmittedOK`             |
| `out-multicast-frames`      | `MulticastFramesXmittedOK`        |
| `out-broadcast-frames`      | `BroadcastFramesXmittedOK`        |
| `in-total-frames`           | `FramesReceivedOK`                |
|                             | + `FrameCheckSequenceErrors`      |
|                             | + `FramesLostDueToIntMACRcvError` |
|                             | + `AlignmentErrors`               |
|                             | + `etherStatsOversizePkts`        |
|                             | + `etherStatsJabbers`             |
| `in-frames`                 | `FramesReceivedOK`                |
| `in-multicast-frames`       | `MulticastFramesReceivedOK`       |
| `in-broadcast-frames`       | `BroadcastFramesReceivedOK`       |
| `in-error-undersize-frames` | `undersize_pkts`                  |
| `in-error-fcs-frames`       | `FrameCheckSequenceErrors`        |

- Greatly improved branding support using `make menuconfig`.  All the
  identifying strings, including firmware image, is in `/etc/os-release`, will
  be used in CLI `show system-information`, the WebUI About dialog, and any
  prominent areas when booting up (on console), logging in to CLI and WebUI.
- IGMP/MLD snooping is now disabled by default on new bridges.  Support
  for multicast filtering bridges expected no later than v24.01.
- The SSDP responder, device discovery in Windows, has been removed in favor
  of Windows 10 (build 1709) native support for mDNS-SD.  Details in #166
- A GreenPAK programmer has been added, not enabled by default.  This is a
  popular programmable little chip from Renesas.  Worth a look!
- The `confd` script `gen-interfaces` can now generate bridges and stand-alone
  interfaces with IPv6 (SLAAC) for `factory-config` et al.
- Drop `x86_64_minimal_defconfig`, previously used for regression tests only
- Documentation updates of how IPv4/IPv6 addresses are shown in NETCONF
  operational data, as well as the built-in CLI, see #163 for details.

### Fixes

- Fix #106: confd: drop deviation `ietf-system:timezone-utc-offset`
- Fix #151: Operational status broken in v23.09
- Fix #159: Hacky generation of `/etc/resolv.conf` at boot
- Fix #162: VLAN interface without encapsulation is accepted by YANG model


[v23.09.0][] - 2023-10-02
-------------------------

> **Note:** upcoming releases will lock the `root` user for system-only
> services.  Instead an `admin` user will be the only default user with
> the CLI as its login shell.  This user is already available, so please
> consider updating any guidelines or documentation you may have.

### YANG Status

 - [ietf-system][]:
   - [infix-system][]: MotD (Message of the Day) augment
   - [infix-system][]: user login shell augment, default: `/bin/false`
   - [infix-system-software][]: system-state/software augment for
     remotely querying firmware version information
   - [infix-system-software][]: firmware upgrade with `install-bundle` RPC
   - [infix-system][]: timezone-name deviation, replaced with IANA timezones
   - [infix-system][]: username deviation, clarifying Linux restrictions
   - [infix-system][]: deviations for unsupported features, e.g. RADIUS
 - [ietf-interfaces][]:
   - [infix-interfaces][]: deviation for `if:phys-address` to allow read-write
   - [ietf-ip][]: augmented with IPv4LL similar to standardized IPv6LL
   - [infix-ip][]: deviations (`not-supported`) added for IPv4 and IPv6:
     - `/if:interfaces/if:interface/ip:ipv4/ip:address/ip:subnet/ip:netmask`
	 - `/if:interfaces/if:interface/ip:ipv6/ip:address/ip:status`
	 - `/if:interfaces/if:interface/ip:ipv4/ip:mtu`
	 - `/if:interfaces/if:interface/ip:ipv6/ip:mtu`
	 - `/if:interfaces/if:interface/ip:ipv4/ip:neighbor`
     - `/if:interfaces/if:interface/ip:ipv6/ip:neighbor`
   - [ietf-if-vlan-encapsulation][]: Linux VLAN interfaces, e.g. `eth0.10`
   - [infix-if-bridge][]: Linux bridge interfaces with native VLAN support
   - [infix-if-veth][]: Linux VETH pairs
   - [infix-if-type][]: deviation for interface types, limiting number
     to supported types only.  New identities are derived from default
     IANA interface types, ensuring compatibility with other standard
     models, e.g., `ieee802-ethernet-interface.yang`
 - Configurable services:
   - [ieee802-dot1ab-lldp][]: stripped down to an `enabled` setting
   - [infix-services][]: support for enabling mDNS and SSDP discovery

[br2023.02.2]:     https://gitlab.com/buildroot.org/buildroot/-/tags/2023.02.2
[ieee802-dot1ab-lldp]: https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/ieee802-dot1ab-lldp%402022-03-15.yang
[ietf-system]:     https://www.rfc-editor.org/rfc/rfc7317.html
[ietf-interfaces]: https://www.rfc-editor.org/rfc/rfc7223.html
[ietf-ip]:         https://www.rfc-editor.org/rfc/rfc8344.html
[ietf-if-vlan-encapsulation]: https://datatracker.ietf.org/doc/draft-ietf-netmod-sub-intf-vlan-model/08/
[infix-if-bridge]: https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-if-bridge%402023-08-21.yang
[infix-if-type]:   https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-if-type%402023-08-21.yang
[infix-if-veth]:   https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-if-veth%402023-06-05.yang
[infix-interfaces]: https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-interfaces%402023-09-19.yang
[infix-ip]:        https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-ip%402023-09-14.yang
[infix-services]:  https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-services%402023-08-22.yang
[infix-system]:    https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-system%402023-08-15.yang
[infix-system-software]: https://github.com/kernelkit/infix/tree/784c175/src/confd/yang/infix-system-software%402023-06-27.yang

### Changes

- The following new NETCONF interface operational status have been added:
  - admin-status
  - IP address origin (dhcp, static, link-layer, random, other)
  - bridge
  - parent-interface
  - basic statistics (`in_octets`, `out_octets`)
- Support for custom interface `phys-address` (MAC address)
- The CLI admin-exec command `show interfaces` now fully uses NETCONF
  operational data to display both available interfaces and all of their
  IP addresses.  Displaying an individual interface will show more info.
- The CLI admin-exec command `password encrypt` now default to SHA512

### Fixes

- Fix #136: IPv6 autoconf `create-global-addresses true` does not bite
- Fix #138: Not possible to have static IP and DHCP at the same time
- Minor fixes and updates to documentation (faulty links, references)
- The `sync-fork.yml` workflow has finally been fixed.


[v23.08.0][] - 2023-08-31
-------------------------

> **Note:** upcoming releases will lock the `root` user for system-only
> services.  Instead an `admin` user will be the only default user with
> the CLI as its login shell.  This user is already available, so please
> consider updating any guidelines or documentation you may have.

### YANG Status

 - [ietf-system][]:
   - [infix-system][]: MotD (Message of the Day) augment
   - [infix-system][]: user login shell augment, default: `/bin/false`
   - [infix-system-software][]: system-state/software augment for
     remotely querying firmware version information
   - [infix-system-software][]: firmware upgrade with `install-bundle` RPC
   - [infix-system][]: timezone-name deviation, replaced with IANA timezones
   - [infix-system][]: username deviation, clarifying Linux restrictions
   - [infix-system][]: deviations for unsupported features, e.g. RADIUS
 - [ietf-interfaces][]:
   - [ietf-ip][]: augmented with IPv4LL similar to standardized IPv6LL
   - [ietf-if-vlan-encapsulation][]: Linux VLAN interfaces, e.g. `eth0.10`
   - [infix-if-bridge][]: Linux bridge interfaces with native VLAN support
   - [infix-if-veth][]: Linux VETH pairs
   - [infix-if-type][]: deviation for interface types, limiting number
     to supported types only.  New identities are derived from default
     IANA interface types, ensuring compatibility with other standard
     models, e.g., `ieee802-ethernet-interface.yang`
 - Configurable services:
   - [ieee802-dot1ab-lldp][]: stripped down to an `enabled` setting
   - [infix-services][]: support for enabling mDNS and SSDP discovery

[br2023.02.2]:     https://gitlab.com/buildroot.org/buildroot/-/tags/2023.02.2
[ieee802-dot1ab-lldp]: https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/ieee802-dot1ab-lldp%402022-03-15.yang
[ietf-system]:     https://www.rfc-editor.org/rfc/rfc7317.html
[ietf-interfaces]: https://www.rfc-editor.org/rfc/rfc7223.html
[ietf-ip]:         https://www.rfc-editor.org/rfc/rfc8344.html
[ietf-if-vlan-encapsulation]: https://datatracker.ietf.org/doc/draft-ietf-netmod-sub-intf-vlan-model/08/
[infix-if-bridge]: https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/infix-if-bridge%402023-08-21.yang
[infix-if-veth]:   https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/infix-if-veth%402023-06-05.yang
[infix-if-type]:   https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/infix-if-type%402023-08-21.yang
[infix-services]:  https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/infix-services%402023-08-22.yang
[infix-system]:    https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/infix-system%402023-08-15.yang
[infix-system-software]: https://github.com/kernelkit/infix/tree/50a550b/src/confd/yang/infix-system-software%402023-06-27.yang

### Changes

 - Bump Linux kernel: v5.19 to v6.1
 - Updated board support for Microchip SparX-5i and Marvell CN9130 CRB
 - New logo and significant updates to the documentation
 - New NETCONF RPC `factory-default` to reset `running-config`
 - Replaced limited BusyBox ping with iputils-ping
 - Most system services are now disabled by default, support for enabling
   LLDP, mDNS-SD, and SSDP using NETCONF, enabled in `factory-config`
 - Firmware upgrade framework, based on [RAUC](https://rauc.io/), added
   - Matching YANG model (see above) and an `install-bundle` RPC
   - Currently supported upgrade protocols: HTTP/HTTPS, FTP, SCP
 - Initial support for interface operational status, in ietf-interfaces
 - Add support for setting user login shell: `bash`, `clish`, `false`
 - Default login shell for new users: `false`
 - Massive updates and fixes to the CLI (klish):
   - Line editing now works as similar CLI:s from major vendors
   - Hotkey fixes: Ctrl-D and Ctrl-Z now work as expected
   - Prompt changed from JunOS style to be more similar to Bash
   - Online help commands, both in admin-exec and configure context,
     type `help` after entering the CLI to get started
   - Improved help for configure context using YANG descriptions
   - Support for reading and setting system "datetime" (RPC), an
     optional `iso` keyword can be used when reading time to see the
     format required when setting the time
   - Support for showing interfaces status, using above operational data
   - Support for showing bridge status: links, fdb, mdb, vlans
   - Support for showing log files, including tailing with `follow`
   - Support for `password generate` and `password encrypt`, highly
     useful from configure context when creating new users: use the
	 `do password encrypt type sha256` to generate the hash
   - Support show uptime, version, calling `netcalc`, ping, and tcpdump

### Fixes

 - Fix #57: unneccesary lldpd restarts on configuration change
 - Ensure mDNS advertises the correct hostname after hostname change
 - Fix regression in enabling IPv4 ZeroConf address
 - Loopback interface now shows `UP` operstate instead of `UNKNOWN`
 - Fix adding user without password, i.e., login using SSH keys only


[v23.06.0][] - 2023-06-23
-------------------------

Midsummer release.  The first official Infix release, based on [Buildroot
2023.02.2][br2023.02.2], with NETCONF support using the [sysrepo][] and
[netopeer2][].

Supported YANG models in addition to those used by sysrepo and netopeer:

 - [ietf-system][]
   - Everything except radius authentication and timezone-utc-offset
   - Augmented with MotD (Message of the Day), Infix YANG model
 - [ietf-interfaces][]
   - [ietf-ip][] augmented with IPv4LL similar to standardized IPv6LL
   - [ietf-if-vlan-encapsulation][], Linux VLAN interfaces, e.g. `eth0.10`
   - Linux bridge interfaces with native VLAN support, Infix YANG model
   - Linux VETH pairs, Infix YANG model

> **DISCLAIMER:** the [Infix YANG models for Linux][yang23.06], are
> still under heavy development.  New revisions are expected which may
> not be backwards compatible.  When upgrading to a new release, test on
> a GNS3 staging environment first, or start over from a factory reset.

[br2023.02.2]:     https://gitlab.com/buildroot.org/buildroot/-/tags/2023.02.2
[ietf-system]:     https://www.rfc-editor.org/rfc/rfc7317.html
[ietf-interfaces]: https://www.rfc-editor.org/rfc/rfc7223.html
[ietf-ip]:         https://www.rfc-editor.org/rfc/rfc8344.html
[ietf-if-vlan-encapsulation]: https://datatracker.ietf.org/doc/draft-ietf-netmod-sub-intf-vlan-model/08/
[yang23.06]:       https://github.com/kernelkit/infix/blob/aea74842e0475441d8df834f2dcd8cbc21fa253d/src/confd/yang/infix-interfaces%402023-06-05.yang

### Changes

 - Bump sysrepo to v2.2.73
   - Backport support for initializing factory-default data store with
     default config data also for sysrepo internal modules.
   - Add support for `sysrepocfg -Cfactory -d running`, for testing
 - Bump netopeer2 to v2.1.62
 - Bump libyang to v2.1.80
 - Add klish, a CLI for sysrepo
 - Add podman for container support, backported from upstream Buildroot
 - Add conmon for container support, backported from upstream Buildroot
 - Backport cni-plugins support for host-local and static plugins

### Fixes

 - N/A

[buildroot]:  https://buildroot.org/
[UNRELEASED]: https://github.com/kernelkit/infix/compare/v26.11.0...HEAD
[v26.11.0]:   https://github.com/kernelkit/infix/compare/v26.10.0...v26.11.0
[v26.10.0]:   https://github.com/kernelkit/infix/compare/v26.09.0...v26.10.0
[v26.09.0]:   https://github.com/kernelkit/infix/compare/v26.08.0...v26.09.0
[v26.08.0]:   https://github.com/kernelkit/infix/compare/v26.06.0...v26.08.0
[v26.06.0]:   https://github.com/kernelkit/infix/compare/v26.05.0...v26.06.0
[v26.05.0]:   https://github.com/kernelkit/infix/compare/v26.04.0...v26.05.0
[v26.04.0]:   https://github.com/kernelkit/infix/compare/v26.03.0...v26.04.0
[v26.03.0]:   https://github.com/kernelkit/infix/compare/v26.02.0...v26.03.0
[v26.02.0]:   https://github.com/kernelkit/infix/compare/v26.01.0...v26.02.0
[v26.01.0]:   https://github.com/kernelkit/infix/compare/v25.11.0...v26.01.0
[v25.11.0]:   https://github.com/kernelkit/infix/compare/v25.10.0...v25.11.0
[v25.10.0]:   https://github.com/kernelkit/infix/compare/v25.09.0...v25.10.0
[v25.09.0]:   https://github.com/kernelkit/infix/compare/v25.08.0...v25.09.0
[v25.08.0]:   https://github.com/kernelkit/infix/compare/v25.06.0...v25.08.0
[v25.06.0]:   https://github.com/kernelkit/infix/compare/v25.05.1...v25.06.0
[v25.05.1]:   https://github.com/kernelkit/infix/compare/v25.05.0...v25.05.1
[v25.05.0]:   https://github.com/kernelkit/infix/compare/v25.04.0...v25.05.0
[v25.04.0]:   https://github.com/kernelkit/infix/compare/v25.03.0...v25.04.0
[v25.03.0]:   https://github.com/kernelkit/infix/compare/v25.02.0...v25.03.0
[v25.02.0]:   https://github.com/kernelkit/infix/compare/v25.01.0...v25.02.0
[v25.01.0]:   https://github.com/kernelkit/infix/compare/v24.11.0...v25.01.0
[v24.11.1]:   https://github.com/kernelkit/infix/compare/v24.11.0...v24.11.1
[v24.11.0]:   https://github.com/kernelkit/infix/compare/v24.10.0...v24.11.0
[v24.10.2]:   https://github.com/kernelkit/infix/compare/v24.10.1...v24.10.2
[v24.10.1]:   https://github.com/kernelkit/infix/compare/v24.10.0...v24.10.1
[v24.10.0]:   https://github.com/kernelkit/infix/compare/v24.09.0...v24.10.0
[v24.09.0]:   https://github.com/kernelkit/infix/compare/v24.08.0...v24.09.0
[v24.08.0]:   https://github.com/kernelkit/infix/compare/v24.06.0...v24.08.0
[v24.06.0]:   https://github.com/kernelkit/infix/compare/v24.04.0...v24.06.0
[v24.04.2]:   https://github.com/kernelkit/infix/compare/v24.04.1...v24.04.2
[v24.04.1]:   https://github.com/kernelkit/infix/compare/v24.04.0...v24.04.1
[v24.04.0]:   https://github.com/kernelkit/infix/compare/v24.02.0...v24.04.0
[v24.02.0]:   https://github.com/kernelkit/infix/compare/v23.11.0...v24.02.0
[v23.11.0]:   https://github.com/kernelkit/infix/compare/v23.10.0...v23.11.0
[v23.10.0]:   https://github.com/kernelkit/infix/compare/v23.09.0...v23.10.0
[v23.09.0]:   https://github.com/kernelkit/infix/compare/v23.08.0...v23.09.0
[v23.08.0]:   https://github.com/kernelkit/infix/compare/v23.06.0...v23.08.0
[v23.06.0]:   https://github.com/kernelkit/infix/compare/BASE...v23.06.0
[sysrepo]:    https://www.sysrepo.org/
[netopeer2]:  https://github.com/CESNET/netopeer2
