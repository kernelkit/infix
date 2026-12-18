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

static void finish(struct session *s)
{
	if (!s->ok)
		strlcpy(s->err, "No answer", sizeof(s->err));
}

static const struct session_ops ops = {
	.what   = "Lookup",
	.op     = "lookup",
	.parse  = parse,
	.finish = finish,
};

static int rpc_start(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		     const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		     struct lyd_node *output, void *priv)
{
	const char *family = diag_str(input, "address-family");
	const char *host = diag_str(input, "host");
	char addr[DIAG_ADDRLEN];
	struct lookup *l;
	char *argv[8];
	int i = 0;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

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
	argv[i++] = "--";
	argv[i++] = (char *)host;
	argv[i] = NULL;

	return diag_start(session, &ops, l, host, argv, 0, output);
}

int diag_lookup_init(struct confd *confd)
{
	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":start-lookup", rpc_start,
				 NULL, &confd->sub);
}
