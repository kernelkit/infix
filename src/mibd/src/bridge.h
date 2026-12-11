/* SPDX-License-Identifier: BSD-3-Clause */

#ifndef MIBD_BRIDGE_H_
#define MIBD_BRIDGE_H_

#include <net/if.h>

#include "mibd.h"

/* The kernel numbers bridge ports 1-1023 */
#define BR_PORT_MAX     1023
#define BR_PORTLIST_LEN ((BR_PORT_MAX + 7) / 8)

/*
 * BRIDGE-MIB and Q-BRIDGE-MIB describe one bridge.  With several, the
 * one with the lowest if-index is served.  The nodes are only valid
 * while the bridge source loads.
 */
struct br_port {
	char  name[IFNAMSIZ];
	int   ifindex;
	int   num;		/* dot1dBasePort */

	struct lyd_node *bp;	/* bridge-port container */
};

struct bridge {
	char  name[IFNAMSIZ];
	bool  vlan_filtering;

	struct br_port *port;
	size_t          num;

	struct lyd_node *iface;
	struct lyd_node *node;	/* bridge container */
};

struct fdb_entry {
	uint8_t mac[6];
	int     vid;		/* 0: none */
	int     port;		/* dot1dBasePort, 0: the bridge itself */
	int     status;		/* dot1dTpFdbStatus */
};

extern struct mib_source bridge_source;
extern struct mib_source fdb_source;

int    bridge_port_num(const struct bridge *br, const char *name);
size_t bridge_portlist(const struct bridge *br, struct lyd_node *parent,
		       const char *name, uint8_t list[BR_PORTLIST_LEN]);

/* The FDB entries are sorted by vid, then mac */
void bridge_mib_load(const struct bridge *br);
void bridge_mib_fdb (const struct bridge *br, const struct fdb_entry *entry, size_t num);

void q_bridge_mib_load(const struct bridge *br);
void q_bridge_mib_fdb (const struct bridge *br, const struct fdb_entry *entry, size_t num);

#endif /* MIBD_BRIDGE_H_ */
