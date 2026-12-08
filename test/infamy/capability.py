"""
What a device under test can actually do.

Tests ask here instead of working it out from sysfs and qdisc dumps
themselves, so a rig whose fabric differs skips with a stated reason
rather than failing a measurement that was never meaningful.
"""


class Port:
    """What one interface of a device under test can do.

    What the port is is read once, over ssh, since it cannot change
    while a test runs.  What the port is currently doing is read every
    time, since the test is what changes it.  An ssh transport is only
    needed for the former.
    """

    def __init__(self, target, name, ssh=None):
        self.target = target
        self.name = name
        self.ssh = ssh
        self._switched = None
        self._driver = None
        self._tx_queues = None
        self._quirks = {}

    @property
    def caps(self):
        """The qos capabilities the port reports, {} when it reports none"""
        data = self.target.get_data(
            f"/ietf-interfaces:interfaces/interface[name='{self.name}']"
            "/infix-interfaces:qos/capabilities")
        iface = next(iter(data["interfaces"]["interface"]), {})
        qos = iface.get("qos") or iface.get("infix-interfaces:qos") or {}
        return qos.get("capabilities", {})

    @property
    def profile(self):
        """The QoS profile the port runs, None when it runs its own settings"""
        data = self.target.get_data(
            f"/ietf-interfaces:interfaces/interface[name='{self.name}']"
            "/infix-interfaces:qos")
        iface = next(iter(data["interfaces"]["interface"]), {}) if data else {}
        qos = iface.get("qos") or iface.get("infix-interfaces:qos") or {}
        return qos.get("active-profile")

    @property
    def switched(self):
        """Whether the port belongs to a switch fabric.

        Such a port forwards most frames without the CPU seeing them, so
        whatever the kernel alone would do to them does not happen.  A
        fabric port carries the chip's id in sysfs.  DSA ports are asked
        a second way because that id reaches them through devlink, which
        has not been confirmed on every generation we run on.
        """
        if self._switched is None:
            out = self.ssh.runsh(
                f"cat /sys/class/net/{self.name}/phys_switch_id 2>/dev/null; echo ---; "
                f"cat /sys/class/net/{self.name}/uevent", retry=True).stdout
            switch_id, _, uevent = out.partition("---")
            self._switched = bool(switch_id.strip()) or "DEVTYPE=dsa" in uevent.split()

        return self._switched

    def _has_quirk(self, quirk):
        """Whether the port has @quirk in the device's interface quirks"""
        if quirk not in self._quirks:
            out = self.ssh.runsh(
                f"/usr/libexec/infix/has-quirk {quirk} {self.name}", retry=True).stdout
            self._quirks[quirk] = out.strip() == "true"

        return self._quirks[quirk]

    @property
    def class_at_ingress(self):
        """Whether the port's switch picks the queue where a frame comes in.

        Such a port takes the traffic class table in its classification:
        its DCB table holds the traffic class of each PCP, and its
        scheduler keeps one class per priority.
        """
        return self._has_quirk("qos-class-at-ingress")

    @property
    def ets_table(self):
        """Whether the port's switch takes the traffic class table as the DCB ETS object.

        The priority to traffic class map of the object then holds the
        table, and the port's scheduler keeps one class per priority.
        """
        return self._has_quirk("qos-ets-table")

    @property
    def queue_counters(self):
        """Whether the port's traffic class counters are counted at its queues.

        They are on a port the kernel serves, and on a switch that counts
        the frames each queue sends.  A switch that counts per priority
        works its traffic class counters out from the table, so they
        cannot show which queue a frame took.
        """
        return not self.switched or self._has_quirk("qos-queue-counters")

    @property
    def driver(self):
        """The driver bound to the port, None when it has no device"""
        if self._driver is None:
            self._driver = self.ssh.runsh(
                f"sed -n 's/^DRIVER=//p' /sys/class/net/{self.name}/device/uevent",
                retry=True).stdout.strip()

        return self._driver or None

    @property
    def tx_queues(self):
        """How many transmit queues the port has"""
        if self._tx_queues is None:
            self._tx_queues = int(self.ssh.runsh(
                f"ls -d /sys/class/net/{self.name}/queues/tx-* | wc -l", retry=True).stdout)

        return self._tx_queues

    @property
    def offload(self):
        """The stages the port currently runs in hardware"""
        return self.caps.get("offload", [])

    @property
    def supported(self):
        """The stages the port's fabric can run, [] when it names none"""
        return self.caps.get("supported-offload", [])

    @property
    def traffic_classes(self):
        """How many traffic classes the port has"""
        return self.caps.get("max-traffic-classes", 8)

    @property
    def trust_orders(self):
        """The classification trust orders the driver accepts, [] for none"""
        return self.caps.get("supported-trust-order", [])

    def offloads(self, stage):
        """Whether the port runs @stage in hardware"""
        return stage in self.offload

    def require_offload(self, test, stage):
        """Skip unless a fabric port can run @stage in hardware

        A port the CPU serves needs no offload: the kernel does the work
        and the measurement means what it says.
        """
        if self.switched and stage not in self.supported:
            test.skip(f"{self.name} forwards in hardware and its driver "
                      f"does not offload {stage}")

    def require_classes(self, test, count):
        """Skip unless the port has at least @count traffic classes"""
        if self.traffic_classes < count:
            test.skip(f"{self.name} has {self.traffic_classes} traffic "
                      f"classes, the test needs {count}")
