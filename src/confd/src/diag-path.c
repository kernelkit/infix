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

/* Probes past the destination are answered by the destination too, hop after hop */
static void learn(struct path *p, int idx, const char *str)
{
	const char *prev = NULL;

	diag_addr(p->hops[idx].addr, sizeof(p->hops[idx].addr), str, strlen(str));

	p->last = MAX_HOPS;
	for (int i = MAX_HOPS - 1; i >= 0; i--) {
		const char *addr = p->hops[i].addr;

		if (!addr[0])
			continue;
		if (prev && !strcmp(prev, addr))
			p->last = i;
		prev = addr;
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

static int start(sr_session_ctx_t *session, const struct lyd_node *input, struct lyd_node *output)
{
	const char *family = diag_str(input, "address-family");
	const char *ifname = diag_str(input, "source-interface");
	const char *dst = diag_str(input, "destination");
	const char *timeout = diag_str(input, "timeout");
	uint32_t interval = diag_uint(input, "interval");
	char ival[16];
	struct path *p;
	char *argv[24];
	int i = 0;

	p = calloc(1, sizeof(*p));
	if (!p)
		return SR_ERR_NO_MEMORY;
	p->last = MAX_HOPS;

	snprintf(ival, sizeof(ival), "%u.%03u", interval / 1000, interval % 1000);

	argv[i++] = "mtr";
	argv[i++] = "--raw";
	argv[i++] = "-n";
	diag_arg(argv, &i, "-c", diag_str(input, "rounds"));
	argv[i++] = "-i";
	argv[i++] = ival;
	diag_arg(argv, &i, "-m", diag_str(input, "max-hops"));
	diag_arg(argv, &i, "-Z", timeout);
	diag_arg(argv, &i, "-G", timeout);
	if (family)
		argv[i++] = !strcmp(family, "ipv6") ? "-6" : "-4";
	diag_arg(argv, &i, "-I", ifname);
	diag_arg(argv, &i, "--", dst);
	argv[i] = NULL;

	return diag_start(session, &diag_path_ops, p, dst, argv, 0, output);
}

const struct session_ops diag_path_ops = {
	.what   = "Path discovery",
	.op     = "path-discovery",
	.rpc    = "start-path-discovery",
	.start  = start,
	.parse  = parse,
	.finish = finish,
};
