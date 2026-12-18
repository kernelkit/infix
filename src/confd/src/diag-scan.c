/* SPDX-License-Identifier: BSD-3-Clause */
#include "diagnostics.h"

static void host(struct session *s, const char *addr)
{
	struct lyd_node *notif;

	notif = diag_notif(s, "scan-host");
	if (!notif)
		return;

	diag_term(notif, "address", "%s", addr);
	diag_send(notif);
}

/* One entry is port/state/protocol/owner/service/rpc/version/ */
static void port(struct session *s, const char *addr, char *entry)
{
	char *field[7] = { NULL };
	struct lyd_node *notif;
	char *state;

	for (int i = 0; i < 7 && entry; i++)
		field[i] = strsep(&entry, "/");
	if (!field[2] || !strcmp(field[1], "closed"))
		return;

	state = strchr(field[1], '|');
	if (state)
		field[1] = !strncmp(field[1], "open", 4) ? "open-or-filtered" : "closed-or-filtered";

	notif = diag_notif(s, "scan-port");
	if (!notif)
		return;

	diag_term(notif, "address", "%s", addr);
	diag_term(notif, "port", "%s", field[0]);
	diag_term(notif, "protocol", "%s", field[2]);
	diag_term(notif, "state", "%s", field[1]);
	if (field[4] && field[4][0])
		diag_term(notif, "service", "%s", field[4]);
	if (field[6] && field[6][0])
		diag_term(notif, "version", "%s", field[6]);

	diag_send(notif);
}

/* Host: 192.0.2.1 ()<tab>Ports: 22/open/tcp//ssh///, 80/open/tcp//http///<tab>... */
static void parse(struct session *s, char *line)
{
	char addr[DIAG_ADDRLEN];
	char *ptr, *entry;

	if (!strncmp(line, "Failed to resolve", 17)) {
		strlcpy(s->err, line, sizeof(s->err));
		return;
	}
	if (!strncmp(line, "# Nmap done", 11)) {
		s->ok = !s->err[0];
		return;
	}
	if (strncmp(line, "Host: ", 6))
		return;

	line += 6;
	diag_addr(addr, sizeof(addr), line, strcspn(line, " \t"));
	if (!addr[0])
		return;

	if (strstr(line, "\tStatus: Up")) {
		host(s, addr);
		return;
	}

	ptr = strstr(line, "\tPorts: ");
	if (!ptr)
		return;
	ptr += 8;
	ptr[strcspn(ptr, "\t")] = 0;

	while ((entry = strsep(&ptr, ","))) {
		entry += strspn(entry, " ");
		port(s, addr, entry);
	}
}

static void finish(struct session *s)
{
	if (!s->ok && !s->err[0])
		strlcpy(s->err, "The scan could not run", sizeof(s->err));
}

static const struct session_ops ops = {
	.what   = "Port scan",
	.op     = "port-scan",
	.parse  = parse,
	.finish = finish,
};

static int rpc_start(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		     const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		     struct lyd_node *output, void *priv)
{
	const char *family = diag_str(input, "address-family");
	const char *ifname = diag_str(input, "source-interface");
	const char *dst = diag_str(input, "destination");
	const char *scan = diag_str(input, "scan") ?: "common-ports";
	char *argv[16];
	int i = 0;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	argv[i++] = "nmap";
	argv[i++] = "-n";
	argv[i++] = "-oG";
	argv[i++] = "-";
	if (family && !strcmp(family, "ipv6"))
		argv[i++] = "-6";
	if (!strcmp(scan, "hosts"))
		argv[i++] = "-sn";
	else if (!strcmp(scan, "common-ports"))
		argv[i++] = "-F";
	else if (!strcmp(scan, "services"))
		argv[i++] = "-sV";
	if (ifname) {
		argv[i++] = "-e";
		argv[i++] = (char *)ifname;
	}
	argv[i++] = "--";
	argv[i++] = (char *)dst;
	argv[i] = NULL;

	return diag_start(session, &ops, NULL, dst, argv, 0, output);
}

int diag_scan_init(struct confd *confd)
{
	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":start-port-scan", rpc_start,
				 NULL, &confd->sub);
}
