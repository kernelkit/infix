/* SPDX-License-Identifier: BSD-3-Clause */

#include <ctype.h>
#include <inttypes.h>
#include <stdbool.h>
#include <dirent.h>
#include <jansson.h>
#include <net/if.h>

#include <srx/common.h>
#include <srx/lyx.h>

#include "interfaces.h"

#define NUM_PRIO   8
#define ETS_QUANTUM_UNIT 1514	/* one frame of bytes per percent of share */
#define MAX_TC     8
#define FRAME_OVERHEAD 22	/* Ethernet header, VLAN tag and FCS beyond the MTU */
#define MAX_GATE_ENTRIES 1024	/* where the port names no limit of its own */
#define MAX_MBPS   1000000	/* 1 Tbps, bounds a speed read from the system */
#define NSEC_PER_SEC 1000000000ULL
#define MAX_TRUST   2		/* trusted fields, each a block of a hundred filter prefs */
#define FILTER_VARIANTS 4	/* prefs a block uses, one per protocol matched */
#define PREF_DEFAULT 900	/* catch-all after the trusted fields */

/*
 * IEEE 802.1Q-2022 Table 8-5, recommended priority to traffic class
 * mappings for an ordinary bridge.  Indexed by [num_tc - 1][priority].
 */
static const uint8_t tc_ieee[MAX_TC][NUM_PRIO] = {
	{ 0, 0, 0, 0, 0, 0, 0, 0 },
	{ 0, 0, 0, 0, 1, 1, 1, 1 },
	{ 0, 0, 0, 0, 1, 1, 2, 2 },
	{ 0, 0, 1, 1, 2, 2, 3, 3 },
	{ 0, 0, 1, 1, 2, 2, 3, 4 },
	{ 1, 0, 2, 2, 3, 3, 4, 5 },
	{ 1, 0, 2, 3, 4, 4, 5, 6 },
	{ 1, 0, 2, 3, 4, 5, 6, 7 },
};

/*
 * IEEE 802.1Q-2022 Table 34-1, priority to traffic class with SR
 * classes A (priority 3) and B (priority 2) on the two highest classes.
 */
static const uint8_t tc_ieee_sr[MAX_TC][NUM_PRIO] = {
	{ 0, 0, 0, 0, 0, 0, 0, 0 },
	{ 0, 0, 1, 1, 0, 0, 0, 0 },
	{ 0, 0, 1, 2, 0, 0, 0, 0 },
	{ 0, 0, 2, 3, 1, 1, 1, 1 },
	{ 0, 0, 3, 4, 1, 1, 2, 2 },
	{ 0, 0, 4, 5, 1, 1, 2, 3 },
	{ 0, 0, 5, 6, 1, 2, 3, 4 },
	{ 1, 0, 6, 7, 2, 3, 4, 5 },
};

/* RFC 4594 per-hop-behaviour groups to priority; other codepoints untrusted. */
static const uint8_t dscp_ietf[][2] = {
	{  0, 0 },
	{  8, 1 }, { 10, 1 }, { 12, 1 }, { 14, 1 },
	{ 16, 2 }, { 18, 2 }, { 20, 2 }, { 22, 2 },
	{ 24, 3 }, { 26, 3 }, { 28, 3 }, { 30, 3 },
	{ 32, 4 }, { 34, 4 }, { 36, 4 }, { 38, 4 },
	{ 40, 5 }, { 46, 5 },
	{ 48, 6 },
	{ 56, 7 },
};

/* In rank order: a port lays its classes out shaped, strict, weighted from the top. */
enum tsa {
	TSA_ETS,
	TSA_STRICT,
	TSA_CBS,
};

/* The IEEE 802.1Qbv gate control list, times in nanoseconds. */
struct qos_gates {
	bool     enabled;
	int      num;
	uint32_t *index;
	uint8_t  *mask;
	uint32_t *interval;
	uint64_t cycle;		/* 0 = the sum of the intervals */
	uint32_t extension;
	uint64_t base;
	uint32_t max_sdu[MAX_TC];
};

struct qos_egress {
	int      num_tc;
	uint8_t  map[NUM_PRIO];
	bool     at_ingress;		/* the fabric queues by the dcb app priority */
	bool     ets_table;		/* the fabric takes the table as the DCB ETS object */
	bool     direct;		/* the table is not in the root qdisc, queue[] is 1:1 */
	uint8_t  queue[NUM_PRIO];	/* priority to class as the root qdisc takes it */
	enum tsa algo[MAX_TC];
	uint8_t  bandwidth[MAX_TC];	/* percent, ETS classes only */
	uint64_t idle[MAX_TC];		/* bits/s, CBS classes only */
	uint64_t rate;		/* bits/s, 0 = no egress shaper */
	uint32_t burst;		/* bytes */
	struct qos_gates gates;
};

/*
 * A non-presence container with defaults always exists in the tree; only
 * a leaf, list entry or presence container that is not a default makes
 * it configuration.
 */
static bool qos_is_explicit(struct lyd_node *node)
{
	struct lyd_node *child;

	if (!node || !node->schema)
		return false;

	switch (node->schema->nodetype) {
	case LYS_LEAF:
	case LYS_LEAFLIST:
		return !(node->flags & LYD_DEFAULT);
	case LYS_LIST:
		return true;
	case LYS_CONTAINER:
		if (node->schema->flags & LYS_PRESENCE)
			return true;
		break;
	default:
		break;
	}

	LY_LIST_FOR(lyd_child(node), child)
		if (qos_is_explicit(child))
			return true;

	return false;
}

/* Transmit queues of a port, 0 for one that does not exist yet. */
static int qos_num_txq(const char *ifname)
{
	char path[PATH_MAX];
	struct dirent *d;
	int n = 0;
	DIR *dir;

	snprintf(path, sizeof(path), "/sys/class/net/%s/queues", ifname);
	dir = opendir(path);
	if (!dir)
		return 0;

	while ((d = readdir(dir)))
		if (!strncmp(d->d_name, "tx-", 3))
			n++;
	closedir(dir);

	return n;
}

/*
 * One class per transmit queue, at most eight.  A single queue has no
 * queue structure to respect, so the kernel's eight classes apply.
 * Interfaces that do not exist yet get eight as well.
 */
static int qos_num_tc(const char *ifname)
{
	int n = qos_num_txq(ifname);

	return n > 1 ? MIN(n, MAX_TC) : MAX_TC;
}

/* Physical ports get the defaults; virtual interfaces only on request. */
static bool qos_is_port(const char *ifname)
{
	char path[PATH_MAX];

	snprintf(path, sizeof(path), "/sys/class/net/%s/device", ifname);
	return access(path, F_OK) == 0;
}

/* Switch port behind a DSA conduit: the fabric never sees frames the CPU sends. */
static bool qos_is_dsa(const char *ifname)
{
	char path[PATH_MAX], line[128];
	bool dsa = false;
	FILE *fp;

	snprintf(path, sizeof(path), "/sys/class/net/%s/uevent", ifname);
	fp = fopen(path, "r");
	if (!fp)
		return false;

	while (fgets(line, sizeof(line), fp))
		if (!strcmp(chomp(line), "DEVTYPE=dsa"))
			dsa = true;
	fclose(fp);

	return dsa;
}

static bool qos_list_has(json_t *list, const char *word)
{
	json_t *val;
	size_t i;

	json_array_foreach(list, i, val)
		if (json_is_string(val) && !strcmp(json_string_value(val), word))
			return true;

	return false;
}

/* Whether a quirk list of the port, e.g. qos-offload, holds @word */
static bool qos_quirk_has(const char *ifname, const char *quirk, const char *word)
{
	return qos_list_has(iface_quirk(ifname, quirk), word);
}

/* A numeric quirk of the port, e.g. sched-supported-list-max, or @dflt */
static uint64_t qos_quirk_int(const char *ifname, const char *quirk, uint64_t dflt)
{
	json_t *val = iface_quirk(ifname, quirk);

	return json_is_integer(val) ? (uint64_t)json_integer_value(val) : dflt;
}

/* Whether the port's fabric can run a stage of the pipeline */
static bool qos_offloads(const char *ifname, const char *stage)
{
	return qos_quirk_has(ifname, "qos-offload", stage);
}

/* A fabric port that runs a shaper in software shapes only what the CPU sends */
static void gen_shaper_log(FILE *fp, const char *ifname, const char *stage)
{
	if (!iface_quirk(ifname, "qos-offload") || qos_offloads(ifname, stage))
		return;

	fprintf(fp, "logger -t confd -p user.notice \"%s: %s not offloaded by the switch, "
		"applies only to frames the CPU sends\"\n", ifname, stage);
}

/*
 * A switch fabric queues a frame by the priority dcb app gives it where
 * it comes in, and takes no priority to traffic class table of its own.
 * The table is applied in dcb app instead, see gen_ingress_dcb().
 */
static bool qos_class_at_ingress(const char *ifname)
{
	return iface_has_quirk(ifname, "qos-class-at-ingress");
}

/*
 * A switch fabric keeps the priority and the traffic class of a frame
 * apart, and takes the priority to traffic class table as the IEEE ETS
 * managed object, dcb ets, see gen_ets_table().  A qdisc on such a port
 * only says how the classes are served.
 */
static bool qos_ets_table(const char *ifname)
{
	return iface_has_quirk(ifname, "qos-ets-table");
}

/*
 * A switch fabric that carries only the priority of a frame between its
 * chips writes the PCP from it on every port, so a frame leaves the same
 * whether it crossed a chip or not.
 */
static bool qos_pcp_encoded(const char *ifname)
{
	return iface_has_quirk(ifname, "qos-pcp-encoded");
}

/* The priority each traffic class holds, false when two share a class. */
static bool qos_class_prio(const uint8_t *map, uint8_t *prio)
{
	unsigned int seen = 0;
	int i;

	for (i = 0; i < NUM_PRIO; i++) {
		seen |= 1U << map[i];
		prio[map[i]] = i;
	}

	return seen == (1U << NUM_PRIO) - 1;
}

/* A priority as dcb app takes it: its traffic class on such a fabric, else itself */
static int qos_app_prio(const struct qos_egress *eg, int prio)
{
	return eg->at_ingress ? eg->map[prio] : prio;
}

/* Unknown drivers are not limited: without DCB the order is honoured in software. */
static bool qos_trust_supported(const char *ifname, const char *order)
{
	json_t *orders = iface_quirk(ifname, "qos-trust-order");

	return !orders || qos_list_has(orders, order);
}

static bool qos_has_cbs(const struct qos_egress *eg)
{
	int i;

	for (i = 0; i < MAX_TC; i++)
		if (eg->algo[i] == TSA_CBS)
			return true;

	return false;
}

/* The root qdisc of a port: ets inverts the class numbering, the others queue by it. */
enum qos_root {
	ROOT_ETS,
	ROOT_MQPRIO,
	ROOT_TAPRIO,
};

/*
 * A fabric shapes a queue, not an ets band, so a shaped class needs a
 * root with one queue per class, mqprio, where the fabric takes it; so
 * does a fabric that takes mqprio but not ets.  Gates take taprio in
 * any case.
 */
static enum qos_root qos_root(const char *ifname, const struct qos_egress *eg)
{
	json_t *roots = iface_quirk(ifname, "qos-root-qdisc");

	if (eg->gates.enabled)
		return ROOT_TAPRIO;
	if (qos_list_has(roots, "mqprio") && (qos_has_cbs(eg) || !qos_list_has(roots, "ets")))
		return ROOT_MQPRIO;

	return ROOT_ETS;
}

static enum tsa tsa_from_str(const char *val)
{
	const char *id = strrchr(val, ':');

	id = id ? id + 1 : val;

	if (!strcmp(id, "enhanced-transmission-selection"))
		return TSA_ETS;
	if (!strcmp(id, "credit-based-shaper"))
		return TSA_CBS;

	return TSA_STRICT;
}

/* The trust leaf as dcb apptrust order words, none as an empty order. */
static const char *trust_order(struct lyd_node *ingress)
{
	const char *val = ingress ? lydx_get_cattr(ingress, "trust") : NULL;

	if (!val)
		return "pcp";
	if (!strcmp(val, "dscp-pcp"))
		return "dscp pcp";
	if (!strcmp(val, "pcp-dscp"))
		return "pcp dscp";
	if (!strcmp(val, "none"))
		return "";

	return val;
}

static int qos_parse_egress(struct lyd_node *egress, const char *ifname, struct qos_egress *eg)
{
	struct lyd_node *table, *tc;
	const char *val;
	int i;

	memset(eg, 0, sizeof(*eg));
	eg->num_tc = qos_num_tc(ifname);

	table = egress ? lydx_get_child(egress, "traffic-class-table") : NULL;

	/* Preset, or custom leaves with the ieee preset behind unset ones. */
	val = table ? lydx_get_cattr(table, "preset") : NULL;
	memcpy(eg->map, val && !strcmp(val, "ieee-sr") ? tc_ieee_sr[eg->num_tc - 1]
	       : tc_ieee[eg->num_tc - 1], sizeof(eg->map));
	for (i = 0; i < NUM_PRIO && table; i++) {
		char name[16];

		snprintf(name, sizeof(name), "priority%d", i);
		val = lydx_get_cattr(table, name);
		if (val)
			eg->map[i] = atoi(val);
	}

	eg->at_ingress = qos_class_at_ingress(ifname);
	eg->ets_table = qos_ets_table(ifname);
	eg->direct = eg->at_ingress || eg->ets_table;
	for (i = 0; i < NUM_PRIO; i++)
		eg->queue[i] = eg->direct ? MIN(i, eg->num_tc - 1) : eg->map[i];

	for (i = 0; i < MAX_TC; i++)
		eg->algo[i] = TSA_STRICT;

	if (!egress)
		return 0;

	LYX_LIST_FOR_EACH(lyd_child(egress), tc, "traffic-class") {
		int id = atoi(lydx_get_cattr(tc, "id"));

		if (id < 0 || id >= MAX_TC)
			return -EINVAL;

		val = lydx_get_cattr(tc, "algorithm");
		eg->algo[id] = val ? tsa_from_str(val) : TSA_STRICT;

		val = lydx_get_cattr(tc, "bandwidth");
		if (val)
			eg->bandwidth[id] = strtoul(val, NULL, 10);
	}

	return 0;
}

static void qos_parse_shaper(struct lyd_node *qos, struct qos_egress *eg)
{
	struct lyd_node *shaper = qos ? lydx_get_child(qos, "egress-shaper") : NULL;
	const char *val;

	if (!shaper)
		return;

	val = lydx_get_cattr(shaper, "rate");
	eg->rate = val ? strtoull(val, NULL, 10) : 0;

	/* Ten milliseconds at rate, never below one frame */
	val = lydx_get_cattr(shaper, "burst");
	eg->burst = val ? strtoul(val, NULL, 10) : eg->rate / 8 / 100;
	if (eg->burst < 1518)
		eg->burst = 1518;
}

/* The IEEE 802.1Qav reservations, ieee802-dot1dc-cbsa-if beside qos. */
static void qos_parse_cbsa(struct lyd_node *cif, struct qos_egress *eg)
{
	struct lyd_node *cbsa, *entry;

	cbsa = lydx_get_child(cif, "cbsa");
	if (!cbsa)
		return;

	LYX_LIST_FOR_EACH(lyd_child(cbsa), entry, "cbsa-parameter-table") {
		int tc = atoi(lydx_get_cattr(entry, "traffic-class"));
		const char *val = lydx_get_cattr(entry, "admin-idle-slope");

		if (tc >= 0 && tc < MAX_TC && val)
			eg->idle[tc] = strtoull(val, NULL, 10);
	}
}

static uint64_t qos_get_u64(struct lyd_node *parent, const char *name)
{
	const char *val = parent ? lydx_get_cattr(parent, name) : NULL;

	return val ? strtoull(val, NULL, 10) : 0;
}

/*
 * The IEEE 802.1Qbv schedule, ieee802-dot1dc-sched-if beside qos.  The
 * cycle is a rational number of seconds and the base time a PTP
 * timestamp; both become nanoseconds here.  Entries are kept in index
 * order, whatever order the list arrives in.
 */
static int qos_parse_gates(struct lyd_node *cif, struct qos_gates *gates)
{
	struct lyd_node *table, *list, *entry;
	uint64_t num, den;
	int count = 0;

	table = lydx_get_child(cif, "gate-parameter-table");
	if (!table)
		return 0;

	gates->enabled = lydx_get_bool(table, "gate-enabled");

	num = qos_get_u64(lydx_get_child(table, "admin-cycle-time"), "numerator");
	den = qos_get_u64(lydx_get_child(table, "admin-cycle-time"), "denominator");
	if (num && den)
		gates->cycle = num * NSEC_PER_SEC / den;
	gates->extension = qos_get_u64(table, "admin-cycle-time-extension");

	gates->base = qos_get_u64(lydx_get_child(table, "admin-base-time"), "seconds") * NSEC_PER_SEC
		+ qos_get_u64(lydx_get_child(table, "admin-base-time"), "nanoseconds");

	LYX_LIST_FOR_EACH(lyd_child(table), entry, "queue-max-sdu-table") {
		int tc = atoi(lydx_get_cattr(entry, "traffic-class"));

		if (tc >= 0 && tc < MAX_TC)
			gates->max_sdu[tc] = qos_get_u64(entry, "queue-max-sdu");
	}

	list = lydx_get_child(table, "admin-control-list");
	LYX_LIST_FOR_EACH(lyd_child(list), entry, "gate-control-entry")
		count++;
	if (!count)
		return 0;

	gates->index    = calloc(count, sizeof(gates->index[0]));
	gates->mask     = calloc(count, sizeof(gates->mask[0]));
	gates->interval = calloc(count, sizeof(gates->interval[0]));
	if (!gates->index || !gates->mask || !gates->interval)
		return -ENOMEM;

	LYX_LIST_FOR_EACH(lyd_child(list), entry, "gate-control-entry") {
		uint64_t index = qos_get_u64(entry, "index");
		const char *op = lydx_get_cattr(entry, "operation-name");
		int i;

		if (!op || !strstr(op, "set-gate-states"))
			return -EOPNOTSUPP;

		/* Insert sorted by index */
		for (i = gates->num; i > 0 && gates->index[i - 1] > index; i--)
			;
		memmove(&gates->index[i + 1], &gates->index[i], (gates->num - i) * sizeof(gates->index[0]));
		memmove(&gates->mask[i + 1], &gates->mask[i], (gates->num - i) * sizeof(gates->mask[0]));
		memmove(&gates->interval[i + 1], &gates->interval[i],
			(gates->num - i) * sizeof(gates->interval[0]));
		gates->index[i] = index;
		gates->mask[i] = qos_get_u64(entry, "gate-states-value");
		gates->interval[i] = qos_get_u64(entry, "time-interval-value");
		gates->num++;
	}

	return 0;
}

static void qos_gates_free(struct qos_gates *gates)
{
	free(gates->index);
	free(gates->mask);
	free(gates->interval);
}

/* Total time per cycle that the gate of a class stands open. */
static uint64_t qos_gate_open(const struct qos_gates *gates, int tc)
{
	uint64_t open = 0;
	int i;

	for (i = 0; i < gates->num; i++)
		if (gates->mask[i] & (1 << tc))
			open += gates->interval[i];

	return open;
}

static uint64_t qos_gate_cycle(const struct qos_gates *gates)
{
	uint64_t sum = 0;
	int i;

	if (gates->cycle)
		return gates->cycle;

	for (i = 0; i < gates->num; i++)
		sum += gates->interval[i];

	return sum;
}

/*
 * The node holding a port's ingress and egress: the qos container
 * itself, or the profile it references under /system/qos-profile.
 */
static struct lyd_node *qos_source(struct lyd_node *cif, struct lyd_node *qos)
{
	const char *name = lydx_get_cattr(qos, "profile");

	if (!name)
		return qos;

	return lydx_get_xpathf(cif, "/ietf-system:system/infix-qos:qos-profile[name='%s']", name);
}

static int qos_parse(struct lyd_node *cif, struct lyd_node *src, struct lyd_node *qos,
		     struct qos_egress *eg)
{
	int err;

	err = qos_parse_egress(lydx_get_child(src, "egress"), lydx_get_cattr(cif, "name"), eg);
	if (err)
		return err;

	qos_parse_shaper(qos, eg);
	qos_parse_cbsa(cif, eg);

	return qos_parse_gates(cif, &eg->gates);
}

static long qos_sysfs_long(const char *ifname, const char *attr, long dflt)
{
	char path[PATH_MAX];
	long val = dflt;
	FILE *fp;

	snprintf(path, sizeof(path), "/sys/class/net/%s/%s", ifname, attr);
	fp = fopen(path, "r");
	if (!fp)
		return dflt;
	if (fscanf(fp, "%ld", &val) != 1 || val <= 0)
		val = dflt;
	fclose(fp);

	return val;
}

/* Highest rate the port can link at in Mbps, 0 when it names no link modes. */
static long qos_max_speed(const char *ifname)
{
	long speed, max = 0;
	char line[64];
	FILE *pp;

	pp = popenf("r", "ethtool --json %s 2>/dev/null | "
		    "jq -r '.[0][\"supported-link-modes\"][]?'", ifname);
	if (!pp)
		return 0;
	while (fgets(line, sizeof(line), pp)) {
		speed = strtol(line, NULL, 10);
		if (speed > max)
			max = speed;
	}
	pclose(pp);

	return max;
}

/* Mbps to bits per second, a gigabit for a speed no port links at. */
static uint64_t qos_bps(long mbps)
{
	if (mbps <= 0 || mbps > MAX_MBPS)
		mbps = 1000;

	return (uint64_t)mbps * 1000000;
}

/* The port's highest rate in bits per second, a gigabit when it is virtual. */
static uint64_t qos_port_rate(const char *ifname)
{
	long speed = qos_max_speed(ifname);

	if (!speed)
		speed = qos_sysfs_long(ifname, "speed", 1000);

	return qos_bps(speed);
}

/* Link rate in bits per second, the port's highest while the link is down. */
static uint64_t qos_link_rate(const char *ifname)
{
	long speed = qos_sysfs_long(ifname, "speed", 0);

	return speed ? qos_bps(speed) : qos_port_rate(ifname);
}

/*
 * Turning CBS on takes the algorithm in qos and the reservation in
 * cbsa, so the two are checked against each other here.  Without gates
 * the layout is the one tc ets accepts, strict bands first, with the
 * shaped classes on top as IEEE 802.1Q-2022 34.5 has it.  Gates give
 * each class its own windows, so a scheduled class may sit above them.
 */
static int qos_validate_shapers(sr_session_ctx_t *session, const char *ifname, const char *label,
				struct qos_egress *eg)
{
	enum qos_root root = qos_root(ifname, eg);
	uint64_t link = 0, max;
	enum tsa below = TSA_CBS;
	int i;

	for (i = 0; i < MAX_TC; i++) {
		if (eg->algo[i] == TSA_CBS && !eg->idle[i]) {
			sr_session_set_error_message(session, "%s: traffic class %d: credit-based-"
						     "shaper needs an admin-idle-slope in cbsa",
						     label, i);
			return -EINVAL;
		}
		if (eg->algo[i] != TSA_CBS && eg->idle[i]) {
			sr_session_set_error_message(session, "%s: cbsa traffic class %d has an "
						     "admin-idle-slope but its algorithm is not "
						     "credit-based-shaper", label, i);
			return -EINVAL;
		}
		if (eg->idle[i] && !link)
			link = qos_port_rate(ifname);
		if (eg->idle[i] > link) {
			sr_session_set_error_message(session, "%s: traffic class %d: admin-idle-slope "
						     "%" PRIu64 " exceeds the port's rate %" PRIu64,
						     label, i, eg->idle[i], link);
			return -EINVAL;
		}
		if (eg->algo[i] == TSA_CBS && eg->rate) {
			sr_session_set_error_message(session, "%s: egress-shaper and credit-based "
						     "shaping exclude each other", label);
			return -EINVAL;
		}
	}

	/* Walk from the top: shaped classes, then strict, then weighted, never back. */
	for (i = eg->num_tc - 1; i >= 0 && !eg->gates.enabled; i--) {
		if (eg->algo[i] > below) {
			sr_session_set_error_message(session, "%s: traffic class %d: classes must be "
						     "laid out credit-based-shaper, then strict-"
						     "priority, then weighted, from the top",
						     label, i);
			return -EINVAL;
		}
		if (eg->algo[i] == TSA_ETS && root == ROOT_MQPRIO) {
			sr_session_set_error_message(session, "%s: traffic class %d: enhanced-"
						     "transmission-selection cannot share the port "
						     "with a credit-based shaper, its fabric serves "
						     "shaped queues under strict priority", label, i);
			return -EINVAL;
		}
		below = eg->algo[i];
	}

	if (!eg->gates.enabled)
		return 0;

	/*
	 * Gates: taprio takes the root with nothing above it and has no
	 * weights, and a shaped class earns credit only while its gate is
	 * open, so its slope scaled up to the cycle must still fit the link.
	 */
	if (!eg->gates.num) {
		sr_session_set_error_message(session, "%s: gate-enabled with an empty "
					     "admin-control-list", label);
		return -EINVAL;
	}
	max = qos_quirk_int(ifname, "sched-supported-list-max", MAX_GATE_ENTRIES);
	if ((uint64_t)eg->gates.num > max) {
		sr_session_set_error_message(session, "%s: gate control list has %d entries, "
					     "the port supports %" PRIu64, label,
					     eg->gates.num, max);
		return -EINVAL;
	}
	max = qos_quirk_int(ifname, "sched-supported-cycle-max", UINT64_MAX);
	if (qos_gate_cycle(&eg->gates) > max) {
		sr_session_set_error_message(session, "%s: gate cycle of %" PRIu64 " ns, the "
					     "port supports %" PRIu64, label,
					     qos_gate_cycle(&eg->gates), max);
		return -EINVAL;
	}
	for (i = 0; i < MAX_TC; i++) {
		if (!eg->gates.max_sdu[i] || !qos_offloads(ifname, "time-aware-shaper") ||
		    iface_has_quirk(ifname, "sched-queue-max-sdu"))
			continue;
		sr_session_set_error_message(session, "%s: traffic class %d: queue-max-sdu is "
					     "not supported by this port", label, i);
		return -EINVAL;
	}
	max = qos_quirk_int(ifname, "sched-supported-interval-max", UINT64_MAX);
	if (eg->rate) {
		sr_session_set_error_message(session, "%s: egress-shaper and gate-enabled exclude "
					     "each other", label);
		return -EINVAL;
	}
	for (i = 0; i < eg->gates.num; i++) {
		if (!eg->gates.interval[i]) {
			sr_session_set_error_message(session, "%s: gate-control-entry %u: time-"
						     "interval-value must be above zero", label,
						     eg->gates.index[i]);
			return -EINVAL;
		}
		if (eg->gates.interval[i] > max) {
			sr_session_set_error_message(session, "%s: gate-control-entry %u: time-"
						     "interval-value %u ns, the port supports %"
						     PRIu64, label, eg->gates.index[i],
						     eg->gates.interval[i], max);
			return -EINVAL;
		}
	}
	for (i = 0; i < eg->num_tc; i++) {
		uint64_t open = qos_gate_open(&eg->gates, i);

		if (eg->algo[i] == TSA_ETS) {
			sr_session_set_error_message(session, "%s: traffic class %d: enhanced-"
						     "transmission-selection cannot be gated, "
						     "use strict-priority", label, i);
			return -EINVAL;
		}
		if (eg->algo[i] != TSA_CBS)
			continue;
		if (!open) {
			sr_session_set_error_message(session, "%s: traffic class %d: credit-based-"
						     "shaper on a gate that never opens", label, i);
			return -EINVAL;
		}
		if ((double)eg->idle[i] * qos_gate_cycle(&eg->gates) / open > (double)link) {
			sr_session_set_error_message(session, "%s: traffic class %d: admin-idle-slope "
						     "%" PRIu64 " over the gate's share of the "
						     "cycle exceeds the link rate %" PRIu64,
						     label, i, eg->idle[i], link);
			return -EINVAL;
		}
	}

	if (qos_num_txq(ifname) < eg->num_tc) {
		sr_session_set_error_message(session, "%s: scheduled traffic needs a transmit "
					     "queue per traffic class, port has %d", label,
					     qos_num_txq(ifname));
		return -EINVAL;
	}

	return 0;
}

/*
 * Checks the YANG model cannot express: map values and class ids
 * against the port's class count, the algorithms in use today, and
 * the layout tc ets accepts (strict bands first, i.e. the highest
 * classes).
 */
/* The label names the port, and the profile when the settings come from one */
static int qos_validate_port(sr_session_ctx_t *session, struct lyd_node *cif,
			     struct lyd_node *src, struct lyd_node *qos, const char *label,
			     struct qos_egress *eg)
{
	const char *ifname = lydx_get_cattr(cif, "name");
	struct lyd_node *ingress = lydx_get_child(src, "ingress");
	struct lyd_node *egress, *tc;
	const char *trust;
	int i;

	trust = ingress ? lydx_get_cattr(ingress, "trust") : NULL;
	if (trust && strcmp(trust, "none") && !qos_trust_supported(ifname, trust)) {
		sr_session_set_error_message(session, "%s: trust order %s not supported "
					     "by this port, see qos capabilities", label, trust);
		return -EINVAL;
	}

	egress = lydx_get_child(src, "egress");
	switch (qos_parse(cif, src, qos, eg)) {
	case 0:
		break;
	case -EOPNOTSUPP:
		sr_session_set_error_message(session, "%s: gate-control-entry operation must "
					     "be set-gate-states", label);
		return -EINVAL;
	default:
		sr_session_set_error_message(session, "%s: invalid traffic class table", label);
		return -EINVAL;
	}

	for (i = 0; i < NUM_PRIO; i++) {
		if (eg->map[i] >= eg->num_tc) {
			sr_session_set_error_message(session, "%s: priority%d maps to traffic "
						     "class %d, port has %d classes", label, i,
						     eg->map[i], eg->num_tc);
			return -EINVAL;
		}
	}

	if (!egress)
		return 0;

	LYX_LIST_FOR_EACH(lyd_child(egress), tc, "traffic-class") {
		int id = atoi(lydx_get_cattr(tc, "id"));

		if (id >= eg->num_tc) {
			sr_session_set_error_message(session, "%s: traffic class %d, port has "
						     "%d classes", label, id, eg->num_tc);
			return -EINVAL;
		}
	}

	return qos_validate_shapers(session, ifname, label, eg);
}

static int qos_validate(sr_session_ctx_t *session, struct lyd_node *cif, struct lyd_node *src,
			struct lyd_node *qos, const char *label)
{
	struct qos_egress eg = { 0 };
	int err;

	err = qos_validate_port(session, cif, src, qos, label, &eg);
	qos_gates_free(&eg.gates);

	return err;
}

enum trust {
	TRUST_PCP,
	TRUST_DSCP,
};

struct qos_ingress {
	const char *order;
	int        nfields;
	enum trust field[MAX_TRUST];
	int        dflt;
	int8_t     pcp[NUM_PRIO][2];	/* [pcp][dei] to priority, -1 unset */
	int8_t     dscp[64];		/* to priority, -1 untrusted */
};

static void qos_parse_ingress(struct lyd_node *ingress, struct qos_ingress *in)
{
	struct lyd_node *map, *entry;
	const char *val, *preset, *word;
	int i;

	memset(in, 0, sizeof(*in));
	memset(in->pcp, -1, sizeof(in->pcp));
	memset(in->dscp, -1, sizeof(in->dscp));

	in->order = trust_order(ingress);
	for (word = in->order; *word; word = *word == ' ' ? word + 1 : word) {
		in->field[in->nfields++] = strncmp(word, "pcp", 3) ? TRUST_DSCP : TRUST_PCP;
		word += strcspn(word, " ");
	}

	if (ingress) {
		val = lydx_get_cattr(ingress, "default-priority");
		in->dflt = val ? atoi(val) : 0;
	}

	/* The one preset is the 802.1Q default decoding, PCP n to priority n. */
	map = ingress ? lydx_get_child(ingress, "pcp-map") : NULL;
	if (!map || !lydx_get_child(map, "entry")) {
		for (i = 0; i < NUM_PRIO; i++)
			in->pcp[i][0] = in->pcp[i][1] = i;
	} else {
		LYX_LIST_FOR_EACH(lyd_child(map), entry, "entry") {
			int pcp = atoi(lydx_get_cattr(entry, "pcp"));
			int dei = lydx_get_bool(entry, "dei") ? 1 : 0;

			in->pcp[pcp][dei] = atoi(lydx_get_cattr(entry, "priority"));
		}
	}

	map = ingress ? lydx_get_child(ingress, "dscp-map") : NULL;
	if (!map || !lydx_get_child(map, "entry")) {
		preset = map ? lydx_get_cattr(map, "preset") : NULL;
		if (preset && !strcmp(preset, "msb")) {
			for (i = 0; i < 64; i++)
				in->dscp[i] = i >> 3;
		} else {
			for (i = 0; i < (int)NELEMS(dscp_ietf); i++)
				in->dscp[dscp_ietf[i][0]] = dscp_ietf[i][1];
		}
	} else {
		LYX_LIST_FOR_EACH(lyd_child(map), entry, "entry") {
			if (!lydx_get_bool(entry, "trusted"))
				continue;

			in->dscp[atoi(lydx_get_cattr(entry, "dscp"))] =
				atoi(lydx_get_cattr(entry, "priority"));
		}
	}
}

/*
 * One DCB APP table per port, the trust order as dcb apptrust.  Drivers
 * without the operations fail the calls; app_err then selects the
 * software path below.  On a port that queues by the dcb app priority,
 * each priority is written as its traffic class.
 */
static void gen_ingress_dcb(FILE *fp, const char *ifname, const struct qos_ingress *in,
			    const struct qos_egress *eg)
{
	int i, dei, n;

	if (eg->at_ingress)
		fputs("# The switch queues a frame by its dcb app priority, so the traffic\n"
		      "# class table is applied here: PCP or DSCP to priority to traffic class.\n", fp);

	fputs("trust_err=0 app_err=0 rewr_err=0\n", fp);
	fprintf(fp, "dcb apptrust set dev %s order %s 2>/dev/null || trust_err=1\n", ifname, in->order);
	fprintf(fp, "dcb app flush dev %s default-prio pcp-prio dscp-prio 2>/dev/null || app_err=1\n",
		ifname);
	fprintf(fp, "dcb app add dev %s", ifname);

	for (i = 0, n = 0; i < NUM_PRIO; i++)
		for (dei = 0; dei < 2; dei++)
			if (in->pcp[i][dei] >= 0)
				fprintf(fp, "%s %d%s:%d", n++ ? "" : " pcp-prio", i,
					dei ? "de" : "nd", qos_app_prio(eg, in->pcp[i][dei]));

	for (i = 0, n = 0; i < 64; i++)
		if (in->dscp[i] >= 0)
			fprintf(fp, "%s %d:%d", n++ ? "" : " dscp-prio", i,
				qos_app_prio(eg, in->dscp[i]));

	/* default-prio takes every following word as a priority, so it goes last */
	fprintf(fp, " default-prio %d 2>/dev/null || app_err=1\n", qos_app_prio(eg, in->dflt));
}

/*
 * Software classification: tc flower on a clsact ingress, one block of
 * rules per trusted field in trust order, then a catch-all for the
 * default priority.  First match wins.  flower cannot match DEI, so the
 * DEI 0 entry is used for both.  Tagged IP needs its own rules since the
 * DSCP then sits behind the VLAN header, and a pref holds one protocol,
 * so each variant gets its own.  A hundred rules per port is normal, so
 * they go through one tc batch rather than one process each.
 */
static void gen_ingress_flower(FILE *fp, const char *ifname, const struct qos_ingress *in)
{
	static const char *ipproto[FILTER_VARIANTS] = {
		"protocol ip flower skip_hw",
		"protocol ipv6 flower skip_hw",
		"protocol 802.1Q flower skip_hw vlan_ethtype ip",
		"protocol 802.1Q flower skip_hw vlan_ethtype ipv6",
	};
	int f, i, p, pref = 100;

	fputs("tc -force -batch - <<EOF\n", fp);
	fprintf(fp, "qdisc replace dev %s clsact\n", ifname);

	for (f = 0; f < in->nfields; f++, pref += 100) {
		if (in->field[f] == TRUST_PCP) {
			for (i = 0; i < NUM_PRIO; i++) {
				int prio = in->pcp[i][0] >= 0 ? in->pcp[i][0] : in->pcp[i][1];

				if (prio < 0)
					continue;
				fprintf(fp, "filter add dev %s ingress pref %d protocol 802.1Q "
					"flower skip_hw vlan_prio %d action skbedit priority %d\n",
					ifname, pref, i, prio);
			}
			continue;
		}

		for (i = 0; i < 64; i++) {
			if (in->dscp[i] < 0)
				continue;
			for (p = 0; p < (int)NELEMS(ipproto); p++)
				fprintf(fp, "filter add dev %s ingress pref %d %s ip_tos 0x%02x/0xfc "
					"action skbedit priority %d\n", ifname, pref + p, ipproto[p],
					i << 2, in->dscp[i]);
		}
	}

	fprintf(fp, "filter add dev %s ingress pref %d matchall skip_hw action skbedit priority %d\n",
		ifname, PREF_DEFAULT, in->dflt);
	fputs("EOF\n", fp);
}

static void gen_ingress(FILE *fp, const char *ifname, struct lyd_node *ingress,
			const struct qos_egress *eg)
{
	struct qos_ingress in;

	qos_parse_ingress(ingress, &in);
	gen_ingress_dcb(fp, ifname, &in, eg);

	fputs("if [ $app_err -ne 0 ]; then\n", fp);
	gen_ingress_flower(fp, ifname, &in);
	fputs("fi\n", fp);
}

/*
 * Software DSCP remarking: tc basic filters on the egress side matching
 * the skb priority and the frame's ethertype, rewriting the DS field
 * with pedit and fixing the IPv4 header checksum.  Tagged frames carry
 * the ethertype behind the tag when the NIC has no VLAN offload, hence
 * the second pair of rules.  PCP has no software counterpart: act_vlan
 * cannot change the priority without also setting the VLAN ID.
 */
static void gen_remark_pedit(FILE *fp, const char *ifname)
{
	static const struct {
		const char *match;
		const char *munge;
		const char *csum;
	} variants[FILTER_VARIANTS] = {
		{ "cmp(u16 at 12 layer link eq 0x0800)", "ip dsfield", " pipe action csum ip" },
		{ "cmp(u16 at 12 layer link eq 0x86dd)", "ip6 traffic_class", "" },
		{ "cmp(u16 at 12 layer link eq 0x8100) and cmp(u16 at 16 layer link eq 0x0800)",
		  "ip dsfield", " pipe action csum ip" },
		{ "cmp(u16 at 12 layer link eq 0x8100) and cmp(u16 at 16 layer link eq 0x86dd)",
		  "ip6 traffic_class", "" },
	};
	int i, v;

	fputs("tc -force -batch - <<EOF\n", fp);
	fprintf(fp, "qdisc replace dev %s clsact\n", ifname);
	for (i = 0; i < NUM_PRIO; i++)
		for (v = 0; v < (int)NELEMS(variants); v++)
			fprintf(fp, "filter add dev %s egress pref %d protocol all basic match %s "
				"and meta(priority eq %d) action pedit ex munge %s set 0x%02x retain 0xfc%s\n",
				ifname, 100 + v, variants[v].match, i, variants[v].munge, i << 5,
				variants[v].csum);
	fputs("EOF\n", fp);
}

/*
 * Same DCB table as ingress, in the other direction.  prio-pcp takes
 * one entry per DEI value; both map priority to PCP 1:1 since nothing
 * assigns a drop precedence yet.  prio-dscp uses the class selector
 * codepoints, CS0 to CS7.
 *
 * On a port that queues by the dcb app priority the table is keyed by
 * traffic class and gives the priority behind it.  Such a port writes
 * the PCP of every frame it sends tagged, so the PCP entries are there
 * with or without remark pcp: a frame then leaves with its priority,
 * where it would otherwise leave with its traffic class.  A table with
 * two priorities on one class has no way back, so nothing is rewritten
 * for it.
 */
static void gen_remark(FILE *fp, const char *ifname, struct lyd_node *remark,
		       const struct qos_egress *eg)
{
	uint8_t prio[NUM_PRIO] = { 0, 1, 2, 3, 4, 5, 6, 7 };
	bool unique = !eg->at_ingress || qos_class_prio(eg->map, prio);
	const char *pcp, *dscp;
	int i;

	pcp  = remark ? lydx_get_cattr(remark, "pcp") : NULL;
	dscp = remark ? lydx_get_cattr(remark, "dscp") : NULL;

	if (!qos_offloads(ifname, "remarking")) {
		fputs("rewr_err=1\n", fp);
	} else {
		fprintf(fp, "dcb rewr flush dev %s prio-pcp prio-dscp 2>/dev/null || rewr_err=1\n", ifname);
		/* One code point per priority, a DEI 1 entry would replace the DEI 0 one */
		if (!unique) {
			if (qos_is_explicit(remark))
				fprintf(fp, "logger -t confd -p user.notice \"%s: priorities share a "
					"traffic class, forwarded frames are not remarked\"\n", ifname);
		} else if (eg->at_ingress || qos_pcp_encoded(ifname) ||
			   (pcp && !strcmp(pcp, "from-priority"))) {
			if (eg->at_ingress)
				fputs("# dcb app gave each frame its traffic class as priority; map the\n"
				      "# class back, so a tagged frame leaves with its priority as PCP.\n", fp);
			fprintf(fp, "dcb rewr add dev %s prio-pcp", ifname);
			for (i = 0; i < NUM_PRIO; i++)
				fprintf(fp, " %d:%dnd", i, prio[i]);
			fputs(" 2>/dev/null || rewr_err=1\n", fp);
		}
		if (unique && dscp && !strcmp(dscp, "from-priority")) {
			fprintf(fp, "dcb rewr add dev %s prio-dscp", ifname);
			for (i = 0; i < NUM_PRIO; i++)
				fprintf(fp, " %d:%d", i, prio[i] << 3);
			fputs(" 2>/dev/null || rewr_err=1\n", fp);
		}
	}

	/*
	 * On a DSA switch the hardware tables only see forwarded frames;
	 * frames the CPU sends are injected past them, so those are
	 * remarked by the kernel on the port's egress as well.
	 */
	if (dscp && !strcmp(dscp, "from-priority")) {
		bool dsa = qos_is_dsa(ifname);

		if (!dsa)
			fputs("if [ $rewr_err -ne 0 ]; then\n", fp);
		gen_remark_pedit(fp, ifname);
		if (!dsa)
			fputs("fi\n", fp);
	}
}

/*
 * Only settings the user configured are reported; the defaults are
 * applied on every port with a qos container and would flood the log
 * on hardware without DCB.  Software classification honours the trust
 * order itself, so trust_err only matters when the DCB table was taken.
 */
static void gen_dcb_log(FILE *fp, const char *ifname, struct lyd_node *ingress,
			struct lyd_node *remark)
{
	if (qos_is_explicit(ingress)) {
		fprintf(fp, "[ $app_err -eq 0 ] || logger -t confd -p user.notice "
			"\"%s: no DCB support in driver, classifying in software\"\n", ifname);
		fprintf(fp, "[ $trust_err -eq 0 ] || [ $app_err -ne 0 ] || logger -t confd -p user.notice "
			"\"%s: dcb apptrust unsupported by driver, trust order not applied\"\n",
			ifname);
	}

	if (qos_is_explicit(remark)) {
		const char *pcp = lydx_get_cattr(remark, "pcp");

		fprintf(fp, "[ $rewr_err -eq 0 ] || logger -t confd -p user.notice "
			"\"%s: no DCB rewrite support in driver, remarking DSCP in software\"\n",
			ifname);
		if (pcp && !strcmp(pcp, "from-priority"))
			fprintf(fp, "[ $rewr_err -eq 0 ] || logger -t confd -p user.notice "
				"\"%s: PCP remarking needs driver support, not applied\"\n", ifname);
	}
}

/*
 * One cbs child per shaped class, on its band.  The operator gives the
 * idle slope; the send slope and the credits follow IEEE 802.1Q-2022
 * Annex L from it and the link rate, with one maximum frame as the
 * interfering burst.  tc takes the slopes in kbps.  The shaper is
 * offloaded where the fabric runs it, and is the real thing in software
 * elsewhere.
 */
static void gen_cbs(FILE *fp, const char *ifname, struct qos_egress *eg, int handle,
		    bool by_queue)
{
	uint64_t link = qos_link_rate(ifname) / 1000;
	long frame = qos_sysfs_long(ifname, "mtu", 1500) + FRAME_OVERHEAD;
	bool offload = qos_offloads(ifname, "credit-based-shaper");
	int tc;

	for (tc = 0; tc < eg->num_tc; tc++) {
		uint64_t bps, idle, send;
		int band;

		if (eg->algo[tc] != TSA_CBS)
			continue;

		/*
		 * A gated class earns credit only while its gate is open, so
		 * the slope is scaled by the cycle over the open time to keep
		 * the reservation, IEEE 802.1Q-2022 8.6.8.2.  A queue root
		 * numbers its classes as the standard does, ets inverts them.
		 */
		bps = eg->idle[tc];
		if (eg->gates.enabled) {
			uint64_t cycle = qos_gate_cycle(&eg->gates);
			uint64_t open = qos_gate_open(&eg->gates, tc);

			if (open)
				bps = bps / open * cycle + bps % open * cycle / open;
		}
		idle = (bps + 999) / 1000;
		band = by_queue ? tc + 1 : eg->num_tc - tc;
		send = link > idle ? link - idle : 0;
		fprintf(fp, "qdisc replace dev %s parent %d:%d handle %d: cbs idleslope %" PRIu64
			" sendslope -%" PRIu64 " hicredit %" PRIu64 " locredit -%" PRIu64
			" offload %d\n", ifname, handle, band, 0x10 + tc, idle, send,
			(frame * idle + link / 2) / link, (frame * send + link / 2) / link, offload);
	}
}

/* One class per queue in standard numbering, as mqprio and taprio take it */
static void gen_queue_map(FILE *fp, const struct qos_egress *eg)
{
	int i;

	fprintf(fp, " num_tc %d map", eg->num_tc);
	for (i = 0; i < NUM_PRIO; i++)
		fprintf(fp, " %d", eg->queue[i]);
	fputs(" queues", fp);
	for (i = 0; i < eg->num_tc; i++)
		fprintf(fp, " 1@%d", i);
}

/*
 * A root for a fabric that shapes queues: the classes on their queues,
 * served under strict priority by the hardware, the shapers below.
 */
static void gen_mqprio(FILE *fp, const char *ifname, struct qos_egress *eg)
{
	fprintf(fp, "qdisc replace dev %s root handle 1: mqprio", ifname);
	gen_queue_map(fp, eg);
	fputs(" hw 1\n", fp);
}

/*
 * The gate control list as a taprio root: one class per queue in
 * standard numbering, the gate masks and intervals as given, offloaded
 * where the fabric runs it and against TAI in software elsewhere.
 */
static void gen_taprio(FILE *fp, const char *ifname, struct qos_egress *eg)
{
	struct qos_gates *gates = &eg->gates;
	int i;

	fprintf(fp, "qdisc replace dev %s root handle 1: taprio", ifname);
	gen_queue_map(fp, eg);
	fprintf(fp, " base-time %" PRIu64, gates->base);
	if (gates->cycle)
		fprintf(fp, " cycle-time %" PRIu64, gates->cycle);
	if (gates->extension)
		fprintf(fp, " cycle-time-extension %u", gates->extension);
	for (i = 0; i < gates->num; i++)
		fprintf(fp, " sched-entry S %02x %u", gates->mask[i], gates->interval[i]);
	for (i = 0; i < eg->num_tc && !gates->max_sdu[i]; i++)
		;
	if (i < eg->num_tc) {
		fputs(" max-sdu", fp);
		for (i = 0; i < eg->num_tc; i++)
			fprintf(fp, " %u", gates->max_sdu[i]);
	}
	fputs(qos_offloads(ifname, "time-aware-shaper") ? " flags 0x2\n" : " clockid CLOCK_TAI\n", fp);
}

/*
 * tc ets carries the whole layout, and a driver that offloads it says
 * so in the qdisc: band 0 is dequeued first, so class N-1 is band 0,
 * strict bands come first, and quanta are listed for the weighted
 * bands in band order, one frame per percent of share so no band gets
 * less than a frame of credit per round.
 */
static void gen_ets(FILE *fp, const char *ifname, struct qos_egress *eg, const char *attach)
{
	int i, nstrict = 0;

	for (i = eg->num_tc - 1; i >= 0 && eg->algo[i] != TSA_ETS; i--)
		nstrict++;

	fprintf(fp, "qdisc add dev %s %s ets bands %d strict %d", ifname, attach, eg->num_tc, nstrict);
	if (nstrict < eg->num_tc) {
		fputs(" quanta", fp);
		for (i = eg->num_tc - 1 - nstrict; i >= 0; i--)
			fprintf(fp, " %u", eg->bandwidth[i] * ETS_QUANTUM_UNIT);
	}
	fputs(" priomap", fp);
	for (i = 0; i < NUM_PRIO; i++)
		fprintf(fp, " %d", eg->num_tc - 1 - eg->queue[i]);
	fputc('\n', fp);
}

/*
 * The priority to traffic class table as the IEEE ETS managed object.
 * Only its map is used; transmission selection is set up by the qdisc.
 */
static void gen_ets_table(FILE *fp, const char *ifname, const struct qos_egress *eg)
{
	int i;

	fprintf(fp, "dcb ets set dev %s prio-tc", ifname);
	for (i = 0; i < NUM_PRIO; i++)
		fprintf(fp, " %d:%d", i, eg->map[i]);
	fprintf(fp, " || logger -t confd -p user.err \"%s: failed setting the traffic class table\"\n",
		ifname);
}

static void gen_egress(FILE *fp, const char *ifname, struct qos_egress *eg)
{
	const char *attach = "root handle 1:";
	int handle = 1;

	fprintf(fp, "tc qdisc del dev %s root 2>/dev/null\n", ifname);
	if (!eg->rate && eg->num_tc < 2)
		return;

	fputs("tc -force -batch - <<EOF\n", fp);

	/*
	 * The egress shaper is one bucket on the whole port, so it takes
	 * the root and the scheduler hangs below it.
	 */
	if (eg->rate) {
		fprintf(fp, "qdisc add dev %s root handle 1: tbf rate %" PRIu64 "bit burst %u"
			" latency 100ms\n", ifname, eg->rate, eg->burst);
		attach = "parent 1:1 handle 2:";
		handle = 2;
	}

	if (eg->num_tc >= 2) {
		enum qos_root root = qos_root(ifname, eg);

		switch (root) {
		case ROOT_TAPRIO:
			gen_taprio(fp, ifname, eg);
			break;
		case ROOT_MQPRIO:
			gen_mqprio(fp, ifname, eg);
			break;
		case ROOT_ETS:
			gen_ets(fp, ifname, eg, attach);
			break;
		}
		gen_cbs(fp, ifname, eg, handle, root != ROOT_ETS);
	}
	fputs("EOF\n", fp);

	if (eg->gates.enabled)
		gen_shaper_log(fp, ifname, "time-aware-shaper");
	if (qos_has_cbs(eg))
		gen_shaper_log(fp, ifname, "credit-based-shaper");
}

/*
 * Remove the filters of gen_ingress_flower() and gen_remark_pedit().
 * The qdisc stays, it may hold filters that are not ours.
 */
static void gen_filter_flush(FILE *fp, const char *ifname)
{
	int f, p;

	fputs("tc -force -batch - 2>/dev/null <<EOF\n", fp);
	for (f = 1; f <= MAX_TRUST; f++)
		for (p = 0; p < FILTER_VARIANTS; p++)
			fprintf(fp, "filter del dev %s ingress pref %d\n", ifname, f * 100 + p);
	fprintf(fp, "filter del dev %s ingress pref %d\n", ifname, PREF_DEFAULT);
	for (p = 0; p < FILTER_VARIANTS; p++)
		fprintf(fp, "filter del dev %s egress pref %d\n", ifname, 100 + p);
	fputs("EOF\n", fp);
}

static int gen_reset(struct dagger *net, const char *ifname)
{
	FILE *fp;

	fp = dagger_fopen_net_init(net, ifname, NETDAG_INIT_POST, "qos.sh");
	if (!fp)
		return -EIO;

	fputs("tc -force -batch - 2>/dev/null <<EOF\n", fp);
	fprintf(fp, "qdisc del dev %s root\n", ifname);
	fputs("EOF\n", fp);
	gen_filter_flush(fp, ifname);
	fputs("dcb -f -b - 2>/dev/null <<EOF\n", fp);
	fprintf(fp, "app flush dev %s default-prio pcp-prio dscp-prio\n", ifname);
	fprintf(fp, "rewr flush dev %s prio-pcp prio-dscp\n", ifname);
	fprintf(fp, "apptrust set dev %s order\n", ifname);
	fputs("EOF\n", fp);
	fprintf(fp, "rm -f /run/qos/%s\n", ifname);
	fputs("exit 0\n", fp);
	fclose(fp);

	return 0;
}

/*
 * Whether a diff subtree carries a change to configuration.  A leaf
 * going back to its default shows up flagged default with the old value
 * in metadata, which lydx_get_diff() reads; a deleted list entry or
 * presence container always counts.
 */
/*
 * A port put on, taken off, or moved between profiles.  A profile edit
 * adds the port's profile leaf to the diff as well, with its value
 * unchanged; that is handled from the profile's own diff.
 */
static bool qos_profile_switched(struct lyd_node *dqos)
{
	struct lyd_node *leaf = lydx_get_child(dqos, "profile");
	struct lydx_diff nd;

	if (!leaf || !lydx_get_diff(leaf, &nd))
		return false;

	return !nd.old || !nd.new || strcmp(nd.old, nd.new);
}

static bool qos_has_change(struct lyd_node *node)
{
	struct lyd_node *child;
	struct lydx_diff nd;

	if (!node || !node->schema)
		return false;

	switch (node->schema->nodetype) {
	case LYS_LEAF:
	case LYS_LEAFLIST:
		return lydx_get_diff(node, &nd);
	case LYS_LIST:
		return true;
	case LYS_CONTAINER:
		if (node->schema->flags & LYS_PRESENCE)
			return true;
		break;
	default:
		break;
	}

	LY_LIST_FOR(lyd_child(node), child)
		if (qos_has_change(child))
			return true;

	return false;
}

int netdag_gen_qos(sr_session_ctx_t *session, struct dagger *net, struct lyd_node *cif,
		   struct lyd_node *dif)
{
	const char *ifname = lydx_get_cattr(cif, "name");
	struct lyd_node *qos, *dqos, *src, *dsrc, *ingress, *remark;
	struct lyd_node *cbsa = lydx_get_child(cif, "cbsa");
	struct lyd_node *dcbsa = lydx_get_child(dif, "cbsa");
	struct lyd_node *gates = lydx_get_child(cif, "gate-parameter-table");
	struct lyd_node *dgates = lydx_get_child(dif, "gate-parameter-table");
	char label[IFNAMSIZ + 80];
	struct qos_egress eg = { 0 };
	const char *profile;
	FILE *fp;
	int err;

	qos  = lydx_get_child(cif, "qos");
	dqos = lydx_get_child(dif, "qos");

	/*
	 * The defaults are a complete pipeline and apply on every
	 * physical port, at creation and whenever qos or the shapers
	 * beside it change.  Virtual interfaces get one only when
	 * configured; removing it there resets the interface.
	 */
	if (!qos_has_change(dqos) && !qos_has_change(dcbsa) && !qos_has_change(dgates) &&
	    lydx_get_op(dif) != LYDX_OP_CREATE)
		return 0;

	if (!qos_is_explicit(qos) && !qos_is_explicit(cbsa) && !qos_is_explicit(gates) &&
	    !qos_is_port(ifname)) {
		if (qos_has_change(dqos) || qos_has_change(dcbsa) || qos_has_change(dgates))
			return gen_reset(net, ifname);
		return 0;
	}

	/* The settings a port runs are its own or its profile's, and so is their diff */
	profile = lydx_get_cattr(qos, "profile");
	src = qos_source(cif, qos);
	if (profile) {
		dsrc = lydx_get_xpathf(dif, "/ietf-system:system/infix-qos:qos-profile[name='%s']", profile);
		snprintf(label, sizeof(label), "%s (profile %s)", ifname, profile);
	} else {
		dsrc = dqos;
		snprintf(label, sizeof(label), "%s", ifname);
	}

	err = qos_validate(session, cif, src, qos, label);
	if (err)
		return err;

	err = qos_parse(cif, src, qos, &eg);
	if (!err) {
		fp = dagger_fopen_net_init(net, ifname, NETDAG_INIT_POST, "qos.sh");
		if (!fp)
			err = -EIO;
	}
	if (err) {
		qos_gates_free(&eg.gates);
		return err;
	}

	ingress = lydx_get_child(src, "ingress");
	remark  = lydx_get_descendant(lyd_child(src), "egress", "remark", NULL);

	gen_filter_flush(fp, ifname);
	gen_ingress(fp, ifname, ingress, &eg);
	gen_remark(fp, ifname, remark, &eg);
	if (eg.ets_table)
		gen_ets_table(fp, ifname, &eg);
	gen_dcb_log(fp, ifname, ingress, remark);

	/* The profile in use, read back as operational state */
	if (profile)
		fprintf(fp, "mkdir -p /run/qos && echo %s > /run/qos/%s\n", profile, ifname);
	else
		fprintf(fp, "rm -f /run/qos/%s\n", ifname);

	/*
	 * Replacing the root qdisc reprograms the port's queues, which on
	 * offloading hardware drops traffic for a moment.  Only do it when
	 * the traffic classes changed, not for an ingress or remark edit.
	 */
	if (lydx_get_op(dif) == LYDX_OP_CREATE || qos_profile_switched(dqos) ||
	    (!eg.direct && qos_has_change(lydx_get_descendant(lyd_child(dsrc), "egress",
							      "traffic-class-table", NULL))) ||
	    qos_has_change(lydx_get_descendant(lyd_child(dsrc), "egress", "traffic-class", NULL)) ||
	    qos_has_change(lydx_get_child(dqos, "egress-shaper")) ||
	    qos_has_change(dcbsa) || qos_has_change(dgates))
		gen_egress(fp, ifname, &eg);
	fclose(fp);
	qos_gates_free(&eg.gates);

	return 0;
}

/* One traffic class of the get-statistics output, a counter left out when negative */
static void qos_stats_class(struct lyd_node *output, int tc, json_int_t frames,
			    json_int_t octets, json_int_t discards)
{
	static const char *leaf[] = { "out-frames", "out-octets", "out-discards" };
	json_int_t val[] = { frames, octets, discards };
	struct lyd_node *node;
	char buf[32];
	size_t i;

	snprintf(buf, sizeof(buf), "%d", tc);
	if (lyd_new_list(output, NULL, "traffic-class", LYD_NEW_VAL_OUTPUT, &node, buf))
		return;

	for (i = 0; i < NELEMS(leaf); i++) {
		if (val[i] < 0)
			continue;

		snprintf(buf, sizeof(buf), "%" JSON_INTEGER_FORMAT, val[i]);
		lyd_new_term(node, NULL, leaf[i], buf, LYD_NEW_VAL_OUTPUT, NULL);
	}
}

/*
 * Add up the frame counters a driver lists in ethtool -S as @prefix
 * followed by a digit, into @count by that digit.
 */
static bool qos_stats_ethtool(const char *ifname, const char *prefix, json_int_t *count)
{
	size_t len = strlen(prefix);
	bool found = false;
	char line[128];
	FILE *pp;

	pp = popenf("re", "ethtool -S %s 2>/dev/null", ifname);
	if (!pp)
		return false;

	while (fgets(line, sizeof(line), pp)) {
		char *name = line + strspn(line, " \t");
		unsigned int n;

		if (strncmp(name, prefix, len) || !isdigit(name[len]) || name[len + 1] != ':')
			continue;

		n = name[len] - '0';
		if (n >= MAX_TC)
			continue;

		count[n] += strtoll(&name[len + 2], NULL, 10);
		found = true;
	}
	pclose(pp);

	return found;
}

/* The traffic class of each priority the port runs, from its ETS object, into @map */
static void qos_stats_table(const char *ifname, uint8_t *map)
{
	char word[16];
	int prio, tc;
	FILE *pp;

	pp = popenf("re", "dcb ets show dev %s prio-tc 2>/dev/null", ifname);
	if (!pp)
		return;

	while (fscanf(pp, "%15s", word) == 1)
		if (sscanf(word, "%d:%d", &prio, &tc) == 2 &&
		    prio >= 0 && prio < NUM_PRIO && tc >= 0 && tc < MAX_TC)
			map[prio] = tc;
	pclose(pp);
}

/*
 * The switch's own frame counters, per traffic class.  A switch that
 * counts per queue lists them so.  One that counts per priority has what
 * a class sent as the sum over the priorities the port's table puts in
 * it now.
 */
static void qos_stats_fabric(struct lyd_node *output, const char *ifname, json_t *per_queue,
			     json_t *per_prio)
{
	json_int_t count[MAX_TC] = { 0 }, sent[MAX_TC] = { 0 };
	uint8_t map[NUM_PRIO] = { 0, 1, 2, 3, 4, 5, 6, 7 };
	bool found = false;
	json_t *prefix;
	size_t i;
	int n;

	if (json_is_string(per_queue)) {
		found = qos_stats_ethtool(ifname, json_string_value(per_queue), count);
	} else {
		json_array_foreach(per_prio, i, prefix)
			if (json_is_string(prefix))
				found |= qos_stats_ethtool(ifname, json_string_value(prefix), count);
		qos_stats_table(ifname, map);
	}
	if (!found)
		return;

	for (n = 0; n < NUM_PRIO; n++)
		sent[map[n]] += count[n];
	for (n = 0; n < MAX_TC; n++)
		qos_stats_class(output, n, sent[n], -1, -1);
}

static bool qos_is_ets_class(json_t *cls)
{
	const char *kind = json_string_value(json_object_get(cls, "class"));

	return kind && !strcmp(kind, "ets");
}

/*
 * The counters of the kernel's ets qdisc, for a port the kernel serves.
 * Band 0 is dequeued first, so class N-1 is the class with minor 1.
 */
static void qos_stats_kernel(struct lyd_node *output, const char *ifname)
{
	json_t *root, *cls;
	int bands = 0;
	size_t i;
	FILE *pp;

	pp = popenf("re", "tc -s -j class show dev %s 2>/dev/null", ifname);
	if (!pp)
		return;
	root = json_loadf(pp, 0, NULL);
	pclose(pp);

	json_array_foreach(root, i, cls)
		if (qos_is_ets_class(cls))
			bands++;

	json_array_foreach(root, i, cls) {
		const char *handle = json_string_value(json_object_get(cls, "handle"));
		json_t *st = json_object_get(cls, "stats") ?: cls;
		const char *minor = handle ? strchr(handle, ':') : NULL;
		int tc;

		if (!qos_is_ets_class(cls) || !minor)
			continue;

		tc = bands - (int)strtol(minor + 1, NULL, 16);
		if (tc < 0 || tc >= MAX_TC)
			continue;

		qos_stats_class(output, tc, json_integer_value(json_object_get(st, "packets")),
				json_integer_value(json_object_get(st, "bytes")),
				json_integer_value(json_object_get(st, "drops")));
	}
	json_decref(root);
}

/*
 * The get-statistics action.  The kernel's counters say nothing about a
 * switch port, where they count only frames from the CPU and by the band
 * of the qdisc, so such a port answers from its fabric or not at all.
 */
static int qos_get_statistics(sr_session_ctx_t *session, uint32_t sub_id, const char *op_path,
			      const struct lyd_node *input, sr_event_t event, uint32_t request_id,
			      struct lyd_node *output, void *priv)
{
	json_t *per_queue, *per_prio;
	struct lyd_node *iface;
	const char *ifname;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	iface = lyd_parent(lyd_parent(input));
	ifname = iface ? lydx_get_cattr(iface, "name") : NULL;
	if (!ifname || !valid_ifname(ifname) || !if_nametoindex(ifname))
		return rpc_failed(session, "No such interface");

	per_queue = iface_quirk(ifname, "qos-queue-counters");
	per_prio = iface_quirk(ifname, "qos-priority-counters");
	if (per_queue || per_prio)
		qos_stats_fabric(output, ifname, per_queue, per_prio);
	else if (!iface_quirk(ifname, "qos-offload"))
		qos_stats_kernel(output, ifname);

	return SR_ERR_OK;
}

int qos_rpc_init(struct confd *confd)
{
	int rc;

	REGISTER_RPC_TREE(confd->session, IF_XPATH "/infix-interfaces:qos/get-statistics",
			  qos_get_statistics, NULL, &confd->sub);
	return SR_ERR_OK;
fail:
	ERROR("Init qos rpc failed: %s", sr_strerror(rc));
	return rc;
}
