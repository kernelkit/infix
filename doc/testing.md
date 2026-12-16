# Regression Testing with Infamy

Infix comes with a test suite that is intended to provide end-to-end
verification of supported features.  Generally speaking, this means that
one or more DUTs are configured over NETCONF or RESTCONF; the resulting
network is then black-box tested by injecting and inspecting network
traffic at various points.

This document is intended to be a practical guide on how to run, develop
and debug tests.  There is a separate document describing the [Test
System Architecture](test-arch.md).

## Modes of Testing

### Virtual Devices

By default, tests are run on a topology made up of virtual Infix nodes
using [Qeneth][]. To run the full regression test suite: build Infix
for `x86_64`:

```
$ make x86_64_defconfig
...
$ make
...
$ make test
...
```

Only x86_64 images can run here.  With an image for another
architecture no virtual node comes up, and every test times out
waiting for its DUTs.  Keep a second output directory for x86_64, see
the [Developer's Guide](developers-guide.md).

### Physical Devices

To run the tests on a preexisting topology from the host's network
namespace, specify the `host` `TEST_MODE`:

```
$ make TEST_MODE=host test
...
```

This is typically used when testing on physical hardware. By default the
topology will be sourced from `/etc/infamy.dot`, but this can be
overwritten by setting the `TOPOLOGY` variable:

```
$ make TEST_MODE=host TOPOLOGY=~/my-topology.dot test
...
```

> [!IMPORTANT]
> Physical devices must be put into *test mode* before running tests.
> See [Test Mode](test-arch.md#test-mode) in the architecture document
> for details.  The short version: log in to the device and run
> `touch /mnt/aux/test-mode && reboot`.

### `make run` Devices

Some tests only require a single DUT.  These can therefore be run
against an Infix image started from `make run`. This requires that the
instance is configured to use TAP networking.

When the instance is running, you can open a separate terminal and run
the subset of the test suite that can be mapped to it:

```
$ make TEST_MODE=run test
...
```

## Interactive Usage

When developing and debugging tests, the overhead of repeatedly
setting up and tearing down the test environment can quickly start to
weigh you down. In these situation, you can start an interactive test
environment:

```
$ make test-sh
Info: Generating topology
Info: Generating node YAML
Info: Generating executables
Info: Launching dut1
Info: Launching dut2
Info: Launching dut3
Info: Launching dut4
11:42:52 infamy0:test #
```

The example above uses the default mode (`qeneth`), but the `host` and
`run` modes also support the `test-sh` target.

It takes a little while to start up, but then we have a shell prompt
inside the container running Infamy.  It's a very limited environment,
but it has enough to easily run single tests, connect to the virtual
devices, and *step* your code.

### Running Subsets of Tests

Each test case is a separate executable, which can be run without
arguments:

```
11:42:53 infamy0:test # ./case/dhcp/client_basic/test.py
```

To run a suite of tests, e.g., only the DHCP client tests, pass the
suite as an argument to [9PM][]:

```
11:42:53 infamy0:test # ./9pm/9pm.py case/dhcp/dhcp_client.yaml
```

To run the suite of all tests:

```
11:42:53 infamy0:test # ./9pm/9pm.py case/all.yaml
```

### Connecting to Infamy

The test system runs in a Docker container, so to get a shell prompt in
*another terminal* you need to connect to that container.  Infamy comes
with a helper script for this:

```
$ ./test/shell
11:42:53 infamy0:test #
```

By default it connect to the latest started Infamy instance.  If you for
some reason run multiple instances of Infamy the `shell` script takes an
optional argument "system", which is the hostname of the container you
want to connect to:

```
$ ./test/shell infamy2
11:42:53 infamy2:test #
```

### Connecting to a DUT

> [!TIP]
> The `console` script uses `telnet` to connect to a port forwarded to
> `localhost` by the Docker container.  To exit Telnet, use Ctrl-] and
> then 'q' followed by enter.  This can be customized in `~/.telnetrc`

All DUTs in a virtual Infamy topology are emulated in Qemu instances
managed by qeneth.  If you want to watch what's happening on one of the
target systems, e.g., tail a log file or run `tcpdump` during the test,
there is another helper script in Infamy for this:

```
$ ./test/console 1
Trying 127.0.0.1...
Connected to 127.0.0.1.

Infix OS — Immutable.Friendly.Secure v23.11.0-226-g0c144da (console)
infix-00-00-00 login: admin
Password:
.-------.
|  . .  | Infix OS — Immutable.Friendly.Secure
|-. v .-| https://www.kernelkit.org
'-'---'-'

Run the command 'cli' for interactive OAM

admin@infix-00-00-00:~$
```

From here we can observe `dut1` freely while running tests.

Like the `shell` script, `console` takes an optional "system" argument
in case you run multiple instances of Infamy:

```
$ ./test/console 1 infamy2
...
```

You can also connect to the console of a DUT from within a `shell`:

```
$ ./test/shell
11:42:54 infamy0:test # qeneth status
11:42:54 infamy0:test # qeneth console dut1
login: admin
password: *****
admin@infix-00-00-00:~$
```

> [!TIP]
> Disconnect from the qeneth console by bringing up the old Telnet
> "menu" using Ctrl-], compared to standard Telnet this is the BusyBox
> version so you press 'e' + enter instead of 'q' to quit.

### Reaching the Web Interface and SSH of a DUT

The web server and SSH server of every DUT with a management port in
the topology can be reached on ports in the container: 9011 and 9021
for `dut1`, 9012 and 9022 for `dut2`, and so on.  `make test-sh` prints
the addresses when the topology starts:

```
$ make test-sh
...
Web on dut1: https://172.17.0.2:9011/
SSH to dut1: ssh -p 9021 admin@172.17.0.2
Web on dut2: https://172.17.0.2:9012/
SSH to dut2: ssh -p 9022 admin@172.17.0.2
```

Use them from a browser or a terminal on the host.  Docker also
publishes the ports on the host itself, run `docker port infamy0 9011`
to see where.

### Reading DUT Logs

When a test fails, the DUTs' logs often show why.  The test environment
saves the logs of all DUTs in test mode in one file per run, see
[DUT Logs](test-arch.md#dut-logs).  Its name is in `$TEST_SYSLOG` inside
the environment:

```
11:42:54 infamy0:test # tail -f $TEST_SYSLOG
```

Filter it on a test, a device, or both:

```
11:42:54 infamy0:test # utils/syslog_split.py -t 0006-test -d dut1 $TEST_SYSLOG
```

After `make test`, the logs of each test and device are also in
`test/.log/last/syslog/<test>/<device>.log`, and packed in
`test/.log/last/logs.tar.gz`.  In CI, download the `dut-syslog`
artifact.

### Support Bundles From Failed Tests

When a test fails, the DUTs are reset before anyone can look at them.
So a failed test first saves the support bundle of each DUT it used.
The bundle has the device's logs, configuration and network state.
The logs mark where the test and each of its steps start, so you can
find the failing step.

`make test` saves them in `test/.log/last/support/<test>/<node>.tar.gz`,
and CI uploads them as the `support-bundles` artifact.  When you run a
test by hand, add `--support-dir` to save them:

```
11:42:54 infamy0:test # ./case/system/hostname/test.py --support-dir /tmp/support
```

All DUTs are collected at once, and collection stops after five
minutes.

### Attaching to MACVLANs

To fully isolate the host's interfaces from one another, many tests
will stack a MACVLAN on an interface, which is then placed in a
separate network namespace.

It is often useful to attach to those namespaces, so that you can
interactively inject traffic into the test setup.

First, connect to the Infamy instance in question:

```
$ ./test/shell
11:43:19 infamy0:test #
```

Then, attach to the MACVLAN namespace by running the `nsenter` helper
script from the test directory, supplying the base interface name as
the first argument:

```
11:43:19 infamy0:test # ./nsenter d1b
11:43:20 infamy0(d1b):test #
```

By default, an interactive shell is started, but you can also supply
another command:

```
11:43:19 infamy0:test # ./nsenter d1b ip -br addr
lo               UNKNOWN        127.0.0.1/8 ::1/128
iface@if7        UP             10.0.0.1/24 fe80::38d0:88ff:fe77:b7cd/64
```

You can now freely debug the network activity of your test and the
responses from the DUT.

### Using the Python Debugger

The built in `breakpoint()` function in Python is very useful when you
want to run a test case to a certain point at which you might want to
interactively inspect either the test's or the device's state.

Simply insert a call to `breakpoint()` at the point of interest in
your test and run it as normal. Once Python executes the call, it will
drop you into the Python debugger:

```
11:42:58 infamy0:test # ./case/dhcp/client_basic/test.py
# Starting (2024-02-10 11:42:59)
# Probing dut1 on port d1a for IPv6LL mgmt address ...
# Connecting to mgmt IP fe80::ff:fe00:0%d1a:830 ...
ok 1 - Initialize
> /home/jocke/src/infix/test/case/dhcp/client_basic/test.py(44)<module>()
(Pdb)
```

At this point you have full access to the test's state, but it is also
an opportunity to inspect the state of the DUTs (e.g. via their
console or over SSH).

It is also possible to run a test under Pdb from the get-go, if you
want to setup breakpoints without modifying the source, or simply step
through the code:

```
11:42:58 infamy0:test # python -m pdb case/dhcp/client_basic/test.py
```

### Deterministic Topology Mappings

By default, mappings from logical to physical topologies are not
stable across test case executions. This can be very frustrating when
debugging a failing test, since logical nodes are suffled around
between phyical nodes. In such cases, supplying a `PYTHONHASHSEED`
variable (set to any 32-bit unsigned integer) when launching the test
environment will make sure that topology mappings are deterministic:

```
$ make PYTHONHASHSEED=0 test-sh
```

If a seed is not supplied, a random value is chosen. This seed is
logged by the `meta/reproducible.py` test case when running a test
suite:

```
$ make test
Info: Generating topology
Info: Generating node YAML
Info: Generating executables
Info: Launching dut1
Info: Launching dut2
Info: Launching dut3
Info: Launching dut4
9PM - Simplicity is the ultimate sophistication

Starting test 0002-reproducible.py
2024-05-03 10:40:30 # Starting (2024-05-03 10:40:30)
2024-05-03 10:40:30 # Specify PYTHONHASHSEED=3773822171 to reproduce this test environment
2024-05-03 10:40:30 ok 1 - $PYTHONHASHSEED is set
2024-05-03 10:40:30 # Exiting (2024-05-03 10:40:30)
2024-05-03 10:40:30 1..1
...
```

This is useful because this value can then be used to rerun a test (or
the whole suite) with identical topology mappings:

```
$ make PYTHONHASHSEED=3773822171 TESTS=case/system/hostname/test.py test
```

### Deterministic Transport Protocol

By default, the communication transport protocol (NETCONF/RESTCONF) is
chosen randomly.  If you supply a `PYTHONHASHSEED` as described above,
you get the same protocol used for that hash.  But if you want to choose
the protocol, add extra arguments to Infamy:

```
$ make INFAMY_EXTRA_ARGS="--transport=restconf" TESTS=case/system/hostname/test.py test
```

or, when running interactively:

```
$ make test-sh
09:08:17 infamy0:test # ./9pm/9pm.py -o"--transport=restconf" case/system/hostname/test.py
```

### Test specification

The test specification is automaticly generated from the test cases,
this puts some constraints on the test cases:

All test cases must be written so that it can be understandable with
only the steps so the result can be reproduced manually.  E.g., instead
of `set ip address on the interface` it should be more human readable,
for example:

```python
test.step("Set IPv4 address on the interface dut:cross")
test.step("Verify the IP address is set on dut:cross")
```

where *dut*, *cross* and the IPv4 address could be found inside the
logical topology for the test.

A few rules follow from this:

 - One action or one check per step, with the concrete values an
   operator needs, e.g., `Verify ping from host:data to 10.0.0.1`
 - Step strings are literal, an f-string with a variable shows up as
   `{var}` in the specification
 - A check hidden in the Python body of a step does not exist for the
   reader, split it into a step of its own
 - Keep explanations of ordering or timeouts out of the test, put them
   in the commit message

Each test case must begin with the test name followed by a empty line
and the description of the test. For example:

```
"""
Set hostname

Verify that it it possible to change hostname
"""
```

The test specifaction can be genererated with:

```
$ make test-spec
...
```

### Node and Link Capabilities

Logical topology files (`topology.dot`) declare what each node and link
*requires*; physical topology files declare what each node and link
*provides*.  When mapping a logical topology to physical hardware, infamy
only assigns a physical node to a logical node when the physical node's
`provides` set is a superset of the logical node's `requires` set.  Tests
are skipped if no matching physical topology can be found.

#### Declaring requirements (logical topology)

```dot
dut [
    requires="infix",
];

host:data -- dut:data [requires="ptp-hwts"]
```

#### Declaring capabilities (physical topology)

```dot
switch1 [
    provides="infix",
];

switch1:eth0 -- switch2:eth0 [provides="ptp-hwts"]
```

#### Node capabilities

| Capability        | Meaning                                                                 |
|-------------------|-------------------------------------------------------------------------|
| `controller`      | Reserved for the host/controller node; never assigned to a DUT          |
| `infix`           | Node runs Infix OS — required by virtually all DUT nodes                |
| `gps`             | Node has a GPS receiver available as a time reference                   |
| `watchdog`        | Node has a hardware watchdog device                                     |

#### Link capabilities

| Capability        | Meaning                                                                 |
|-------------------|-------------------------------------------------------------------------|
| `mgmt`            | Link is a management path (typically coloured grey in diagrams)         |
| `ieee-mc`         | Link carries IEEE multicast traffic (required by LAG and some L2 tests) |
| `link-ctrl copper`| Link supports copper speed/duplex control                               |
| `ptp-hwts`        | Both ends of this link support PTP hardware timestamping (PHC); required for sub-microsecond accuracy |
| `mirrorable`     | The DUT port of this link can mirror to the other ports marked the same way; only needed on a DUT where not every port can |
| `mirrorable-to-cpu` | The DUT port of this link can mirror to the CPU; only needed on a DUT where not every port can |

A capability that only some rigs need to mark goes in the `prefers`
attribute of a logical link instead of `requires`.  It binds only where
the physical topology marks a link between the same two nodes with it.
On a DUT where every port qualifies nothing is marked, and the link
maps to any port.

### Test Development

For adding a new test to the automated regression test suite, it's best
to start by reviewing an existing test case.

All tests are located in the `infix/test/case` repository and are
grouped by the features they verify. For example,
`infix/test/case/services` contains tests for various Infix
services, such as LLDP and mDNS.

While test grouping is flexible, each test should be placed in a
logically relevant category.

When creating a new test group, add it to `infix/test/case/all.yaml`, to
enable it to run as a [subset of the test
suite](#running-subsets-of-tests):

```
- name: "Services"
  suite: services/all.yaml
```

A new test (e.g., lldp_enable_disable) should be added to the
corresponding test group .yaml file, such as
`infix/test/case/services/lldp/all.yaml`:

```
- name: LLDP Enable/Disable
  case: lldp_enable_disable/test.py
```

It is necessary to include the test in
`infix/test/case/services/Readme.adoc` to ensure proper test
specification generation:

```
include::lldp/lldp_enable_disable/Readme.adoc[]
```

Each test case should have its own directory under its group, e.g.,
`infix/test/case/services/lldp`, containing:

- `test.py` - the test script
- `topology.dot` - the logical topology definition.

When the [test specification](#test-specification) is generated,
`topology.svg` and `Readme.adoc` should also be created.

Use `make test-spec` to regenerate them, and commit only the files of
your own test.

Read operational data with specific paths rather than whole subtrees,
NETCONF and RESTCONF do not return the same thing for a whole subtree.

In the virtual topology, Wi-Fi radios with the same index share one
cell: every node's `radio0` hears every other `radio0`, but no `radio1`.
Nodes that should associate must use the same radio index.  Interfaces
get their MAC address from the node, read it back with
`wifi.phys_address()` instead of setting one.  `wifi_ap_station_2dut`
and `wifi_mesh_roaming` are good templates.

[9PM]:    https://github.com/rical/9pm
[Qeneth]: https://github.com/wkz/qeneth
