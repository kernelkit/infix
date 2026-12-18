/* SPDX-License-Identifier: ISC */
#include <err.h>
#include <libgen.h>
#include <pwd.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include <sysrepo.h>
#include <sysrepo/netconf_acm.h>

#include "session.h"
#include "util.h"

const char *prognm;
int debug;

/* Current system user, same as sysrepo user */
const char *getuser(void)
{
	const struct passwd *pw;
	uid_t uid = getuid();

	pw = getpwuid(uid);
	if (!pw)
		err(1, "failed querying user info for uid %d", uid);

	return pw->pw_name;
}

void sysrepo_print_error(sr_session_ctx_t *sess)
{
	const sr_error_info_t *erri = NULL;
	const char *msg;
	int err;

	if (!sess)
		return;

	err = sr_session_get_error(sess, &erri);
	if (err || !erri || !erri->err_count)
		return;

	msg = erri->err->message;
	if (!msg)
		msg = sr_strerror(erri->err->err_code);
	warnx("%s (%d)", msg, erri->err->err_code);
}

/*
 * The NACM subscription has a listener thread that refers to the
 * session and connection, so it must go first, before NACM itself.
 */
void sysrepo_exit(sr_subscription_ctx_t *sub, sr_session_ctx_t *sess)
{
	sr_conn_ctx_t *conn = sr_session_get_connection(sess);

	if (sub)
		sr_unsubscribe(sub);
	sr_nacm_destroy();
	sr_session_stop(sess);
	sr_disconnect(conn);
}

/* Connect to sysrepo and create NACM-aware session on running datastore */
int sysrepo_init(sr_conn_ctx_t **conn, sr_session_ctx_t **sess,
		 sr_subscription_ctx_t **sub)
{
	const char *user = getuser();
	int err;

	err = sr_connect(SR_CONN_DEFAULT, conn);
	if (err != SR_ERR_OK) {
		warnx("failed connecting to sysrepo: %s", sr_strerror(err));
		return err;
	}

	/* Always open running, because sr_nacm_init() does not work
	 * against the factory DS.
	 */
	err = sr_session_start(*conn, SR_DS_RUNNING, sess);
	if (err != SR_ERR_OK) {
		warnx("failed starting session: %s", sr_strerror(err));
		goto fail;
	}

	err = sr_nacm_init(*sess, 0, sub);
	if (err != SR_ERR_OK) {
		warnx("NACM init failed: %s", sr_strerror(err));
		goto fail;
	}

	if (debug)
		fprintf(stderr, DBGMSG "Setting NACM user %s for session\n", user);
	err = sr_nacm_set_user(*sess, user);
	if (err != SR_ERR_OK) {
		warnx("NACM setup failed for user %s: %s", user, sr_strerror(err));
		goto fail;
	}

	/* Like klish-plugin-sysrepo, lets RPC callbacks see who called */
	sr_session_set_orig_name(*sess, user);

	return SR_ERR_OK;
fail:
	sysrepo_print_error(*sess);
	if (*sess)
		sysrepo_exit(*sub, *sess);
	else
		sr_disconnect(*conn);
	*sess = NULL;
	*sub = NULL;

	return err;
}

/* The user chose the environment, and the libraries take paths from it */
static void reset_env(void)
{
	const struct passwd *pw = getpwuid(getuid());

	if (!pw || clearenv())
		err(1, "failed resetting environment");

	setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin", 1);
	setenv("HOME", pw->pw_dir, 1);
}

/* Call first in a program installed set-group-ID sysrepo */
void setup(char *arg0)
{
	prognm = basename(arg0);
	reset_env();

	/* sysrepo checks files by the real group */
	if (setresgid(getegid(), getegid(), getgid()))
		err(1, "failed setting group");
}
