/* SPDX-License-Identifier: BSD-3-Clause */

#include <dirent.h>
#include <errno.h>
#include <limits.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>
#include <jansson.h>
#include <libite/lite.h>

#include "reachd.h"

#define ALARM_DIR "/run/alarm/active/connectivity-lost"

static void marker(const struct check *check, char *path, size_t len)
{
	snprintf(path, len, ALARM_DIR "/%s", check->name);
}

int alarm_is_raised(const struct check *check)
{
	char path[PATH_MAX];

	marker(check, path, sizeof(path));
	return !access(path, F_OK);
}

void alarm_raise(struct check *check)
{
	char path[PATH_MAX], tmp[PATH_MAX + 4];
	char text[1024];
	json_t *obj;
	size_t len;

	len = snprintf(text, sizeof(text), "No reply from ");
	for (size_t i = 0; i < check->num && len < sizeof(text); i++)
		len += snprintf(&text[len], sizeof(text) - len, "%s%s", i ? ", " : "",
				check->targets[i].name);
	if (check->port && len < sizeof(text))
		len += snprintf(&text[len], sizeof(text) - len, " on TCP port %u", check->port);
	if (check->ifname[0] && len < sizeof(text))
		snprintf(&text[len], sizeof(text) - len, " via %s", check->ifname);

	if (!check->raised)
		INFO("%s: connectivity lost, %s", check->name, text);
	check->raised = 1;

	marker(check, path, sizeof(path));
	snprintf(tmp, sizeof(tmp), "%s.tmp", path);

	obj = json_pack("{s:s, s:s}", "severity", "major", "text", text);
	if (mkpath(ALARM_DIR, 0755) && errno != EEXIST)
		ERROR("failed creating %s: %s", ALARM_DIR, strerror(errno));
	if (!obj || json_dump_file(obj, tmp, JSON_COMPACT) || rename(tmp, path))
		ERROR("failed raising alarm %s: %s", path, strerror(errno));
	json_decref(obj);
}

void alarm_clear(struct check *check)
{
	char path[PATH_MAX];

	INFO("%s: connectivity restored", check->name);
	check->raised = 0;

	marker(check, path, sizeof(path));
	if (unlink(path) && errno != ENOENT)
		ERROR("failed clearing alarm %s: %s", path, strerror(errno));
}

/* Clear the alarms of checks that no longer exist */
void alarm_prune(struct check_head *checks)
{
	struct check *check;
	struct dirent *d;
	DIR *dir;

	dir = opendir(ALARM_DIR);
	if (!dir)
		return;

	while ((d = readdir(dir))) {
		if (d->d_name[0] == '.')
			continue;

		TAILQ_FOREACH(check, checks, link) {
			if (!strcmp(check->name, d->d_name))
				break;
		}
		if (!check && unlinkat(dirfd(dir), d->d_name, 0))
			ERROR("failed removing %s/%s: %s", ALARM_DIR, d->d_name, strerror(errno));
	}
	closedir(dir);
}
