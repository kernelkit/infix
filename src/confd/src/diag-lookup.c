/* SPDX-License-Identifier: BSD-3-Clause */
#include "diagnostics.h"

#define MAX_ANSWERS	32

struct lookup {
	bool  reverse;
	char  answers[MAX_ANSWERS][DIAG_ADDRLEN];
	int   num;
};

static void answer(struct session *s, const char *name, const char *val)
{
	struct lyd_node *notif;

	notif = diag_notif(s, "lookup-answer");
	if (!notif)
		return;

	diag_term(notif, name, "%s", val);
	diag_send(notif);
	s->ok = true;
}

/* An address is listed once for each socket type, IPv4 as IPv6 is not an answer */
static void address(struct session *s, const char *str)
{
	struct lookup *l = s->data;
	char addr[DIAG_ADDRLEN];

	diag_addr(addr, sizeof(addr), str, strlen(str));
	if (!addr[0] || !strncasecmp(addr, "::ffff:", 7) || l->num >= MAX_ANSWERS)
		return;

	for (int i = 0; i < l->num; i++) {
		if (!strcmp(l->answers[i], addr))
			return;
	}

	strlcpy(l->answers[l->num++], addr, sizeof(l->answers[0]));
	answer(s, "address", addr);
}

static void parse(struct session *s, char *line)
{
	struct lookup *l = s->data;
	char *save, *tok;

	tok = strtok_r(line, " \t", &save);
	if (!tok)
		return;

	if (!l->reverse) {
		address(s, tok);
		return;
	}

	while ((tok = strtok_r(NULL, " \t", &save)))
		answer(s, "name", tok);
}

static int start(sr_session_ctx_t *session, const struct lyd_node *input, struct lyd_node *output)
{
	const char *family = diag_str(input, "address-family");
	const char *host = diag_str(input, "host");
	char addr[DIAG_ADDRLEN];
	struct lookup *l;
	char *argv[8];
	int i = 0;

	l = calloc(1, sizeof(*l));
	if (!l)
		return SR_ERR_NO_MEMORY;

	diag_addr(addr, sizeof(addr), host, strlen(host));
	l->reverse = addr[0];

	argv[i++] = "getent";
	if (l->reverse)
		argv[i++] = "hosts";
	else if (!family)
		argv[i++] = "ahosts";
	else
		argv[i++] = !strcmp(family, "ipv6") ? "ahostsv6" : "ahostsv4";
	diag_arg(argv, &i, "--", host);
	argv[i] = NULL;

	return diag_start(session, &diag_lookup_ops, l, host, argv, 0, output);
}

const struct session_ops diag_lookup_ops = {
	.what    = "Lookup",
	.op      = "lookup",
	.rpc     = "start-lookup",
	.nothing = "No answer",
	.start   = start,
	.parse   = parse,
};
