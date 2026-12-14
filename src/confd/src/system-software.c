/* SPDX-License-Identifier: BSD-3-Clause */
#include <srx/common.h>
#include <srx/lyx.h>

#include <dirent.h>
#include <ev.h>
#include <fnmatch.h>
#include <pwd.h>
#include <jansson.h>

#include "core.h"
#include "rauc-installer.h"

#define UPDATE_STATE "/run/software-update.json"
#define UPLOAD_DIR   "/var/tmp/upload"
#define UPLOAD_TOKEN "token"
#define UPLOAD_SPOOL "spool"
#define UPLOAD_USER  "www-data"
#define UPLOAD_PATH  UPLOAD_DIR "/bundle.pkg"
#define UPLOAD_IDLE  300.

static struct ev_timer upload_timer;
static char upload_token[37];

static RaucInstaller *infix_system_sw_new_rauc(void)
{
	RaucInstaller *rauc;
	GError *raucerr = NULL;

	rauc = rauc_installer_proxy_new_for_bus_sync(G_BUS_TYPE_SYSTEM, G_DBUS_PROXY_FLAGS_NONE,
						     "de.pengutronix.rauc", "/", NULL, &raucerr);
	if (raucerr) {
		ERROR("Unable to connect to RAUC: %s", raucerr->message);
		g_error_free(raucerr);
		return NULL;
	}

	return rauc;
}

/* The web server owns the token and spool directories, never follow a link to or in them */
static int upload_dir(const char *name)
{
	int dir, fd;

	dir = open(UPLOAD_DIR, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
	if (dir < 0)
		return dir;

	fd = openat(dir, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC);
	close(dir);

	return fd;
}

/* Drop the token and the bundle, RAUC keeps its own reference while installing */
static void upload_discard(void)
{
	int dir;

	ev_timer_stop(EV_DEFAULT_ &upload_timer);
	if (upload_token[0] && (dir = upload_dir(UPLOAD_TOKEN)) >= 0) {
		unlinkat(dir, upload_token, 0);
		close(dir);
	}
	upload_token[0] = 0;
	unlink(UPLOAD_PATH);
}

/* True while the web server is receiving a bundle */
static int upload_receiving(void)
{
	struct dirent *d;
	int active = 0;
	DIR *dir;
	int fd;

	fd = upload_dir(UPLOAD_SPOOL);
	if (fd < 0)
		return 0;

	dir = fdopendir(fd);
	if (!dir) {
		close(fd);
		return 0;
	}

	while ((d = readdir(dir))) {
		if (d->d_name[0] != '.')
			active = 1;
	}
	closedir(dir);

	return active;
}

/* True if the token was requested, or its bundle received, less than UPLOAD_IDLE ago */
static int upload_fresh(void)
{
	struct stat st;
	int dir, rc;

	dir = upload_dir(UPLOAD_TOKEN);
	if (dir < 0)
		return 0;

	rc = fstatat(dir, upload_token, &st, AT_SYMLINK_NOFOLLOW);
	close(dir);

	return !rc && time(NULL) - st.st_ctime < UPLOAD_IDLE;
}

static int upload_installing(void)
{
	RaucInstaller *rauc;
	int busy = 0;

	rauc = infix_system_sw_new_rauc();
	if (rauc) {
		const char *op = rauc_installer_get_operation(rauc);

		busy = op && strcmp(op, "idle");
		g_object_unref(rauc);
	}

	return busy;
}

static void upload_timeout(struct ev_loop *loop, struct ev_timer *w, int revents)
{
	if (upload_installing())
		return;
	if (upload_token[0] && (upload_receiving() || upload_fresh()))
		return;

	upload_discard();
}

/* The token is the name of an empty file the web server replaces with the bundle */
static int upload_token_new(void)
{
	struct passwd *pw;
	int dir, fd = -1;
	FILE *fp;

	pw = getpwnam(UPLOAD_USER);
	fp = fopen("/proc/sys/kernel/random/uuid", "r");
	if (!pw || !fp || !fgets(upload_token, sizeof(upload_token), fp)) {
		if (fp)
			fclose(fp);
		upload_token[0] = 0;
		return -1;
	}
	fclose(fp);

	dir = upload_dir(UPLOAD_TOKEN);
	if (dir >= 0)
		fd = openat(dir, upload_token, O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
	if (fd < 0 || fchown(fd, pw->pw_uid, pw->pw_gid)) {
		if (fd >= 0) {
			close(fd);
			unlinkat(dir, upload_token, 0);
		}
		if (dir >= 0)
			close(dir);
		upload_token[0] = 0;
		return -1;
	}
	close(fd);
	close(dir);

	return 0;
}

static int infix_system_sw_upload(sr_session_ctx_t *session, uint32_t sub_id,
				  const char *path, const struct lyd_node *input,
				  sr_event_t event, uint32_t request_id,
				  struct lyd_node *output, void *priv)
{
	const char *user, *via;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	if (upload_installing())
		return rpc_failed(session, "Busy, an installation is in progress");
	if (upload_token[0] && upload_receiving())
		return rpc_failed(session, "Busy, an upload is in progress");

	user = rpc_user(session, &via);
	AUDIT("Software bundle upload requested by user \"%s\" over %s.",
	      user ?: "unknown", via);

	upload_discard();
	if (upload_token_new()) {
		ERROR("Failed creating an upload file in %s: %s", UPLOAD_DIR, strerror(errno));
		return rpc_failed(session, "Could not prepare the upload, see the log for details");
	}

	ev_timer_again(EV_DEFAULT_ &upload_timer);

	if (lyd_new_term(output, NULL, "token", upload_token, LYD_NEW_VAL_OUTPUT, NULL))
		return SR_ERR_NO_MEMORY;

	return SR_ERR_OK;
}

static void upload_empty(const char *name)
{
	struct dirent *d;
	DIR *dir;
	int fd;

	fd = upload_dir(name);
	if (fd < 0)
		return;

	dir = fdopendir(fd);
	if (!dir) {
		close(fd);
		return;
	}

	while ((d = readdir(dir))) {
		if (d->d_name[0] != '.')
			unlinkat(fd, d->d_name, 0);
	}
	closedir(dir);
}

/* Uploads left by an earlier instance */
static void upload_cleanup(void)
{
	unlink(UPLOAD_PATH);
	upload_empty(UPLOAD_TOKEN);
	upload_empty(UPLOAD_SPOOL);
}

/* Move the bundle out of reach of the web server, which ends the upload */
static int upload_take(const char *token)
{
	struct stat st, moved;
	int dir, fd, moved_fd, rc = -1;

	if (!upload_token[0] || strcasecmp(token, upload_token))
		return -1;

	dir = upload_dir(UPLOAD_TOKEN);
	if (dir < 0)
		return -1;

	fd = openat(dir, upload_token, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
	if (fd < 0) {
		close(dir);
		return errno == ENOENT ? access(UPLOAD_PATH, F_OK) : -1;
	}

	if (fstat(fd, &st) || !S_ISREG(st.st_mode) || !st.st_size)
		goto done;
	if (renameat(dir, upload_token, AT_FDCWD, UPLOAD_PATH))
		goto done;

	moved_fd = open(UPLOAD_PATH, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
	if (moved_fd < 0 || fstat(moved_fd, &moved) ||
	    moved.st_dev != st.st_dev || moved.st_ino != st.st_ino ||
	    fchown(fd, 0, 0) || fchmod(fd, 0600))
		unlink(UPLOAD_PATH);
	else
		rc = 0;
	if (moved_fd >= 0)
		close(moved_fd);
done:
	close(fd);
	close(dir);

	return rc;
}

static int infix_system_sw_install(sr_session_ctx_t *session, uint32_t sub_id,
				   const char *path, const sr_val_t *input,
				   const size_t input_cnt, sr_event_t event,
				   unsigned request_id, sr_val_t **output,
				   size_t *output_cnt, void *priv)
{
	const char *url = UPLOAD_PATH;
	sr_error_t srerr = SR_ERR_OK;
	GError *raucerr = NULL;
	RaucInstaller *rauc;
	GVariant *args;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	if (fnmatch("*/url", input->xpath, 0) == 0)
		url = input->data.string_val;
	else if (upload_take(input->data.string_val))
		return rpc_failed(session, "No bundle uploaded with this token");
	else {
		const char *via, *user = rpc_user(session, &via);

		AUDIT("Install of uploaded software bundle requested by user \"%s\" over %s.",
		      user ?: "unknown", via);
		ev_timer_again(EV_DEFAULT_ &upload_timer);
	}

	DEBUG("url:%s", url);

	rauc = infix_system_sw_new_rauc();
	if (!rauc)
		return SR_ERR_INTERNAL;

	/* Empty args dictionary for InstallBundle method, for now. */
	args = g_variant_new("a{sv}", NULL);

	rauc_installer_call_install_bundle_sync(rauc, url, args, NULL, &raucerr);
	if (raucerr) {
		sr_session_set_netconf_error(session, "application", "operation-failed",
					     NULL, NULL, raucerr->message, 0);
		g_error_free(raucerr);
		srerr = SR_ERR_OPERATION_FAILED;
	}

	g_object_unref(rauc);
	return srerr;
}

/*
  boot order can only be: primary, secondary and net, limited by model
 */
static int infix_system_sw_set_boot_order(sr_session_ctx_t *session, uint32_t sub_id,
					  const char *path, const sr_val_t *input,
					  const size_t input_cnt, sr_event_t event,
					  unsigned request_id, sr_val_t **output,
					  size_t *output_cnt, void *priv) {
	char boot_order[23] = "";
	for (size_t i = 0; i < input_cnt; i++) {
		const sr_val_t *val = &input[i];

		if (i != 0)
			 strlcat(boot_order, " ", sizeof(boot_order));
		 strlcat(boot_order, val->data.string_val, sizeof(boot_order));
	 }

	 if (fexist("/sys/firmware/devicetree/base/chosen/u-boot,version")) {
		 if (systemf("fw_setenv BOOT_ORDER %s", boot_order)) {
			 ERROR("Set-boot-order: Failed to set boot order in U-Boot");
			 return SR_ERR_INTERNAL;
		 }
	 } else if (!systemf("/usr/libexec/confd/bareboxcfg --available")) {
		 if (systemf("/usr/libexec/confd/bareboxcfg --set-order %s", boot_order)) {
			 ERROR("Set-boot-order: Failed to set boot order in Barebox");
			 return SR_ERR_INTERNAL;
		 }
	 } else {
		 ERROR("No supported boot loader found");
		 return SR_ERR_UNSUPPORTED;
	 }

	return SR_ERR_OK;
}

/* Append output leaf PATH/LEAF from the state file, skipped when absent. */
static int add_output(sr_val_t **output, size_t *cnt, const char *path,
		      const char *leaf, json_t *val)
{
	sr_val_t *v;

	if (!val || json_is_null(val))
		return 0;
	if (sr_realloc_values(*cnt, *cnt + 1, output))
		return -1;

	v = &(*output)[(*cnt)++];
	if (sr_val_build_xpath(v, "%s/%s", path, leaf))
		return -1;
	if (json_is_boolean(val)) {
		v->type = SR_BOOL_T;
		v->data.bool_val = json_is_true(val);
		return 0;
	}

	return sr_val_set_str_data(v, SR_STRING_T, json_string_value(val)) ? -1 : 0;
}

/*
 * Run the scheduled check now.  The script records the outcome in the
 * state file yangerd serves, the reply repeats the parts a caller acts on.
 */
static int infix_system_sw_check_update(sr_session_ctx_t *session, uint32_t sub_id,
					const char *path, const sr_val_t *input,
					const size_t input_cnt, sr_event_t event,
					unsigned request_id, sr_val_t **output,
					size_t *output_cnt, void *priv)
{
	const char *leaves[] = { "latest", "available", "release-url", "bundle-url" };
	json_error_t jerr;
	json_t *state;
	size_t cnt = 0;
	int rc;

	rc = systemf("/usr/sbin/check-update -s");
	switch (rc) {
	case 0:
		break;
	case 2:
		return rpc_failed(session, "Could not read the release feed, see the log for details");
	case 3:
		return rpc_failed(session, "No update source configured, set system software update-url");
	default:
		return rpc_failed(session, "Update check failed, see the log for details");
	}

	state = json_load_file(UPDATE_STATE, 0, &jerr);
	if (!state)
		return rpc_failed(session, "Update check left no result");

	for (size_t i = 0; i < NELEMS(leaves); i++) {
		if (add_output(output, &cnt, path, leaves[i], json_object_get(state, leaves[i]))) {
			sr_free_values(*output, cnt);
			*output = NULL;
			json_decref(state);
			return SR_ERR_NO_MEMORY;
		}
	}
	json_decref(state);

	*output_cnt = cnt;
	return SR_ERR_OK;
}

int system_sw_rpc_init(struct confd *confd)
{
	int rc = 0;

	ev_timer_init(&upload_timer, upload_timeout, 0., UPLOAD_IDLE);
	upload_cleanup();

	REGISTER_RPC_TREE(confd->session, "/infix-system:request-upload",
			  infix_system_sw_upload, NULL, &confd->sub);
	REGISTER_RPC(confd->session, "/infix-system:install-bundle",
		     infix_system_sw_install, NULL, &confd->sub);
	REGISTER_RPC(confd->session, "/infix-system:set-boot-order",
		     infix_system_sw_set_boot_order, NULL, &confd->sub);
	REGISTER_RPC(confd->session, "/infix-system:check-update",
		     infix_system_sw_check_update, NULL, &confd->sub);

fail:
	return rc;
}
