/* SPDX-License-Identifier: BSD-3-Clause */
/* BRIDGE-MIB, RFC 4188 */

#include "bridge.h"

#define DOT1D 1, 3, 6, 1, 2, 1, 17

static struct mib_scalars base = {
	.name = "dot1dBase", MIB_OID(DOT1D, 1), .ids = { 1, 2, 3 },
};
static struct mib_table base_ports = {
	.name = "dot1dBasePortTable", MIB_OID(DOT1D, 1, 4),
	.index = { ASN_INTEGER }, .max_col = 3,
};
static struct mib_scalars stp = {
	.name = "dot1dStp", MIB_OID(DOT1D, 2), .ids = { 1, 2, 3, 4, 5, 6, 7, 8, 9, 11, 12, 13, 14 },
};
static struct mib_table stp_ports = {
	.name = "dot1dStpPortTable", MIB_OID(DOT1D, 2, 15),
	.index = { ASN_INTEGER }, .max_col = 11,
};
static struct mib_scalars tp = {
	.name = "dot1dTp", MIB_OID(DOT1D, 4), .ids = { 2 },
};
static struct mib_table tp_fdb = {
	.name = "dot1dTpFdbTable", MIB_OID(DOT1D, 4, 3),
	.index = { ASN_INDEX_FIXED_STR }, .max_col = 3,
};

/* BridgeId: priority and system ID extension, then the address */
static bool bridge_id(struct lyd_node *parent, const char *name, uint8_t id[8])
{
	struct lyd_node *node = lydx_get_child(parent, name);
	long sysid;

	if (!node || !leaf_mac(node, "address", &id[2]))
		return false;

	sysid = leaf_num(node, "system-id", 0);
	id[0] = leaf_num(node, "priority", 0) << 4 | (sysid >> 8 & 0x0f);
	id[1] = sysid & 0xff;

	return true;
}

static bool port_id(struct lyd_node *parent, uint8_t id[2])
{
	struct lyd_node *node = lydx_get_child(parent, "port-id");
	long num;

	if (!node)
		return false;

	num   = leaf_num(node, "port-id", 0);
	id[0] = leaf_num(node, "priority", 0) << 4 | (num >> 8 & 0x0f);
	id[1] = num & 0xff;

	return true;
}

static const char *const stp_states[] = {
	"disabled", "blocking", "listening", "learning", "forwarding",
};

static void load_base(const struct bridge *br)
{
	uint8_t mac[6];
	size_t i;

	if (leaf_mac(br->iface, "phys-address", mac))
		mib_set_buf(base.row, 1, ASN_OCTET_STR, mac, sizeof(mac));
	mib_set_num(base.row, 2, ASN_INTEGER32, br->num);
	mib_set_num(base.row, 3, ASN_INTEGER, 2);	/* transparent-only */

	for (i = 0; i < br->num; i++) {
		struct mib_row *row = mib_row_new(&base_ports);

		if (!row)
			return;

		mib_row_index_num(row, ASN_INTEGER, br->port[i].num);
		mib_set_num(row, 1, ASN_INTEGER32, br->port[i].num);
		mib_set_num(row, 2, ASN_INTEGER32, br->port[i].ifindex);
		mib_set_zero_oid(row, 3);
		mib_row_add(&base_ports, row);
	}
}

static void load_stp_port(const struct br_port *port)
{
	struct lyd_node *pstp = lydx_get_child(port->bp, "stp");
	struct lyd_node *cist = pstp ? lydx_get_child(pstp, "cist") : NULL;
	struct lyd_node *node;
	struct mib_row *row;
	uint8_t id[8];

	if (!cist)
		return;

	row = mib_row_new(&stp_ports);
	if (!row)
		return;

	mib_row_index_num(row, ASN_INTEGER, port->num);
	mib_set_num(row, 1, ASN_INTEGER32, port->num);
	if (port_id(cist, id))
		mib_set_num(row, 2, ASN_INTEGER32, id[0] & 0xf0);
	/* RSTP discarding is blocking(2) */
	mib_set_num(row, 3, ASN_INTEGER, leaf_enum(cist, "state", stp_states, NELEMS(stp_states), 2));
	mib_set_num(row, 4, ASN_INTEGER, 1);	/* enabled */

	if (lydx_get_cattr(cist, "external-path-cost")) {
		long cost = leaf_num(cist, "external-path-cost", 0);

		mib_set_num(row, 5, ASN_INTEGER32, cost > 65535 ? 65535 : cost);
		mib_set_num(row, 11, ASN_INTEGER32, cost);
	}

	node = lydx_get_child(cist, "designated");
	if (node) {
		if (bridge_id(node, "root-id", id))
			mib_set_buf(row, 6, ASN_OCTET_STR, id, 8);
		mib_set_leaf(row, 7, ASN_INTEGER32, node, "root-path-cost", 1);
		if (bridge_id(node, "bridge-id", id))
			mib_set_buf(row, 8, ASN_OCTET_STR, id, 8);
		if (port_id(node, id))
			mib_set_buf(row, 9, ASN_OCTET_STR, id, 2);
	}

	mib_set_leaf(row, 10, ASN_COUNTER, lydx_get_child(pstp, "statistics"), "to-forwarding", 1);

	mib_row_add(&stp_ports, row);
}

static void load_stp(const struct bridge *br)
{
	struct lyd_node *bstp = lydx_get_child(br->node, "stp");
	struct lyd_node *cist = bstp ? lydx_get_child(bstp, "cist") : NULL;
	struct lyd_node *node;
	uint8_t id[8];
	time_t when;
	size_t i;

	if (!cist)
		return;

	mib_set_num(stp.row, 1, ASN_INTEGER, 3);	/* ieee8021d */
	if (bridge_id(cist, "bridge-id", id))
		mib_set_num(stp.row, 2, ASN_INTEGER32, id[0] << 8 | id[1]);

	node = lydx_get_child(cist, "topology-change");
	if (node && leaf_time(node, "time", &when)) {
		time_t now = time(NULL);

		mib_set_num(stp.row, 3, ASN_TIMETICKS, now > when ? (now - when) * 100 : 0);
	}
	mib_set_leaf(stp.row, 4, ASN_COUNTER, node, "count", 1);

	if (bridge_id(cist, "root-id", id))
		mib_set_buf(stp.row, 5, ASN_OCTET_STR, id, 8);
	mib_set_leaf(stp.row, 6, ASN_INTEGER32, cist, "root-path-cost", 1);
	mib_set_num(stp.row, 7, ASN_INTEGER32,
		    bridge_port_num(br, lydx_get_cattr(cist, "root-port")));

	/* Timeout, in hundredths of a second */
	node = lydx_get_child(bstp, "root-times");
	mib_set_leaf(stp.row, 8, ASN_INTEGER32, node, "max-age", 100);
	/* The hello time is the bridge's own, the root's is not known */
	mib_set_leaf(stp.row, 9, ASN_INTEGER32, bstp, "hello-time", 100);
	mib_set_leaf(stp.row, 11, ASN_INTEGER32, node, "forward-delay", 100);
	mib_set_leaf(stp.row, 12, ASN_INTEGER32, bstp, "max-age", 100);
	mib_set_leaf(stp.row, 13, ASN_INTEGER32, bstp, "hello-time", 100);
	mib_set_leaf(stp.row, 14, ASN_INTEGER32, bstp, "forward-delay", 100);

	for (i = 0; i < br->num; i++)
		load_stp_port(&br->port[i]);
}

void bridge_mib_load(const struct bridge *br)
{
	load_base(br);
	load_stp(br);

	mib_set_leaf(tp.row, 2, ASN_INTEGER32, br->node, "aging-time", 1);
}

/* Indexed by address alone, so only for a bridge without VLANs */
void bridge_mib_fdb(const struct bridge *br, const struct fdb_entry *entry, size_t num)
{
	size_t i;

	if (br->vlan_filtering)
		return;

	for (i = 0; i < num; i++) {
		struct mib_row *row = mib_row_new(&tp_fdb);

		if (!row)
			return;

		mib_row_index_buf(row, ASN_INDEX_FIXED_STR, entry[i].mac, sizeof(entry[i].mac));
		mib_set_buf(row, 1, ASN_OCTET_STR, entry[i].mac, sizeof(entry[i].mac));
		mib_set_num(row, 2, ASN_INTEGER32, entry[i].port);
		mib_set_num(row, 3, ASN_INTEGER, entry[i].status);
		mib_row_add(&tp_fdb, row);
	}
}

void bridge_mib_init(void)
{
	mib_scalars_register(&bridge_source, &base);
	mib_table_register(&bridge_source, &base_ports);
	mib_scalars_register(&bridge_source, &stp);
	mib_table_register(&bridge_source, &stp_ports);
	mib_scalars_register(&bridge_source, &tp);
	mib_table_register(&fdb_source, &tp_fdb);
}
