/* SPDX-License-Identifier: BSD-3-Clause */

#include <fnmatch.h>
#include <stdbool.h>
#include <jansson.h>
#include <arpa/inet.h>
#include <net/if.h>

#include <srx/common.h>
#include <srx/lyx.h>
#include <srx/srx_val.h>

#include "interfaces.h"

struct ixif_br {
	const char *name;
	struct lyd_node *cif;
	struct lyd_node *dif;

	FILE *ip;
	struct snippet bropts;

	struct {
		struct snippet vlan;
		struct snippet mcast;
		struct snippet mdb;
		struct snippet fdb;
	} init;
	struct {
		struct snippet fdb;
		struct snippet mdb;
		struct snippet mcast;
		struct snippet vlan;
	} exit;
};


/* MDB */

static int gen_mdb_filter(struct ixif_br *br, struct lyd_node *filter,
			  const char *vidstr)
{
	const char *group, *iface;
	struct lyd_node *port;
	enum lydx_op gop, pop;

	group = lydx_get_cattr(filter, "group");
	gop = lydx_get_op(filter);

	LYX_LIST_FOR_EACH(lyd_child(filter), port, "ports") {
		iface = lydx_get_cattr(port, "port");
		pop = lydx_get_op(port);

		switch (gop) {
		case LYDX_OP_NONE:
		case LYDX_OP_CREATE:
		case LYDX_OP_REPLACE:
			if (pop == LYDX_OP_DELETE)
				/* The group was modified, but this
				 * particular port was removed.
				 */
				goto delete;

			fprintf(br->init.mdb.fp, "mdb replace dev %s port %s grp %s %s %s\n",
				br->name, iface, group, vidstr ? : "",
				lydx_get_cattr(port, "state"));
			break;
		case LYDX_OP_DELETE:
		delete:
			fprintf(br->exit.mdb.fp, "mdb del dev %s port %s grp %s %s\n",
				br->name, iface, group, vidstr ? : "");
			break;
		}
	}

	return 0;
}

static int gen_mdb(struct ixif_br *br, struct lyd_node *ctx)
{
	struct lyd_node *filters, *filter;
	char *vidstr = NULL;
	const char *vid;
	int err = 0;

	filters = lydx_get_child(ctx, "multicast-filters");
	if (!filters)
		return 0;

	vid = lydx_get_cattr(ctx, "vid");
	if (vid)
		asprintf(&vidstr, "vid %s", vid);

	LYX_LIST_FOR_EACH(lyd_child(filters), filter, "multicast-filter") {
		err = gen_mdb_filter(br, filter, vidstr);
		if (err)
			break;
	}

	free(vidstr);

	return err;
}

/* MDB */

/* FDB */

static void gen_fdb_entry(struct ixif_br *br, struct lyd_node *entry,
			  const char *vid)
{
	const char *addr, *port;
	bool self;

	addr = lydx_get_cattr(entry, "address");
	port = lydx_get_cattr(entry, "port");
	self = !strcmp(br->name, port);

	switch (lydx_get_op(entry)) {
	case LYDX_OP_NONE:
	case LYDX_OP_CREATE:
	case LYDX_OP_REPLACE:
		fprintf(br->init.fdb.fp, "fdb replace %s dev %s %s%s%s\n", addr, port,
			self ? "self local" : "master static", vid ? " vlan " : "", vid ? : "");
		break;
	case LYDX_OP_DELETE:
		fprintf(br->exit.fdb.fp, "fdb del %s dev %s %s%s%s\n", addr, port,
			self ? "self" : "master", vid ? " vlan " : "", vid ? : "");
		break;
	}
}

static void gen_fdb(struct ixif_br *br, struct lyd_node *ctx)
{
	struct lyd_node *entry;
	const char *vid;

	vid = lydx_get_cattr(ctx, "vid");
	LYX_LIST_FOR_EACH(lyd_child(lydx_get_child(ctx, "forwarding-database")), entry, "entry")
		gen_fdb_entry(br, entry, vid);
}

/* FDB */

/* MCAST */

static bool has_vlan_mcast_snooping(struct ixif_br *br)
{
	struct lyd_node *vlans, *vlan, *mcast;

	vlans = lydx_get_descendant(lyd_child(br->cif), "bridge", "vlans", NULL);
	if (!vlans)
		return false;

	LYX_LIST_FOR_EACH(lyd_child(vlans), vlan, "vlan") {
		mcast = lydx_get_descendant(lyd_child(vlan), "multicast", NULL);

		if (mcast && lydx_is_enabled(mcast, "snooping"))
			return true;
	}

	return false;
}

static int gen_vlan_mcast(struct ixif_br *br, struct lyd_node *vlan)
{
	struct lyd_node *mcast;
	bool snooping;
	int vid;

	mcast = lydx_get_descendant(lyd_child(vlan), "multicast", NULL);
	if (!mcast)
		return 0;

	vid = atoi(lydx_get_cattr(vlan, "vid"));
	snooping = lydx_is_enabled(mcast, "snooping");

	fprintf(br->init.mcast.fp, "vlan global set vid %d dev %s mcast_snooping %d",
		vid, br->name, snooping ? 1 : 0);
	fprintf(br->init.mcast.fp, " mcast_igmp_version 3 mcast_mld_version 2\n");

	return 0;
}

static int gen_vlans_mcast(struct ixif_br *br)
{
	struct lyd_node *vlans, *vlan;
	int err;

	vlans = lydx_get_descendant(lyd_child(br->cif), "bridge", "vlans", NULL);
	if (!vlans)
		return 0;

	LYX_LIST_FOR_EACH(lyd_child(vlans), vlan, "vlan") {
		err = gen_vlan_mcast(br, vlan);
		if (err)
			return err;
	}

	return 0;
}

static int gen_ieee_forward(struct ixif_br *br)
{
	struct lyd_node *node, *proto;
	int fwd_mask = 0;

	node = lydx_get_descendant(lyd_child(br->cif), "bridge", NULL);
	if (!node)
		return 0;

	LYX_LIST_FOR_EACH(lyd_child(node), proto, "ieee-group-forward") {
		struct lyd_node_term  *leaf  = (struct lyd_node_term *)proto;
		struct lysc_node_leaf *sleaf = (struct lysc_node_leaf *)leaf->schema;

		if ((sleaf->nodetype & (LYS_LEAF | LYS_LEAFLIST)) && (sleaf->type->basetype == LY_TYPE_UNION)) {
			struct lyd_value *actual = &leaf->value.subvalue->value;
			int val;

			if (actual->realtype->basetype == LY_TYPE_UINT8)
				val = actual->uint8;
			else
				val = actual->enum_item->value;

			fwd_mask |= 1 << val;
		}
	}

	fprintf(br->bropts.fp, " group_fwd_mask %d", fwd_mask);
	return 0;
}

static int gen_mcast(struct ixif_br *br)
{
	bool vlan_snooping = has_vlan_mcast_snooping(br);
	struct lyd_node *mcast;
	bool snooping = false;
	int err, interval = 0;

	err = gen_ieee_forward(br);
	if (err)
		return err;

	mcast = lydx_get_descendant(lyd_child(br->cif), "bridge", "multicast", NULL);
	if (mcast) {
		snooping = lydx_is_enabled(mcast, "snooping");
		interval = atoi(lydx_get_cattr(mcast, "query-interval"));
	}

	fprintf(br->bropts.fp, " mcast_snooping %d mcast_querier 0",
		(snooping || vlan_snooping) ? 1 : 0);
	fprintf(br->bropts.fp, " mcast_vlan_snooping %d", vlan_snooping ? 1 : 0);

	if (snooping)
		fprintf(br->bropts.fp, " mcast_igmp_version 3 mcast_mld_version 2");

	if (interval)
		fprintf(br->bropts.fp, " mcast_query_interval %d", interval * 100);

	if (vlan_snooping)
		err = gen_vlans_mcast(br);

	return err;
}

/* MCAST */

/* VLAN */

/* MSTP compatible management of port states, instead of per VLAN */
static bool mst_enabled(struct lyd_node *cif)
{
	return lydx_get_descendant(lyd_child(cif), "bridge", "stp", NULL) &&
		lydx_get_descendant(lyd_child(cif), "bridge", "vlans", NULL);
}

static bool mst_changed(struct lyd_node *dif, struct lyd_node *cif)
{
	bool was = lydx_had_descendant(lyd_child(dif), lyd_child(cif), "bridge", "stp", NULL) &&
		lydx_had_descendant(lyd_child(dif), lyd_child(cif), "bridge", "vlans", NULL);

	return was != mst_enabled(cif);
}

static int gen_vlan_membership(struct ixif_br *br, struct lyd_node *vlan, const char *mode)
{
	struct lyd_node *portentry;
	enum lydx_op pop, vop;
	const char *iface;
	int pvid, vid;

	vid = atoi(lydx_get_cattr(vlan, "vid"));
	vop = lydx_get_op(vlan);

	LYX_LIST_FOR_EACH(lyd_child(vlan), portentry, mode) {
		iface = lyd_get_value(portentry);
		pop = lydx_get_op(portentry);

		switch (vop) {
		case LYDX_OP_NONE:
		case LYDX_OP_CREATE:
		case LYDX_OP_REPLACE:
			if (pop == LYDX_OP_DELETE)
				/* This VLAN was modified, but this
				 * particular port was removed.
				 */
				goto delete;

			/* The kernel only changes MST mode while no port is in a VLAN */
			if (pop != LYDX_OP_CREATE && strcmp(br->name, iface) &&
			    mst_changed(br->dif, br->cif))
				fprintf(br->exit.vlan.fp, "vlan del vid %d dev %s\n", vid, iface);

			pvid = 0;
			srx_get_int(confd.netdag.session, &pvid, SR_UINT16_T,
				    IF_XPATH "[name='%s']/bridge-port/pvid", iface);

			fprintf(br->init.vlan.fp, "vlan add vid %d dev %s %s %s %s\n",
				vid, iface, vid == pvid ? "pvid" : "", mode,
				!strcmp(br->name, iface) ? "self" : "");
			break;
		case LYDX_OP_DELETE:
		delete:
			fprintf(br->exit.vlan.fp, "vlan del vid %d dev %s %s\n",
				vid, iface, !strcmp(br->name, iface) ? "self" : "");
			break;
		}
	}

	return 0;
}

static int gen_vlan(struct ixif_br *br)
{
	static const char *modes[] = { "tagged", "untagged", NULL };
	struct lyd_node *vlans, *vlan;
	const char **mode;
	int err;

	vlans = lydx_get_descendant(lyd_child(br->cif), "bridge", "vlans", NULL);
	if (!vlans) {
		fputs(" vlan_filtering 0", br->bropts.fp);
		return 0;
	}

	fputs(" vlan_filtering 1", br->bropts.fp);
	fprintf(br->bropts.fp, " vlan_protocol %s",
		bridge_tagtype2str(lydx_get_cattr(vlans, "proto")));

	vlans = lydx_get_descendant(lyd_child(br->dif), "bridge", "vlans", NULL);
	if (!vlans)
		return 0;

	LYX_LIST_FOR_EACH(lyd_child(vlans), vlan, "vlan") {
		for (mode = modes; *mode; mode++) {
			err = gen_vlan_membership(br, vlan, *mode);
			if (err)
				return err;
		}

		err = gen_mdb(br, vlan);
		if (err)
			return err;

		gen_fdb(br, vlan);
	}

	return 0;
}

/* VLAN */

/* STP */

int bridge_mstpd_gen(struct lyd_node *cifs)
{
	struct ly_set *stp_brs;
	int n, err = 0;
	FILE *cond;

	if (lyd_find_xpath(cifs, "../interface/bridge/stp", &stp_brs))
		return -EINVAL;

	n = stp_brs->count;
	ly_set_free(stp_brs, NULL);

	if (n) {
		cond = dagger_fopen_next(&confd.netdag, "init", "@pre", 50, "enable-mstpd.sh");
		if (!cond)
			return -EIO;

		fputs("initctl -bnq start mstpd\n"
		      "/usr/libexec/confd/mstpd-wait-online || exit 1\n", cond);
		fclose(cond);
	} else if (!dagger_is_bootstrap(&confd.netdag)) {
		cond = dagger_fopen_current(&confd.netdag, "exit", "@post", 50, "disable-mstpd.sh");
		if (!cond)
			return -EIO;

		fputs("initctl -bnq stop mstpd\n", cond);
		fclose(cond);
	}

	return err;
}

static int gen_stp(struct ixif_br *br)
{
	struct lyd_node *stp, *dstp;
	FILE *mstpctl;

	if (mst_changed(br->dif, br->cif))
		fprintf(br->bropts.fp, " mst_enabled %d", mst_enabled(br->cif));

	stp = lydx_get_descendant(lyd_child(br->cif), "bridge", "stp", NULL);
	if (!stp) {
		fputs(" stp_state 0", br->bropts.fp);

		/* Leave user STP mode before mstpd is stopped */
		if (lydx_had_descendant(lyd_child(br->dif), lyd_child(br->cif), "bridge", "stp", NULL)) {
			mstpctl = dagger_fopen_net_exit(&confd.netdag, br->name,
							NETDAG_EXIT_PROTO, "exit-stp.ip");
			if (!mstpctl)
				return -EIO;

			fprintf(mstpctl, "link set dev %s type bridge stp_state 0\n", br->name);
			fclose(mstpctl);
		}

		return 0;
	}

	fputs(" stp_state 1", br->bropts.fp);

	mstpctl = dagger_fopen_net_init(&confd.netdag, br->name,
					NETDAG_INIT_DAEMON, "init-br.mstpctl");
	if (!mstpctl)
		return -EIO;

	fputs("#!/sbin/mstpctl -b\n", mstpctl);

	fprintf(mstpctl, "setforcevers %s %s\n", br->name,
		lydx_get_cattr(stp, "force-protocol"));

	fprintf(mstpctl, "sethello %s %s\n", br->name,
		lydx_get_cattr(stp, "hello-time"));

	/* mstpd checks max age against the forward delay it has, so raise that first */
	dstp = lydx_get_descendant(lyd_child(br->dif), "bridge", "stp", NULL);
	if (dstp && (lydx_get_child(dstp, "forward-delay") || lydx_get_child(dstp, "max-age")))
		fprintf(mstpctl, "setfdelay %s 30\n", br->name);

	fprintf(mstpctl, "setmaxage %s %s\n", br->name,
		lydx_get_cattr(stp, "max-age"));

	fprintf(mstpctl, "setfdelay %s %s\n", br->name,
		lydx_get_cattr(stp, "forward-delay"));

	fprintf(mstpctl, "settxholdcount %s %s\n", br->name,
		lydx_get_cattr(stp, "transmit-hold-count"));

	fprintf(mstpctl, "setmaxhops %s %s\n", br->name,
		lydx_get_cattr(stp, "max-hops"));

	fprintf(mstpctl, "settreeprio %s 0 %s\n", br->name,
		lydx_get_cattr(lydx_get_child(stp, "cist"), "priority"));

	fclose(mstpctl);
	return 0;

}

/* STP */

/* BR */

static void gen_phys_address(struct ixif_br *br)
{
	const char *chassis;
	int err;

	err = link_gen_address(br->cif, br->ip);
	if (!err)
		return;

	chassis = get_chassis_addr();
	if (!chassis)
		return;

	fprintf(br->ip, " address %s", chassis);
}

static int init_snippets(struct ixif_br *br, struct lyd_node *dif, struct lyd_node *cif,
			 FILE *ip)
{
	int err = 0;

	memset(br, 0, sizeof(*br));

	br->name = lydx_get_cattr(cif, "name");
	br->dif = dif;
	br->cif = cif;

	br->ip = ip;

	err = snippet_open(&br->bropts);
	err = err ? : snippet_open(&br->init.vlan);
	err = err ? : snippet_open(&br->init.mcast);
	err = err ? : snippet_open(&br->init.mdb);
	err = err ? : snippet_open(&br->init.fdb);
	err = err ? : snippet_open(&br->exit.fdb);
	err = err ? : snippet_open(&br->exit.mdb);
	err = err ? : snippet_open(&br->exit.mcast);
	err = err ? : snippet_open(&br->exit.vlan);
	if (err) {
		snippet_close(&br->exit.vlan, NULL);
		snippet_close(&br->exit.mcast, NULL);
		snippet_close(&br->exit.mdb, NULL);
		snippet_close(&br->exit.fdb, NULL);
		snippet_close(&br->init.fdb, NULL);
		snippet_close(&br->init.mdb, NULL);
		snippet_close(&br->init.mcast, NULL);
		snippet_close(&br->init.vlan, NULL);
		snippet_close(&br->bropts, NULL);
		return err;
	}

	return 0;
}

static int collect_snippets(struct ixif_br *br)
{
	FILE *init, *exit = NULL;
	int err;

	err = snippet_close(&br->bropts, br->ip);
	fputc('\n', br->ip);

	init = dagger_fopen_net_init(&confd.netdag, br->name,
				 NETDAG_INIT_PROTO, "init.bridge");

	if (!dagger_is_bootstrap(&confd.netdag))
		exit = dagger_fopen_net_exit(&confd.netdag, br->name,
					    NETDAG_EXIT_PROTO, "exit.bridge");

	err = err ? : snippet_close(&br->init.vlan, init);
	err = err ? : snippet_close(&br->init.mcast, init);
	err = err ? : snippet_close(&br->init.mdb, init);
	err = err ? : snippet_close(&br->init.fdb, init);

	err = err ? : snippet_close(&br->exit.fdb, exit);
	err = err ? : snippet_close(&br->exit.mdb, exit);
	err = err ? : snippet_close(&br->exit.mcast, exit);
	err = err ? : snippet_close(&br->exit.vlan, exit);

	if (exit)
		fclose(exit);
	else if (!dagger_is_bootstrap(&confd.netdag))
		err = err ? : -EIO;

	if (init)
		fclose(init);
	else
		err = err ? : -EIO;

	return err;
}

int bridge_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip, int add)
{
	const char *op = add ? "add" : "set";
	struct ixif_br br;
	int err;

	err = init_snippets(&br, dif, cif, ip);
	if (err)
		return err;

	fputs(" mcast_flood_always 1", br.bropts.fp);
	fputs(" vlan_default_pvid 0", br.bropts.fp);
	fprintf(br.bropts.fp, " ageing_time %d",
		atoi(lydx_get_cattr(lydx_get_child(cif, "bridge"), "aging-time")) * 100);

	err = gen_stp(&br);
	if (err)
		goto out;

	err = gen_vlan(&br);
	if (err)
		goto out;

	err = gen_mcast(&br);
	if (err)
		goto out;

	err = gen_mdb(&br, lydx_get_child(dif, "bridge"));
	if (err)
		goto out;

	gen_fdb(&br, lydx_get_child(dif, "bridge"));

	fprintf(br.ip, "link %s dev %s", op, br.name);
	if (add)
		gen_phys_address(&br);

	fprintf(br.ip, " type bridge");

out:
	err = collect_snippets(&br);
	return err;
}

/* A changed MST mode pulls the VLAN memberships of the ports into the diff */
void bridge_dep(struct dep *d)
{
	static const char *modes[] = { "tagged", "untagged", NULL };
	struct ly_set *bridges, *nodes;
	const char **mode;
	uint32_t i, j;

	bridges = lydx_find_xpathf(*d->diff, IF_XPATH "/infix-interfaces:bridge");
	for (i = 0; bridges && i < bridges->count; i++) {
		struct lyd_node *dif = lyd_parent(bridges->dnodes[i]);
		const char *name = lydx_get_cattr(dif, "name");
		struct lyd_node *cif;

		cif = lydx_get_xpathf(d->config, IF_XPATH "[name='%s']", name);
		if (!cif || lydx_get_op(dif) == LYDX_OP_CREATE || !mst_changed(dif, cif))
			continue;

		for (mode = modes; *mode; mode++) {
			nodes = lydx_find_xpathf(d->config, IF_XPATH "[name='%s']"
						 "/infix-interfaces:bridge/vlans/vlan/%s", name, *mode);
			for (j = 0; nodes && j < nodes->count; j++)
				dep_add_node(d, nodes->dnodes[j]);
			ly_set_free(nodes, NULL);
		}
	}
	ly_set_free(bridges, NULL);
}

int bridge_add_deps(struct lyd_node *cif)
{
	const char *brname = lydx_get_cattr(cif, "name");
	struct ly_set *brports;
	const char *portname;
	int err = 0;
	uint32_t i;

	brports = lydx_find_xpathf(cif, "../interface[bridge-port/bridge='%s']", brname);
	if (!brports)
		return ERR_IFACE(cif, -ENOENT, "Unable to fetch bridge ports");


	for (i = 0; i < brports->count; i++) {
		portname = lydx_get_cattr(brports->dnodes[i], "name");

		err = dagger_add_dep(&confd.netdag, brname, portname);
		if (err) {
			ERR_IFACE(cif, err, "Unable to depend on \"%s\"", portname);
			break;
		}
	}

	ly_set_free(brports, NULL);
	return err;
}

/* BR */

/* A switch port, whose self FDB entries are the switch's own FDB */
static bool fdb_switch_port(const char *ifname)
{
	char buf[64];
	FILE *fp;
	bool ok;

	fp = fopenf("r", "/sys/class/net/%s/phys_switch_id", ifname);
	if (!fp)
		return false;
	ok = fgets(buf, sizeof(buf), fp) != NULL;
	fclose(fp);

	return ok;
}

static void fdb_add_entry(struct lyd_node *output, json_t *row, bool bridged)
{
	const char *mac, *port, *state;
	struct lyd_node *entry;
	bool offloaded = !bridged;
	json_t *flags, *flag, *val;
	char buf[32];
	size_t i;

	mac = json_string_value(json_object_get(row, "mac"));
	port = json_string_value(json_object_get(row, "ifname"));

	state = json_string_value(json_object_get(row, "state"));
	if (state && !strcmp(state, "permanent"))
		state = "local";
	else if (!state || strcmp(state, "static"))
		state = "dynamic";

	flags = json_object_get(row, "flags");
	json_array_foreach(flags, i, flag) {
		if (json_is_string(flag) && !strcmp(json_string_value(flag), "offload"))
			offloaded = true;
	}

	if (lyd_new_list2(output, NULL, "entry", NULL, LYD_NEW_VAL_OUTPUT, &entry)) {
		ERROR("get-forwarding-database: failed adding %s", mac);
		return;
	}
	lyd_new_term(entry, NULL, "address", mac, LYD_NEW_VAL_OUTPUT, NULL);

	val = json_object_get(row, "vlan");
	if (json_is_integer(val)) {
		snprintf(buf, sizeof(buf), "%lld", json_integer_value(val));
		lyd_new_term(entry, NULL, "vid", buf, LYD_NEW_VAL_OUTPUT, NULL);
	}

	lyd_new_term(entry, NULL, "port", port, LYD_NEW_VAL_OUTPUT, NULL);
	lyd_new_term(entry, NULL, "state", state, LYD_NEW_VAL_OUTPUT, NULL);

	val = json_object_get(row, "updated");
	if (!strcmp(state, "dynamic") && json_is_integer(val)) {
		snprintf(buf, sizeof(buf), "%lld", json_integer_value(val));
		lyd_new_term(entry, NULL, "age", buf, LYD_NEW_VAL_OUTPUT, NULL);
	}

	lyd_new_term(entry, NULL, "offloaded", offloaded ? "true" : "false",
		     LYD_NEW_VAL_OUTPUT, NULL);
}

/*
 * The get-forwarding-database action.  The bridge's own entries come
 * first, then the addresses its switch ports learned in hardware, the
 * self entries of a port with a switch ID, unless the bridge already
 * has them.  Permanent self entries are a port's own address list, and
 * group addresses belong in the MDB, so both are left out.
 */
static int bridge_fdb_show(sr_session_ctx_t *session, uint32_t sub_id, const char *op_path,
			   const struct lyd_node *input, sr_event_t event, uint32_t request_id,
			   struct lyd_node *output, void *priv)
{
	json_t *root, *row, *seen;
	struct lyd_node *iface;
	const char *brname;
	json_error_t jerr;
	unsigned int idx;
	size_t i;
	FILE *pp;
	int pass;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	iface = lyd_parent(lyd_parent(input));
	brname = iface ? lydx_get_cattr(iface, "name") : NULL;
	idx = brname ? if_nametoindex(brname) : 0;
	if (!idx)
		return rpc_failed(session, "No such bridge");

	pp = popenf("r", "bridge -j -s fdb show br if%u", idx);
	if (!pp)
		return rpc_failed(session, "Failed reading forwarding database");
	root = json_loadf(pp, 0, &jerr);
	pclose(pp);
	if (!json_is_array(root)) {
		json_decref(root);
		return rpc_failed(session, "Forwarding database returned no data");
	}

	seen = json_object();
	for (pass = 0; pass < 2; pass++) {
		json_array_foreach(root, i, row) {
			const char *mac = json_string_value(json_object_get(row, "mac"));
			const char *port = json_string_value(json_object_get(row, "ifname"));
			const char *master = json_string_value(json_object_get(row, "master"));
			const char *state = json_string_value(json_object_get(row, "state"));
			bool bridged = master && !strcmp(master, brname);
			char key[32];

			if (!mac || !port || strtoul(mac, NULL, 16) & 1)
				continue;
			if (pass == 0 && !bridged)
				continue;
			if (pass == 1 && (bridged || (state && !strcmp(state, "permanent")) ||
					  !fdb_switch_port(port)))
				continue;

			snprintf(key, sizeof(key), "%s/%lld", mac,
				 json_integer_value(json_object_get(row, "vlan")));
			if (json_object_get(seen, key))
				continue;
			json_object_set_new(seen, key, json_true());

			fdb_add_entry(output, row, bridged);
		}
	}
	json_decref(seen);
	json_decref(root);

	return SR_ERR_OK;
}

int bridge_rpc_init(struct confd *confd)
{
	int rc;

	REGISTER_RPC_TREE(confd->session, IF_XPATH "/infix-interfaces:bridge/get-forwarding-database",
			  bridge_fdb_show, NULL, &confd->sub);

	return SR_ERR_OK;
fail:
	ERROR("Init bridge rpc failed: %s", sr_strerror(rc));
	return rc;
}
