# Scripting with RESTCONF

RESTCONF provides a programmatic interface to both configuration and
operational data over HTTPS.  This guide shows practical examples using
`curl` to interact with the RESTCONF API.

All examples use the following conventions:

- **Host**: `example.local` (replace with your device hostname/IP)
- **Credentials**: `admin:admin` (default username:password)
- **HTTPS**: Self-signed certificates require `-k` flag in curl

## Helper Script

To simplify RESTCONF operations, create a `curl.sh` wrapper script:

```bash
#!/bin/sh
# RESTCONF CLI wrapper for curl

HOST=${HOST:-infix.local}
DATASTORE=running
AUTH=admin:admin

usage()
{
    cat <<EOF >&2
Usage: $0 [-v] [-h HOST] [-d DATASTORE] [-u USER:PASS] METHOD XPATH [CURL_ARGS...]

Options:
  -h HOST    Target host (default: infix.local)
  -d DS      Datastore: running, operational, startup (default: running)
  -u CREDS   Credentials as user:pass (default: admin:admin)
  -v         Verbose mode, use it to display variables and curl command

Methods: GET, POST, PUT, PATCH, DELETE
EOF
    exit "$1"
}

check()
{
    hint="Note: URL may be missing a module prefix (e.g., ietf-system:system)"
    resp="$1"
    url="$2"

    if ! command -v jq >/dev/null 2>&1; then
        printf "%s\n" "$resp"
        return
    fi

    case "$resp" in
        *"Syntax error"*)
            path_only="${url#*//}"

            # Check for common URL error(s), e.g., missing module prefix
            case "$path_only" in
                *":"*)
                    printf "%s\n" "$resp" | jq .
                    ;;
                *)
                    printf "%s\n" "$resp" | jq --arg hint "$hint" \
                           '.["ietf-restconf:errors"].error[] |= . + {comment: $hint}'
                    ;;
            esac
            ;;
        *)
            printf "%s\n" "$resp" | jq .
            ;;
    esac
}

while getopts "h:d:u:v" opt; do
    case $opt in
        h) HOST="$OPTARG"      ;;
        d) DATASTORE="$OPTARG" ;;
        u) AUTH="$OPTARG"      ;;
        v) VERBOSE=1           ;;
        *) usage 1 ;;
    esac
done
shift $((OPTIND - 1))

if [ $# -lt 2 ]; then
    echo "Error: METHOD and XPATH are required" >&2
    usage 1
fi

METHOD=$1
XPATH=$2
shift 2

# Ensure XPATH starts with /
case "$XPATH" in
    /*) ;;
    *) XPATH="/$XPATH" ;;
esac

case "$DATASTORE" in
    running|startup)
        URL="https://${HOST}/restconf/data${XPATH}"
        ;;
    operational)
        URL="https://${HOST}/restconf/data${XPATH}"
        ;;
    *)
        echo "Error: Invalid datastore '$DATASTORE'. Use: running, operational, or startup" >&2
        exit 1
        ;;
esac

if [ "$VERBOSE" ]; then
    echo "DS     : $DATASTORE"
    echo "OP     : $METHOD"
    echo "XPATH  : $XPATH"
    echo "AUTH   : $AUTH"
    echo "=> URL : $URL"
    set -x
fi

RESP=$(/usr/bin/curl --silent                           \
    --insecure                                          \
    --user "${AUTH}"                                    \
    --request "${METHOD}"                               \
    --header "Content-Type: application/yang-data+json" \
    --header "Accept: application/yang-data+json"       \
    "$@"                                                \
    "${URL}")

check "$RESP" "$URL"
```

Make it executable:

```bash
~$ chmod +x curl.sh
```

This wrapper handles authentication, headers, SSL certificates, and URL
construction, making commands much cleaner. You can override defaults with
command-line options or environment variables:

```bash
# Using command-line options
~$ ./curl.sh -h 192.168.1.10 -d operational -u admin:secret GET /ietf-interfaces:interfaces

# Using environment variables
~$ HOST=192.168.1.10 ./curl.sh GET /ietf-system:system
```

The examples below show both raw `curl` commands and the equivalent using
`curl.sh` where applicable.

## HTTP Methods in RESTCONF

RESTCONF uses standard HTTP methods to perform different operations on
configuration and operational data. Understanding when to use each method is
crucial for correct and safe operations.

### GET - Read Data

Retrieve configuration or operational data without making changes.

**When to use:**

- Reading current configuration
- Querying operational state (interface statistics, routing tables, etc.)
- Discovering what exists before making changes

**Characteristics:**

- Safe operation (no side effects)
- Can be repeated without consequences
- Works on both configuration and operational datastores

**Example:**
```bash
~$ ./curl.sh -h example.local GET /ietf-interfaces:interfaces
```

### PUT - Replace Resource

> [!DANGER] Heads-up!
> PUT replaces everything - missing fields will be deleted!

Replace an entire resource with new content.

**When to use:**

- Replacing entire datastore (backup/restore scenarios)
- Complete reconfiguration of a container
- When you want to ensure the resource matches exactly what you provide

**Characteristics:**

- Replaces all content at the target path
- Any existing data not in the PUT request is **removed**
- Requires complete, valid configuration
- Dangerous if you don't include all necessary fields

**Example:**
```bash
~$ ./curl.sh -h example.local PUT /ietf-system:system \
     -d '{"ietf-system:system":{"hostname":"newhost","contact":"admin@example.com"}}'
```

### PATCH - Merge/Update Resource

Partially update a resource by merging changes with existing data.

**When to use:**

- Modifying specific fields while preserving others
- Working with path-based NACM permissions
- Incremental configuration changes
- Safer alternative to PUT for most use cases

**Characteristics:**

- Merges changes with existing configuration
- Only specified fields are modified
- Unspecified fields remain unchanged
- Works with partial data structures
- NACM-friendly (respects path-based permissions)

**Example:**
```bash
~$ ./curl.sh -h example.local PATCH /ietf-interfaces:interfaces \
     -d '{"ietf-interfaces:interfaces":{"interface":[{"name":"e0","description":"WAN"}]}}'
```

> [!TIP] Best practice
> Use PATCH instead of PUT for most configuration updates.

### POST - Create New Resource

Create a new resource within a collection or invoke an RPC.

**When to use:**

- Adding new list entries (interfaces, users, routes, etc.)
- Creating resources at specific paths
- Invoking RPC operations (reboot, factory-reset, etc.)

**Characteristics:**

- Creates new resources
- For lists: adds a new element
- For RPCs: executes the operation
- Returns error if resource already exists (for configuration)

**Example - Add IP address:**
```bash
~$ ./curl.sh -h example.local POST \
     /ietf-interfaces:interfaces/interface=lo/ietf-ip:ipv4/address=192.168.254.254 \
     -d '{"prefix-length": 32}'
```

**Example - Invoke RPC:**
```bash
~$ curl -kX POST -u admin:admin \
     -H "Content-Type: application/yang-data+json" \
     https://example.local/restconf/operations/ietf-system:system-restart
```

### DELETE - Remove Resource

Delete a resource or configuration element.

**When to use:**

- Removing interfaces, routes, users, etc.
- Deleting specific configuration items
- Cleaning up unwanted configuration

**Characteristics:**

- Removes the resource completely
- Cannot be undone (except by reconfiguration)
- Returns error if resource doesn't exist

**Example:**
```bash
~$ ./curl.sh -h example.local DELETE \
     /ietf-interfaces:interfaces/interface=lo/ietf-ip:ipv4/address=192.168.254.254
```

### Quick Reference

| **Method** | **Use Case**            | **Safe?** | **Idempotent?** | **NACM Impact**          |
|------------|-------------------------|-----------|-----------------|--------------------------|
| GET        | Read data               | ✓         | ✓               | Read permissions         |
| PUT        | Replace entire resource | ✗         | ✓               | Full write access needed |
| PATCH      | Merge/update fields     | ✓         | ✓               | Path-specific write      |
| POST       | Create new/invoke RPC   | ✗         | ✗               | Create/exec permissions  |
| DELETE     | Remove resource         | ✗         | ✓               | Delete permissions       |

**Key takeaways:**

- **Use PATCH for updates** - Safer than PUT, works with NACM
- **Use PUT sparingly** - Only when you need complete replacement
- **GET is always safe** - Read as much as you need
- **POST for creation/RPCs** - Creating new items or executing operations
- **DELETE with care** - Cannot be undone

## Discovery & Common Patterns

Before working with specific configuration items, you often need to discover
what exists on the system. This section shows common discovery patterns and
practical workflows.

### Discovering Available Interfaces

**List all interface names:**

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces 2>/dev/null | jq -r '.["ietf-interfaces:interfaces"]["interface"][].name'
lo
e0
e1
```

This is essential for automation - interface names vary by platform (eth0,
e1, enp0s3, etc.), so scripts should discover them rather than hardcode.

### Get API Capabilities

Discover what YANG modules are available:

```bash
~$ curl -kX GET -u admin:admin \
        -H 'Accept: application/yang-data+json' \
        https://example.local/restconf/data/ietf-yang-library:yang-library
```

This returns all supported YANG modules, revisions, and features.

### Get Entire Running Configuration

Useful for exploration or backup:

```bash
~$ ./curl.sh -h example.local GET / -o backup.json
```

### Common Workflow Patterns

#### Pattern 1: Find interface by IP address

Get all interfaces with IPs and search:

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces 2>/dev/null \
     | jq -r '.["ietf-interfaces:interfaces"]["interface"][] | select(.["ietf-ip:ipv4"]["address"][]?.ip == "192.168.1.100") | .name'
```

#### Pattern 2: List all interfaces that are down

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces 2>/dev/null \
     | jq -r '.["ietf-interfaces:interfaces"]["interface"][] | select(.["oper-status"] == "down") | .name'
```

#### Pattern 3: Get statistics for all interfaces

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces 2>/dev/null \
     | jq -r '.["ietf-interfaces:interfaces"]["interface"][] | "\(.name): RX \(.statistics["in-octets"]) TX \(.statistics["out-octets"])"'
```

Output:

```
lo: RX 29320 TX 29320
e0: RX 1847392 TX 892341
e1: RX 0 TX 0
```

#### Pattern 4: Check if interface exists before configuring

```bash
~$ if ./curl.sh -h example.local GET /ietf-interfaces:interfaces/interface=eth0 2>/dev/null | grep -q "ietf-interfaces:interface"; then
     echo "Interface eth0 exists"
   else
     echo "Interface eth0 not found"
   fi
```

## Configuration Operations

### Read Hostname

Example of fetching JSON configuration data:

**Using curl directly:**

```bash
~$ curl -kX GET -u admin:admin \
        -H 'Accept: application/yang-data+json' \
        https://example.local/restconf/data/ietf-system:system/hostname
{
  "ietf-system:system": {
    "hostname": "foo"
  }
}
```

**Using curl.sh:**

```bash
~$ ./curl.sh -h example.local GET /ietf-system:system/hostname
{
  "ietf-system:system": {
    "hostname": "foo"
  }
}
```

### Set Hostname

Example of updating configuration with inline JSON data:

**Using curl directly:**

```bash
~$ curl -kX PATCH -u admin:admin \
     -H 'Content-Type: application/yang-data+json' \
     -d '{"ietf-system:system":{"hostname":"bar"}}' \
     https://example.local/restconf/data/ietf-system:system
```

**Using curl.sh:**

```bash
~$ ./curl.sh -h example.local PATCH /ietf-system:system \
     -d '{"ietf-system:system":{"hostname":"bar"}}'
```

### Update Interface Description

PATCH allows you to modify specific parts of the configuration without
replacing the entire container. This is particularly useful when working
with NACM (Network Access Control Model) permissions that grant access to
specific paths.

**Why use PATCH instead of PUT:**

- **Partial updates**: Only changes specified fields, preserves others
- **NACM-friendly**: Works with path-based access control rules
- **Safer**: Reduces risk of accidentally removing unrelated configuration

**Example - Modify an interface description:**

```bash
~$ curl -kX PATCH -u admin:admin \
     -H 'Content-Type: application/yang-data+json' \
     -d '{"ietf-interfaces:interfaces":{"interface":[{"name":"e0","description":"WAN Port"}]}}' \
     https://example.local/restconf/data/ietf-interfaces:interfaces
```

**Using curl.sh:**

```bash
~$ ./curl.sh -h example.local PATCH /ietf-interfaces:interfaces \
     -d '{"ietf-interfaces:interfaces":{"interface":[{"name":"e0","description":"WAN Port"}]}}'
```

**Formatted for readability:**

```bash
~$ curl -kX PATCH -u admin:admin \
     -H 'Content-Type: application/yang-data+json' \
     -d '{
       "ietf-interfaces:interfaces": {
         "interface": [
           {
             "name": "e0",
             "description": "WAN Port"
           }
         ]
       }
     }' \
     https://example.local/restconf/data/ietf-interfaces:interfaces
```

**Key points:**

- PATCH URL targets the **container** (`/interfaces`), not a specific interface
- JSON body includes the full structure with the interface array
- Only specified fields are modified; other interface settings remain unchanged
- The `name` field identifies which interface to update

**Verify the change:**

```bash
~$ ./curl.sh -h example.local GET /ietf-interfaces:interfaces/interface=e0 2>/dev/null \
     | jq '.["ietf-interfaces:interface"][0].description'
"WAN Port"
```

### Add IP Address to Interface

Add an IP address to the loopback interface:

```bash
~$ ./curl.sh -h example.local POST \
     /ietf-interfaces:interfaces/interface=lo/ietf-ip:ipv4/address=192.168.254.254 \
     -d '{ "prefix-length": 32 }'
```

### Delete IP Address from Interface

Remove an IP address from the loopback interface:

```bash
~$ ./curl.sh -h example.local DELETE \
     /ietf-interfaces:interfaces/interface=lo/ietf-ip:ipv4/address=192.168.254.254
```

### Copy Running to Startup

No copy command available yet to copy between datastores, and the
Rousette back-end also does not support "write-through" to the
startup datastore.

To save running-config to startup-config, fetch running to a local file
and then update startup with it:

**Using curl directly:**

```bash
~$ curl -kX GET -u admin:admin -o running-config.json \
        -H 'Accept: application/yang-data+json'       \
         https://example.local/restconf/ds/ietf-datastores:running

~$ curl -kX PUT -u admin:admin -d @running-config.json \
        -H 'Content-Type: application/yang-data+json'  \
        https://example.local/restconf/ds/ietf-datastores:startup
```

**Using curl.sh:**

```bash
~$ ./curl.sh -h example.local GET / -o running-config.json
~$ ./curl.sh -h example.local -d startup PUT / -d @running-config.json
```

## Operational Data

### Read Interface Configuration

Get the running configuration for the loopback interface:

```bash
~$ ./curl.sh -h example.local GET /ietf-interfaces:interfaces/interface=lo
```

### Read Interface Operational State

Get operational data (state, statistics, etc.) for an interface:

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces/interface=lo
```

This includes administrative and operational state, MAC address, MTU, and
statistics counters.

### Read Interface Statistics

Extract specific statistics using `jq`:

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces/interface=eth0 2>/dev/null \
     | jq -r '.["ietf-interfaces:interfaces"]["interface"][0]["statistics"]["in-octets"]'
```

### List All Interfaces

Get operational data for all interfaces:

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-interfaces:interfaces
```

### Read Routing Table

Get the IPv4 routing table:

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-routing:routing/ribs/rib=ipv4-default
```

### Read OSPF State

Get OSPF operational data (neighbors, routes, etc.):

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-routing:routing/control-plane-protocols/control-plane-protocol=ietf-ospf:ospfv2,default
```

Or get just the neighbor information:

```bash
~$ ./curl.sh -h example.local -d operational GET /ietf-routing:routing/control-plane-protocols/control-plane-protocol=ietf-ospf:ospfv2,default/ietf-ospf:ospf/areas/area=0.0.0.0/interfaces
```

## System Operations (RPCs)

### Factory Reset

Reset the system to factory defaults:

```bash
~$ curl -kX POST -u admin:admin \
        -H "Content-Type: application/yang-data+json" \
        https://example.local/restconf/operations/ietf-factory-default:factory-reset
curl: (56) OpenSSL SSL_read: error:0A000126:SSL routines::unexpected eof while reading, errno 0
```

> **Note:** The connection error is expected - the device resets immediately.

### System Reboot

Reboot the system:

```bash
~$ curl -kX POST -u admin:admin \
        -H "Content-Type: application/yang-data+json" \
        https://example.local/restconf/operations/ietf-system:system-restart
```

### Set Date and Time

Example of an RPC that takes input/arguments:

```bash
~$ curl -kX POST -u admin:admin \
        -H "Content-Type: application/yang-data+json" \
        -d '{"ietf-system:input": {"current-datetime": "2024-04-17T13:48:02-01:00"}}' \
        https://example.local/restconf/operations/ietf-system:set-current-datetime
```

Verify the change with SSH:

```bash
~$ ssh admin@example.local 'date'
Wed Apr 17 14:48:12 UTC 2024
```

## Notifications

A client can subscribe to notifications and read them as a stream of
server-sent events, instead of polling.  Subscribing is an RPC, and the
reply has the address of the stream:

```bash
~$ curl -sk -u admin:admin -X POST                                   \
        -H 'Content-Type: application/yang-data+json'                \
        -d '{"ietf-subscribed-notifications:input":{"stream":"NETCONF","encoding":"encode-json"}}' \
        https://example.local/restconf/operations/ietf-subscribed-notifications:establish-subscription
{
  "ietf-subscribed-notifications:output": {
    "id": 1,
    "ietf-restconf-subscribed-notifications:uri": "https://example.local/streams/subscribed/5c7d0cfb-93a1-4a31-9cb4-1ee3c8b4a6f4"
  }
}
```

Open the stream within a minute, or the device removes the subscription:

```bash
~$ curl -sk -N -u admin:admin -H 'Accept: text/event-stream' \
        https://example.local/streams/subscribed/5c7d0cfb-93a1-4a31-9cb4-1ee3c8b4a6f4
```

The stream stays open until the client closes it.  One client address
can have up to 32 streams open at a time.  The device answers the next
one with 429 Too Many Requests.

The address in the reply has the same host name or IP address as the
request.  If you used an IPv6 link-local address, the reply has it
without the zone.  Add the zone again, e.g. `%25eth0`, before you open
the stream.

### Lost Connections

The device sends every event once, to the client that has the stream
open at the time, and keeps no history of them.  A client has to cope
with a stream that breaks:

- When nothing happens the device sends a comment line, starting with
  a colon, every 55 seconds.  If the stream has been silent for two
  minutes, treat it as lost and open it again
- Events have no `id`, and the device ignores `Last-Event-ID`.  A
  browser `EventSource` reconnects by itself, but it does not get the
  events it missed
- A subscription has one reader.  If the stream is already open, a
  second request for it gets 409 Conflict
- The device keeps the subscription for a minute after the stream
  closes.  Open the same address again within that time to continue.
  Later the address answers 404 Not Found, and you have to subscribe
  again
- Only the user who subscribed can open the stream
- A subscription does not survive a reboot, or a restart of the web
  services
- Do not count on events from the time the stream was closed.  The
  device cannot replay them, and answers a request with `start-time`
  with 400 Bad Request

A client that goes away without closing its connection keeps its
stream, and its place among the 32, until the device notices.  That
can take up to 15 minutes.  Close the stream, or end the subscription
with `delete-subscription` and the `id` from the reply, when you are
done.

### Subscribe to Changes

The system supports reporting changes to interfaces and their addresses, LLDP
neighbors and alarms.  Counters are not included and must be polled with GET.

To be notified on operational data changes, subscribe with `on-change` and a
filter for the data you want.  This subscription reports when an interface
goes up or down:

```bash
~$ curl -sk -u admin:admin -X POST                                   \
        -H 'Content-Type: application/yang-data+json'                \
        -d '{"ietf-subscribed-notifications:input":{
               "ietf-yang-push:datastore":"ietf-datastores:operational",
               "ietf-yang-push:datastore-xpath-filter":"/ietf-interfaces:interfaces/interface/oper-status",
               "ietf-yang-push:on-change":{},
               "encoding":"encode-json"}}'                           \
        https://example.local/restconf/operations/ietf-subscribed-notifications:establish-subscription
```

The stream starts with the current values in a `push-update`, followed
by a `push-change-update` for every change:

```json
{
  "ietf-restconf:notification": {
    "ietf-yang-push:push-change-update": {
      "id": 2,
      "datastore-changes": {
        "yang-patch": {
          "patch-id": "patch-1",
          "edit": [
            {
              "edit-id": "edit-1",
              "operation": "replace",
              "target": "/ietf-interfaces:interfaces/interface[name='e2']/oper-status",
              "value": {
                "ietf-interfaces:oper-status": "down"
              }
            }
          ]
        }
      }
    },
    "eventTime": "2026-11-19T09:39:39.286415871+00:00"
  }
}
```
The `push-update` holds the values as they are when you subscribe.  An
interface that went down and came back before that is only shown as
up.  Set `"sync-on-start": false` inside `on-change` to skip the
`push-update` and only get the changes.

The device then reports every change by itself, in the order they
happened.  The `patch-id` counts up from `patch-1` in each
subscription, so a missing number means a change was lost.

To get back in step after a lost connection, subscribe again and start
over from the new `push-update`.  Opening the old stream again within
the minute gives no new `push-update`, so changes from the time it was
closed can be missing.

A NETCONF client can make the same subscription.  Its notifications
arrive on the session that subscribed, so there is no stream to open,
and the subscription ends when the session does.

### Capture Packets

The network diagnostics report their results as notifications: ping,
traceroute, name lookup, port scan and packet capture.  This example
lists the ICMP packets on the loopback interface, as `tcpdump lo
expression icmp` does in the CLI.  Only an administrator can run it.

Subscribe first, packets from before the subscription are not
repeated:

```bash
~$ curl -sk -u admin:admin -X POST                                   \
        -H 'Content-Type: application/yang-data+json'                \
        -d '{"ietf-subscribed-notifications:input":{
               "stream":"NETCONF",
               "encoding":"encode-json",
               "stream-xpath-filter":"/infix-diagnostics:packet | /infix-diagnostics:session-ended"}}' \
        https://example.local/restconf/operations/ietf-subscribed-notifications:establish-subscription
```

Open the stream from the reply in one terminal, as shown above.  Then
start the capture from another:

```bash
~$ curl -sk -u admin:admin -X POST                                   \
        -H 'Content-Type: application/yang-data+json'                \
        -d '{"infix-diagnostics:input":{"interface":"lo","filter":"icmp","count":2}}' \
        https://example.local/restconf/operations/infix-diagnostics:start-capture
{
  "infix-diagnostics:output": {
    "id": 1
  }
}
```

The reply has the `id` of the session.  Every packet is then a `packet`
notification with that `id` on the stream, and `session-ended` is the
last one:

```json
{
  "ietf-restconf:notification": {
    "infix-diagnostics:packet": {
      "id": 1,
      "time": "2026-12-16T09:39:37.955930Z",
      "text": "IP 127.0.0.1 > 127.0.0.1: ICMP echo request, id 3168, seq 1, length 64"
    },
    "eventTime": "2026-12-16T09:39:38.003927643+00:00"
  }
}
```

```json
{
  "ietf-restconf:notification": {
    "infix-diagnostics:session-ended": {
      "id": 1,
      "reason": "completed",
      "summary": {},
      "capture": {
        "packets": 2,
        "dropped": 0
      }
    },
    "eventTime": "2026-12-16T09:39:38.016567638+00:00"
  }
}
```

The stream carries every running session, so only act on the
notifications with your own `id`.

Without `count` and `duration` a capture runs until it is stopped.  To
stop it, call `stop` with the `id`:

```bash
~$ curl -sk -u admin:admin -X POST                                   \
        -H 'Content-Type: application/yang-data+json'                \
        -d '{"infix-diagnostics:input":{"id":1}}'                    \
        https://example.local/restconf/operations/infix-diagnostics:stop
```

A session that nobody is subscribed to for a minute is stopped by the
device, so a script that dies does not leave a capture running.  The
sessions that are running are listed in the operational data, which
only an admin or an operator can read:

```bash
~$ curl -sk -u admin:admin                                           \
        https://example.local/restconf/data/infix-diagnostics:diagnostics
{
  "infix-diagnostics:diagnostics": {
    "session": [
      {
        "id": 1,
        "operation": "capture",
        "target": "lo",
        "user": "admin",
        "started": "2026-12-16T13:13:16Z"
      }
    ]
  }
}
```

A capture on the interface you reach the device over also sees the
stream itself.  Leave it out with a filter, e.g. `not port 443`.

With `"format":"raw"` in the input of `start-capture` a packet is
reported as its bytes instead of as text:

```json
{
  "ietf-restconf:notification": {
    "infix-diagnostics:packet": {
      "id": 6,
      "time": "2026-12-17T14:50:52.269050Z",
      "data": "AAAAAAAAAAAAAAAACABFAABUNTRAAEABB3N/AAABfwAAAQgAR+wTwwABzPYjawAAAADpGgQAAAAAABAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKissLS4vMDEyMzQ1Njc=",
      "length": 98,
      "link-type": 1
    },
    "eventTime": "2026-12-17T14:50:53.224409033+00:00"
  }
}
```

The `data` is base64 encoded and starts with the link layer header,
`link-type` is its pcap link type and `length` the size of the packet
before `snap-length` cut it.  That is what a pcap file needs.

### Follow a Capture in Wireshark

This script does the steps above and writes the packets as a pcap
file to its standard output, so you can follow the traffic on an
interface of the device live in Wireshark on your own computer.  It
needs Python 3 and nothing else:

```python
#!/usr/bin/env python3
"""Usage: capture.py HOST IFNAME [FILTER] | wireshark -k -i -"""
import base64
import calendar
import json
import os
import ssl
import struct
import sys
import time
import urllib.request
from urllib.parse import urlparse

HOST, IFNAME = sys.argv[1:3]
FILTER = sys.argv[3] if len(sys.argv) > 3 else "not port 443"
AUTH = "Basic " + base64.b64encode(b"admin:admin").decode()
TLS = ssl._create_unverified_context()
DIAG = "infix-diagnostics"
SUBS = "ietf-subscribed-notifications"


def request(path, body=None, accept="application/yang-data+json"):
    req = urllib.request.Request(f"https://{HOST}{path}", headers={
        "Authorization": AUTH,
        "Accept": accept,
        "Content-Type": "application/yang-data+json"
    }, data=json.dumps(body).encode() if body else None)

    return urllib.request.urlopen(req, context=TLS)


def call(module, operation, args):
    reply = request(f"/restconf/operations/{module}:{operation}",
                    {f"{module}:input": args}).read()

    return json.loads(reply)[f"{module}:output"] if reply else {}


def events(stream):
    data = b""
    for line in stream:
        if line.startswith(b"data:"):
            data += line[5:]
        elif not line.strip() and data:
            yield json.loads(data)["ietf-restconf:notification"]
            data = b""


sub = call(SUBS, "establish-subscription", {
    "stream": "NETCONF",
    "encoding": "encode-json",
    "stream-xpath-filter": f"/{DIAG}:packet | /{DIAG}:session-ended"
})
uri = sub["ietf-restconf-subscribed-notifications:uri"]
stream = request(urlparse(uri).path, accept="text/event-stream")

sid = call(DIAG, "start-capture", {
    "interface": IFNAME,
    "filter": FILTER,
    "format": "raw"
})["id"]

out = sys.stdout.buffer
started = False
try:
    for event in events(stream):
        end = event.get(f"{DIAG}:session-ended")
        if end and end["id"] == sid:
            if end["reason"] == "failed":
                sys.exit(end.get("text"))
            sid = None
            break

        pkt = event.get(f"{DIAG}:packet")
        if not pkt or pkt["id"] != sid:
            continue

        if not started:
            out.write(struct.pack("=IHHiIII", 0xa1b2c3d4, 2, 4, 0, 0, 262144,
                                  pkt["link-type"]))
            started = True

        data = base64.b64decode(pkt["data"])
        when = pkt["time"]
        sec = calendar.timegm(time.strptime(when[:19], "%Y-%m-%dT%H:%M:%S"))
        out.write(struct.pack("=IIII", sec, int(when[20:26]), len(data),
                              pkt["length"]))
        out.write(data)
        out.flush()
except BrokenPipeError:
    os.dup2(os.open(os.devnull, os.O_WRONLY), sys.stdout.fileno())
except KeyboardInterrupt:
    pass
finally:
    if sid:
        call(DIAG, "stop", {"id": sid})
```

Save it as `capture.py` and give it the device and the interface.  The
capture stops when Wireshark is closed:

```bash
~$ python3 capture.py example.local e1 | wireshark -k -i -
```

A third argument is the filter.  Without one the script leaves out
port 443, which is its own connection to the device:

```bash
~$ python3 capture.py example.local e1 "icmp" > icmp.pcap
```

Stop a capture to a file with Ctrl-C.  With SSH access to the device
there is a shorter way, see [tcpdump](cli/tcpdump.md#live-capture-in-wireshark).

The other diagnostics work the same way, with `start-reachability`,
`start-path-discovery`, `start-lookup` or `start-port-scan` in place of
`start-capture`.

## Advanced Examples

### Makefile for Common Operations

Create a `Makefile` to simplify common operations:

```makefile
HOST ?= infix.local

lo-running:
	./curl.sh -h $(HOST) GET /ietf-interfaces:interfaces/interface=lo

lo-operational:
	./curl.sh -h $(HOST) -d operational GET /ietf-interfaces:interfaces/interface=lo

lo-add-ip:
	./curl.sh -h $(HOST) POST \
	    /ietf-interfaces:interfaces/interface=lo/ietf-ip:ipv4/address=192.168.254.254 \
	    -d '{ "prefix-length": 32 }'

lo-del-ip:
	./curl.sh -h $(HOST) DELETE \
	    /ietf-interfaces:interfaces/interface=lo/ietf-ip:ipv4/address=192.168.254.254

%-stats:
	@./curl.sh -h $(HOST) -d operational GET /ietf-interfaces:interfaces/interface=$* 2>/dev/null \
	    | jq -r '.["ietf-interfaces:interfaces"]["interface"][0]["statistics"]["in-octets"]'

%-monitor:
	while sleep 0.2; do make -s HOST=$(HOST) $*-stats; done \
	    | ttyplot -t "$(HOST):$* in-octets" -r
```

Usage examples:

```bash
# Get loopback operational state
~$ make lo-operational

# Add IP to loopback
~$ make lo-add-ip

# Get eth0 statistics
~$ make eth0-stats

# Monitor eth0 traffic in real-time (requires ttyplot)
~$ make eth0-monitor
```

You can override the host:

```bash
~$ make HOST=192.168.1.10 lo-operational
```

### Monitoring Interface Traffic

The `%-monitor` target demonstrates real-time monitoring by polling
interface statistics and piping to `ttyplot` for visualization. Install
`ttyplot` with:

```bash
~$ sudo apt install ttyplot
```

Then monitor any interface:

```bash
~$ make eth0-monitor
```

This creates a live ASCII graph of incoming octets on `eth0`.

## References

- [RESTCONF Protocol (RFC 8040)](https://datatracker.ietf.org/doc/html/rfc8040)
- [YANG Data Modeling Language (RFC 7950)](https://datatracker.ietf.org/doc/html/rfc7950)
- [ietf-interfaces YANG module](https://datatracker.ietf.org/doc/html/rfc8343)
- [ietf-routing YANG module](https://datatracker.ietf.org/doc/html/rfc8349)
- [ietf-system YANG module](https://datatracker.ietf.org/doc/html/rfc7317)
