# mibd

mibd serves the MIBs net-snmp has no module for.  It is an AgentX
sub-agent: it attaches to snmpd, registers its subtrees, and answers
from the operational datastore.

```
 SNMP manager
      |
    snmpd  <-- AgentX, /var/agentx/master --  mibd
                                                    |
                                                 sysrepo
                                                    |
                                  operational datastore, actions
```

| MIB | Source |
|---|---|
| BRIDGE-MIB | `/ietf-interfaces:interfaces`, the `get-forwarding-database` action |
| Q-BRIDGE-MIB | same |
| ENTITY-MIB, ENTITY-SENSOR-MIB | `/ietf-hardware:hardware` |

confd enables mibd together with snmpd, when
`/ietf-snmp:snmp/engine/enabled` is true.


## Design decisions

### Read-only

SNMP is for monitoring from existing management
systems, configuration goes over NETCONF, RESTCONF or the CLI.  Every
object is registered read-only, also those the MIB defines as
read-write, so a SET the master lets through is refused before any code
here runs.  The master has no write view either, see `snmp.c` in confd.  The sysrepo session is on the operational datastore and
nothing writes to it.

### The data comes from the YANG models

mibd reads what a NETCONF
client reads and maps it to OIDs.  A value that is missing from the
operational datastore is added there first, see `src/yangerd`, and then
mapped here, like the `port-number` of a bridge port.

### Loaded on request, kept for a few seconds

A source reads its part
of the datastore when a request arrives and its values are older than
its `ttl`, and fills every table and scalar group that depends on it in
one go.  A walk of a table is then one read, not one per row, and an
idle agent reads nothing.  SNMP has no end of a walk, every request
stands alone, so the values are freed when the `ttl` is out and read
again at the next request.  No libyang data is kept between loads, since
sysrepo holds its context lock for as long as the data lives.

### An object without data is left out

A scalar or column the system
has no value for is not registered or not set, and reads as
noSuchObject or noSuchInstance.  It is never zero.

### One bridge

BRIDGE-MIB and Q-BRIDGE-MIB describe a single bridge.
With several, the one with the lowest `if-index` is served.

### The FDB is read with an action

A switch learns and ages addresses
without telling anyone, so the FDB is not operational data.  Its source
has a longer `ttl`, 30 s, since a walk of a large table takes a while.
On a VLAN filtering bridge the FDB is in `dot1qTpFdbTable` only:
`dot1dTpFdbTable` is indexed by address alone and cannot hold one
address in two VLANs.


## Adding a MIB

1. Add `src/<name>-mib.c`.  Declare a `struct mib_source` with a `ttl`
   and a `load()`, and a `struct mib_table` or `struct mib_scalars` for
   each table and scalar group, with its `MIB_OID()` and index types.  A
   source that builds on another one names it in `needs`, like the FDB
   source needs the bridge and its ports.
2. In `load()`, read with `data_get()` or `data_action()`, add a row per
   entry with `mib_row_new()`, `mib_row_index_*()`, `mib_set_*()` and
   `mib_row_add()`, set the scalars in `group->row`, and release the
   data.  The `leaf_*()` helpers read a leaf, and `mib_set_leaf()` sets
   a cell only when the leaf is there.  Add the rows of a large table
   in index order.
3. Register the tables and groups from a `<name>_mib_init()` and call
   it from `main()`.
4. List the MIB in `doc/snmp.md` and add its subtree to
   `test/case/snmp/`.

`entity-mib.c` is the shortest example.  A table index of a fixed
length string, like a MAC address, is `ASN_INDEX_FIXED_STR`.


## Gotchas

- The agent is single threaded and answers nothing else while a source
  loads.  The master waits 10 s for an answer, `AGENTX_TIMEOUT`, and a
  read from sysrepo gives up after 8 s.
- When snmpd restarts, mibd finds out at the next ping, up to 15 s
  later, and registers again.
- Each scalar is registered on its own, list them in `ids`.  A group
  registered at its parent OID, e.g. `dot1dBase`, with a table below
  it, `dot1dBasePortTable`, is split around the table and registered
  twice, which the master refuses as a duplicate.
- Finit sends SIGHUP on `initctl reload`.  There is nothing to reload,
  so it is ignored.


## Building and testing

mibd is built by the `mibd` package when net-snmp is.  To see what it
serves on a running system:

```
snmpwalk -v2c -c public 127.0.0.1 .1.3.6.1.2.1.17
```

Run it in the foreground with debug logging, after `initctl stop mibd`:

```
mibd -d
```
