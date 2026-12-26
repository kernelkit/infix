/* SPDX-License-Identifier: BSD-3-Clause */
#include "diagnostics.h"

#define WINDOW	1024

enum { NEW, WAITING, DONE, ANSWERED };

struct slot {
	uint32_t  seq;
	uint8_t   state;
};

/* lag is the number of probes sent while one is waited for */
struct ping {
	char         addr[DIAG_ADDRLEN];
	struct slot  win[WINDOW];
	uint32_t     lag, low;
	uint32_t     high, sent, received;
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

static struct slot *slot(struct ping *p, uint32_t seq)
{
	struct slot *sl = &p->win[seq % WINDOW];

	if (sl->seq != seq) {
		sl->seq = seq;
		sl->state = NEW;
	}

	return sl;
}

/* A reply to a probe already given up on is dropped, the totals have it as lost */
static void report(struct session *s, uint32_t seq, const char *result, const char *from,
		   uint32_t rtt, int ttl)
{
	bool reply = !strcmp(result, "reply");
	struct ping *p = s->data;
	struct slot *sl;

	if (seq < 1 || seq + WINDOW <= p->high)
		return;

	sl = slot(p, seq);
	if (seq > p->high)
		p->high = seq;

	if (sl->state == ANSWERED && reply)
		probe(s, seq, "duplicate", from, rtt, ttl);
	if (sl->state == ANSWERED || sl->state == DONE)
		return;

	sl->state = reply ? ANSWERED : DONE;
	if (reply) {
		if (!p->received || rtt < p->min)
			p->min = rtt;
		if (!p->received || rtt > p->max)
			p->max = rtt;
		p->sum += rtt;
		p->received++;
	}

	probe(s, seq, result, from, rtt, ttl);
}

/* now is the newest probe sent, the ones that timed out before it are lost */
static void expire(struct session *s, uint32_t now)
{
	struct ping *p = s->data;

	if (p->low + WINDOW <= now)
		p->low = now - WINDOW + 1;

	for (; p->low + p->lag <= now; p->low++) {
		if (p->low && slot(p, p->low)->state == WAITING)
			report(s, p->low, "lost", p->addr, 0, 0);
	}
}

/* ping counts in 16 bits */
static uint32_t unwrap(struct ping *p, uint32_t seq)
{
	seq |= p->high & ~0xffffU;
	if (seq + 0x8000 < p->high)
		seq += 0x10000;
	else if (seq > p->high + 0x8000 && seq >= 0x10000)
		seq -= 0x10000;

	return seq;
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
		uint32_t seq = unwrap(p, strtoul(ptr + 9, NULL, 10));
		char addr[sizeof(p->addr)] = "";
		const char *from, *end;
		uint32_t rtt = 0;
		int ttl = 0;

		if (!strncmp(line, "no answer yet", 13)) {
			if (seq + WINDOW > p->high && slot(p, seq)->state == NEW)
				slot(p, seq)->state = WAITING;
			if (seq > p->high)
				p->high = seq;
			expire(s, seq + 1);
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
			expire(s, seq);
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

	for (uint32_t seq = p->sent < WINDOW ? 1 : p->sent - WINDOW + 1; seq <= p->sent; seq++)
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

static int start(sr_session_ctx_t *session, const struct lyd_node *input, struct lyd_node *output)
{
	const char *family = diag_str(input, "address-family");
	const char *ifname = diag_str(input, "source-interface");
	const char *dst = diag_str(input, "destination");
	uint32_t interval = diag_uint(input, "interval");
	uint32_t timeout = diag_uint(input, "timeout");
	uint32_t count = diag_uint(input, "count");
	char cnt[16], ival[16];
	struct ping *p;
	char *argv[24];
	int i = 0;

	p = calloc(1, sizeof(*p));
	if (!p)
		return SR_ERR_NO_MEMORY;
	p->lag = (timeout * 1000 + interval - 1) / interval;

	snprintf(cnt, sizeof(cnt), "%u", count);
	snprintf(ival, sizeof(ival), "%u.%03u", interval / 1000, interval % 1000);

	argv[i++] = "ping";
	argv[i++] = "-n";
	argv[i++] = "-O";
	diag_arg(argv, &i, "-c", count ? cnt : NULL);
	argv[i++] = "-i";
	argv[i++] = ival;
	diag_arg(argv, &i, "-s", diag_str(input, "size"));
	diag_arg(argv, &i, "-W", diag_str(input, "timeout"));
	if (family)
		argv[i++] = !strcmp(family, "ipv6") ? "-6" : "-4";
	diag_arg(argv, &i, "-I", ifname);
	diag_arg(argv, &i, "-t", diag_str(input, "ttl"));
	diag_arg(argv, &i, "--", dst);
	argv[i] = NULL;

	return diag_start(session, &diag_reachability_ops, p, dst, argv, 0, output);
}

const struct session_ops diag_reachability_ops = {
	.what    = "Ping",
	.op      = "reachability",
	.rpc     = "start-reachability",
	.start   = start,
	.parse   = parse,
	.finish  = finish,
	.summary = summary,
};
