/* SPDX-License-Identifier: BSD-3-Clause */

#include <stdio.h>
#include <stdlib.h>

#include "mibd.h"

/* The agent answers nothing else while we wait, the master gives us 10 s */
#define DATA_TIMEOUT 8000

static sr_conn_ctx_t    *conn;
static sr_session_ctx_t *sess;

int data_init(void)
{
	int rc;

	rc = sr_connect(0, &conn);
	if (!rc)
		rc = sr_session_start(conn, SR_DS_OPERATIONAL, &sess);
	if (rc)
		ERROR("failed connecting to sysrepo: %s", sr_strerror(rc));

	return rc;
}

void data_exit(void)
{
	sr_disconnect(conn);
}

time_t data_uptime(void)
{
	struct timespec ts;

	clock_gettime(CLOCK_MONOTONIC, &ts);

	return ts.tv_sec;
}

/* Operational data at xpath, release with sr_release_data(). */
sr_data_t *data_get(const char *xpath)
{
	sr_data_t *data = NULL;
	int rc;

	rc = sr_get_data(sess, xpath, 0, DATA_TIMEOUT, 0, &data);
	if (rc) {
		ERROR("failed reading %s: %s", xpath, sr_strerror(rc));
		return NULL;
	}

	return data;
}

/* Call the action at xpath, output is its node in the reply. */
sr_data_t *data_action(const char *xpath, struct lyd_node **output)
{
	struct lyd_node *top = NULL, *action = NULL;
	const struct ly_ctx *ctx;
	sr_data_t *reply = NULL;
	int rc;

	ctx = sr_acquire_context(conn);
	rc = lyd_new_path2(NULL, ctx, xpath, NULL, 0, 0, 0, &top, &action);
	if (rc || !action) {
		ERROR("failed creating %s: %s", xpath, ly_errmsg(ctx));
		lyd_free_all(top);
		sr_release_context(conn);
		return NULL;
	}

	rc = sr_rpc_send_tree(sess, action, DATA_TIMEOUT, &reply);
	lyd_free_all(top);
	sr_release_context(conn);
	if (rc) {
		ERROR("failed calling %s: %s", xpath, sr_strerror(rc));
		return NULL;
	}
	if (!reply)
		return NULL;

	for (top = reply->tree; top && lyd_parent(top); top = lyd_parent(top))
		;
	if (!top || lyd_find_path(top, xpath, 1, output)) {
		sr_release_data(reply);
		return NULL;
	}

	return reply;
}

long leaf_num(struct lyd_node *parent, const char *name, long def)
{
	const char *val = lydx_get_cattr(parent, name);

	return val ? (long)strtoll(val, NULL, 10) : def;
}

const char *leaf_str(struct lyd_node *parent, const char *name)
{
	return lydx_get_cattr(parent, name) ?: "";
}

bool leaf_mac(struct lyd_node *parent, const char *name, uint8_t mac[6])
{
	const char *val = lydx_get_cattr(parent, name);

	return val && sscanf(val, "%hhx:%hhx:%hhx:%hhx:%hhx:%hhx", &mac[0], &mac[1],
			     &mac[2], &mac[3], &mac[4], &mac[5]) == 6;
}

bool leaf_time(struct lyd_node *parent, const char *name, time_t *when)
{
	const char *val = lydx_get_cattr(parent, name);

	return val && !ly_time_str2time(val, when, NULL);
}

/* Position of the leaf's value in list, counted from 1, or def. */
int leaf_enum(struct lyd_node *parent, const char *name,
	      const char *const *list, size_t num, int def)
{
	const char *val = leaf_str(parent, name);
	size_t i;

	for (i = 0; i < num; i++) {
		if (!strcmp(list[i], val))
			return i + 1;
	}

	return def;
}
