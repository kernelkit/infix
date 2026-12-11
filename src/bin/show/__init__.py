#!/usr/bin/env python3

import re
import subprocess
import sys
import json
from typing import List
import os
import shlex
import argparse

RAW_OUTPUT = False


def get_json(xpath: str, datastore: str = "operational", quiet: bool = False) -> dict:
    if not isinstance(xpath, str) or not xpath.startswith("/"):
        if not quiet:
            print("Invalid XPATH. It must be a valid string starting with '/'.")
        return {}

    result = subprocess.run(["copy", datastore, "-x", xpath],
                            capture_output=True, text=True)
    if result.returncode != 0:
        # copy already wrote a 'failed retrieving …' message (and a
        # sysrepo error line) to stderr; relay it verbatim.
        if not quiet and result.stderr:
            print(result.stderr.rstrip())
        return {}
    if not result.stdout.strip():
        return {}
    try:
        return json.loads(result.stdout)
    except json.JSONDecodeError as e:
        if not quiet:
            print(f"Error parsing JSON output: {e}")
        return {}


def cli_pretty(json_data: dict, command: str, *args: str):
    if not command or not all(isinstance(arg, str) for arg in args):
        print("Invalid command or arguments. All arguments must be strings.")
        return

    safe_args = [shlex.quote(arg) for arg in args]
    json_input = json.dumps(json_data)
    result = subprocess.run([
        "/usr/libexec/statd/cli-pretty", command, *safe_args
    ], input=json_input, capture_output=True, text=True)

    # cli-pretty prints a user-facing message on stdout before any
    # sys.exit(1) (e.g. 'Interface "w" not found').  Relay it regardless
    # of the exit status, and only surface the generic exec error when
    # nothing useful was produced.
    if result.stdout:
        print(result.stdout, end="")
    elif result.returncode != 0:
        msg = result.stderr.strip() or f"exit status {result.returncode}"
        print(f"Error running cli-pretty: {msg}")


def dhcp(args: List[str]) -> None:
    data = get_json("/infix-dhcp-server:dhcp-server")
    if not data:
        print("DHCP server not enabled.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    if args and args[0] == "brief":
        cli_pretty(data, "show-dhcp-server", "-b")
    else:
        cli_pretty(data, "show-dhcp-server")


def dhcp_relay(args: List[str]) -> None:
    data = get_json("/infix-dhcp-relay:dhcp-relay")
    if not data:
        print("DHCP relay not enabled.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-dhcp-relay")


def tftp(args: List[str]) -> None:
    data = get_json("/infix-services:tftp")
    if not data:
        print("TFTP server not enabled.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-tftp")


def hardware(args: List[str]) -> None:
    """show hardware [<component> [survey [passive] | scan]]"""
    if len(args) >= 2 and args[1] == "survey":
        channel_survey(args[0], "passive" in args[2:])
        return
    if len(args) >= 2 and args[1] == "scan":
        wifi_scan(args[0])
        return

    data = get_json("/ietf-hardware:hardware")
    if not data:
        print("No hardware data retrieved.")
        return

    if args:
        hw = data.get("ietf-hardware:hardware", {})
        comps = [c for c in hw.get("component", []) if c.get("name") == args[0]]
        if not comps:
            print(f"No hardware component named {args[0]}.")
            return
        # Modems and USB get the detail view, with the URI to anchor by
        if not RAW_OUTPUT and comps[0].get("class") in ("infix-hardware:modem",
                                                         "infix-hardware:usb",
                                                         "infix-hardware:usb-device"):
            cli_pretty(data, "show-hardware-detail", args[0])
            return
        # A radio gets the detail view above its capabilities, channel and sensors
        if not RAW_OUTPUT and comps[0].get("class") == "infix-hardware:wifi":
            cli_pretty(data, "show-hardware-detail", args[0])
        # The component and what sits on it: devices on a USB port, sensors on a radio
        hw["component"] = comps + [c for c in hw.get("component", [])
                                   if c.get("parent") == args[0]]

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-hardware")


def radio_action(radio: str, action: str, what: str, *args: str):
    """Run an action on a WiFi radio, return its stdout or None after printing why"""
    # Same character set as the hardware component name in the model
    if not re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.:+@-]*", radio):
        print(f"No WiFi radio named {radio}.")
        return None

    xpath = f"/ietf-hardware:hardware/component[name='{radio}']/infix-hardware:wifi-radio/{action}"
    cmd = ["rpc", "-j", xpath, *args]

    # Progress goes to stderr, past the pager, which would otherwise
    # print the result twice when it arrives piecemeal after the scan
    print(f"Scanning channels on {radio}, this takes a few seconds ...",
          file=sys.stderr, flush=True)
    result = subprocess.run(cmd, capture_output=True, text=True)
    if result.returncode != 0:
        if "does not exist" in result.stderr:
            print(f"No WiFi radio named {radio}.")
            return None
        # The rpc tool prints the device's reason, then its own verdict
        for line in result.stderr.splitlines():
            if line.startswith("rpc: ") and "RPC execution failed" not in line:
                print(re.sub(r" \(\d+\)$", "", line[len("rpc: "):]))
                return None
        print(result.stderr.strip() or f"{what} failed")
        return None

    return result.stdout


def find_container(data, name: str):
    """The first container called name, however the output is wrapped, None when absent"""
    if isinstance(data, dict):
        for k, v in data.items():
            if k == name and isinstance(v, dict):
                return v
            if found := find_container(v, name):
                return found
    elif isinstance(data, list):
        for item in data:
            if found := find_container(item, name):
                return found
    return None


def run_action(ifname: str, path: str, what: str, quiet: bool = False):
    """Run an action below an interface, its output as JSON, None when it fails"""
    xpath = f"/ietf-interfaces:interfaces/interface[name='{ifname}']{path}"
    result = subprocess.run(["rpc", "-j", xpath], capture_output=True, text=True)
    if result.returncode != 0:
        if not quiet:
            print(result.stderr.strip() or f"reading the {what} failed")
        return None
    try:
        return json.loads(result.stdout)
    except json.JSONDecodeError:
        return None


def ethernet_get_statistics(ifname: str, quiet: bool = False):
    """Run the get-statistics action on an Ethernet port, None when it fails"""
    return run_action(ifname, "/ieee802-ethernet-interface:ethernet"
                      "/infix-ethernet-interface:get-statistics", "Ethernet statistics",
                      quiet)


def ethernet_statistics(ifname: str):
    """The frame counters of an Ethernet port, None when it has none"""
    out = ethernet_get_statistics(ifname)
    return find_container(out, "frame") if out is not None else None


def ethernet_counters(ifname: str) -> None:
    """Print every counter an Ethernet port keeps, under the port's names"""
    out = ethernet_get_statistics(ifname, quiet=True)
    if out is None:
        print(f"{ifname} is not an Ethernet port")
        return
    counters = find_lists(out, "counter", "name")
    if not counters:
        print(f"{ifname} keeps no counters of its own")
        return
    name = max(len(c["name"]) for c in counters)
    value = max(len(str(c["value"])) for c in counters)
    for c in counters:
        print(f"{c['name']:<{name}}  {c['value']:>{value}}")


def qos_statistics(ifname: str) -> list:
    """Run the get-statistics action on a port's qos, [] when it keeps no counters"""
    out = run_action(ifname, "/infix-interfaces:qos/get-statistics", "QoS statistics")
    return find_lists(out, "traffic-class", "id") if out is not None else []


def mesh_paths(ifname: str) -> list:
    """Run the get-mesh-paths action on a mesh point, [] when it has no paths or is down"""
    out = run_action(ifname, "/infix-interfaces:wifi/mesh-point/get-mesh-paths", "mesh paths",
                     quiet=True)
    return find_lists(out, "path", "destination") if out is not None else []


def find_lists(data, name: str, key: str) -> list:
    """Collect every list called name whose entries carry key, however the output is wrapped"""
    found = []
    if isinstance(data, dict):
        for k, v in data.items():
            if k == name and isinstance(v, list) and \
               all(isinstance(e, dict) and key in e for e in v):
                found.extend(v)
            else:
                found.extend(find_lists(v, name, key))
    elif isinstance(data, list):
        for item in data:
            found.extend(find_lists(item, name, key))
    return found


def wifi_scan(radio: str) -> None:
    """Run the scan action on a WiFi radio and list the networks heard"""
    out = radio_action(radio, "scan", "Scan")
    if out is None:
        return

    if RAW_OUTPUT:
        print(out)
        return

    try:
        networks = find_lists(json.loads(out), "network", "bssid")
    except json.JSONDecodeError:
        print("Scan returned no data")
        return

    if not networks:
        print(f"No networks heard on {radio}.")
        return

    rows = []
    for net in networks:
        signal = net.get("signal-strength")
        rows.append((net.get("ssid", ""),
                     net.get("bssid", ""),
                     ", ".join(net.get("encryption", [])) or "Open",
                     f"{signal} dBm" if signal is not None else "",
                     str(net.get("channel", ""))))

    width = max(20, min(32, max(len(r[0]) for r in rows)))
    sec = max(8, max(len(r[2]) for r in rows))
    print(f"{'SSID':<{width}}  {'BSSID':<17}  {'SECURITY':<{sec}}  {'SIGNAL':>8}  CHANNEL")
    for ssid, bssid, security, signal, channel in rows:
        print(f"{ssid:<{width}.{width}}  {bssid:<17}  {security:<{sec}}  {signal:>8}  {channel:>7}")


def fdb(args: List[str]) -> None:
    """Run the get-forwarding-database action on every bridge and list the entries"""
    data = get_json("/ietf-interfaces:interfaces", "running")
    bridges = [iface["name"] for iface in
               data.get("ietf-interfaces:interfaces", {}).get("interface", [])
               if iface.get("type") == "infix-if-type:bridge"]

    entries = {}
    for br in bridges:
        xpath = (f"/ietf-interfaces:interfaces/interface[name='{br}']"
                 "/infix-interfaces:bridge/get-forwarding-database")
        result = subprocess.run(["rpc", "-j", xpath], capture_output=True, text=True)
        if result.returncode != 0:
            print(f"{br}: {result.stderr.strip() or 'reading the forwarding database failed'}")
            continue
        try:
            entries[br] = find_lists(json.loads(result.stdout), "entry", "address")
        except json.JSONDecodeError:
            entries[br] = []

    if RAW_OUTPUT:
        print(json.dumps(entries, indent=2))
        return

    cli_pretty({"bridges": entries}, "show-bridge-fdb", *args)


def channel_survey(radio: str, passive: bool) -> None:
    """Run the channel-survey action on a WiFi radio and render the channel map"""
    out = radio_action(radio, "channel-survey", "Channel survey",
                       *(["passive", "true"] if passive else []))
    if out is None:
        return

    if RAW_OUTPUT:
        print(out)
        return

    if not out.strip():
        print(f"No channel survey data from {radio}.")
        return

    chart = subprocess.run(["/usr/libexec/infix/wifi-channel-map.py"],
                           input=out, capture_output=True, text=True)
    sys.stdout.write(chart.stdout or chart.stderr)
    sys.stdout.flush()


def modem(args: List[str]) -> None:
    ref = args[0] if args else None

    data = get_json("/ietf-hardware:hardware")
    if not data:
        print("No modem data available.")
        return

    # Merge bearer-state from wwan interfaces (lives under ietf-interfaces).
    # Quiet on miss — a system without wwan interfaces still shows modems.
    iface_data = get_json("/ietf-interfaces:interfaces", quiet=True)
    if iface_data:
        data.update(iface_data)

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    if ref:
        cli_pretty(data, "show-modem-detail", ref)
    else:
        cli_pretty(data, "show-modem")


def ntp(args: List[str]) -> None:
    # Create argument parser for ntp subcommands
    parser = argparse.ArgumentParser(prog='show ntp', add_help=False)

    # Add subparsers for source and tracking
    subparsers = parser.add_subparsers(dest='subcommand', help='NTP subcommands')

    # source subcommand
    source_parser = subparsers.add_parser('source', help='Show NTP source(s)')
    source_parser.add_argument('address', nargs='?', help='Show details for specific source address')

    # tracking subcommand
    tracking_parser = subparsers.add_parser('tracking', help='Show NTP tracking status')

    # Parse the arguments
    try:
        parsed_args = parser.parse_args(args)
    except SystemExit:
        # argparse calls sys.exit on error, catch it
        return

    # Dispatch to appropriate handler
    if parsed_args.subcommand == 'source':
        return ntp_source([parsed_args.address] if parsed_args.address else [])
    elif parsed_args.subcommand == 'tracking':
        return ntp_tracking([])

    # Default: show ntp (no subcommand or address)
    # Fetch both client and server operational data
    client_data = get_json("/system-state/ntp")
    server_data = get_json("/ietf-ntp:ntp")
    hw_data = get_json("/ietf-hardware:hardware")

    # Merge into single data structure
    data = {}
    if client_data:
        data.update(client_data)
    if server_data:
        data.update(server_data)
    if hw_data:
        data.update(hw_data)

    if RAW_OUTPUT:
        if not data:
            print("No ntp data retrieved.")
            return
        print(json.dumps(data, indent=2))
        return

    # Always call cli_pretty, even with empty data, to show proper message
    if not data:
        data = {}

    # Default show ntp - summary view (no address support at top level)
    cli_pretty(data, "show-ntp")


def ntp_tracking(args: List[str]) -> None:
    data = get_json("/ietf-ntp:ntp")
    if not data:
        print("No ntp server data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-ntp-tracking")


def ntp_source(args: List[str]) -> None:
    data = get_json("/ietf-ntp:ntp")
    if not data:
        print("No ntp server data retrieved.")
        return

    # Also fetch hardware data for GPS receiver info
    hw_data = get_json("/ietf-hardware:hardware")
    if hw_data:
        data.update(hw_data)

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    # Pass address argument if provided
    if len(args) > 0 and args[0]:
        cli_pretty(data, "show-ntp-source", "-a", args[0])
    else:
        cli_pretty(data, "show-ntp-source")


def is_valid_interface_name(interface_name: str) -> bool:
    """
    Validates a Linux network interface name.
    """
    if len(interface_name) > 15:
        return False

    pattern = r'^[a-zA-Z0-9._-]+$'
    return bool(re.match(pattern, interface_name))


def interface(args: List[str]) -> None:
    # Forwarding interfaces, and modems for a modem interface's network and signal
    data = get_json("/ietf-interfaces:interfaces"
                    " | /ietf-routing:routing/interfaces"
                    " | /ietf-hardware:hardware/component[class='infix-hardware:modem']")
    if not data.get("ietf-interfaces:interfaces"):
        print("No interface data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    ifaces = data["ietf-interfaces:interfaces"].get("interface", [])
    if len(args) == 0 or not args[0]:  # Treat "" as no arg.
        cli_pretty(data, "show-interfaces")
    elif len(args) == 1:
        iface = args[0]
        if is_valid_interface_name(iface):
            for entry in ifaces:
                if entry.get("name") != iface:
                    continue
                if "infix-interfaces:qos" in entry:
                    if classes := qos_statistics(iface):
                        entry["infix-interfaces:qos"]["statistics"] = {"traffic-class": classes}
                if mesh := entry.get("infix-interfaces:wifi", {}).get("mesh-point"):
                    if paths := mesh_paths(iface):
                        mesh["paths"] = {"path": paths}
                if entry.get("type") != "infix-if-type:ethernet":
                    continue
                if frame := ethernet_statistics(iface):
                    eth = entry.setdefault("ieee802-ethernet-interface:ethernet", {})
                    eth["statistics"] = {"frame": frame}
            cli_pretty(data, "show-interfaces", "-n", iface)
        else:
            print(f"Invalid interface name: {iface}")
    elif len(args) == 2 and args[1] == "counters":
        if is_valid_interface_name(args[0]):
            ethernet_counters(args[0])
        else:
            print(f"Invalid interface name: {args[0]}")
    else:
        print("Usage: show interface [NAME [counters]]")


def stp(args: List[str]) -> None:
    data = get_json("/ietf-interfaces:interfaces")
    if not data:
        print("No interface data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-bridge-stp")


def software(args: List[str]) -> None:
    data = get_json("/ietf-system:system-state/infix-system:software")
    if not data:
        print("No software data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    if len(args) == 0 or not args[0]:  # Treat "" as no arg.
        # Trigger settings for the software updates section.
        for xpath in ("/ietf-system:system/infix-system:software",
                      "/ietf-system:system/infix-schedule:schedules"):
            cfg = get_json(xpath, "running-config", quiet=True)
            data.setdefault("ietf-system:system", {}).update(cfg.get("ietf-system:system", {}))
        cli_pretty(data, "show-software")
    elif len(args) == 1:
        name = args[0]
        if name not in ("primary", "secondary"):
            print(f"Invalid software name: {name}")
            return

        cli_pretty(data, f"show-software", "-n", name)
    else:
        print("Too many arguments provided. Only one name is expected.")


def boot_order(args: List[str]) -> None:
    data = get_json("/ietf-system:system-state/infix-system:software")
    if not data:
        print("No software data retrieved.")
        return

    try:
        boot_order_list = data.get("ietf-system:system-state", {}).get("infix-system:software", {}).get("boot-order", [])
        if boot_order_list:
            print(" ".join(boot_order_list))
    except (KeyError, TypeError):
        print("No boot order data available.")


def services(args: List[str]) -> None:
    data = get_json("/ietf-system:system-state/infix-system:services")
    if not data:
        print("No service data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    cli_pretty(data, "show-services")


def container(args: List[str]) -> None:
    """Handle show container [name]

    Arguments:
        (none) - Show all containers in table format
        name   - Show detailed view of specific container
    """
    data = get_json("/infix-containers:containers")
    if not data:
        print("No container data retrieved.")
        return

    # Fetch interface data for bridge resolution (table and detailed views)
    # Fetch operational interface data
    iface_oper = get_json("/ietf-interfaces:interfaces")

    # Also fetch config data for veth peer information (not in operational)
    iface_config = get_json("/ietf-interfaces:interfaces", "running")

    # Merge config veth peer info into operational data
    if iface_oper and iface_config:
        oper_ifaces = iface_oper.get('ietf-interfaces:interfaces', {}).get('interface', [])
        config_ifaces = iface_config.get('ietf-interfaces:interfaces', {}).get('interface', [])

        # Create a map of config interfaces
        config_map = {iface['name']: iface for iface in config_ifaces}

        # Merge veth peer info from config into operational
        for oper_iface in oper_ifaces:
            name = oper_iface.get('name')
            if name in config_map:
                config_iface = config_map[name]
                # Add veth peer if it exists in config but not in operational
                if 'infix-interfaces:veth' in config_iface and 'infix-interfaces:veth' not in oper_iface:
                    oper_iface['infix-interfaces:veth'] = config_iface['infix-interfaces:veth']

        data.update(iface_oper)
    elif iface_oper:
        # If config fetch fails, just use operational data
        data.update(iface_oper)

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    if len(args) == 0 or not args[0]:
        cli_pretty(data, "show-container")
    elif len(args) == 1:
        name = args[0]
        cli_pretty(data, "show-container-detail", name)
    else:
        print("Too many arguments provided. Expected: show container [name]")


def bfd(args: List[str]) -> None:
    """Handle show bfd [subcommand] [peer] [brief]

    Subcommands:
        (none)      - Show BFD status summary (default)
        peers       - Show BFD peer sessions
        peers brief - Show BFD peers in brief format
        peer <addr> - Show specific BFD peer details
    """
    data = get_json("/ietf-routing:routing/control-plane-protocols/control-plane-protocol")
    if not data:
        print("No BFD data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    # Parse arguments: [subcommand] [peer_addr] [brief]
    subcommand = ""
    peer_addr = None
    brief_flag = False

    for arg in args:
        if arg == "brief":
            brief_flag = True
        elif arg in ["peers", "peer"]:
            subcommand = arg
        elif arg:  # Must be peer address
            peer_addr = arg

    # Default to empty string for general status
    if not subcommand and not peer_addr:
        subcommand = ""

    # Add metadata to data
    if peer_addr:
        data['_peer_addr'] = peer_addr
    if brief_flag:
        data['_brief'] = True

    # For brief view, fetch interface data to show interface:ip format
    if brief_flag:
        ifaces_data = get_json("/ietf-interfaces:interfaces")
        if ifaces_data:
            data['_interfaces'] = ifaces_data

    # Route to appropriate formatter
    if subcommand == "":
        cli_pretty(data, "show-bfd-status")
    elif subcommand == "peers":
        if brief_flag:
            cli_pretty(data, "show-bfd-peers-brief")
        else:
            cli_pretty(data, "show-bfd-peers")
    elif subcommand == "peer":
        cli_pretty(data, "show-bfd-peer")
    else:
        print(f"Unknown BFD subcommand: {subcommand}")


def protocol_routes(ptype: str, container: str, module: str):
    """Run the get-routes action on the control-plane protocol of ptype, None when there is none"""
    data = get_json("/ietf-routing:routing/control-plane-protocols", "running", quiet=True)
    name = None
    for proto in find_lists(data, "control-plane-protocol", "type"):
        if proto.get("type") == ptype:
            name = proto.get("name")
            break
    if name is None:
        return None

    xpath = (f"/ietf-routing:routing/control-plane-protocols"
             f"/control-plane-protocol[type='{ptype}'][name='{name}']/{container}/{module}:get-routes")
    result = subprocess.run(["rpc", "-j", xpath], capture_output=True, text=True)
    if result.returncode != 0:
        print(result.stderr.strip() or "reading the routes failed")
        return None
    try:
        return find_lists(json.loads(result.stdout), "route", "prefix")
    except json.JSONDecodeError:
        return []


def _ospf(args: List[str], afi: str) -> None:
    """Handle show [ip|ipv6] ospf [subcommand] [ifname] [detail]

    afi selects the address family: 'ipv4' (OSPFv2) or 'ipv6' (OSPFv3).

    Subcommands:
        (none)      - General OSPF instance information
        neighbor    - OSPF neighbor table
        interfaces  - OSPF interface details (optionally for specific interface)
        routes      - OSPF routing table (local-rib)

    Optional:
        ifname      - Interface name (for interfaces subcommand)
        detail      - Show detailed information (Cisco-style)
    """
    # Parse arguments: subcommand, optional interface name, optional detail flag
    subcommand = args[0] if len(args) > 0 and args[0] else ""

    if subcommand in ("route", "routes"):
        routes = protocol_routes("infix-routing:ospfv3" if afi == "ipv6" else "infix-routing:ospfv2",
                                 "ietf-ospf:ospf", "infix-ospf")
        if routes is None:
            print("OSPF is not configured or running")
            return
        if RAW_OUTPUT:
            print(json.dumps(routes, indent=2))
            return
        cli_pretty({"route": routes}, "show-ospf-routes")
        return

    data = get_json("/ietf-routing:routing/control-plane-protocols/control-plane-protocol")
    if not data:
        print("No OSPF data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    # Tell the formatters which address family (OSPFv2 vs OSPFv3) to select.
    data['_afi'] = afi

    # Determine if second arg is interface name or detail flag
    ifname = None
    detail_flag = False

    if len(args) > 1:
        if args[1] == "detail":
            detail_flag = True
        else:
            ifname = args[1]
            # Check if third arg is detail
            if len(args) > 2 and args[2] == "detail":
                detail_flag = True

    # Add metadata to data for formatters
    if detail_flag:
        data['_detail'] = True
    if ifname:
        data['_ifname'] = ifname
        # For detailed interface view, fetch additional data (interfaces and BFD)
        if subcommand == "interface" or subcommand == "interfaces":
            ifaces_data = get_json("/ietf-interfaces:interfaces")
            if ifaces_data:
                data['_interfaces'] = ifaces_data

            # Fetch BFD data for per-interface status
            routing_data = get_json("/ietf-routing:routing/control-plane-protocols/control-plane-protocol")
            if routing_data:
                data['_routing'] = routing_data

    # Route to appropriate formatter
    if subcommand == "":
        cli_pretty(data, "show-ospf")
    elif subcommand == "neighbor":
        cli_pretty(data, "show-ospf-neighbor")
    elif subcommand == "interface" or subcommand == "interfaces":
        cli_pretty(data, "show-ospf-interfaces")
    else:
        print(f"Unknown OSPF subcommand: {subcommand}")


def ospf(args: List[str]) -> None:
    """Show OSPFv2 (IPv4) operational status."""
    _ospf(args, "ipv4")


def ospf6(args: List[str]) -> None:
    """Show OSPFv3 (IPv6) operational status."""
    _ospf(args, "ipv6")


def ripng(args: List[str]) -> None:
    """Show the RIPng routing table, the get-routes action on the RIPng instance"""
    routes = protocol_routes("infix-routing:ripng", "ietf-rip:rip", "infix-rip")
    if routes is None:
        print("RIPng is not configured or running")
        return
    if RAW_OUTPUT:
        print(json.dumps(routes, indent=2))
        return
    cli_pretty({"route": routes}, "show-rip-routes")


def rip(args: List[str]) -> None:
    """Handle show rip [subcommand] [ifname]

    Subcommands:
        (none)      - General RIP instance information
        route       - RIP routing table
        interface   - RIP interface details (optionally for specific interface)
        neighbor    - RIP neighbor information

    Optional:
        ifname      - Interface name (for interface subcommand)
    """
    # Parse arguments: subcommand, optional interface name
    subcommand = args[0] if len(args) > 0 and args[0] else ""
    ifname = args[1] if len(args) > 1 else None

    if subcommand in ("route", "routes"):
        routes = protocol_routes("infix-routing:ripv2", "ietf-rip:rip", "infix-rip")
        if routes is None:
            print("RIP is not configured or running")
            return
        if RAW_OUTPUT:
            print(json.dumps(routes, indent=2))
            return
        cli_pretty({"route": routes}, "show-rip-routes")
        return

    data = get_json("/ietf-routing:routing/control-plane-protocols/control-plane-protocol")
    if not data:
        data = {}

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    # Add metadata to data for formatters
    if ifname:
        data['_ifname'] = ifname

    # Route to appropriate formatter
    if subcommand == "":
        cli_pretty(data, "show-rip")
    elif subcommand == "interface" or subcommand == "interfaces":
        cli_pretty(data, "show-rip-interfaces")
    elif subcommand == "neighbor" or subcommand == "neighbors":
        cli_pretty(data, "show-rip-neighbors")
    else:
        print(f"Unknown RIP subcommand: {subcommand}")


def routes(args: List[str]):
    ip_version = args[0] if args and args[0] in ["ipv4", "ipv6"] else "ipv4"

    data = get_json("/ietf-routing:routing/ribs")
    if not data:
        print("No route data retrieved.")
        return
    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-routing-table", "-i", ip_version)


def alarms(args: List[str]):
    data = get_json("/ietf-alarms:alarms")
    if not data:
        print("No alarm data retrieved.")
        return
    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    opts = ["-s"] if "shelved" in args else []
    opts += [a for a in args if a != "shelved"][:1]
    cli_pretty(data, "show-alarms", *opts)


def lldp(args: List[str]):
    data = get_json("/ieee802-dot1ab-lldp:lldp")
    if not data:
        print("No lldp data retrieved.")
        return
    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return
    cli_pretty(data, "show-lldp")


def mdns(args: List[str]) -> None:
    # Fetch config from running DS (enabled, domain, hostname, reflector)
    cfg = get_json("/infix-services:mdns", "running")
    # Fetch live state from operational DS (neighbors pushed by avahi)
    oper = get_json("/infix-services:mdns")

    data: dict = {}
    if cfg:
        data.update(cfg)
    if oper:
        oper_mdns = oper.get("infix-services:mdns", {})
        data_mdns = data.setdefault("infix-services:mdns", {})
        data_mdns.update(oper_mdns)

    if not data:
        print("No mDNS data available.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    cli_pretty(data, "show-mdns")


def snmp(args: List[str]) -> None:
    data = get_json("/ietf-snmp:snmp", "running")
    if not data:
        print("SNMP not configured.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    cli_pretty(data, "show-snmp")


def system(args: List[str]) -> None:
    """Get system state from sysrepo"""
    data = get_json("/ietf-system:system-state")
    if not data:
        print("No system data retrieved.")
        return

    # Get hardware data (including thermal sensors)
    hardware_data = get_json("/ietf-hardware:hardware")

    # Augment with runtime data
    runtime = {}

    # Extract CPU temperature and fan speed from hardware components
    cpu_temp = None
    fan_rpm = None
    if hardware_data and "ietf-hardware:hardware" in hardware_data:
        components = hardware_data.get("ietf-hardware:hardware", {}).get("component", [])
        # A sensor says nothing in its name, what it measures follows from
        # the component it belongs to, see doc/hardware.md
        classes = {c.get("name"): c.get("class") for c in components}
        soc_temps = []
        for component in components:
            if component.get("class") == "iana-hardware:cpu":
                runtime["cpu"] = component
            sensor_data = component.get("sensor-data", {})
            if not sensor_data:
                continue

            parent = classes.get(component.get("parent"))
            value_type = sensor_data.get("value-type")

            # An SoC may report several dies or clusters, take the hottest
            if value_type == "celsius" and parent == "iana-hardware:cpu":
                soc_temps.append(sensor_data.get("value", 0) / 1000.0)

            # Capture fan speed if available
            elif value_type == "rpm" and fan_rpm is None:
                fan_rpm = sensor_data.get("value", 0)

        if soc_temps:
            cpu_temp = max(soc_temps)

    if cpu_temp is not None:
        runtime["cpu_temp"] = cpu_temp
    if fan_rpm is not None:
        runtime["fan_rpm"] = fan_rpm

    # Extract resource usage from system-state
    system_state = data.get("ietf-system:system-state", {})
    resource_usage = system_state.get("infix-system:resource-usage", {})

    # Memory info - convert KiB to MiB for display
    memory_kib = resource_usage.get("memory", {})
    if memory_kib:
        memory = {}
        if "total" in memory_kib:
            memory["MemTotal"] = int(memory_kib["total"]) // 1024
        if "free" in memory_kib:
            memory["MemFree"] = int(memory_kib["free"]) // 1024
        if "available" in memory_kib:
            memory["MemAvailable"] = int(memory_kib["available"]) // 1024
        runtime["memory"] = memory

    # Load average
    load_avg = resource_usage.get("load-average", {})
    if load_avg:
        runtime["load"] = {
            "1min": str(load_avg.get("load-1min", "0.00")),
            "5min": str(load_avg.get("load-5min", "0.00")),
            "15min": str(load_avg.get("load-15min", "0.00"))
        }

    # Filesystem usage - convert KiB to human-readable format
    filesystems = resource_usage.get("filesystem", [])
    if filesystems:
        disk_usage = []
        for fs in filesystems:
            mount = fs.get("mount-point", "")
            size_kib = int(fs.get("size", 0))
            used_kib = int(fs.get("used", 0))
            avail_kib = int(fs.get("available", 0))

            # Convert KiB to human-readable format (similar to df -h)
            def human_readable(kib_val):
                for unit in ['K', 'M', 'G', 'T']:
                    if kib_val < 1024.0:
                        return f"{kib_val:.1f}{unit}"
                    kib_val /= 1024.0
                return f"{kib_val:.1f}P"

            # Calculate percentage
            percent = f"{int((used_kib / size_kib * 100) if size_kib > 0 else 0)}%"

            disk_usage.append({
                "mount": mount,
                "size": human_readable(size_kib),
                "used": human_readable(used_kib),
                "available": human_readable(avail_kib),
                "percent": percent
            })
        runtime["disk"] = disk_usage

    # Add runtime data to main data structure
    data["runtime"] = runtime

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    cli_pretty(data, "show-system")


def nacm(args: List[str]) -> None:
    """Handle show nacm [subcommand] [name]

    Subcommands:
        (none)      - Overview with users, groups, and permissions matrix
        group NAME  - Detailed view of a specific group's rules
        user NAME   - Detailed view of a specific user's permissions
    """
    data = get_json("/ietf-netconf-acm:nacm", "running", quiet=True)
    if not data:
        user = os.environ.get('USER', 'unknown')
        print(f'Error: Access denied because "{user}" NACM authorization failed.')
        return

    # Fetch user data from operational (includes shell and authorized-key from yangerd)
    user_oper = get_json("/ietf-system:system/authentication", quiet=True)

    if user_oper:
        oper_users = user_oper.get("ietf-system:system", {}).get("authentication", {}).get("user", [])
        data["ietf-system:system"] = {"authentication": {"user": oper_users}}

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    # Parse arguments: subcommand and optional name
    subcommand = args[0] if len(args) > 0 and args[0] else ""
    name = args[1] if len(args) > 1 else None

    # Route to appropriate formatter
    if subcommand == "":
        cli_pretty(data, "show-nacm")
    elif subcommand == "group":
        if not name:
            print("Usage: show nacm group <name>")
            return
        data['_group_name'] = name
        cli_pretty(data, "show-nacm-group")
    elif subcommand == "user":
        if not name:
            print("Usage: show nacm user <name>")
            return
        data['_user_name'] = name
        cli_pretty(data, "show-nacm-user")
    else:
        print(f"Unknown NACM subcommand: {subcommand}")


def keystore(args: List[str]) -> None:
    data = get_json("/ietf-keystore:keystore", "running", quiet=True)
    if not data:
        user = os.environ.get('USER', 'unknown')
        print(f'No keystore data available (check NACM permissions for "{user}").')
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    if len(args) == 0 or not args[0]:
        cli_pretty(data, "show-keystore")
    elif len(args) >= 2 and args[0] in ("symmetric", "asymmetric"):
        cli_pretty(data, "show-keystore", "-t", args[0], "-n", args[1])
    else:
        print("Usage: show keystore [symmetric <name> | asymmetric <name>]")


def ptp(args: List[str]) -> None:
    data = get_json("/ieee1588-ptp-tt:ptp")
    if not data:
        print("PTP: no instances running.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    # Optional: filter to a specific instance-index
    if args and args[0].isdigit():
        cli_pretty(data, "show-ptp", args[0])
    else:
        cli_pretty(data, "show-ptp")


def qos(args: List[str]) -> None:
    data = get_json("/ietf-interfaces:interfaces")
    if not data:
        print("No QoS data retrieved.")
        return

    if RAW_OUTPUT:
        print(json.dumps(data, indent=2))
        return

    cli_pretty(data, "show-qos")


def commands():
    return {
        'alarm': alarms,
        'bfd': bfd,
        'boot-order': boot_order,
        'container': container,
        'dhcp': dhcp,
        'dhcp-relay': dhcp_relay,
        'fdb': fdb,
        'hardware': hardware,
        'interface': interface,
        'keystore': keystore,
        'lldp': lldp,
        'mdns': mdns,
        'modem': modem,
        'nacm': nacm,
        'ntp': ntp,
        'ospf': ospf,
        'ospf6': ospf6,
        'ptp': ptp,
        'qos': qos,
        'rip': rip,
        'ripng': ripng,
        'routes': routes,
        'services': services,
        'snmp': snmp,
        'software': software,
        'stp': stp,
        'system': system,
        'tftp': tftp
    }


def execute_command(command: str, args: List[str]):
    command_mapping = commands()

    if command in command_mapping:
        command_mapping[command](args)
    else:
        print(f"Unknown command: {command}")
        print("Commands: " + " ".join(command_mapping))


class ListCommands(argparse.Action):
    def __call__(self, parser, namespace, values, option_string=None):
        print(" ".join(commands()))
        parser.exit()


def main():
    global RAW_OUTPUT

    parser = argparse.ArgumentParser(description="Show operational data")
    parser.add_argument('command', help="Command to execute")
    parser.add_argument('args', nargs=argparse.REMAINDER, help="Additional arguments for the command")
    parser.add_argument('-r', '--raw', action='store_true', help="Print raw JSON output from Sysrepo")
    parser.add_argument('--commands', action=ListCommands, nargs=0, help="List the commands, for tab completion")

    args = parser.parse_args()
    RAW_OUTPUT = args.raw

    execute_command(args.command, args.args)


if __name__ == "__main__":
    main()
