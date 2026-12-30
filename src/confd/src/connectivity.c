/* SPDX-License-Identifier: BSD-3-Clause */

#include <srx/common.h>
#include <srx/lyx.h>

#include "core.h"

#define REACHD_CONF "/etc/reachd.conf"
#define REACHD_NEXT REACHD_CONF "+"

static void gen_check(FILE *fp, struct lyd_node *check)
{
	const char *ifname = lydx_get_cattr(check, "interface");
	const char *port = lydx_get_cattr(check, "port");
	struct lyd_node *target;
	const char *sep = "";

	fprintf(fp, "check \"%s\" {\n    target    = {", lydx_get_cattr(check, "name"));
	LYX_LIST_FOR_EACH(lyd_child(check), target, "target") {
		fprintf(fp, "%s \"%s\"", sep, lyd_get_value(target));
		sep = ",";
	}
	fprintf(fp, " }\n");
	if (ifname)
		fprintf(fp, "    interface = \"%s\"\n", ifname);
	if (port)
		fprintf(fp, "    port      = %s\n", port);
	fprintf(fp, "    interval  = %s\n", lydx_get_cattr(check, "interval"));
	fprintf(fp, "    timeout   = %s\n", lydx_get_cattr(check, "timeout"));
	fprintf(fp, "    down      = %s\n", lydx_get_cattr(check, "down-count"));
	fprintf(fp, "    up        = %s\n}\n", lydx_get_cattr(check, "up-count"));
}

int connectivity_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff,
			sr_event_t event, struct confd *confd)
{
	struct lyd_node *checks, *check;
	FILE *fp;

	if (event != SR_EV_DONE || !lydx_get_descendant(diff, "system", "connectivity-check", NULL))
		return SR_ERR_OK;

	checks = lydx_get_descendant(config, "system", "connectivity-check", NULL);
	if (!checks) {
		finit_disable("reachd");
		erase(REACHD_CONF);
		return SR_ERR_OK;
	}

	fp = fopen(REACHD_NEXT, "w");
	if (!fp) {
		ERRNO("Failed creating %s", REACHD_NEXT);
		return SR_ERR_SYS;
	}
	LYX_LIST_FOR_EACH(checks, check, "connectivity-check")
		gen_check(fp, check);
	fclose(fp);

	if (rename(REACHD_NEXT, REACHD_CONF)) {
		ERRNO("Failed installing %s", REACHD_CONF);
		return SR_ERR_SYS;
	}

	finit_enable("reachd");
	finit_reload("reachd");

	return SR_ERR_OK;
}
