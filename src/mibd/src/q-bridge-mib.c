/* SPDX-License-Identifier: BSD-3-Clause */
/* Q-BRIDGE-MIB, RFC 4363 */

#include "bridge.h"

#define DOT1Q   1, 3, 6, 1, 2, 1, 17, 7, 1
#define VID_MAX 4094

static struct mib_scalars base = {
	.name = "dot1qBase", MIB_OID(DOT1Q, 1), .ids = { 1, 2, 3, 4, 5 },
};
static struct mib_table fdbs = {
	.name = "dot1qFdbTable", MIB_OID(DOT1Q, 2, 1),
	.index = { ASN_UNSIGNED }, .min_col = 2, .max_col = 2,
};
static struct mib_table tp_fdb = {
	.name = "dot1qTpFdbTable", MIB_OID(DOT1Q, 2, 2),
	.index = { ASN_UNSIGNED, ASN_INDEX_FIXED_STR }, .min_col = 2, .max_col = 3,
};
static struct mib_table vlan_current = {
	.name = "dot1qVlanCurrentTable", MIB_OID(DOT1Q, 4, 2),
	.index = { ASN_TIMETICKS, ASN_UNSIGNED }, .min_col = 3, .max_col = 6,
};
static struct mib_table vlan_static = {
	.name = "dot1qVlanStaticTable", MIB_OID(DOT1Q, 4, 3),
	.index = { ASN_UNSIGNED }, .max_col = 5,
};
static struct mib_table port_vlan = {
	.name = "dot1qPortVlanTable", MIB_OID(DOT1Q, 4, 5),
	.index = { ASN_INTEGER }, .max_col = 1,
};

/* No VLAN is registered dynamically, so the current and static tables agree */
static void load_vlan(const struct bridge *br, struct lyd_node *vlan)
{
	uint8_t egress[BR_PORTLIST_LEN], untagged[BR_PORTLIST_LEN], none[BR_PORTLIST_LEN] = { 0 };
	long vid = leaf_num(vlan, "vid", 0);
	struct mib_row *row;
	size_t len, i;

	len = bridge_portlist(br, vlan, "tagged", egress);
	bridge_portlist(br, vlan, "untagged", untagged);
	for (i = 0; i < len; i++)
		egress[i] |= untagged[i];

	row = mib_row_new(&vlan_current);
	if (row) {
		mib_row_index_num(row, ASN_TIMETICKS, 0);
		mib_row_index_num(row, ASN_UNSIGNED, vid);
		mib_set_num(row, 3, ASN_UNSIGNED32, vid);
		mib_set_buf(row, 4, ASN_OCTET_STR, egress, len);
		mib_set_buf(row, 5, ASN_OCTET_STR, untagged, len);
		mib_set_num(row, 6, ASN_INTEGER, 2);	/* permanent */
		mib_row_add(&vlan_current, row);
	}

	row = mib_row_new(&vlan_static);
	if (row) {
		mib_row_index_num(row, ASN_UNSIGNED, vid);
		mib_set_str(row, 1, "");
		mib_set_buf(row, 2, ASN_OCTET_STR, egress, len);
		mib_set_buf(row, 3, ASN_OCTET_STR, none, len);
		mib_set_buf(row, 4, ASN_OCTET_STR, untagged, len);
		mib_set_num(row, 5, ASN_INTEGER, 1);	/* active */
		mib_row_add(&vlan_static, row);
	}
}

void q_bridge_mib_load(const struct bridge *br)
{
	struct lyd_node *vlans, *vlan;
	long num = 0;
	size_t i;

	if (!br->vlan_filtering)
		return;

	vlans = lydx_get_child(br->node, "vlans");
	LYX_LIST_FOR_EACH(lyd_child(vlans), vlan, "vlan") {
		load_vlan(br, vlan);
		num++;
	}

	mib_set_num(base.row, 1, ASN_INTEGER, 1);	/* version1 */
	mib_set_num(base.row, 2, ASN_INTEGER32, VID_MAX);
	mib_set_num(base.row, 3, ASN_UNSIGNED32, VID_MAX);
	mib_set_num(base.row, 4, ASN_UNSIGNED32, num);
	mib_set_num(base.row, 5, ASN_INTEGER, 2);	/* GVRP disabled */

	for (i = 0; i < br->num; i++) {
		struct mib_row *row;

		if (!lydx_get_cattr(br->port[i].bp, "pvid"))
			continue;

		row = mib_row_new(&port_vlan);
		if (!row)
			return;

		mib_row_index_num(row, ASN_INTEGER, br->port[i].num);
		mib_set_leaf(row, 1, ASN_UNSIGNED32, br->port[i].bp, "pvid", 1);
		mib_row_add(&port_vlan, row);
	}
}

static void load_fdb(int vid, unsigned long learned)
{
	struct mib_row *row = mib_row_new(&fdbs);

	if (!row)
		return;

	mib_row_index_num(row, ASN_UNSIGNED, vid);
	mib_set_num(row, 2, ASN_COUNTER, learned);
	mib_row_add(&fdbs, row);
}

/* Each VLAN learns on its own, so the VLAN ID is the FDB ID. */
void q_bridge_mib_fdb(const struct bridge *br, const struct fdb_entry *entry, size_t num)
{
	unsigned long learned = 0;
	size_t i;

	if (!br->vlan_filtering)
		return;

	for (i = 0; i < num; i++) {
		const struct fdb_entry *e = &entry[i];
		struct mib_row *row;

		if (e->vid < 1 || e->vid > VID_MAX)
			continue;

		row = mib_row_new(&tp_fdb);
		if (!row)
			return;

		mib_row_index_num(row, ASN_UNSIGNED, e->vid);
		mib_row_index_buf(row, ASN_INDEX_FIXED_STR, e->mac, sizeof(e->mac));
		mib_set_num(row, 2, ASN_INTEGER32, e->port);
		mib_set_num(row, 3, ASN_INTEGER, e->status);
		mib_row_add(&tp_fdb, row);

		if (e->status == 3)
			learned++;
		if (i + 1 == num || entry[i + 1].vid != e->vid) {
			load_fdb(e->vid, learned);
			learned = 0;
		}
	}
}

void q_bridge_mib_init(void)
{
	mib_scalars_register(&bridge_source, &base);
	mib_table_register(&fdb_source, &fdbs);
	mib_table_register(&fdb_source, &tp_fdb);
	mib_table_register(&bridge_source, &vlan_current);
	mib_table_register(&bridge_source, &vlan_static);
	mib_table_register(&bridge_source, &port_vlan);
}
