/* SPDX-License-Identifier: BSD-3-Clause */
#include "diagnostics.h"

#define MAX_HOPS	64

struct hop {
	char      addr[DIAG_ADDRLEN];
	uint32_t  round;
	int       txid;
	bool      pending;
};

/* last is the hop of the destination, MAX_HOPS until it is known */
struct path {
	struct hop hops[MAX_HOPS];
	int        last;
};

static void report(struct session *s, int idx, const char *result, int usec)
{
	struct path *p = s->data;
	struct hop *hop = &p->hops[idx];
	struct lyd_node *notif;

	hop->pending = false;
	if (idx > p->last)
		return;

	notif = diag_notif(s, "hop-probe");
	if (!notif)
		return;

	diag_term(notif, "hop", "%d", idx + 1);
	diag_term(notif, "sequence", "%u", hop->round);
	diag_term(notif, "result", "%s", result);
	if (!strcmp(result, "reply")) {
		if (hop->addr[0])
			diag_term(notif, "address", "%s", hop->addr);
		diag_term(notif, "round-trip-time", "%d", usec);
	}

	diag_send(notif);
}

/* Probes past the destination are answered by the destination too */
static void learn(struct path *p, int idx, const char *str)
{
	char *addr = p->hops[idx].addr;

	diag_addr(addr, sizeof(p->hops[idx].addr), str, strlen(str));
	if (!addr[0])
		return;

	for (int i = 0; i < MAX_HOPS; i++) {
		int first = i < idx ? i : idx;

		if (i != idx && !strcmp(p->hops[i].addr, addr) && first < p->last)
			p->last = first;
	}
}

static void parse(struct session *s, char *line)
{
	struct path *p = s->data;
	char addr[DIAG_ADDRLEN];
	int idx, txid, usec;
	struct hop *hop;

	if (!strncmp(line, "mtr: ", 5)) {
		strlcpy(s->err, line + 5, sizeof(s->err));
		return;
	}

	if (sscanf(line, "%*c %d", &idx) != 1 || idx < 0 || idx >= MAX_HOPS)
		return;
	hop = &p->hops[idx];

	if (sscanf(line, "x %*d %d", &txid) == 1) {
		if (hop->pending)
			report(s, idx, "lost", 0);
		hop->round++;
		hop->txid = txid;
		hop->pending = true;
		s->ok = true;
	} else if (sscanf(line, "h %*d %62s", addr) == 1) {
		learn(p, idx, addr);
	} else if (sscanf(line, "p %*d %d %d", &usec, &txid) == 2) {
		if (hop->pending && hop->txid == txid)
			report(s, idx, "reply", usec);
	}
}

static void finish(struct session *s)
{
	struct path *p = s->data;

	for (int idx = 0; idx < MAX_HOPS; idx++) {
		if (p->hops[idx].pending)
			report(s, idx, "lost", 0);
	}
}

static const struct session_ops ops = {
	.what   = "Path discovery",
	.op     = "path-discovery",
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
	uint32_t interval = diag_uint(input, "interval", 1000);
	char rounds[16], ival[16], hops[16], timeout[16];
	struct path *p;
	char *argv[24];
	int i = 0;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	snprintf(rounds, sizeof(rounds), "%u", diag_uint(input, "rounds", 1));
	snprintf(ival, sizeof(ival), "%u.%03u", interval / 1000, interval % 1000);
	snprintf(hops, sizeof(hops), "%u", diag_uint(input, "max-hops", 30));
	snprintf(timeout, sizeof(timeout), "%u", diag_uint(input, "timeout", 1));

	argv[i++] = "mtr";
	argv[i++] = "--raw";
	argv[i++] = "-n";
	argv[i++] = "-c";
	argv[i++] = rounds;
	argv[i++] = "-i";
	argv[i++] = ival;
	argv[i++] = "-m";
	argv[i++] = hops;
	argv[i++] = "-Z";
	argv[i++] = timeout;
	argv[i++] = "-G";
	argv[i++] = timeout;
	if (family)
		argv[i++] = !strcmp(family, "ipv6") ? "-6" : "-4";
	if (ifname) {
		argv[i++] = "-I";
		argv[i++] = (char *)ifname;
	}
	argv[i++] = "--";
	argv[i++] = (char *)dst;
	argv[i] = NULL;

	p = calloc(1, sizeof(*p));
	if (p)
		p->last = MAX_HOPS;

	return diag_start(session, &ops, p, dst, argv, 0, output);
}

int diag_path_init(struct confd *confd)
{
	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":start-path-discovery", rpc_start,
				 NULL, &confd->sub);
}
