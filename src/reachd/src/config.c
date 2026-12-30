/* SPDX-License-Identifier: BSD-3-Clause */

#include <arpa/inet.h>
#include <errno.h>
#include <stdlib.h>
#include <string.h>
#include <sys/random.h>
#include <unistd.h>
#include <confuse.h>
#include <libite/lite.h>

#include "reachd.h"

static void parse_error(cfg_t *cfg, const char *fmt, va_list ap)
{
	char buf[256];

	vsnprintf(buf, sizeof(buf), fmt, ap);
	ERROR("%s:%d: %s", cfg->filename ?: CONF_FILE, cfg->line, buf);
}

static int parse_target(struct target *target, const char *name)
{
	strlcpy(target->name, name, sizeof(target->name));

	if (!strcmp(name, DEFAULT_GATEWAY))
		return 0;

	if (inet_pton(AF_INET, name, &target->addr.sin.sin_addr) == 1) {
		target->addr.sa.sa_family = AF_INET;
		return 0;
	}
	if (inet_pton(AF_INET6, name, &target->addr.sin6.sin6_addr) == 1) {
		target->addr.sa.sa_family = AF_INET6;
		return 0;
	}

	return -1;
}

static void check_free(struct check *check)
{
	free(check->targets);
	free(check->name);
	free(check);
}

static struct check *check_new(cfg_t *cfg)
{
	const char *ifname = cfg_getstr(cfg, "interface");
	struct check *check;

	check = calloc(1, sizeof(*check));
	if (!check)
		return NULL;

	check->num = cfg_size(cfg, "target");
	check->name = strdup(cfg_title(cfg));
	check->targets = calloc(check->num ?: 1, sizeof(*check->targets));
	if (!check->name || !check->targets)
		goto fail;

	for (size_t i = 0; i < check->num; i++) {
		const char *name = cfg_getnstr(cfg, "target", i);

		if (parse_target(&check->targets[i], name)) {
			ERROR("%s: invalid target %s", check->name, name);
			goto fail;
		}
	}

	if (ifname)
		strlcpy(check->ifname, ifname, sizeof(check->ifname));
	check->interval = cfg_getint(cfg, "interval") / 1000.;
	check->timeout = cfg_getint(cfg, "timeout") / 1000.;
	check->port = cfg_getint(cfg, "port");
	check->down = cfg_getint(cfg, "down");
	check->up = cfg_getint(cfg, "up");
	if (check->interval <= 0 || check->timeout <= 0 || check->timeout > check->interval ||
	    check->down < 1 || check->up < 1 || cfg_getint(cfg, "port") < 0 || cfg_getint(cfg, "port") > 65535) {
		ERROR("%s: invalid interval, timeout, down, up or port", check->name);
		goto fail;
	}

	if (getrandom(&check->id, sizeof(check->id), 0) != sizeof(check->id) ||
	    getrandom(&check->cookie, sizeof(check->cookie), 0) != sizeof(check->cookie)) {
		ERROR("%s: no random data: %s", check->name, strerror(errno));
		goto fail;
	}

	return check;
fail:
	check_free(check);
	return NULL;
}

/* No file is a valid configuration, without checks */
int config_load(struct check_head *checks)
{
	cfg_opt_t check_opts[] = {
		CFG_STR_LIST("target",    NULL, CFGF_NONE),
		CFG_STR     ("interface", NULL, CFGF_NONE),
		CFG_INT     ("interval",  10000, CFGF_NONE),
		CFG_INT     ("timeout",   2000, CFGF_NONE),
		CFG_INT     ("port",      0,    CFGF_NONE),
		CFG_INT     ("down",      3,    CFGF_NONE),
		CFG_INT     ("up",        3,    CFGF_NONE),
		CFG_END()
	};
	cfg_opt_t opts[] = {
		CFG_SEC("check", check_opts, CFGF_MULTI | CFGF_TITLE),
		CFG_END()
	};
	int rc = 0;
	cfg_t *cfg;

	if (access(CONF_FILE, F_OK))
		return 0;

	cfg = cfg_init(opts, CFGF_NONE);
	if (!cfg)
		return -1;
	cfg_set_error_function(cfg, parse_error);

	if (cfg_parse(cfg, CONF_FILE) != CFG_SUCCESS) {
		rc = -1;
		goto done;
	}

	for (unsigned int i = 0; i < cfg_size(cfg, "check"); i++) {
		struct check *check = check_new(cfg_getnsec(cfg, "check", i));

		if (!check) {
			rc = -1;
			break;
		}
		TAILQ_INSERT_TAIL(checks, check, link);
	}
done:
	cfg_free(cfg);
	if (rc)
		config_free(checks);

	return rc;
}

void config_free(struct check_head *checks)
{
	struct check *check;

	while ((check = TAILQ_FIRST(checks))) {
		TAILQ_REMOVE(checks, check, link);
		check_free(check);
	}
}
