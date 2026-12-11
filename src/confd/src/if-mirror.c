/* SPDX-License-Identifier: BSD-3-Clause */

#include <stdbool.h>
#include <net/if.h>

#include <srx/common.h>
#include <srx/lyx.h>

#include "interfaces.h"

#define MIRROR_PREF 10	/* ahead of the QoS filters, which start at 100 */

static const char *hooks[] = { "ingress", "egress" };

/* How the frames of a port are copied */
enum mirror_mode {
	MIRROR_SW,	/* by the kernel */
	MIRROR_HW,	/* by the switch, to another of its ports */
	MIRROR_CPU,	/* by the switch to the CPU, the kernel takes them from there */
};

static bool switch_id(const char *ifname, char *id, size_t len)
{
	id[0] = 0;
	return readsnf(id, len, "/sys/class/net/%s/phys_switch_id", ifname) && id[0];
}

static enum mirror_mode mirror_mode(const char *ifname, const char *dst)
{
	char src_id[64], dst_id[64];

	if (!switch_id(ifname, src_id, sizeof(src_id)))
		return MIRROR_SW;
	if (switch_id(dst, dst_id, sizeof(dst_id)) && !strcmp(src_id, dst_id))
		return MIRROR_HW;
	return MIRROR_CPU;
}

static bool mirror_in_hw(const char *ifname, const char *hook)
{
	return !systemf("tc -j filter show dev %s %s pref %d | grep -q '\"in_hw\":true'",
			ifname, hook, MIRROR_PREF);
}

static void mirror_del(const char *ifname)
{
	size_t i;

	for (i = 0; i < NELEMS(hooks); i++)
		systemf("tc filter del dev %s %s pref %d 2>/dev/null", ifname, hooks[i], MIRROR_PREF);
}

/* Returns 0, or -1 with what tc said in err */
static int mirror_add(const char *ifname, const char *hook, const char *dst,
		      enum mirror_mode mode, char *err, size_t len)
{
	FILE *pp;
	int rc;

	err[0] = 0;
	pp = popenf("re", "tc filter add dev %s %s pref %d protocol all matchall %s"
		    "action mirred egress mirror dev %s continue 2>&1",
		    ifname, hook, MIRROR_PREF, mode == MIRROR_HW ? "skip_sw " : "", dst);
	if (!pp)
		return -1;
	if (fgets(err, len, pp))
		chomp(err);
	while (fgetc(pp) != EOF)
		;

	rc = pclose(pp) ? -1 : 0;

	/* The kernel falls back to software without a word */
	if (!rc && mode == MIRROR_CPU && !mirror_in_hw(ifname, hook)) {
		snprintf(err, len, "the switch cannot mirror to the CPU");
		rc = -1;
	}

	return rc;
}

static const char *action_ifname(const struct lyd_node *input)
{
	struct lyd_node *iface = lyd_parent(lyd_parent(input));
	const char *ifname = iface ? lydx_get_cattr(iface, "name") : NULL;

	if (!ifname || !valid_ifname(ifname) || !if_nametoindex(ifname))
		return NULL;
	return ifname;
}

/*
 * The start action.  A switch only mirrors what it is told to in
 * hardware, a rule in software would see the frames to the CPU alone.
 * To another port of the switch the rule is hardware only.  To any
 * other interface the switch mirrors to the CPU, where the same rule
 * in software passes the copies on.
 */
static int mirror_start(sr_session_ctx_t *session, uint32_t sub_id, const char *op_path,
			const struct lyd_node *input, sr_event_t event, uint32_t request_id,
			struct lyd_node *output, void *priv)
{
	const char *ifname, *dst, *dir;
	char err[128], msg[256];
	enum mirror_mode mode;
	size_t i;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	ifname = action_ifname(input);
	if (!ifname)
		return rpc_failed(session, "No such interface");

	dst = lydx_get_cattr((struct lyd_node *)input, "destination");
	if (!dst || !valid_ifname(dst) || !if_nametoindex(dst))
		return rpc_failed(session, "No such destination interface");
	dir = lydx_get_cattr((struct lyd_node *)input, "direction") ?: "both";

	mode = mirror_mode(ifname, dst);
	mirror_del(ifname);
	systemf("tc qdisc replace dev %s clsact 2>/dev/null", ifname);

	for (i = 0; i < NELEMS(hooks); i++) {
		if (strcmp(dir, "both") && strcmp(dir, hooks[i]))
			continue;
		if (!mirror_add(ifname, hooks[i], dst, mode, err, sizeof(err)))
			continue;

		mirror_del(ifname);
		snprintf(msg, sizeof(msg), "Cannot mirror %s to %s%s%s", ifname, dst,
			 err[0] ? ": " : "", err);
		return rpc_failed(session, msg);
	}

	return SR_ERR_OK;
}

static int mirror_stop(sr_session_ctx_t *session, uint32_t sub_id, const char *op_path,
		       const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		       struct lyd_node *output, void *priv)
{
	const char *ifname;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	ifname = action_ifname(input);
	if (!ifname)
		return rpc_failed(session, "No such interface");

	mirror_del(ifname);

	return SR_ERR_OK;
}

int mirror_rpc_init(struct confd *confd)
{
	int rc;

	REGISTER_RPC_TREE(confd->session, IF_XPATH "/infix-interfaces:mirror/start",
			  mirror_start, NULL, &confd->sub);
	REGISTER_RPC_TREE(confd->session, IF_XPATH "/infix-interfaces:mirror/stop",
			  mirror_stop, NULL, &confd->sub);
	return SR_ERR_OK;
fail:
	ERROR("Init mirror rpc failed: %s", sr_strerror(rc));
	return rc;
}
