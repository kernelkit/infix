/* SPDX-License-Identifier: BSD-3-Clause */
#include "diagnostics.h"

#define MAX_COUNT	3600

struct ping {
	char      addr[DIAG_ADDRLEN];
	uint8_t   seen[MAX_COUNT / 8 + 1];
	uint8_t   answered[MAX_COUNT / 8 + 1];
	uint32_t  high, sent, received;
	uint32_t  min, max;
	uint64_t  sum;
};

static void probe(struct session *s, uint32_t seq, const char *result, const char *from,
		  uint32_t rtt, int ttl)
{
	struct lyd_node *notif;

	notif = diag_notif(s, "probe");
	if (!notif)
		return;

	if (from[0])
		diag_term(notif, "address", "%s", from);
	diag_term(notif, "sequence", "%u", seq);
	diag_term(notif, "result", "%s", result);
	if (!strcmp(result, "reply") || !strcmp(result, "duplicate")) {
		diag_term(notif, "round-trip-time", "%u", rtt);
		if (ttl > 0)
			diag_term(notif, "ttl", "%d", ttl);
	}

	diag_send(notif);
}

/* A reply to a probe already given up on is dropped, the totals have it as lost */
static void report(struct session *s, uint32_t seq, const char *result, const char *from,
		   uint32_t rtt, int ttl)
{
	bool reply = !strcmp(result, "reply");
	uint8_t bit = 1 << (seq % 8);
	struct ping *p = s->data;

	if (seq < 1 || seq > MAX_COUNT)
		return;

	if (p->seen[seq / 8] & bit) {
		if (reply && p->answered[seq / 8] & bit)
			probe(s, seq, "duplicate", from, rtt, ttl);
		return;
	}

	p->seen[seq / 8] |= bit;
	if (seq > p->high)
		p->high = seq;

	if (reply) {
		p->answered[seq / 8] |= bit;
		if (!p->received || rtt < p->min)
			p->min = rtt;
		if (!p->received || rtt > p->max)
			p->max = rtt;
		p->sum += rtt;
		p->received++;
	}

	probe(s, seq, result, from, rtt, ttl);
}

static void parse(struct session *s, char *line)
{
	struct ping *p = s->data;
	const char *ptr;
	unsigned int n;

	if (!strncmp(line, "PING ", 5)) {
		ptr = strchr(line, '(');
		if (ptr)
			diag_addr(p->addr, sizeof(p->addr), ptr + 1, strcspn(ptr + 1, ")"));
	} else if (!strncmp(line, "ping: ", 6)) {
		strlcpy(s->err, line + 6, sizeof(s->err));
	} else if ((ptr = strstr(line, "icmp_seq="))) {
		uint32_t seq = strtoul(ptr + 9, NULL, 10);
		char addr[sizeof(p->addr)] = "";
		const char *from, *end;
		uint32_t rtt = 0;
		int ttl = 0;

		if (!strncmp(line, "no answer yet", 13)) {
			report(s, seq, "lost", p->addr, 0, 0);
		} else if (!strncmp(line, "From ", 5)) {
			report(s, seq, "unreachable", p->addr, 0, 0);
		} else if ((from = strstr(line, " bytes from "))) {
			from += 12;
			end = strstr(from, ": icmp_seq=");
			if (end)
				diag_addr(addr, sizeof(addr), from, end - from);
			if (!p->addr[0])
				strlcpy(p->addr, addr, sizeof(p->addr));

			ptr = strstr(line, "ttl=");
			if (ptr)
				ttl = atoi(ptr + 4);
			ptr = strstr(line, "time=");
			if (ptr)
				rtt = strtod(ptr + 5, NULL) * 1000 + 0.5;

			report(s, seq, "reply", addr, rtt, ttl);
		}
	} else if (sscanf(line, "%u packets transmitted", &n) == 1) {
		p->sent = n;
	}
}

/* The last probes of a run are lost without a word from ping */
static void finish(struct session *s)
{
	struct ping *p = s->data;

	if (p->sent < p->high)
		p->sent = p->high;
	if (p->sent > MAX_COUNT)
		p->sent = MAX_COUNT;

	for (uint32_t seq = 1; seq <= p->sent; seq++)
		report(s, seq, "lost", p->addr, 0, 0);

	s->ok = p->sent > 0;
}

static void summary(struct session *s, struct lyd_node *notif)
{
	struct ping *p = s->data;
	struct lyd_node *sum;

	if (lyd_new_inner(notif, NULL, "summary", 0, &sum))
		return;

	diag_term(sum, "sent", "%u", p->sent);
	diag_term(sum, "received", "%u", p->received);
	if (p->sent)
		diag_term(sum, "loss", "%u", (p->sent - p->received) * 100 / p->sent);
	if (p->received) {
		diag_term(sum, "min", "%u", p->min);
		diag_term(sum, "avg", "%u", (uint32_t)(p->sum / p->received));
		diag_term(sum, "max", "%u", p->max);
	}
}

static const struct session_ops ops = {
	.what    = "Ping",
	.op      = "reachability",
	.parse   = parse,
	.finish  = finish,
	.summary = summary,
};

static int rpc_start(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		     const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		     struct lyd_node *output, void *priv)
{
	const char *family = diag_str(input, "address-family");
	const char *ifname = diag_str(input, "source-interface");
	const char *dst = diag_str(input, "destination");
	uint32_t interval = diag_uint(input, "interval", 1000);
	const char *ttl = diag_str(input, "ttl");
	char cnt[16], ival[16], size[16], timeout[16];
	char *argv[24];
	int i = 0;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	snprintf(cnt, sizeof(cnt), "%u", diag_uint(input, "count", 0));
	snprintf(ival, sizeof(ival), "%u.%03u", interval / 1000, interval % 1000);
	snprintf(size, sizeof(size), "%u", diag_uint(input, "size", 56));
	snprintf(timeout, sizeof(timeout), "%u", diag_uint(input, "timeout", 1));

	argv[i++] = "ping";
	argv[i++] = "-n";
	argv[i++] = "-O";
	if (strcmp(cnt, "0")) {
		argv[i++] = "-c";
		argv[i++] = cnt;
	}
	argv[i++] = "-i";
	argv[i++] = ival;
	argv[i++] = "-s";
	argv[i++] = size;
	argv[i++] = "-W";
	argv[i++] = timeout;
	if (family)
		argv[i++] = !strcmp(family, "ipv6") ? "-6" : "-4";
	if (ifname) {
		argv[i++] = "-I";
		argv[i++] = (char *)ifname;
	}
	if (ttl) {
		argv[i++] = "-t";
		argv[i++] = (char *)ttl;
	}
	argv[i++] = "--";
	argv[i++] = (char *)dst;
	argv[i] = NULL;

	return diag_start(session, &ops, calloc(1, sizeof(struct ping)), dst, argv, 0, output);
}

int diag_reachability_init(struct confd *confd)
{
	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":start-reachability", rpc_start,
				 NULL, &confd->sub);
}
