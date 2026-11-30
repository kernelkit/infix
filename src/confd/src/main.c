/* SPDX-License-Identifier: BSD-3-Clause */
/*
 * confd - Infix configuration daemon
 *
 * Replaces sysrepo-plugind + bootstrap + load with a single binary.
 * One sr_connect(), all datastore operations in-process, then load
 * plugins and enter the event loop.
 *
 * Copyright (c) 2018 - 2021 Deutsche Telekom AG.
 * Copyright (c) 2018 - 2021 CESNET, z.s.p.o.
 */

#include <dirent.h>
#include <dlfcn.h>
#include <errno.h>
#include <ev.h>
#include <fcntl.h>
#include <getopt.h>
#include <glob.h>
#include <poll.h>
#include <stdarg.h>
#include <stdint.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <unistd.h>

#include <jansson.h>
#include <libyang/libyang.h>
#include <libite/lite.h>
#include <srx/common.h>
#include <sysrepo.h>
#include <sysrepo/version.h>
#include <wdog/wdog.h>

/* Maximum number of sysrepo event pipe file descriptors across all plugins */
#define MAX_EVENT_FDS 64

/*
 * Restart sentinel: written to tmpfs after a successful bootstrap.
 * Survives crash and clean exit within the same boot session (cleared by
 * reboot since /run is tmpfs).  On restart confd detects it and skips the
 * destructive bootstrap phases (gen-config, SHM wipe, sr_install_factory_config,
 * clearing the running datastore, loading startup-config), letting the already-
 * consistent sysrepo state drive a lightweight re-attach.
 */
#define SENTINEL_PATH "/run/confd.boot"

/* Migrated startup-config, loaded into running but never saved to /cfg */
#define MIGRATED_PATH "/run/confd-migrated.cfg"

/* Raised while startup-config is of an older version, cleared when saved */
#define MIGRATED_ALARM "/run/alarm/active/out-of-date/startup-config"

/* Set when startup-config fails, next boot goes to fail-secure, issue #1637 */
#define FAILED_PATH   "/mnt/aux/startup-config.failed"

/*
 * Set a finit condition in the usr/ namespace, e.g.
 * "usr/startup-config-ok", used to signal IITO (and finit services) about
 * the outcome of the bootstrap/startup sequence.  Finit guarantees
 * /run/finit/cond/usr exists (via its tmpfiles snippet), so no parent
 * directories are created here.
 */
static void set_finit_cond(const char *cond)
{
	char path[128];

	snprintf(path, sizeof(path), "/run/finit/cond/usr/%s", cond);
	if (symlink("/run/finit/cond/reconf", path) && errno != EEXIST)
		WARN("Failed to set finit condition %s: %m", path);
}

/* Callback type names from sysrepo plugin API */
#define SRP_INIT_CB    "sr_plugin_init_cb"
#define SRP_CLEANUP_CB "sr_plugin_cleanup_cb"

#ifndef CONFD_VERSION
#define CONFD_VERSION PACKAGE_VERSION
#endif

#ifndef SRPD_PLUGINS_PATH
#define SRPD_PLUGINS_PATH "/usr/lib/sysrepo-plugind/plugins"
#endif

struct plugin {
	void *handle;
	char *name;
	int (*init_cb)(sr_session_ctx_t *session, void **private_data);
	void (*cleanup_cb)(sr_session_ctx_t *session, void *private_data);
	void (*get_subs)(void *priv, sr_subscription_ctx_t **sub, sr_subscription_ctx_t **fsub);
	void *private_data;
	sr_subscription_ctx_t *sub;
	sr_subscription_ctx_t *fsub;
	int initialized;
};

static sig_atomic_t pump_running = 1;
static int restart;   /* set when sentinel found; suppresses progress output */
int debug = 0;


/*
 * Finit-style progress output.  conout(3, "fmt", ...) marks a step pending
 * and caches the description; conout(0/1/2, NULL) finalises with OK/FAIL/
 * WARN, reprinting the cached description so the line survives intervening
 * stderr writes (sysrepo logs, NOTE/ERROR, ...).
 */
static void conout(int rc, const char *fmt, ...)
{
	const char *msg[] = { " OK ", "FAIL", "WARN", " ⋯  " };
	const int   col[] = { 32, 31, 33, 33 };
	static char desc[80];

	if (restart)
		return;

	if (fmt) {
		va_list ap;

		va_start(ap, fmt);
		vsnprintf(desc, sizeof(desc), fmt, ap);
		va_end(ap);
	}

	fprintf(stderr, "\r\e[K\e[1m[\e[1;%dm%s\e[0m\e[1m]\e[0m %s%s",
		col[rc], msg[rc], desc, rc == 3 ? "" : "\n");

	if (rc != 3)
		desc[0] = '\0';
}

static void version_print(void)
{
	printf("confd - Infix configuration daemon v%s, compiled with libsysrepo v%s\n\n",
	       CONFD_VERSION, SR_VERSION);
}

static void help_print(void)
{
	printf("Usage:\n"
	       "  confd [-h] [-V] [-v <level>] [-f]\n"
	       "        [-F factory-config] [-S startup-config] [-E failure-config]\n"
	       "        [-t timeout]\n"
	       "\n"
	       "Options:\n"
	       "  -h, --help           Prints usage help.\n"
	       "  -V, --version        Prints version information.\n"
	       "  -v, --verbosity <level>\n"
	       "                       Change verbosity to a level (none, error, warning, info, debug).\n"
	       "  -f, --fatal-plugin-fail\n"
	       "                       Terminate if any plugin initialization fails.\n"
	       "  -F, --factory-config <path>\n"
	       "                       Factory default config file (default: /etc/factory-config.cfg).\n"
	       "  -S, --startup-config <path>\n"
	       "                       Startup config file (default: /cfg/startup-config.cfg).\n"
	       "  -E, --failure-config <path>\n"
	       "                       Failure fallback config file (default: /etc/failure-config.cfg).\n"
	       "  -t, --timeout <ms>   Sysrepo operation timeout in seconds (default: 60).\n"
	       "\n"
	       "Environment variable $SRPD_PLUGINS_PATH overwrites the default plugins directory.\n"
	       "\n");
}

/* libev callbacks for steady-state operation */
static void signal_cb(struct ev_loop *loop, struct ev_signal *w, int revents)
{
	(void)revents;
	(void)w;
	ev_break(loop, EVBREAK_ALL);
}

static void sr_event_cb(struct ev_loop *loop, struct ev_io *w, int revents)
{
	(void)loop;
	(void)revents;
	sr_subscription_process_events(w->data, NULL, NULL);
}

/*
 * Temporary event pump process for bootstrap.
 *
 * With SR_SUBSCR_NO_THREAD, sysrepo writes events to a pipe and waits
 * for the application to call sr_subscription_process_events().  During
 * bootstrap, sr_replace_config() blocks waiting for callbacks — this
 * child process ensures those callbacks get dispatched.
 */
static void pump_sigterm(int sig)
{
	(void)sig;
	pump_running = 0;
}

/* With a deadline, a hung callback resets us to fail-secure, issue #1637 */
static void event_pump(struct plugin *plugins, int plugin_count, uint32_t deadline_ms)
{
	sr_subscription_ctx_t *subs[MAX_EVENT_FDS];
	struct pollfd fds[MAX_EVENT_FDS];
	time_t now, last = 0;
	unsigned int ack;
	int nfds = 0;
	int id = -1;

	for (int i = 0; i < plugin_count; i++) {
		struct plugin *p = &plugins[i];

		if (p->sub && sr_get_event_pipe(p->sub, &fds[nfds].fd) == SR_ERR_OK) {
			fds[nfds].events = POLLIN;
			subs[nfds] = p->sub;
			nfds++;
		}
		if (p->fsub && sr_get_event_pipe(p->fsub, &fds[nfds].fd) == SR_ERR_OK) {
			fds[nfds].events = POLLIN;
			subs[nfds] = p->fsub;
			nfds++;
		}
	}

	signal(SIGTERM, pump_sigterm);

	if (deadline_ms) {
		id = wdog_subscribe("confd-bootstrap", deadline_ms, &ack);
		if (id < 0)
			WARN("Not supervised by watchdogd: %s", strerror(-id));
	}

	while (pump_running) {
		if (poll(fds, nfds, 100) > 0) {
			for (int i = 0; i < nfds; i++)
				if (fds[i].revents & POLLIN)
					sr_subscription_process_events(subs[i], NULL, NULL);
		}

		/* Each kick is a round trip to watchdogd, once a second is enough */
		now = time(NULL);
		if (id >= 0 && now != last) {
			last = now;
			wdog_kick2(id, &ack);
		}
	}

	if (id >= 0)
		wdog_unsubscribe(id, ack);

	_exit(0);
}

static void quiet_now(void)
{
	int fd;

	fd = open("/dev/null", O_RDWR, 0);
	if (fd != -1) {
		dup2(fd, STDIN_FILENO);
		dup2(fd, STDOUT_FILENO);
		dup2(fd, STDERR_FILENO);
		close(fd);
	}
}

/*
 * Plugin loading -- external .so files only (no internal plugins)
 */
static size_t path_len_no_ext(const char *path)
{
	const char *dot;

	dot = strrchr(path, '.');
	if (!dot || dot == path)
		return 0;

	return dot - path;
}

static int load_plugins(struct plugin **plugins, int *plugin_count)
{
	const char *plugins_dir;
	struct dirent *ent;
	struct plugin *plugin;
	void *mem, *handle;
	size_t name_len;
	int rc = 0;
	char *path;
	DIR *dir;

	*plugins = NULL;
	*plugin_count = 0;

	plugins_dir = getenv("SRPD_PLUGINS_PATH");
	if (!plugins_dir)
		plugins_dir = SRPD_PLUGINS_PATH;

	dir = opendir(plugins_dir);
	if (!dir) {
		ERRNO("Opening \"%s\" directory failed", plugins_dir);
		return -1;
	}

	while ((ent = readdir(dir))) {
		if (!strcmp(ent->d_name, ".") || !strcmp(ent->d_name, ".."))
			continue;

		if (asprintf(&path, "%s/%s", plugins_dir, ent->d_name) == -1) {
			ERRNO("asprintf() failed");
			rc = -1;
			break;
		}
		handle = dlopen(path, RTLD_LAZY);
		if (!handle) {
			ERROR("Opening plugin \"%s\" failed: %s", path, dlerror());
			free(path);
			rc = -1;
			break;
		}
		free(path);

		mem = realloc(*plugins, (*plugin_count + 1) * sizeof(**plugins));
		if (!mem) {
			ERRNO("realloc() failed");
			dlclose(handle);
			rc = -1;
			break;
		}
		*plugins = mem;
		plugin = &(*plugins)[*plugin_count];
		memset(plugin, 0, sizeof(*plugin));

		*(void **)&plugin->init_cb = dlsym(handle, SRP_INIT_CB);
		if (!plugin->init_cb) {
			ERROR("Failed to find \"%s\" in plugin \"%s\".", SRP_INIT_CB, ent->d_name);
			dlclose(handle);
			rc = -1;
			break;
		}

		*(void **)&plugin->cleanup_cb = dlsym(handle, SRP_CLEANUP_CB);
		if (!plugin->cleanup_cb) {
			ERROR("Failed to find \"%s\" in plugin \"%s\".", SRP_CLEANUP_CB, ent->d_name);
			dlclose(handle);
			rc = -1;
			break;
		}

		/* Optional: allows main to collect subscription contexts */
		*(void **)&plugin->get_subs = dlsym(handle, "confd_get_subscriptions");

		plugin->handle = handle;

		name_len = path_len_no_ext(ent->d_name);
		if (name_len == 0) {
			ERROR("Wrong filename \"%s\".", ent->d_name);
			dlclose(handle);
			rc = -1;
			break;
		}

		plugin->name = strndup(ent->d_name, name_len);
		if (!plugin->name) {
			ERRNO("strndup() failed");
			dlclose(handle);
			rc = -1;
			break;
		}

		++(*plugin_count);
	}

	closedir(dir);
	return rc;
}

/*
 * Wipe stale sysrepo SHM files for a clean slate every boot.
 */
static void wipe_sysrepo_shm(void)
{
	glob_t gl;

	if (glob("/dev/shm/sysrepo/sr_*", 0, NULL, &gl) == 0) {
		for (size_t i = 0; i < gl.gl_pathc; i++)
			unlink(gl.gl_pathv[i]);
		globfree(&gl);
	}
}

const char *basenm(const char *path)
{
	const char *slash;

	if (!path)
		return NULL;

	slash = strrchr(path, '/');
	if (slash)
		return slash[1] ? slash + 1 : NULL;

	return path;
}

/*
 * Append error message to login banners.
 */
static void banner_append(const char *msg)
{
	const char *files[] = {
		"/etc/banner",
		"/etc/issue",
		"/etc/issue.net",
	};

	for (size_t i = 0; i < sizeof(files) / sizeof(files[0]); i++) {
		FILE *fp = fopen(files[i], "a");

		if (fp) {
			fprintf(fp, "\n%s\n", msg);
			fclose(fp);
		}
	}
}

/* Raise the out-of-date alarm on startup-config, a marker file to yangerd */
static void raise_migrated(const char *file, const char *ver)
{
	char text[256];
	json_t *obj;

	snprintf(text, sizeof(text), "%s has version %s, this is %s, use 'copy running-config "
		 "startup-config' to save it.  It is migrated at every boot until then, the "
		 "original is kept in /cfg/backup/ for a downgrade.", file, ver, CONFD_VERSION);

	obj = json_pack("{s:s}", "text", text);
	if (!obj || json_dump_file(obj, MIGRATED_ALARM ".tmp", JSON_COMPACT) ||
	    rename(MIGRATED_ALARM ".tmp", MIGRATED_ALARM))
		ERRNO("Failed raising alarm %s", MIGRATED_ALARM);
	json_decref(obj);
}

/*
 * Read the infix-meta version of a config file, "0.0" if unset.
 */
static int config_version(const char *path, char *buf, size_t len)
{
	json_t *root, *ver;

	root = json_load_file(path, 0, NULL);
	if (!root)
		return -1;

	ver = json_object_get(json_object_get(root, "infix-meta:meta"), "version");
	strlcpy(buf, json_string_value(ver) ?: "0.0", len);
	json_decref(root);

	return 0;
}

/*
 * Migrate a config file of an older version to a temporary file, leaving
 * the original untouched until the user saves running-config, issue #1637.
 * A newer file is loaded as-is.  Returns the file to load, NULL on error.
 */
static const char *maybe_migrate(const char *path, const char *ver)
{
	const char *backup_dir = "/cfg/backup";
	char backup[256], newver[16];
	int rc;

	if (!strcmp(ver, CONFD_VERSION))
		return path;

	/*
	 * After a downgrade the file is often usable, a newer version only
	 * means new settings may be in it.  Try it, the strict parse rejects
	 * any we don't know, instead of reverting to failure-config.
	 */
	if (strverscmp(ver, CONFD_VERSION) > 0) {
		WARN("%s config version %s is newer than confd %s, trying as-is.",
		     path, ver, CONFD_VERSION);
		return path;
	}

	NOTE("%s config version %s vs confd %s, migrating ...", path, ver, CONFD_VERSION);

	if (mkpath(backup_dir, 0770) || chown(backup_dir, 0, 10)) /* root:wheel */
		WARN("Cannot create %s: %m", backup_dir);

	snprintf(backup, sizeof(backup), "%s/%s", backup_dir, basenm(path));
	rc = systemf("migrate -b \"%s\" \"%s\" >%s", backup, path, MIGRATED_PATH);
	if (rc || config_version(MIGRATED_PATH, newver, sizeof(newver)) ||
	    strcmp(newver, CONFD_VERSION)) {
		ERROR("Migration of %s to version %s failed (rc=%d)", path, CONFD_VERSION, rc);
		unlink(MIGRATED_PATH);
		return NULL;
	}

	return MIGRATED_PATH;
}

/*
 * Load a JSON config file into the running datastore.
 * Mirrors what sysrepocfg -I does: lyd_parse_data() + sr_replace_config().
 */
static int load_config(sr_conn_ctx_t *conn, sr_session_ctx_t *sess,
		       const char *path, uint32_t timeout_ms)
{
	const struct ly_ctx *ly_ctx;
	struct lyd_node *data = NULL;
	struct ly_in *in = NULL;
	LY_ERR lyrc;
	int r;

	ly_ctx = sr_acquire_context(conn);

	lyrc = ly_in_new_filepath(path, 0, &in);
	if (lyrc == LY_EINVAL) {
		/* empty file */
		char *empty = strdup("");

		ly_in_new_memory(empty, &in);
	} else if (lyrc) {
		ERROR("Failed to open \"%s\" for reading", path);
		sr_release_context(conn);
		return -1;
	}

	lyrc = lyd_parse_data(ly_ctx, NULL, in, LYD_JSON,
			      LYD_PARSE_NO_STATE | LYD_PARSE_ONLY | LYD_PARSE_STRICT, 0, &data);
	ly_in_free(in, 1);

	if (lyrc) {
		ERROR("Parsing %s failed", path);
		sr_release_context(conn);
		return -1;
	}

	sr_release_context(conn);

	r = sr_replace_config(sess, NULL, data, timeout_ms);
	if (r != SR_ERR_OK) {
		ERROR("sr_replace_config failed: %s", sr_strerror(r));
		return -1;
	}

	return 0;
}

/*
 * Export running datastore to a JSON file.
 */
static int export_running(sr_session_ctx_t *sess, const char *path, uint32_t timeout_ms)
{
	sr_data_t *data = NULL;
	FILE *fp;
	int r;

	r = sr_get_data(sess, "/*", 0, timeout_ms, 0, &data);
	if (r != SR_ERR_OK) {
		ERROR("sr_get_data failed: %s", sr_strerror(r));
		return -1;
	}

	fp = fopen(path, "w");
	if (!fp) {
		ERRNO("Failed to open %s for writing", path);
		sr_release_data(data);
		return -1;
	}

	/* root:wheel for admin group access */
	if (fchown(fileno(fp), 0, 10) || fchmod(fileno(fp), 0660))
		ERRNO("Failed setting owner/mode on %s", path);

	lyd_print_file(fp, data ? data->tree : NULL, LYD_JSON, LYD_PRINT_SIBLINGS);
	fclose(fp);
	sr_release_data(data);

	return 0;
}

/*
 * Handle startup-config load failure: revert to factory-default,
 * then load failure-config, set error banners.
 */
static void handle_startup_failure(sr_session_ctx_t *sess, const char *failure_path,
				   sr_conn_ctx_t *conn, uint32_t timeout_ms)
{
	int r;

	ERROR("Failed loading startup-config, reverting to Fail Secure mode!");
	set_finit_cond("startup-config-error");

	/* Reset to factory-default */
	r = sr_copy_config(sess, NULL, SR_DS_FACTORY_DEFAULT, timeout_ms);
	if (r != SR_ERR_OK) {
		ERROR("sr_copy_config(factory-default) failed: %s", sr_strerror(r));
		/* Nuclear option: wipe everything */
		banner_append("CRITICAL ERROR: Logins are disabled, no credentials available");
		systemf("rm -f /etc/sysrepo/data/*startup* /etc/sysrepo/data/*running* /dev/shm/sysrepo/sr_*");
		set_finit_cond("failure-config-error");
		return;
	}

	/* Load failure-config on top */
	if (fexist(failure_path)) {
		if (load_config(conn, sess, failure_path, timeout_ms)) {
			ERROR("failed applying failure-config, aborting!");
			banner_append("CRITICAL ERROR: Logins are disabled, no credentials available");
			systemf("initctl -nbq runlevel 9");
			set_finit_cond("failure-config-error");
			return;
		}
	}

	banner_append("ERROR: Corrupt startup-config, system has reverted to default login credentials");
	set_finit_cond("failure-config-ok");
}

/*
 * Enable test-mode if the test-mode marker exists.
 */
static void maybe_enable_test_mode(void)
{
	if (fexist("/mnt/aux/test-mode")) {
		int rc;

		conout(3, "Enabling test mode");
		rc = systemf("sysrepoctl -c infix-test -e test-mode-enable");
		conout(!!rc, NULL);
	}
}

/*
 * Determine which config to load:
 * - test-mode (unless override exists)
 * - startup-config
 * - first-boot from factory
 */
static int bootstrap_config(sr_conn_ctx_t *conn, sr_session_ctx_t *sess,
			    const char *factory_path, const char *startup_path,
			    const char *failure_path, const char *test_path,
			    uint32_t timeout_ms)
{
	const char *config_path;
	int r;

	/* Cleared right away, or a failed fail-secure boot is a boot loop */
	if (fexist(FAILED_PATH)) {
		unlink(FAILED_PATH);
		ERROR("Previous boot failed loading startup-config.");
		handle_startup_failure(sess, failure_path, conn, timeout_ms);
		return 1;
	}

	/* Test mode support */
	if (fexist("/mnt/aux/test-mode")) {
		if (fexist("/mnt/aux/test-override-startup")) {
			unlink("/mnt/aux/test-override-startup");
			config_path = startup_path;
		} else {
			NOTE("Test mode detected, switching to test-config");
			config_path = test_path;
		}
	} else {
		config_path = startup_path;
	}

	if (fexist(config_path)) {
		const char *load_path;
		char ver[16];

		if (config_version(config_path, ver, sizeof(ver))) {
			ERROR("Parsing %s failed", config_path);
			goto fail;
		}

		load_path = maybe_migrate(config_path, ver);
		if (!load_path)
			goto fail;

		/* Load startup (or test) config */
		NOTE("Loading %s ...", config_path);
		r = load_config(conn, sess, load_path, timeout_ms);
		unlink(MIGRATED_PATH);
		if (r)
			goto fail;

		NOTE("Loaded %s successfully, syncing startup datastore.", config_path);
		sr_session_switch_ds(sess, SR_DS_STARTUP);
		r = sr_copy_config(sess, NULL, SR_DS_RUNNING, timeout_ms);
		if (r != SR_ERR_OK)
			WARN("Failed to sync startup datastore: %s", sr_strerror(r));

		if (strcmp(ver, CONFD_VERSION)) {
			/* Differ from running, or a save is an empty diff and never hits disk */
			if (r == SR_ERR_OK &&
			    (sr_set_item_str(sess, "/infix-meta:meta/version", ver, NULL, 0) ||
			     sr_apply_changes(sess, timeout_ms)))
				WARN("Failed setting startup datastore version %s", ver);

			raise_migrated(basenm(config_path), ver);
		}
		sr_session_switch_ds(sess, SR_DS_RUNNING);

		set_finit_cond("startup-config-ok");
		return 0;
	}

	/* First boot: no startup-config, initialize from factory */
	NOTE("startup-config missing, initializing from factory-config");

	r = sr_copy_config(sess, NULL, SR_DS_FACTORY_DEFAULT, timeout_ms);
	if (r != SR_ERR_OK) {
		ERROR("sr_copy_config(factory-default) failed: %s", sr_strerror(r));
		return -1;
	}

	/* Export running → startup file */
	if (export_running(sess, startup_path, timeout_ms)) {
		WARN("Failed to export running to %s", startup_path);
		set_finit_cond("startup-config-error");
	} else
		set_finit_cond("startup-config-ok");

	return 0;
fail:
	handle_startup_failure(sess, failure_path, conn, timeout_ms);

	/* Finit ignores a regular reboot in runlevel S, so force it */
	if (touch(FAILED_PATH)) {
		ERRNO("Failed creating %s", FAILED_PATH);
	} else {
		sync();
		systemf("reboot -f");
		ERROR("Failed rebooting, staying in fail-secure mode.");
		unlink(FAILED_PATH);
	}

	return 1; /* fail-secure, keep running */
}

int main(int argc, char **argv)
{
	const char *failure_path = "/etc/failure-config.cfg";
	const char *startup_path = "/cfg/startup-config.cfg";
	const char *factory_path = "/etc/factory-config.cfg";
	const char *test_path = "/etc/test-config.cfg";
	int log_opts = LOG_PID | LOG_NDELAY;
	int rc = EXIT_FAILURE, opt, i, r;
	sr_session_ctx_t *sess = NULL;
	struct plugin *plugins = NULL;
	sr_conn_ctx_t *conn = NULL;
	int log_level = LOG_ERR;
	pid_t gen_pid = -1, pump_pid = -1;
	uint32_t timeout_s = 60;
	int plugin_count = 0;
	int fatal_fail = 0;
	uint32_t timeout_ms, deadline_ms;
	int status;

	struct option options[] = {
		{"help",              no_argument,       NULL, 'h'},
		{"version",           no_argument,       NULL, 'V'},
		{"verbosity",         required_argument, NULL, 'v'},
		{"fatal-plugin-fail", no_argument,       NULL, 'f'},
		{"factory-config",    required_argument, NULL, 'F'},
		{"startup-config",    required_argument, NULL, 'S'},
		{"failure-config",    required_argument, NULL, 'E'},
		{"timeout",           required_argument, NULL, 't'},
		{NULL,                0,                 NULL, 0},
	};

	opterr = 0;
	/* Generated files are root-only unless opened with fopenp() */
	umask(0027);

	while ((opt = getopt_long(argc, argv, "hVv:fF:S:E:t:", options, NULL)) != -1) {
		switch (opt) {
		case 'h':
			version_print();
			help_print();
			return EXIT_SUCCESS;
		case 'V':
			version_print();
			return EXIT_SUCCESS;
		case 'v':
			if (!strcmp(optarg, "none"))
				log_level = LOG_EMERG;
			else if (!strcmp(optarg, "error"))
				log_level = LOG_ERR;
			else if (!strcmp(optarg, "warning"))
				log_level = LOG_WARNING;
			else if (!strcmp(optarg, "info"))
				log_level = LOG_INFO;
			else if (!strcmp(optarg, "debug")) {
				log_level = LOG_DEBUG;
				debug = 1;
			} else {
				fprintf(stderr, "confd error: Invalid verbosity \"%s\"\n", optarg);
				return EXIT_FAILURE;
			}
			break;
		case 'f':
			fatal_fail = 1;
			break;
		case 'F':
			factory_path = optarg;
			break;
		case 'S':
			startup_path = optarg;
			break;
		case 'E':
			failure_path = optarg;
			break;
		case 't':
			timeout_s = (uint32_t)atoi(optarg);
			break;
		default:
			fprintf(stderr, "confd error: Invalid option or missing argument: -%c\n", optopt);
			return EXIT_FAILURE;
		}
	}

	if (optind < argc) {
		fprintf(stderr, "confd error: Redundant parameters\n");
		return EXIT_FAILURE;
	}

	timeout_ms = timeout_s * 1000;

	nice(-20);
	signal(SIGPIPE, SIG_IGN);

	if (getenv("DEBUG")) {
		log_opts |= LOG_PERROR;
		log_level = LOG_DEBUG;
		debug = 1;
	}
	openlog("confd", log_opts, LOG_DAEMON);
	setlogmask(LOG_UPTO(log_level));

	pidfile(NULL);

	/* Load plugins from disk (dlopen) */
	if (load_plugins(&plugins, &plugin_count))
		ERROR("load_plugins failed (continuing)");

	/*
	 * Check for restart sentinel.  If present, sysrepo and the system are
	 * already in a consistent state from a prior completed bootstrap — skip
	 * all destructive phases and re-attach to the live datastore instead.
	 */
	restart = fexist(SENTINEL_PATH);
	if (restart)
		NOTE("Restart sentinel found, skipping bootstrap and re-attaching to sysrepo");

	if (!restart) {
		/* Start gen-config in parallel — child is reaped before we need the result */
		conout(3, "Generating factory-config and failure-config");
		gen_pid = fork();
		if (gen_pid < 0) {
			ERRNO("Failed to fork gen-config");
			conout(1, NULL);
			goto cleanup;
		}
		if (gen_pid == 0)
			_exit(systemf("/usr/libexec/confd/gen-config"));

		/* Phase 1: Wipe stale SHM for a clean slate */
		wipe_sysrepo_shm();
	}

	/* Phase 2: Connect to sysrepo (rebuilds SHM from installed YANG modules) */
	r = sr_connect(0, &conn);
	if (r != SR_ERR_OK) {
		ERROR("Failed to connect: %s", sr_strerror(r));
		goto cleanup;
	}

	if (!restart) {
		/* Phase 3: Wait for gen-config to finish */
		waitpid(gen_pid, &status, 0);
		if (!WIFEXITED(status) || WEXITSTATUS(status) != 0) {
			ERROR("gen-config failed (status=%d)", status);
			conout(1, NULL);
			goto cleanup;
		}
		conout(0, NULL);

		/* Phase 4: Install factory defaults into all datastores */
		NOTE("Loading factory-default datastore from %s ...", factory_path);
		conout(3, "Loading factory-default datastore");
		r = sr_install_factory_config(conn, factory_path);
		if (r != SR_ERR_OK) {
			ERROR("sr_install_factory_config failed: %s", sr_strerror(r));
			conout(1, NULL);
			goto cleanup;
		}
		conout(0, NULL);
	}

	/* Phase 5: Start running-datastore session */
	r = sr_session_start(conn, SR_DS_RUNNING, &sess);
	if (r != SR_ERR_OK) {
		ERROR("Failed to start new session: %s", sr_strerror(r));
		goto cleanup;
	}

	if (!restart) {
		/* Phase 6: Clear running datastore so plugin init sees an empty
		 * tree.  This matches the original bootstrap flow where running
		 * was cleared with '{}' before sysrepo-plugind started.  When we
		 * later load startup-config, the diff will be all-create which is
		 * what the plugin callbacks expect. */
		r = sr_replace_config(sess, NULL, NULL, timeout_ms);
		if (r != SR_ERR_OK) {
			ERROR("Failed to clear running datastore: %s", sr_strerror(r));
			goto cleanup;
		}

		/* Enable test-mode YANG feature if needed */
		maybe_enable_test_mode();
	}

	/* Phase 7: Initialize plugins (subscribe to YANG module changes) */
	conout(3, "Loading confd plugins");
	for (i = 0; i < plugin_count; i++) {
		r = plugins[i].init_cb(sess, &plugins[i].private_data);
		if (r) {
			ERROR("Plugin \"%s\" initialization failed (%s).", plugins[i].name, sr_strerror(r));
			if (fatal_fail) {
				conout(1, NULL);
				goto cleanup;
			}
		} else {
			NOTE("Plugin \"%s\" initialized.", plugins[i].name);
			plugins[i].initialized = 1;
		}
	}
	conout(0, NULL);

	/* Phase 8: Collect subscription contexts from plugins */
	for (i = 0; i < plugin_count; i++) {
		if (plugins[i].initialized && plugins[i].get_subs)
			plugins[i].get_subs(plugins[i].private_data, &plugins[i].sub, &plugins[i].fsub);
	}

	if (!restart) {
		/* Phase 9: Fork event pump process for bootstrap.
		 * With SR_SUBSCR_NO_THREAD, sr_replace_config() blocks waiting
		 * for callbacks.  The pump process processes those events. */
		/* Past the sysrepo timeout, not on a fail-secure boot (reset loop) */
		deadline_ms = fexist(FAILED_PATH) ? 0 : timeout_ms + 10000;
		pump_pid = fork();
		if (pump_pid < 0) {
			ERRNO("Failed to fork event pump");
			goto cleanup;
		}
		if (pump_pid == 0)
			event_pump(plugins, plugin_count, deadline_ms);

		/* Phase 10: Load startup config -- plugins are now subscribed, so
		 * sr_replace_config() will trigger their change callbacks.
		 * The event pump process processes those callbacks. */
		conout(3, "Loading startup-config");
		r = bootstrap_config(conn, sess, factory_path, startup_path,
				     failure_path, test_path, timeout_ms);
		if (r < 0) {
			kill(pump_pid, SIGTERM);
			waitpid(pump_pid, NULL, 0);
			conout(1, NULL);
			goto cleanup;
		}
		if (r > 0)
			conout(2, "Failed loading startup-config, running failure-config");
		else
			conout(0, NULL);

		/* Phase 11: Stop event pump — bootstrap is done */
		kill(pump_pid, SIGTERM);
		waitpid(pump_pid, NULL, 0);
	}

	/* No more progress to show, go to quiet daemon mode */
	quiet_now();

	/* Signal that bootstrap is complete (dbus, resolvconf depend on this) */
	set_finit_cond("bootstrap");

	/*
	 * Write restart sentinel.  From this point on, sysrepo and the system
	 * are in a consistent state.  If confd exits for any reason (crash or
	 * clean shutdown) and Finit restarts it, the sentinel tells it to skip
	 * the destructive bootstrap phases and re-attach to the live datastore.
	 * The sentinel lives in /run (tmpfs) so a real reboot always starts clean.
	 */
	{
		int sfd = open(SENTINEL_PATH, O_CREAT | O_WRONLY | O_TRUNC, 0644);
		if (sfd >= 0)
			close(sfd);
		else
			WARN("Failed to write restart sentinel %s: %m", SENTINEL_PATH);
	}

	/* Phase 12: Steady-state — libev event loop */
	{
		struct ev_signal sigterm_w, sigint_w, sighup_w, sigquit_w;
		struct ev_io io_watchers[MAX_EVENT_FDS];
		struct ev_loop *loop = EV_DEFAULT;
		int nio = 0;

		ev_signal_init(&sigterm_w, signal_cb, SIGTERM);
		ev_signal_init(&sigint_w,  signal_cb, SIGINT);
		ev_signal_init(&sighup_w,  signal_cb, SIGHUP);
		ev_signal_init(&sigquit_w, signal_cb, SIGQUIT);
		ev_signal_start(loop, &sigterm_w);
		ev_signal_start(loop, &sigint_w);
		ev_signal_start(loop, &sighup_w);
		ev_signal_start(loop, &sigquit_w);

		for (i = 0; i < plugin_count; i++) {
			int fd;

			if (plugins[i].sub && sr_get_event_pipe(plugins[i].sub, &fd) == SR_ERR_OK) {
				ev_io_init(&io_watchers[nio], sr_event_cb, fd, EV_READ);
				io_watchers[nio].data = plugins[i].sub;
				ev_io_start(loop, &io_watchers[nio]);
				nio++;
			}
			if (plugins[i].fsub && sr_get_event_pipe(plugins[i].fsub, &fd) == SR_ERR_OK) {
				ev_io_init(&io_watchers[nio], sr_event_cb, fd, EV_READ);
				io_watchers[nio].data = plugins[i].fsub;
				ev_io_start(loop, &io_watchers[nio]);
				nio++;
			}
		}

		ev_run(loop, 0);
		ev_loop_destroy(loop);
	}

	rc = EXIT_SUCCESS;

cleanup:
	while (plugin_count > 0) {
		if (plugins[plugin_count - 1].initialized)
			plugins[plugin_count - 1].cleanup_cb(sess, plugins[plugin_count - 1].private_data);
		if (plugins[plugin_count - 1].handle)
			dlclose(plugins[plugin_count - 1].handle);
		free(plugins[plugin_count - 1].name);
		--plugin_count;
	}
	free(plugins);

	sr_disconnect(conn);
	return rc;
}
