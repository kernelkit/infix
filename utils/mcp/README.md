MCP server for Infix
====================

`infix_mcp.py` lets an MCP client, such as Claude Code, read status from
and configure a network of devices.  It runs on the workstation and
talks RESTCONF to each device, so it needs nothing installed on the
devices and can do only what the login it is given is allowed to do.

Tools
-----

| Tool            | What it does                                        |
|-----------------|-----------------------------------------------------|
| `list_devices`  | List the devices in the inventory                   |
| `discover_devices` | Find devices on the local network over mDNS      |
| `add_device`    | Add a device to the inventory file                  |
| `get_status`    | Read operational data                               |
| `get_config`    | Read running, startup or factory-default            |
| `list_modules`  | List the YANG modules on a device                   |
| `get_schema`    | Fetch a YANG module, or the lines matching a regexp |
| `set_config`    | Merge into, or replace, a part of running           |
| `delete_config` | Remove a part of running                            |
| `save_config`   | Copy running to startup                             |
| `call_rpc`      | Call a YANG rpc, e.g. `ietf-system:system-restart`  |
| `call_action`   | Call a YANG action on a data node                   |

Every tool takes a `device`: one name, several separated by commas, or
`all`.  With more than one device the request runs on them in parallel
and the reply has a section per device.  A device that fails reports
its error in its own section, the others still answer.  `all` only
works for the tools that read, a change has to name its devices.

`discover_devices` and the tools that read data only read and are marked as such, so a client can
run them without asking.  Changes go to running and are lost at reboot
until `save_config` is called.

A change to several devices is not a transaction.  Each device accepts
or rejects it on its own, and nothing is rolled back on the others.

Inventory
---------

    [defaults]
    user = "admin"
    password = "admin"

    [devices.core1]
    host = "192.168.1.1"
    description = "core switch, rack 1"

    [devices.edge7]
    host = "fe80::1%eth0"
    password = "secret"

A device takes `host`, `port`, `user`, `password`, `verify` and
`description`.  What it leaves out comes from `[defaults]`.  Set
`verify = true` to check the TLS certificate.  The file is read again
when it changes, so devices can be added while the server runs.  It
holds passwords, keep it readable by you only.

Discovery
---------

Devices announce their RESTCONF service over mDNS.  `discover_devices`
listens for a few seconds and lists the ones that answer, with product,
version and serial number, and says which are in the inventory already.
`add_device` appends one to the inventory file.  It gets the login from
`[defaults]`.

The same search from the command line prints inventory entries, to
start a new file from:

    infix_mcp.py --discover >> ~/.config/infix-mcp.toml

Discovery needs the `zeroconf` Python package, and only finds devices
on the networks the workstation is attached to.  A device that is only
reachable on its IPv6 link-local address is listed with the interface
it was seen on, e.g. `fe80::1%eth0`.

Setup
-----

    python3 -m venv ~/.venvs/infix-mcp
    ~/.venvs/infix-mcp/bin/pip install mcp zeroconf

Add the server to Claude Code:

    claude mcp add infix -e INFIX_INVENTORY=$HOME/.config/infix-mcp.toml \
        -- ~/.venvs/infix-mcp/bin/python $PWD/utils/mcp/infix_mcp.py

Set `INFIX_READONLY=1` to leave out the tools that change a device.

Without an inventory, `INFIX_HOST`, `INFIX_PORT`, `INFIX_USER` and
`INFIX_PASSWORD` describe a single device, named `default`.
