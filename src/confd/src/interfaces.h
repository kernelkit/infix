/* SPDX-License-Identifier: BSD-3-Clause */

#ifndef CONFD_INTERFACES_H_
#define CONFD_INTERFACES_H_

#include "core.h"
#include "cni.h"

#define IF_XPATH      "/ietf-interfaces:interfaces/interface"
#define IF_VLAN_XPATH "%s/infix-interfaces:vlan"

#define ERR_IFACE(_iface, _err, _fmt, ...)				\
	({								\
		ERROR("%s: " _fmt, lydx_get_cattr(_iface, "name"),	\
		      ##__VA_ARGS__);					\
		_err;							\
	})

#define DEBUG_IFACE(_iface, _fmt, ...)				\
	DEBUG("%s: " _fmt, lydx_get_cattr(_iface, "name"), ##__VA_ARGS__)

#define ONOFF(boolean) boolean ? "on" : "off"

#define IFTYPES(_map) \
	_map(IFT_BRIDGE, "infix-if-type:bridge")	\
	_map(IFT_DUMMY,  "infix-if-type:dummy")		\
	_map(IFT_ETH,    "infix-if-type:ethernet")	\
	_map(IFT_GRE,    "infix-if-type:gre")		\
	_map(IFT_GRETAP, "infix-if-type:gretap")	\
	_map(IFT_LAG,    "infix-if-type:lag")		\
	_map(IFT_LO,     "infix-if-type:loopback")	\
	_map(IFT_MODEM,  "infix-if-type:modem")		\
	_map(IFT_VETH,   "infix-if-type:veth")		\
	_map(IFT_VLAN,   "infix-if-type:vlan")		\
	_map(IFT_VXLAN,  "infix-if-type:vxlan")		\
	_map(IFT_WIFI,   "infix-if-type:wifi")		\
	_map(IFT_WIREGUARD,"infix-if-type:wireguard")	\
	_map(IFT_PPPOE,  "infix-if-type:pppoe")		\
/*  */

enum iftype {
#define ift_enum(_enum, _str) _enum,
	IFTYPES(ift_enum)
#undef ift_enum

	IFT_UNKNOWN
};

static inline enum iftype iftype_from_str(const char *typestr)
{
#define ift_cmp(_enum, _str) if (!strcmp(typestr, _str)) return _enum;
	IFTYPES(ift_cmp)
#undef ift_cmp
	return IFT_UNKNOWN;
}

static inline enum iftype iftype_from_iface(struct lyd_node *ifn)
{
	const char *typestr = lydx_get_cattr(ifn, "type");

	if (!typestr)
		return IFT_UNKNOWN;

	return iftype_from_str(typestr);
}

static inline const char *bridge_tagtype2str(const char *type)
{
	if (!strcmp(type, "ieee802-dot1q-types:c-vlan"))
		return "802.1Q";
	else if (!strcmp(type, "ieee802-dot1q-types:s-vlan"))
		return "802.1ad";

	return NULL;
}

static inline struct lyd_node *get_master(struct lyd_node *cif)
{
	struct lyd_node *node;

	node = lydx_get_descendant(lyd_child(cif), "bridge-port", NULL);
	if (node)
		return lydx_get_child(node, "bridge");

	node = lydx_get_descendant(lyd_child(cif), "lag-port", NULL);
	if (node)
		return lydx_get_child(node, "lag");

	return NULL;
}

static inline bool is_member_port(struct lyd_node *cif)
{
	if (get_master(cif))
		return true;
	return false;
}

json_t *iface_quirk(const char *ifname, const char *quirkname);
bool iface_has_quirk(const char *ifname, const char *quirkname);


/* ieee802-ethernet-interface.c */
int netdag_gen_ethtool(struct dagger *net, struct lyd_node *cif, struct lyd_node *dif);
int ethernet_rpc_init(struct confd *confd);

/* interfaces.c */
const char *get_chassis_addr(void);
int interface_get_phys_addr(struct lyd_node *cif, char *mac);
int link_gen_address(struct lyd_node *cif, FILE *ip);
int interfaces_get_all_l3(const struct lyd_node *tree, char ***ifaces);
int interfaces_validate_keys(sr_session_ctx_t *session, struct lyd_node *config);

/* ip.c */
int ifchange_cand_infer_ipv4_prefix(sr_session_ctx_t *session, const sr_val_t *val);
int netdag_gen_ipv6_autoconf(struct dagger *net, struct lyd_node *cif,
			     struct lyd_node *dif, FILE *ip);
int netdag_gen_ipv4_autoconf(struct dagger *net, struct lyd_node *cif,
			     struct lyd_node *dif);
int netdag_gen_ip_addrs(struct dagger *net, FILE *ip, const char *proto,
			struct lyd_node *cif, struct lyd_node *dif);
int netdag_gen_ip_neighs(struct dagger *net, FILE *ip, const char *proto,
			 struct lyd_node *cif, struct lyd_node *dif);

/* if-bridge.c */
int bridge_mstpd_gen(struct lyd_node *cifs);
int bridge_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip, int add);
int bridge_add_deps(struct lyd_node *cif);
int bridge_rpc_init(struct confd *confd);
/* if-bridge-mcd.c */
int bridge_mcd_gen(struct lyd_node *cifs);
/* if-bridge-port.c */
int bridge_port_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip);

/* if-wifi.c */
typedef enum wifi_mode_t {
	wifi_station,
	wifi_ap,
	wifi_mesh,
	wifi_wds,
	wifi_unknown
} wifi_mode_t;

int wifi_validate_secret(sr_session_ctx_t *session, struct lyd_node *cif);
int wifi_add_deps(struct lyd_node *cif);
int wifi_add_iface(struct lyd_node *cif, struct dagger *net);
int wifi_del_iface(struct lyd_node *dif, struct dagger *net);
int wifi_mode_changed(struct lyd_node *wifi);
int wifi_gen_settings(sr_session_ctx_t *session, struct lyd_node *dif,
		      struct lyd_node *cif, struct dagger *net);
int wifi_gen_station(struct lyd_node *cif);
int wifi_gen_mesh(struct lyd_node *cif);
wifi_mode_t wifi_get_mode(struct lyd_node *wifi);
int wifi_center_chan_80(int ch);
int wifi_center_chan_160(int ch);
int wifi_rpc_init(struct confd *confd);

/* if-gre.c */
int gre_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip);

/* if-lag.c */
int lag_port_gen(struct lyd_node *dif, struct lyd_node *cif);
int lag_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip, int add);
int lag_add_deps(struct lyd_node *cif);

/* if-veth.c */
bool veth_is_primary(struct lyd_node *cif);
int ifchange_cand_infer_veth(sr_session_ctx_t *session, const char *path);
int veth_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip);
int veth_add_deps(struct lyd_node *cif);

/* if-vlan.c */
int ifchange_cand_infer_vlan(sr_session_ctx_t *session, const char *path);
int vlan_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip);
int vlan_add_deps(struct lyd_node *cif);

/* dhcp-common.c */
int ifchange_cand_infer_dhcp(sr_session_ctx_t *session, const char *path);

/* if-vxlan.c */
int vxlan_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip);

/* if-ppp.c, PPP links, so far only PPPoE */
#ifdef HAVE_PPPOE
int ppp_validate_secret(sr_session_ctx_t *session, struct lyd_node *cif);
int ppp_gen(sr_session_ctx_t *session, struct lyd_node *dif, struct lyd_node *cif,
	    struct dagger *net);
int ppp_del(struct lyd_node *dif, struct dagger *net);
int ppp_add_deps(struct lyd_node *cif);
#else
static inline int ppp_validate_secret(sr_session_ctx_t *session, struct lyd_node *cif) { return 0; }
static inline int ppp_gen(sr_session_ctx_t *session, struct lyd_node *dif, struct lyd_node *cif,
			  struct dagger *net) { return 0; }
static inline int ppp_del(struct lyd_node *dif, struct dagger *net) { return 0; }
static inline int ppp_add_deps(struct lyd_node *cif) { return 0; }
#endif

/* if-modem.c */
int modem_add_iface(struct lyd_node *cif, struct dagger *net);
int modem_del_iface(struct lyd_node *dif, struct dagger *net);

/* if-mirror.c */
int mirror_validate(sr_session_ctx_t *session, struct lyd_node *cifs);
int netdag_gen_mirror(struct dagger *net, const char *ifname, struct lyd_node *cif,
		      struct lyd_node *dif);

/* if-qos.c */
int qos_rpc_init(struct confd *confd);
int netdag_gen_qos(sr_session_ctx_t *session, struct dagger *net, struct lyd_node *cif,
		   struct lyd_node *dif);

/* infix-if-wireguard */
int wireguard_validate_peers(sr_session_ctx_t *session, struct lyd_node *cif);
int wireguard_gen(struct lyd_node *dif, struct lyd_node *cif, FILE *ip,  struct dagger *net);

#endif /* CONFD_INTERFACES_H_ */
