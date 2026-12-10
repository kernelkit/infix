#!/usr/bin/env python3
"""MCP server for a network of Infix devices, a thin RESTCONF client

The devices are listed in a TOML inventory, named by INFIX_INVENTORY:

  [defaults]
  user = "admin"
  password = "admin"

  [devices.core1]
  host = "192.168.1.1"
  description = "core switch, rack 1"

  [devices.edge7]
  host = "fe80::1%eth0"
  password = "secret"

A device takes host, port, user, password, verify and description.
What it leaves out comes from [defaults].  The file is read again when
it changes.  Without an inventory, INFIX_HOST, INFIX_PORT, INFIX_USER
and INFIX_PASSWORD describe a single device.

INFIX_READONLY=1 leaves out every tool that changes a device.

Devices announce their RESTCONF service over mDNS.  With the zeroconf
package installed, the discover_devices tool finds them, and

  infix_mcp.py --discover [SECONDS]

prints them as inventory entries.
"""
import asyncio
import ipaddress
import json
import os
import re
import socket
import sys
import tomllib
import urllib.parse
from dataclasses import dataclass

from mcp.types import ToolAnnotations

try:
    import httpx2 as httpx
    from mcp.server.mcpserver import MCPServer
    from mcp.server.mcpserver.exceptions import ToolError
except ImportError:
    import httpx
    from mcp.server.fastmcp import FastMCP as MCPServer
    from mcp.server.fastmcp.exceptions import ToolError

INVENTORY = os.environ.get("INFIX_INVENTORY", "")
READONLY = os.environ.get("INFIX_READONLY", "0") == "1"

DATASTORES = ("running", "startup", "factory-default", "operational")
YANG_JSON = "application/yang-data+json"
MAX_REPLY = 60000
PARALLEL = 16
MDNS_TYPE = "_restconf-tls._tcp.local."

DEVICE_HELP = """device is a name from list_devices, several names separated by
commas, or "all". With more than one device the request runs on them in
parallel and the reply has one section per device."""

PATH_HELP = """A path is a RESTCONF data path (RFC 8040), not an XPath: the
first node carries its module name, list keys follow the list name after
'=', several keys are separated by ',', and key values are percent-encoded.
Examples:
  ietf-interfaces:interfaces
  ietf-interfaces:interfaces/interface=e1
  ietf-interfaces:interfaces/interface=e1/ietf-ip:ipv4/address=10.0.0.1
  ietf-routing:routing/control-plane-protocols/control-plane-protocol=infix-routing%3Astatic,default
  ietf-system:system/hostname
Use list_modules and get_schema to find the right names, do not guess."""

mcp = MCPServer("infix", log_level="WARNING", instructions=f"""Read status from and configure a
network of Infix devices over RESTCONF. All data is modelled in YANG.
Start with list_devices. Look up the model with list_modules and
get_schema before writing configuration. discover_devices finds devices on the local
network that are not in the inventory yet. Changes go to the running
configuration and are lost at reboot until save_config is called. Ask
for narrow paths, the full operational tree is large and slow to
collect. The LLDP neighbours under ieee802-dot1ab-lldp:lldp show how the
devices are connected. When a change can cut the path to a device,
change the far end first.

{DEVICE_HELP}

{PATH_HELP}""")

READ = ToolAnnotations(readOnlyHint=True, openWorldHint=False)
WRITE = ToolAnnotations(readOnlyHint=False, destructiveHint=True,
                        idempotentHint=True, openWorldHint=False)
ACTION = ToolAnnotations(readOnlyHint=False, destructiveHint=True,
                         idempotentHint=False, openWorldHint=False)


@dataclass
class Device:
    name: str
    host: str
    port: int = 443
    user: str = "admin"
    password: str = "admin"
    verify: bool = False
    description: str = ""

    def __post_init__(self):
        # host may carry the port: name:8443, 10.0.0.1:8443, [fe80::1%eth0]:8443
        match = re.fullmatch(r"(\[[^\]]+\]|[^:]+):(\d+)", self.host)
        if match:
            self.host, self.port = match.group(1).strip("[]"), int(match.group(2))

    @property
    def url(self):
        host = self.host.strip("[]")
        if ":" in host:
            # A zone id is separated by %25 inside a URL, RFC 6874
            host = "[" + host.replace("%", "%25") + "]"
        return f"https://{host}:{self.port}"


_inventory = (None, {})


def inventory():
    """The devices by name, read again when the inventory file changes"""
    global _inventory
    if not INVENTORY:
        host = os.environ.get("INFIX_HOST")
        if not host:
            raise ToolError("neither INFIX_INVENTORY nor INFIX_HOST is set")
        return {"default": Device("default", host,
                                  int(os.environ.get("INFIX_PORT", "443")),
                                  os.environ.get("INFIX_USER", "admin"),
                                  os.environ.get("INFIX_PASSWORD", "admin"),
                                  os.environ.get("INFIX_VERIFY", "0") == "1")}
    try:
        mtime = os.stat(INVENTORY).st_mtime
        if mtime != _inventory[0]:
            with open(INVENTORY, "rb") as f:
                data = tomllib.load(f)
            defaults = data.get("defaults", {})
            devices = {name: Device(name, **{**defaults, **dev})
                       for name, dev in data.get("devices", {}).items()}
            _inventory = (mtime, devices)
    except (OSError, tomllib.TOMLDecodeError, TypeError) as err:
        raise ToolError(f"inventory {INVENTORY}: {err}") from None
    return _inventory[1]


def select(device, write=False):
    """The devices a tool call names"""
    devices = inventory()
    names = [n.strip() for n in device.split(",") if n.strip()]
    if not names:
        if len(devices) != 1:
            raise ToolError("name the device, see list_devices")
        return list(devices.values())
    if names == ["all"]:
        if write:
            raise ToolError("\"all\" is for reading only, name the devices to change")
        return list(devices.values())
    unknown = [n for n in names if n not in devices]
    if unknown:
        raise ToolError(f"no device named {', '.join(unknown)}, see list_devices")
    return [devices[n] for n in dict.fromkeys(names)]


async def fanout(device, fn, write=False):
    """Run fn on every selected device, one section per device in the reply"""
    devices = select(device, write)
    if len(devices) == 1:
        return cut(await fn(devices[0]), MAX_REPLY)

    limit = asyncio.Semaphore(PARALLEL)

    async def one(dev):
        async with limit:
            try:
                return await fn(dev)
            except ToolError as err:
                return f"ERROR: {err}"

    replies = await asyncio.gather(*(one(dev) for dev in devices))
    share = max(2000, MAX_REPLY // len(devices))
    return "\n\n".join(f"### {dev.name}\n{cut(reply, share)}"
                       for dev, reply in zip(devices, replies))


def cut(text, limit):
    if len(text) > limit:
        text = (text[:limit] +
                f"\n... cut off, {len(text)} characters in total, narrow the request")
    return text


def write_tool(annotations):
    """Register a tool unless the server runs read-only"""
    if READONLY:
        return lambda fn: fn
    return mcp.tool(annotations=annotations)


def clean(path):
    return path.strip().strip("/")


def ds_url(dev, datastore, path):
    if datastore not in DATASTORES:
        raise ToolError(f"datastore must be one of {', '.join(DATASTORES)}")
    url = f"{dev.url}/restconf/ds/ietf-datastores:{datastore}"
    path = clean(path)
    return f"{url}/{path}" if path else url


def error_message(response):
    """What a RESTCONF error reply says went wrong, without the JSON around it"""
    try:
        errors = response.json()["ietf-restconf:errors"]["error"]
        text = "; ".join(
            " ".join(filter(None, (e.get("error-path"),
                                   e.get("error-message") or e["error-tag"])))
            for e in errors)
    except (ValueError, KeyError, TypeError):
        return response.text.strip() or response.reason_phrase
    return re.sub(r"\s+", " ", text)


async def request(dev, method, url, body=None, accept=YANG_JSON, timeout=150.0):
    headers = {"Accept": accept}
    content = None
    if body is not None:
        headers["Content-Type"] = YANG_JSON
        content = json.dumps(body)
    try:
        async with httpx.AsyncClient(verify=dev.verify, auth=(dev.user, dev.password),
                                     timeout=httpx.Timeout(timeout, connect=20.0)) as client:
            response = await client.request(method, url, headers=headers, content=content)
    except (httpx.HTTPError, httpx.InvalidURL, OSError, ValueError) as err:
        raise ToolError(f"{method} {url}: {err or type(err).__name__}") from None
    if response.status_code >= 400:
        raise ToolError(f"{method} {urllib.parse.urlsplit(url).path}: "
                        f"HTTP {response.status_code}: {error_message(response)}")
    return response


def prune(node):
    """Drop the empty containers the server prints for every unset subtree"""
    if isinstance(node, dict):
        pruned = {k: prune(v) for k, v in node.items()}
        return {k: v for k, v in pruned.items() if v != {}}
    if isinstance(node, list):
        return [prune(v) for v in node]
    return node


def render(response):
    """Reply body as compact JSON text"""
    if not response.content:
        return "OK"
    try:
        text = json.dumps(prune(response.json()), indent=1)
    except ValueError:
        text = response.text
    return text


def parse_body(data):
    if isinstance(data, str):
        try:
            data = json.loads(data)
        except ValueError as err:
            raise ToolError(f"data is not valid JSON: {err}") from None
    if not isinstance(data, dict):
        raise ToolError("data must be a JSON object")
    return data


@mcp.tool(annotations=READ)
async def list_devices() -> str:
    """List the devices in the inventory: name, address and description."""
    return "\n".join(
        f"{dev.name}  {dev.host}{'' if dev.port == 443 else f' port {dev.port}'}"
        f"  {dev.description}".rstrip() for dev in inventory().values())


def best_address(scoped):
    """The address to reach a device on: routable before link-local, IPv4 first"""
    def rank(text):
        addr = ipaddress.ip_address(text.split("%")[0])
        return (addr.is_link_local, addr.version)

    addrs = sorted(scoped, key=rank)
    if not addrs:
        return None
    host, _, zone = addrs[0].partition("%")
    if zone.isdigit():
        try:
            zone = socket.if_indextoname(int(zone))
        except OSError:
            pass
    return f"{host}%{zone}" if zone else host


async def discover(timeout):
    """Devices announcing RESTCONF over mDNS, as a list of dicts"""
    try:
        from zeroconf import ServiceStateChange
        from zeroconf.asyncio import AsyncServiceBrowser, AsyncServiceInfo, AsyncZeroconf
    except ImportError:
        raise ToolError("discovery needs the zeroconf package, pip install zeroconf") from None

    names = set()

    def changed(zeroconf, service_type, name, state_change):
        if state_change is not ServiceStateChange.Removed:
            names.add(name)

    found = {}
    async with AsyncZeroconf() as azc:
        browser = AsyncServiceBrowser(azc.zeroconf, MDNS_TYPE, handlers=[changed])
        await asyncio.sleep(timeout)
        await browser.async_cancel()
        for name in sorted(names):
            info = AsyncServiceInfo(MDNS_TYPE, name)
            if not await info.async_request(azc.zeroconf, 2000):
                continue
            host = best_address(info.parsed_scoped_addresses())
            if not host:
                continue
            txt = {k.decode(): (v or b"").decode(errors="replace")
                   for k, v in info.properties.items()}
            hostname = (info.server or name).split(".")[0]
            os_name = " ".join(filter(None, (txt.get("on"), txt.get("ov"))))
            found[txt.get("deviceid") or hostname] = {
                "name": re.sub(r"[^A-Za-z0-9_-]", "-", hostname),
                "host": host,
                "port": info.port or 443,
                "description": ", ".join(filter(None, (
                    " ".join(filter(None, (txt.get("vendor"), txt.get("product")))),
                    os_name, txt.get("serial") and f"serial {txt['serial']}"))),
            }
    return sorted(found.values(), key=lambda d: d["name"])


def toml_entry(name, host, port=443, description=""):
    lines = [f"[devices.{name}]", f"host = {json.dumps(host)}"]
    if port != 443:
        lines.append(f"port = {port}")
    if description:
        lines.append(f"description = {json.dumps(description)}")
    return "\n".join(lines) + "\n"


@mcp.tool(annotations=READ)
async def discover_devices(timeout: float = 3.0) -> str:
    """Find devices on the local network over mDNS.

    Listens for timeout seconds. Each device found is listed with the
    name it has in the inventory, or as new. A new one can be added
    with add_device. Only devices on the networks this computer is
    attached to are found.
    """
    try:
        known = {(dev.host, dev.port): dev.name for dev in inventory().values()}
    except ToolError:
        known = {}
    lines = []
    for dev in await discover(min(max(timeout, 1.0), 30.0)):
        status = known.get((dev["host"], dev["port"]))
        status = f"in inventory as {status}" if status else "new"
        port = "" if dev["port"] == 443 else f" port {dev['port']}"
        lines.append(f"{dev['name']}  {dev['host']}{port}  {dev['description']}  ({status})")
    return "\n".join(lines) or "no device answered"


@mcp.tool(annotations=ToolAnnotations(readOnlyHint=False, destructiveHint=False,
                                      idempotentHint=False, openWorldHint=False))
async def add_device(name: str, host: str, port: int = 443, description: str = "") -> str:
    """Add a device to the inventory file.

    The login comes from the defaults in the inventory. No device is
    contacted or changed.
    """
    if not INVENTORY:
        raise ToolError("INFIX_INVENTORY is not set, there is no inventory file to add to")
    if not re.fullmatch(r"[A-Za-z0-9_-]+", name) or name == "all":
        raise ToolError("a name is made of letters, digits, - and _")
    if not re.fullmatch(r"[A-Za-z0-9_.:%\[\]-]+", host):
        raise ToolError(f"{host} is not an address or host name")
    if os.path.exists(INVENTORY) and name in inventory():
        raise ToolError(f"there is already a device named {name}")
    fd = os.open(INVENTORY, os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o600)
    with os.fdopen(fd, "a") as f:
        f.write("\n" + toml_entry(name, host, port, description))
    return f"added {name}"


@mcp.tool(annotations=READ)
async def get_status(device: str, path: str) -> str:
    """Read operational data: live status, counters and applied settings.

    Example paths: ietf-interfaces:interfaces/interface=e1,
    ietf-routing:routing/ribs, ietf-hardware:hardware,
    ietf-system:system-state, ieee802-dot1ab-lldp:lldp. See the server
    instructions for the device and path syntax.
    """
    async def fn(dev):
        return render(await request(dev, "GET", ds_url(dev, "operational", path)))
    return await fanout(device, fn)


@mcp.tool(annotations=READ)
async def get_config(device: str, path: str = "", datastore: str = "running") -> str:
    """Read configuration from the running, startup or factory-default datastore.

    An empty path returns the whole configuration.
    """
    if datastore == "operational":
        raise ToolError("use get_status for operational data")

    async def fn(dev):
        return render(await request(dev, "GET", ds_url(dev, datastore, path)))
    return await fanout(device, fn)


@write_tool(WRITE)
async def set_config(device: str, path: str, data: dict | str, replace: bool = False) -> str:
    """Change the running configuration at path.

    data is the JSON (RFC 7951) encoding of the node the path points at,
    wrapped in its own name, the same shape get_config returns for that
    path. By default it is merged with what is there (PATCH). With
    replace=true the node is replaced, and anything under it that is
    left out of data is removed (PUT). A list entry that does not exist
    yet is created. The device validates the result and rejects the
    whole change on error; read the error, check the model with
    get_schema and try again. Call save_config to keep the change over
    a reboot.

    With several devices the same change is made on each, and each one
    accepts or rejects it on its own, so check every section of the
    reply.

    Example: path "ietf-interfaces:interfaces/interface=e1", data
    {"ietf-interfaces:interface": [{"name": "e1", "description": "uplink"}]}
    """
    body = parse_body(data)

    async def fn(dev):
        url = ds_url(dev, "running", path)
        if replace:
            return render(await request(dev, "PUT", url, body))
        try:
            return render(await request(dev, "PATCH", url, body))
        except ToolError as err:
            # PATCH only merges into a node that exists, PUT also creates it
            if "Target resource does not exist" not in str(err):
                raise
        return render(await request(dev, "PUT", url, body))
    return await fanout(device, fn, write=True)


@write_tool(WRITE)
async def delete_config(device: str, path: str) -> str:
    """Remove a node, and all below it, from the running configuration."""
    if not clean(path):
        raise ToolError("refusing to delete the whole configuration")

    async def fn(dev):
        return render(await request(dev, "DELETE", ds_url(dev, "running", path)))
    return await fanout(device, fn, write=True)


@write_tool(WRITE)
async def save_config(device: str) -> str:
    """Copy the running configuration to startup so it is kept over a reboot."""
    async def fn(dev):
        running = (await request(dev, "GET", ds_url(dev, "running", ""))).json()
        return render(await request(dev, "PUT", ds_url(dev, "startup", ""), running))
    return await fanout(device, fn, write=True)


@write_tool(ACTION)
async def call_rpc(device: str, name: str, input: dict | str | None = None) -> str:
    """Call a YANG rpc, e.g. ietf-system:system-restart or infix-system:whoami.

    name is module:rpc. input holds the input leaves without any
    wrapper. The output, if any, is returned.
    """
    module = name.split(":", 1)[0]
    body = {f"{module}:input": parse_body(input)} if input else None

    async def fn(dev):
        url = f"{dev.url}/restconf/operations/{clean(name)}"
        return render(await request(dev, "POST", url, body))
    return await fanout(device, fn, write=True)


@write_tool(ACTION)
async def call_action(device: str, path: str, input: dict | str | None = None) -> str:
    """Call a YANG action on a data node.

    path is the data path of the node followed by the action name.
    input holds the input leaves without any wrapper.
    """
    path = clean(path)
    modules = re.findall(r"(?:^|/)([A-Za-z_][\w.-]*):", path)
    if not modules:
        raise ToolError("the first node of the path needs its module name")
    body = {f"{modules[-1]}:input": parse_body(input)} if input else None

    async def fn(dev):
        return render(await request(dev, "POST", f"{dev.url}/restconf/data/{path}", body))
    return await fanout(device, fn, write=True)


async def modules(dev):
    url = ds_url(dev, "operational", "ietf-yang-library:modules-state")
    reply = (await request(dev, "GET", url)).json()
    return reply["ietf-yang-library:modules-state"]["module"]


@mcp.tool(annotations=READ)
async def list_modules(device: str) -> str:
    """List the YANG modules a device implements, with revision and features."""
    async def fn(dev):
        lines = []
        for mod in sorted(await modules(dev), key=lambda m: m["name"]):
            if mod.get("conformance-type") != "implement":
                continue
            line = f"{mod['name']}@{mod.get('revision', '')}"
            if mod.get("feature"):
                line += " features: " + " ".join(mod["feature"])
            for dev_mod in mod.get("deviation", []):
                line += f" deviated-by: {dev_mod['name']}"
            lines.append(line)
        return "\n".join(lines)
    return await fanout(device, fn)


@mcp.tool(annotations=READ)
async def get_schema(device: str, module: str, pattern: str = "", context: int = 15) -> str:
    """Fetch the YANG source of a module or submodule from one device.

    With pattern (a case-insensitive regular expression) only the
    matching lines are returned, each with context lines around it and
    line numbers. Use it on large modules, e.g. module
    "ietf-interfaces" pattern "leaf (enabled|description)".
    """
    devices = select(device)
    if len(devices) != 1:
        raise ToolError("get_schema takes one device")
    dev = devices[0]
    revision = None
    for mod in await modules(dev):
        for cand in [mod] + mod.get("submodule", []):
            if cand["name"] == module:
                revision = cand.get("revision", "")
    if revision is None:
        raise ToolError(f"no module named {module} on {dev.name}, see list_modules")
    name = f"{module}@{revision}.yang" if revision else f"{module}.yang"
    text = (await request(dev, "GET", f"{dev.url}/yang/{name}", accept="*/*")).text
    if not pattern:
        return cut(text, MAX_REPLY)

    lines = text.splitlines()
    try:
        regex = re.compile(pattern, re.IGNORECASE)
    except re.error as err:
        raise ToolError(f"pattern: {err}") from None
    keep = set()
    for i, line in enumerate(lines):
        if regex.search(line):
            keep.update(range(max(0, i - context), min(len(lines), i + context + 1)))
    if not keep:
        return f"no line in {name} matches {pattern}"
    out = []
    last = None
    for i in sorted(keep):
        if last is not None and i != last + 1:
            out.append("--")
        out.append(f"{i + 1}: {lines[i]}")
        last = i
    return cut("\n".join(out), MAX_REPLY)


if __name__ == "__main__":
    if sys.argv[1:2] == ["--discover"]:
        try:
            devices = asyncio.run(discover(float(sys.argv[2]) if sys.argv[2:] else 3.0))
        except ToolError as err:
            sys.exit(str(err))
        print("\n".join(toml_entry(**dev) for dev in devices), end="")
    else:
        mcp.run()
