/* SPDX-License-Identifier: BSD-3-Clause */

#include <stdio.h>
#include <stdlib.h>

#include "bridge.h"

#define XPATH_IFACES "/ietf-interfaces:interfaces"
#define XPATH_FDB    XPATH_IFACES "/interface[name='%s']/infix-interfaces:bridge/get-forwarding-database"

static struct bridge bridge;

int bridge_port_num(const struct bridge *br, const char *name)
{
	size_t i;

	for (i = 0; name && i < br->num; i++) {
		if (!strcmp(br->port[i].name, name))
			return br->port[i].num;
	}

	return 0;
}

/* PortList of the ports in the leaf-list name, returns its length. */
size_t bridge_portlist(const struct bridge *br, struct lyd_node *parent,
		       const char *name, uint8_t list[BR_PORTLIST_LEN])
{
	struct lyd_node *node;

	memset(list, 0, BR_PORTLIST_LEN);

	LYX_LIST_FOR_EACH(lyd_child(parent), node, name) {
		int num = bridge_port_num(br, lyd_get_value(node));

		if (num)
			list[(num - 1) / 8] |= 0x80 >> ((num - 1) % 8);
	}

	return br->num ? (br->port[br->num - 1].num + 7) / 8 : 0;
}

static void bridge_reset(void)
{
	free(bridge.port);
	memset(&bridge, 0, sizeof(bridge));
}

static int port_cmp(const void *a, const void *b)
{
	return ((const struct br_port *)a)->num - ((const struct br_port *)b)->num;
}

static bool bridge_find(struct lyd_node *ifaces)
{
	struct lyd_node *iface;
	int lowest = 0;

	LYX_LIST_FOR_EACH(lyd_child(ifaces), iface, "interface") {
		struct lyd_node *node = lydx_get_child(iface, "bridge");
		int ifindex = leaf_num(iface, "if-index", 0);

		if (!node || !ifindex)
			continue;
		if (lowest && ifindex > lowest)
			continue;

		bridge.iface = iface;
		bridge.node  = node;
		lowest       = ifindex;
	}
	if (!bridge.iface)
		return false;

	strlcpy(bridge.name, leaf_str(bridge.iface, "name"), sizeof(bridge.name));
	bridge.vlan_filtering = lydx_get_child(bridge.node, "vlans") != NULL;

	LYX_LIST_FOR_EACH(lyd_child(ifaces), iface, "interface") {
		struct lyd_node *bp = lydx_get_child(iface, "bridge-port");
		const char *name = leaf_str(iface, "name");
		struct br_port *port;
		int num;

		if (!bp || strcmp(leaf_str(bp, "bridge"), bridge.name))
			continue;

		num = leaf_num(bp, "port-number", 0);
		if (num < 1 || num > BR_PORT_MAX)
			continue;

		port = realloc(bridge.port, (bridge.num + 1) * sizeof(*port));
		if (!port)
			break;
		bridge.port = port;

		port = &bridge.port[bridge.num++];
		memset(port, 0, sizeof(*port));
		strlcpy(port->name, name, sizeof(port->name));
		port->ifindex = leaf_num(iface, "if-index", 0);
		port->num     = num;
		port->bp      = bp;
	}
	if (bridge.num)
		qsort(bridge.port, bridge.num, sizeof(bridge.port[0]), port_cmp);

	return true;
}

static void bridge_load(void)
{
	sr_data_t *data;

	bridge_reset();

	data = data_get(XPATH_IFACES);
	if (!data)
		return;

	if (data->tree && bridge_find(data->tree)) {
		bridge_mib_load(&bridge);
		q_bridge_mib_load(&bridge);
	}

	bridge.iface = bridge.node = NULL;
	sr_release_data(data);
}

static int fdb_status(const char *state)
{
	if (!strcmp(state, "dynamic"))
		return 3;	/* learned */
	if (!strcmp(state, "local"))
		return 4;	/* self */
	if (!strcmp(state, "static"))
		return 5;	/* mgmt */

	return 1;		/* other */
}

static int fdb_cmp(const void *a, const void *b)
{
	const struct fdb_entry *x = a, *y = b;

	return x->vid != y->vid ? x->vid - y->vid : memcmp(x->mac, y->mac, sizeof(x->mac));
}

/* Sorted first, a table takes rows fastest in index order */
static void fdb_load(void)
{
	struct lyd_node *output, *node;
	struct fdb_entry *entry;
	sr_data_t *reply;
	char xpath[160];
	size_t num = 0;

	if (!bridge.name[0])
		return;

	snprintf(xpath, sizeof(xpath), XPATH_FDB, bridge.name);
	reply = data_action(xpath, &output);
	if (!reply)
		return;

	LYX_LIST_FOR_EACH(lyd_child(output), node, "entry")
		num++;
	entry = calloc(num ?: 1, sizeof(*entry));
	if (!entry)
		goto done;

	num = 0;
	LYX_LIST_FOR_EACH(lyd_child(output), node, "entry") {
		struct fdb_entry *e = &entry[num];

		if (!leaf_mac(node, "address", e->mac))
			continue;

		e->vid    = leaf_num(node, "vid", 0);
		e->port   = bridge_port_num(&bridge, lydx_get_cattr(node, "port"));
		e->status = fdb_status(leaf_str(node, "state"));
		num++;
	}
	qsort(entry, num, sizeof(*entry), fdb_cmp);

	bridge_mib_fdb(&bridge, entry, num);
	q_bridge_mib_fdb(&bridge, entry, num);
	free(entry);
done:
	sr_release_data(reply);
}

struct mib_source bridge_source = { .ttl = 5,  .load = bridge_load };
struct mib_source fdb_source    = { .ttl = 30, .load = fdb_load, .needs = &bridge_source };
