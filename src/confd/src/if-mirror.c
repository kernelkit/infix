/* SPDX-License-Identifier: BSD-3-Clause */

#include <limits.h>
#include <stdbool.h>
#include <stdlib.h>
#include <net/if.h>

#include <srx/common.h>
#include <srx/lyx.h>

#include "interfaces.h"

#define MIRROR_PREF 10	/* ahead of the QoS filters, which start at 100 */

static const char *hooks[] = { "ingress", "egress" };

/* How the frames of a port are copied */
enum mirror_mode {
	MIRROR_SW,	/* by the kernel */
	MIRROR_HW,	/* by the switch alone */
	MIRROR_CPU,	/* by the switch to the CPU, the kernel takes them from there */
};

static bool switch_id(const char *ifname, char *id, size_t len)
{
	id[0] = 0;
	return readsnf(id, len, "/sys/class/net/%s/phys_switch_id", ifname) && id[0];
}

/* The tagger of a DSA port, false for any other interface */
static bool dsa_tagger(const char *ifname, char *tag, size_t len)
{
	char conduit[IFNAMSIZ];
	int idx;

	tag[0] = 0;
	if (readdf(&idx, "/sys/class/net/%s/iflink", ifname) || !if_indextoname(idx, conduit))
		return false;

	return readsnf(tag, len, "/sys/class/net/%s/dsa/tagging", conduit) && tag[0];
}

/* The dsa and edsa taggers pass the copies sent to the CPU on themselves */
static bool tagger_delivers(const char *ifname)
{
	char tag[16];

	if (!dsa_tagger(ifname, tag, sizeof(tag)))
		return false;

	return !strcmp(tag, "dsa") || !strcmp(tag, "edsa");
}

static enum mirror_mode mirror_mode(const char *ifname, const char *dst)
{
	char src_id[64], dst_id[64];

	if (!switch_id(ifname, src_id, sizeof(src_id)))
		return MIRROR_SW;
	if (switch_id(dst, dst_id, sizeof(dst_id)) && !strcmp(src_id, dst_id))
		return MIRROR_HW;
	if (tagger_delivers(ifname))
		return MIRROR_HW;
	return MIRROR_CPU;
}

/* The switch chip of a port, one of several behind the same switch id */
static bool chip_of(const char *ifname, char *chip, size_t len)
{
	char link[128], path[PATH_MAX];

	snprintf(link, sizeof(link), "/sys/class/net/%s/device", ifname);
	if (!realpath(link, path))
		return false;

	strlcpy(chip, path, len);
	return true;
}

static bool chip_has_cpu_port(const char *chip)
{
	const char *dev = strrchr(chip, '/');

	return !systemf("devlink -j port show | jq -e --arg dev '%s' '[.port | to_entries[] | "
			"select(.value.flavour == \"cpu\" and (.key | split(\"/\")[1]) == $dev)] "
			"| length > 0' >/dev/null", dev ? dev + 1 : chip);
}

/* What the validation knows of a configured mirror on a switch port */
struct mirror {
	const char *src;
	const char *dst;	/* NULL when the copies go to the CPU */
	const char *dir;
	const char *monitor;	/* mirror-monitor quirk of the port */
	char        chip[PATH_MAX];
};

/* Returns false for a mirror the kernel does in software */
static bool mirror_read(struct lyd_node *cif, struct mirror *m)
{
	struct lyd_node *mirror = lydx_get_child(cif, "mirror");
	char src_id[64], dst_id[64];
	const char *dst;

	if (!mirror)
		return false;

	m->src = lydx_get_cattr(cif, "name");
	m->dir = lydx_get_cattr(mirror, "direction") ?: "both";
	dst    = lydx_get_cattr(mirror, "destination");
	if (!dst || !valid_ifname(m->src) || !valid_ifname(dst))
		return false;
	if (!switch_id(m->src, src_id, sizeof(src_id)) || !chip_of(m->src, m->chip, sizeof(m->chip)))
		return false;

	m->monitor = json_string_value(iface_quirk(m->src, "mirror-monitor"));
	m->dst = switch_id(dst, dst_id, sizeof(dst_id)) && !strcmp(src_id, dst_id) ? dst : NULL;

	return true;
}

static bool mirror_same_dst(const struct mirror *a, const struct mirror *b)
{
	if (!a->dst || !b->dst)
		return a->dst == b->dst;

	return !strcmp(a->dst, b->dst);
}

static int mirror_validate_one(sr_session_ctx_t *session, struct lyd_node *cifs,
			       struct lyd_node *cif, const struct mirror *m)
{
	const char *dst = lydx_get_cattr(lydx_get_child(cif, "mirror"), "destination");
	struct lyd_node *oif;
	char chip[PATH_MAX], tag[16];
	struct mirror o;

	if (!m->monitor) {
		sr_session_set_error_message(session, "%s: the switch of this port cannot mirror",
					     m->src);
		return SR_ERR_VALIDATION_FAILED;
	}

	if (m->dst) {
		if (chip_of(m->dst, chip, sizeof(chip)) && strcmp(chip, m->chip)) {
			sr_session_set_error_message(session, "%s: cannot mirror to %s, a port of "
						     "another switch chip", m->src, m->dst);
			return SR_ERR_VALIDATION_FAILED;
		}
	} else if (!iface_has_quirk(m->src, "mirror-to-cpu")) {
		sr_session_set_error_message(session, "%s: cannot mirror to %s, only to a port "
					     "of the same switch", m->src, dst);
		return SR_ERR_VALIDATION_FAILED;
	} else if (dsa_tagger(m->src, tag, sizeof(tag)) && !chip_has_cpu_port(m->chip)) {
		sr_session_set_error_message(session, "%s: cannot mirror to %s, the switch chip of "
					     "this port has no link to the CPU", m->src, dst);
		return SR_ERR_VALIDATION_FAILED;
	}

	LYX_LIST_FOR_EACH(cifs, oif, "interface") {
		if (oif == cif || !mirror_read(oif, &o))
			continue;

		if (m->dst && !strcmp(m->dst, o.src)) {
			sr_session_set_error_message(session, "%s: cannot mirror to %s, which is "
						     "mirrored itself", m->src, m->dst);
			return SR_ERR_VALIDATION_FAILED;
		}

		if (strcmp(m->chip, o.chip) || mirror_same_dst(m, &o))
			continue;
		if (!strcmp(m->monitor, "per-direction") &&
		    strcmp(m->dir, "both") && strcmp(o.dir, "both") && strcmp(m->dir, o.dir))
			continue;

		sr_session_set_error_message(session, "%s and %s mirror to different destinations, "
					     "their switch has one%s", m->src, o.src,
					     !strcmp(m->monitor, "per-direction") ?
					     " for each direction" : "");
		return SR_ERR_VALIDATION_FAILED;
	}

	return SR_ERR_OK;
}

/* A bridge or LAG has no switch id of its own, its ports may */
static const char *switch_port_of(struct lyd_node *cif)
{
	const char *name = lydx_get_cattr(cif, "name");
	struct lyd_node *oif, *port;
	const char *ifname, *lower;
	char id[64];

	LYX_LIST_FOR_EACH(lyd_first_sibling(cif), oif, "interface") {
		port = lydx_get_child(oif, "bridge-port");
		if (!port || !lydx_get_cattr(port, "bridge") || strcmp(lydx_get_cattr(port, "bridge"), name)) {
			port = lydx_get_child(oif, "lag-port");
			if (!port || !lydx_get_cattr(port, "lag") || strcmp(lydx_get_cattr(port, "lag"), name))
				continue;
		}

		ifname = lydx_get_cattr(oif, "name");
		if (valid_ifname(ifname) && switch_id(ifname, id, sizeof(id)))
			return ifname;

		lower = switch_port_of(oif);
		if (lower)
			return lower;
	}

	return NULL;
}

/*
 * What a switch can mirror is in the mirror-monitor and mirror-to-cpu
 * quirks of its ports.  A mirror it cannot do is refused here, while
 * the change can still be rejected.
 */
int mirror_validate(sr_session_ctx_t *session, struct lyd_node *cifs)
{
	struct lyd_node *cif;
	const char *port;
	struct mirror m;
	int rc;

	LYX_LIST_FOR_EACH(cifs, cif, "interface") {
		if (!lydx_get_child(cif, "mirror"))
			continue;

		port = switch_port_of(cif);
		if (port) {
			sr_session_set_error_message(session, "%s: cannot be mirrored, the switch "
						     "forwards its traffic, mirror its ports "
						     "instead, e.g. %s", lydx_get_cattr(cif, "name"), port);
			return SR_ERR_VALIDATION_FAILED;
		}

		if (!mirror_read(cif, &m))
			continue;

		rc = mirror_validate_one(session, cifs, cif, &m);
		if (rc)
			return rc;
	}

	return SR_ERR_OK;
}

static bool mirror_wants(const char *dir, const char *hook)
{
	return !strcmp(dir, "both") || !strcmp(dir, hook);
}

static void gen_mirror_del(FILE *fp, const char *ifname)
{
	size_t i;

	for (i = 0; i < NELEMS(hooks); i++)
		fprintf(fp, "tc filter del dev %s %s pref %d 2>/dev/null\n",
			ifname, hooks[i], MIRROR_PREF);
}

/*
 * The rules of an interface, run when all interfaces are in place since
 * the destination may be any of them.  A rule that fails is logged, it
 * must not take the rest of the change with it.  mirror_validate() has
 * refused what the switch is known not to do.
 */
int netdag_gen_mirror(struct dagger *net, const char *ifname, struct lyd_node *cif,
		      struct lyd_node *dif)
{
	struct lyd_node *mirror = cif ? lydx_get_child(cif, "mirror") : NULL;
	bool gone = lydx_get_op(dif) == LYDX_OP_DELETE;
	const char *dst, *dir;
	enum mirror_mode mode;
	size_t i;
	FILE *fp;

	if (!gone && !lydx_get_child(dif, "mirror"))
		return 0;
	if (!valid_ifname(ifname))
		return 0;

	fp = dagger_fopen_net_init(net, "@post", NETDAG_INIT, "mirror.sh");
	if (!fp)
		return -EIO;

	gen_mirror_del(fp, ifname);

	dst = mirror && !gone ? lydx_get_cattr(mirror, "destination") : NULL;
	if (!dst || !valid_ifname(dst))
		goto done;

	dir  = lydx_get_cattr(mirror, "direction") ?: "both";
	mode = mirror_mode(ifname, dst);

	fprintf(fp, "fail() { logger -t confd -p user.err \"Cannot mirror %s to %s: $1\"; }\n",
		ifname, dst);
	fprintf(fp, "tc qdisc replace dev %s clsact 2>/dev/null\n", ifname);
	for (i = 0; i < NELEMS(hooks); i++) {
		if (!mirror_wants(dir, hooks[i]))
			continue;

		fprintf(fp, "err=$(tc filter add dev %s %s pref %d protocol all matchall %s"
			"action mirred egress mirror dev %s continue 2>&1) || fail \"$err\"\n",
			ifname, hooks[i], MIRROR_PREF, mode == MIRROR_HW ? "skip_sw " : "", dst);

		/* The kernel falls back to software without a word */
		if (mode != MIRROR_CPU)
			continue;
		fprintf(fp, "tc -j filter show dev %s %s pref %d | grep -q '\"in_hw\":true' || {\n"
			"\ttc filter del dev %s %s pref %d 2>/dev/null\n"
			"\tfail \"the switch cannot mirror to the CPU\"\n}\n",
			ifname, hooks[i], MIRROR_PREF, ifname, hooks[i], MIRROR_PREF);
	}
done:
	fputs("true\n", fp);
	fclose(fp);

	return 0;
}
