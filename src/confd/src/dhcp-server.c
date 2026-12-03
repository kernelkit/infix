/* SPDX-License-Identifier: BSD-3-Clause */

#include <assert.h>
#include <ctype.h>
#include <ifaddrs.h>

#include <srx/common.h>
#include <srx/lyx.h>
#include <srx/srx_val.h>

#include "core.h"
#include "dhcp-common.h"

#define MODULE			"infix-dhcp-server"
#define ROOT_XPATH		"/infix-dhcp-server:"
#define CFG_XPATH		ROOT_XPATH "dhcp-server"

#define DNSMASQ_GLOBAL_OPTS     "/etc/dnsmasq.d/global-opts.conf"
#define DNSMASQ_SUBNET_FMT      "/etc/dnsmasq.d/%s.conf"
#define DNSMASQ_LEASES          "/var/lib/misc/dnsmasq.leases"
#define DBUS_NAME_DNSMASQ	"uk.org.thekelleys.dnsmasq"

#define DEFAULT_LEASETIME	300  /* seconds */
#define MAX_LEASE_COUNT		1024 /* max. number of leases */
#define MAX_RELAY_SERVER	2    /* max. number of relay servers */


static const char *subnet_tag(const char *subnet)
{
	unsigned int a, b, c, d, m;
	static char tag[32];

	sscanf(subnet, "%u.%u.%u.%u/%u", &a, &b, &c, &d, &m);

	if (m == 8)	   /* Class A */
		snprintf(tag, sizeof(tag), "net-%u", a);
	else if (m == 16)  /* Class B */
		snprintf(tag, sizeof(tag), "net-%u-%u", a, b);
	else if (m == 24)  /* Class C */
		snprintf(tag, sizeof(tag), "net-%u-%u-%u", a, b, c);
	else {
		/* Non-classful, use full format */
		snprintf(tag, sizeof(tag), "net-%u-%u-%u-%u-%u",
			a, b, c, d, m);
	}

	return tag;
}

static const char *host_tag(const char *subnet, const char *addr)
{
	unsigned int a, b, c, d;
	static char tag[128];

	sscanf(addr, "%u.%u.%u.%u", &a, &b, &c, &d);

	if (!subnet)
		snprintf(tag, sizeof(tag), "host-%u-%u-%u-%u", a, b, c, d);
	else
		snprintf(tag, sizeof(tag), "%s-host-%u-%u-%u-%u", subnet, a, b, c, d);

	return tag;
}

static const char *tag_prefix(const char *tag)
{
	static char prefix[160];

	if (!tag)
		return "";

	snprintf(prefix, sizeof(prefix), "tag:%s,", tag);
	return prefix;
}

static int configure_options(FILE *fp, struct lyd_node *cfg, const char *tag)
{
	struct lyd_node *option;

	LYX_LIST_FOR_EACH(lyd_child(cfg), option, "option") {
		struct lyd_node *id = lydx_get_child(option, "id");
		struct lyd_node *suboption;
		const char *val;
		int num;

		num = dhcp_option_lookup(id);
		if (num == -1) {
			ERROR("Unknown option %s", lyd_get_value(id));
			return -1;
		}

		/*
		 * val is validated by the yang model for each of the various
		 * attributes 'address', 'name', and 'string'.  in the future
		 * we may add 'value' as well, for hexadecimal data
		 */
		val = lydx_get_cattr(option, "name")
			?: lydx_get_cattr(option, "string")
			?: lydx_get_cattr(option, "hex")
			?: NULL;
		if (!val) {
			val = lydx_get_cattr(option, "address");
			if (val && !strcmp(val, "auto"))
				val = "0.0.0.0";
		}

		if (val) {
			fprintf(fp, "dhcp-option=%s%d,%s\n", tag_prefix(tag), num, val);
		} else if ((suboption = lydx_get_descendant(option, "option", "static-route", NULL))) {
			struct lyd_node *net;

			LYX_LIST_FOR_EACH(suboption, net, "static-route") {
				fprintf(fp, "dhcp-option=%s%d,%s,%s\n", tag_prefix(tag), num,
					lydx_get_cattr(net, "destination"),
					lydx_get_cattr(net, "next-hop"));
			}
		} else {
			ERROR("Unknown value to option %s", lyd_get_value(id));
			return -1;
		}
	}

	return 0;
}

static void configure_boot(FILE *fp, struct lyd_node *cfg, const char *tag)
{
	struct lyd_node *boot = lydx_get_child(cfg, "boot");
	const char *addr, *name;

	if (!boot)
		return;

	addr = lydx_get_cattr(boot, "server-address");
	name = lydx_get_cattr(boot, "server-name");
	if (!addr || !strcmp(addr, "auto"))
		addr = NULL;

	fprintf(fp, "dhcp-boot=%s%s", tag_prefix(tag), lydx_get_cattr(boot, "file"));
	if (name || addr)
		fprintf(fp, ",%s%s%s", name ?: "", addr ? "," : "", addr ?: "");
	fputc('\n', fp);
}

static const char *host_match(struct lyd_node *match, const char **id, int *quote)
{
	struct {
		const char *key;
		const char *prefix; /* dnsmasq prefix */
	} choice[] = {
		{ "mac-address", NULL  },
		{ "hostname",    NULL  },
		{ "client-id",   "id:" }
	};

	if (!match)
		return NULL;

	for (size_t i = 0; i < NELEMS(choice); i++) {
		struct lyd_node *node, *sub;
		const char *value;

		node = lydx_get_child(match, choice[i].key);
		if (!node)
			continue;

		*id = choice[i].prefix;
		value = lyd_get_value(node);
		if (value)
			return value;

		/* The client-id setting is has a qualifier */
		sub = lydx_get_child(node, "str");
		if (sub) {
			*quote = 1;
			return lyd_get_value(sub);
		}
		sub = lydx_get_child(node, "hex");
		if (sub)
			return lyd_get_value(sub);
	}

	return NULL;
}

/* Colon separated hex, a single byte with a trailing colon or dnsmasq takes it as text */
static void fput_id(FILE *fp, struct lyd_node *id)
{
	const char *str = lydx_get_cattr(id, "str");
	const char *hex = lydx_get_cattr(id, "hex");
	int single;

	if (str) {
		single = !str[1];
		for (; *str; str++)
			fprintf(fp, "%02x%s", (unsigned char)*str, str[1] ? ":" : "");
	} else {
		single = !strchr(hex, ':');
		fputs(hex, fp);
	}

	if (single)
		fputc(':', fp);
}

/*
 * Tags for the sub-options of option 82 to match on, in dhcp-host with
 * any MAC address.  Returns the dhcp-host match, NULL if nothing is set.
 */
static const char *option82_match(FILE *fp, struct lyd_node *opt82, const char *tag)
{
	static const char *sub[][2] = {
		{ "circuit-id", "dhcp-circuitid" },
		{ "remote-id",  "dhcp-remoteid"  },
	};
	static char match[256];
	size_t len = 0;

	for (size_t i = 0; i < NELEMS(sub); i++) {
		struct lyd_node *id = lydx_get_child(opt82, sub[i][0]);

		if (!lydx_get_child(id, "str") && !lydx_get_child(id, "hex"))
			continue;

		fprintf(fp, "%s=set:%s-%s,", sub[i][1], tag, sub[i][0]);
		fput_id(fp, id);
		fputc('\n', fp);
		len += snprintf(match + len, sizeof(match) - len, "tag:%s-%s,", tag, sub[i][0]);
	}
	if (!len)
		return NULL;

	snprintf(match + len, sizeof(match) - len, "*:*:*:*:*:*");

	return match;
}

/* the address is a key in the host node, so is guaranteed to be set */
static int configure_host(FILE *fp, struct lyd_node *host, const char *subnet)
{
	const char *ip = lydx_get_cattr(host, "address");
	const char *tag = host_tag(NULL, ip);
	struct lyd_node *opt82 = lydx_get_descendant(lyd_child(host), "match", "option82", NULL);
	const char *match, *id = NULL, *name;
	int quote = 0;

	if (opt82) {
		fprintf(fp, "\n# Host %s option 82 match\n", ip);
		match = option82_match(fp, opt82, tag);
	} else {
		match = host_match(lydx_get_child(host, "match"), &id, &quote);
	}
	if (!match)
		return -1;

	fprintf(fp, "\n# Host specific options\n");
	if (configure_options(fp, host, tag))
		return -1;
	configure_boot(fp, host, tag);

	name = lydx_get_cattr(host, "hostname");

	/*
	 * set host-specific tag, allow options from that tag,
	 * also allow options from subnet
	 */
	fprintf(fp, "\n# Host %s specific options\n", ip);
	fprintf(fp, "dhcp-host=%s", id ? id : "");
	if (quote)
		fputq(match, fp);
	else
		fputs(match, fp);
	fprintf(fp, ",set:%s,set:%s,%s,%s%s%s%s\n", tag, subnet, ip,
		name ?: "", name ? "," : "", lydx_get_cattr(host, "lease-time"),
		lydx_is_enabled(host, "preempt") ? ",preempt" : "");

	return 0;
}

static void add(const char *subnet, struct lyd_node *cfg)
{
	const char *tag = subnet_tag(subnet);
	const char *val, *ifname;
	struct lyd_node *node;
	FILE *fp = NULL;
	int rc = 0;

	fp = fopenf("w", DNSMASQ_SUBNET_FMT, tag);
	if (!fp) {
		ERRNO("Failed creating dnsmasq conf for %s", subnet);
		return;
	}

	val = lydx_get_cattr(cfg, "description");
	fprintf(fp, "# Subnet %s%s%s\n", subnet, val ? " - " : "", val ?: "");

	if (debug)
		fprintf(fp, "log-dhcp\n");

	fprintf(fp, "\n# Common options for this subnet\n");
	rc = configure_options(fp, cfg, tag);
	if (rc)
		goto err;
	/* Before hosts: dnsmasq prepends dhcp-boot entries, first tag match wins */
	configure_boot(fp, cfg, tag);

	LYX_LIST_FOR_EACH(lyd_child(cfg), node, "host") {
		if ((rc = configure_host(fp, node, tag)))
			goto err;
	}

	/* Optional, may be used to limit scope of subnet */
	ifname = lydx_get_cattr(cfg, "if-name");

	if ((node = lydx_get_child(cfg, "pool"))) {
		const char *start, *end;

		start = lydx_get_cattr(node, "start-address");
		end   = lydx_get_cattr(node, "end-address");

		if (start && end) {
			fprintf(fp, "\n# Subnet pool %s - %s\n", start, end);
			fprintf(fp, "dhcp-range=%s%sset:%s,%s,%s,%s\n",
				ifname ?: "", ifname ? "," : "", tag,
				start, end, lydx_get_cattr(node, "lease-time"));
		}
	} else {
		unsigned int a, b, c, d, len;
		struct in_addr mask;

		/* Without a range the subnet is not served at all */
		if (sscanf(subnet, "%u.%u.%u.%u/%u", &a, &b, &c, &d, &len) == 5 && len <= 32) {
			mask.s_addr = len ? htonl(~0U << (32 - len)) : 0;
			fprintf(fp, "\n# Static hosts only\n");
			fprintf(fp, "dhcp-range=%s%sset:%s,%u.%u.%u.%u,static,%s\n",
				ifname ?: "", ifname ? "," : "", tag, a, b, c, d, inet_ntoa(mask));
		}
	}

err:
	fclose(fp);
}

static void del(const char *subnet, struct lyd_node *cfg)
{
	struct in_addr subnet_addr;
	FILE *fp, *next;
	int prefix_len;
	char line[512];

	fremove(DNSMASQ_SUBNET_FMT, subnet_tag(subnet));

	/* Parse subnet/prefix */
	if (sscanf(subnet, "%15[^/]/%d", line, &prefix_len) != 2)
		goto parse_err;
	if (inet_pton(AF_INET, line, &subnet_addr) != 1) {
	parse_err:
		ERRNO("Failed parsing DHCP server subnet %s for deletion", subnet);
		return;
	}

	fp = fopen(DNSMASQ_LEASES, "r");
	if (!fp)
		return;		/* Nothing to do here */

	/* Create temp file for new leases */
	next = fopen(DNSMASQ_LEASES"+", "w");
	if (!next) {
		ERRNO("Failed creating new leases file %s", DNSMASQ_LEASES"+");
		fclose(fp);
		return;
	}

	/* Copy non-matching leases */
	while (fgets(line, sizeof(line), fp)) {
		char mac[18], ip[16], name[64];
		struct in_addr lease_addr;
		unsigned int lease_time;
		uint32_t subnet_mask;

		if (sscanf(line, "%u %17s %15s %63s", &lease_time, mac, ip, name) < 3)
			continue;

		/* Check if IP is in subnet */
		if (inet_pton(AF_INET, ip, &lease_addr) != 1)
			continue;

		subnet_mask = htonl(~((1UL << (32 - prefix_len)) - 1));
		if ((lease_addr.s_addr & subnet_mask) == (subnet_addr.s_addr & subnet_mask))
			continue;  /* Skip matching lease */

		fputs(line, next);
	}

	fclose(fp);
	fclose(next);

	/* Replace old leases file */
	if (rename(DNSMASQ_LEASES"+", DNSMASQ_LEASES))
		ERRNO("Failed switching to new %s", DNSMASQ_LEASES);
}

int dhcp_server_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd)
{
	struct lyd_node *global, *cifs, *difs, *cif, *dif;
	int enabled = 0;
	sr_error_t err = 0;

	switch (event) {
	case SR_EV_DONE:
		break;
	case SR_EV_CHANGE:
	case SR_EV_ABORT:
	default:
		return SR_ERR_OK;
	}

	if (!lydx_get_xpathf(diff, CFG_XPATH))
		return SR_ERR_OK;

	global = lydx_get_descendant(config, "dhcp-server", NULL);
	enabled = lydx_is_enabled(global, "enabled");

	cifs = lydx_get_descendant(config, "dhcp-server", "subnet", NULL);
	difs = lydx_get_descendant(diff, "dhcp-server", "subnet", NULL);

	/* find the modified one, delete or recreate only that */
	LYX_LIST_FOR_EACH(difs, dif, "subnet") {
		const char *subnet = lydx_get_cattr(dif, "subnet");

		if (lydx_get_op(dif) == LYDX_OP_DELETE) {
			del(subnet, dif);
			continue;
		}

		LYX_LIST_FOR_EACH(cifs, cif, "subnet") {
			const char *cnet = lydx_get_cattr(cif, "subnet");

			if (strcmp(subnet, cnet))
				continue;

			if (!enabled || !lydx_is_enabled(cif, "enabled"))
				del(subnet, cif);
			else
				add(subnet, cif);
			break;
		}
	}

	if (enabled) {
		struct lyd_node *node;
		FILE *fp;

		fp = fopen(DNSMASQ_GLOBAL_OPTS, "w");
		if (!fp)
			goto err_done;

		node = lydx_get_xpathf(config, "/ietf-system:system/hostname");
		if (node) {
			const char *hostname = lyd_get_value(node);
			const char *ptr = hostname ? strchr(hostname, '.') : NULL;

			if (ptr)
				fprintf(fp, "domain = %s\n", ++ptr);
		}

		err = configure_options(fp, global, NULL);
		configure_boot(fp, global, NULL);
		fclose(fp);
		if (err)
			goto err_done;
	} else {
		erase(DNSMASQ_LEASES);
		erase(DNSMASQ_GLOBAL_OPTS);

		LYX_LIST_FOR_EACH(cifs, cif, "subnet") {
			const char *subnet = lydx_get_cattr(cif, "subnet");

			INFO("DHCP server globally disabled, stopping server on %s", subnet);
			del(subnet, cif);
		}
	}

	finit_reload("dnsmasq");
err_done:
	return err;
}

/* The default gateway and DNS server of a server that has none */
static void infer_options(sr_session_ctx_t *session)
{
	const char *opt[] = {
		"router",
		"dns-server",
	};
	size_t i, cnt = 0;

	if (srx_nitems(session, &cnt, CFG_XPATH "/option") || cnt)
		return;

	for (i = 0; i < NELEMS(opt); i++)
		srx_set_str(session, "auto", 0, CFG_XPATH "/option[id='%s']/address", opt[i]);
}

/* Pool .100 to .250 for a /24 subnet with neither pool nor static host */
static void infer_pool(sr_session_ctx_t *session, const char *subnet)
{
	unsigned int a, b, c, d, len;
	char addr[16];
	size_t cnt = 0;

	if (sscanf(subnet, "%u.%u.%u.%u/%u", &a, &b, &c, &d, &len) != 5 || len != 24)
		return;

	if (!srx_nitems(session, &cnt, CFG_XPATH "/subnet[subnet='%s']/pool", subnet) && cnt)
		return;
	if (!srx_nitems(session, &cnt, CFG_XPATH "/subnet[subnet='%s']/host", subnet) && cnt)
		return;

	snprintf(addr, sizeof(addr), "%u.%u.%u.100", a, b, c);
	srx_set_str(session, addr, 0, CFG_XPATH "/subnet[subnet='%s']/pool/start-address", subnet);
	snprintf(addr, sizeof(addr), "%u.%u.%u.250", a, b, c);
	srx_set_str(session, addr, 0, CFG_XPATH "/subnet[subnet='%s']/pool/end-address", subnet);
}

/* Only a new subnet is filled in, what the user removes stays removed */
static int cand(sr_session_ctx_t *session, uint32_t sub_id, const char *module,
		const char *path, sr_event_t event, unsigned request_id, void *priv)
{
	sr_change_iter_t *iter;
	sr_change_oper_t op;
	sr_val_t *old, *new;
	int created = 0;
	int err;

	if (event != SR_EV_UPDATE && event != SR_EV_CHANGE)
		return 0;

	err = sr_dup_changes_iter(session, CFG_XPATH "/subnet/subnet", &iter);
	if (err)
		return err;

	while (sr_get_change_next(session, iter, &op, &old, &new) == SR_ERR_OK) {
		if (op == SR_OP_CREATED) {
			infer_pool(session, new->data.string_val);
			created = 1;
		}
		sr_free_val(old);
		sr_free_val(new);
	}
	sr_free_change_iter(iter);

	if (created)
		infer_options(session);

	return 0;
}

static int clear_stats(sr_session_ctx_t *session, uint32_t sub_id, const char *xpath,
		       const sr_val_t *input, const size_t input_cnt, sr_event_t event,
		       uint32_t request_id, sr_val_t **output, size_t *output_cnt, void *priv)
{
	if (systemf("dbus-send --system --dest=uk.org.thekelleys.dnsmasq "
		    "/uk/org/thekelleys/dnsmasq uk.org.thekelleys.dnsmasq.ClearMetrics"))
		return SR_ERR_SYS;

	return SR_ERR_OK;
}

int dhcp_server_candidate_init(struct confd *confd)
{
	int rc;

	REGISTER_CHANGE(confd->cand, MODULE, CFG_XPATH "//.", SR_SUBSCR_UPDATE, cand, confd, &confd->sub);

	return SR_ERR_OK;
fail:
	ERROR("init failed: %s", sr_strerror(rc));
	return rc;
}

int dhcp_server_rpc_init(struct confd *confd)
{
	int rc;

	REGISTER_RPC(confd->session, CFG_XPATH "/statistics/clear", clear_stats, NULL, &confd->sub);

	return SR_ERR_OK;
fail:
	ERROR("init failed: %s", sr_strerror(rc));
	return rc;
}
