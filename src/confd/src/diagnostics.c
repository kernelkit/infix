/* SPDX-License-Identifier: BSD-3-Clause */
#include <signal.h>
#include <sys/prctl.h>
#include <sys/wait.h>

#include "diagnostics.h"

#define MAX_USER	4
#define MAX_LINE	(64 * 1024)

static TAILQ_HEAD(, session) sessions = TAILQ_HEAD_INITIALIZER(sessions);
static uint32_t last_id;
static pid_t main_pid;

/* NULL for a local session without a name, which only root can open */
static const char *caller(sr_session_ctx_t *session, const char **via)
{
	const char *user = rpc_user(session, via);
	const char *orig = sr_session_get_orig_name(session);

	if (user)
		return user;

	return orig && orig[0] ? orig : NULL;
}

const char *diag_str(const struct lyd_node *input, const char *name)
{
	return lydx_get_cattr((struct lyd_node *)input, name);
}

uint32_t diag_uint(const struct lyd_node *input, const char *name)
{
	const char *val = diag_str(input, name);

	return val ? strtoul(val, NULL, 10) : 0;
}

/* Adds flag and val to argv, unless val is NULL */
void diag_arg(char *argv[], int *i, const char *flag, const char *val)
{
	if (!val)
		return;

	argv[(*i)++] = (char *)flag;
	argv[(*i)++] = (char *)val;
}

/* Empty unless the text is an address, with or without a zone */
void diag_addr(char *addr, size_t size, const char *str, size_t len)
{
	char host[INET6_ADDRSTRLEN];
	struct in6_addr in6;

	addr[0] = 0;
	if (len >= size)
		return;

	snprintf(addr, size, "%.*s", (int)len, str);
	snprintf(host, sizeof(host), "%.*s", (int)strcspn(addr, "%"), addr);
	if (inet_pton(AF_INET, host, &in6) != 1 && inet_pton(AF_INET6, host, &in6) != 1)
		addr[0] = 0;
}

void diag_term(struct lyd_node *parent, const char *name, const char *fmt, ...)
{
	uint32_t opts = parent->schema->nodetype == LYS_RPC ? LYD_NEW_VAL_OUTPUT : 0;
	char val[256];
	va_list ap;

	va_start(ap, fmt);
	vsnprintf(val, sizeof(val), fmt, ap);
	va_end(ap);

	if (lyd_new_term(parent, NULL, name, val, opts, NULL))
		ERROR("failed setting %s to %s", name, val);
}

struct lyd_node *diag_notif(struct session *s, const char *name)
{
	const struct ly_ctx *ctx = sr_acquire_context(confd.conn);
	struct lyd_node *notif = NULL;
	char path[64], val[16];

	snprintf(path, sizeof(path), "/" DIAG_MODULE ":%s/id", name);
	snprintf(val, sizeof(val), "%u", s->id);
	if (lyd_new_path(NULL, ctx, path, val, 0, &notif)) {
		ERROR("failed creating %s notification", name);
		sr_release_context(confd.conn);
	}

	return notif;
}

void diag_send(struct lyd_node *notif)
{
	int rc;

	rc = sr_notif_send_tree(confd.session, notif, 0, 0);
	if (rc)
		ERROR("failed sending %s notification: %s", LYD_NAME(notif), sr_strerror(rc));

	lyd_free_all(notif);
	sr_release_context(confd.conn);
}

/* Returns 0 at end of file, a line too long is cut */
static ssize_t drain(struct session *s)
{
	char buf[1024];
	ssize_t n;

	n = read(s->fd, buf, sizeof(buf));
	if (n <= 0)
		return n;

	for (ssize_t i = 0; i < n; i++) {
		if (buf[i] != '\n') {
			if (s->len + 1 >= s->size && s->size < MAX_LINE) {
				size_t size = s->size ? s->size * 2 : 256;
				char *line = realloc(s->line, size);

				if (line) {
					s->line = line;
					s->size = size;
				}
			}
			if (s->len + 1 < s->size)
				s->line[s->len++] = buf[i];
			continue;
		}

		if (!s->line)
			continue;

		s->line[s->len] = 0;
		s->len = 0;
		s->ops->parse(s, s->line);
	}

	return n;
}

/* A child that closed its output is about to exit, one that lingers is killed */
static int collect(struct session *s)
{
	int status = 0;

	for (int i = 0; i < 200; i++) {
		if (waitpid(s->pid, &status, WNOHANG))
			return status;
		if (i == 100)
			kill(s->pid, SIGKILL);
		usleep(1000);
	}

	ERROR("%s[%d] does not exit, leaving it", s->ops->what, s->pid);

	return 0;
}

static void session_end(struct session *s)
{
	struct lyd_node *notif;
	int status;

	ev_io_stop(EV_DEFAULT_ &s->watcher);
	close(s->fd);
	status = collect(s);

	if (s->ops->finish)
		s->ops->finish(s);
	if (!s->ok && !s->err[0] && s->ops->nothing)
		strlcpy(s->err, s->ops->nothing, sizeof(s->err));

	/* What spawn() exits with when the tool cannot be run */
	if (WIFEXITED(status) && WEXITSTATUS(status) == 127) {
		snprintf(s->err, sizeof(s->err), "This test is not available on this device");
		s->ok = false;
	}

	notif = diag_notif(s, "session-ended");
	if (notif) {
		if (s->stopped) {
			diag_term(notif, "reason", "stopped");
		} else if (s->err[0] && !s->ok) {
			diag_term(notif, "reason", "failed");
			diag_term(notif, "text", "%s", s->err);
		} else {
			diag_term(notif, "reason", "completed");
		}
		if (s->ops->summary)
			s->ops->summary(s, notif);
		diag_send(notif);
	}

	TAILQ_REMOVE(&sessions, s, link);
	free(s->line);
	free(s->data);
	free(s);
}

static void session_cb(struct ev_loop *loop, ev_io *w, int revents)
{
	struct session *s = w->data;
	ssize_t n;

	n = drain(s);
	if (n < 0 && (errno == EAGAIN || errno == EINTR))
		return;
	if (n <= 0)
		session_end(s);
}

static int spawn(struct session *s, char *argv[])
{
	int fds[2];

	if (pipe2(fds, O_CLOEXEC))
		return -1;

	s->pid = fork();
	if (s->pid < 0) {
		close(fds[0]);
		close(fds[1]);
		return -1;
	}

	if (!s->pid) {
		dup2(fds[1], STDOUT_FILENO);
		dup2(fds[1], STDERR_FILENO);
		setenv("LC_ALL", "C", 1);
		signal(SIGPIPE, SIG_DFL);
		prctl(PR_SET_PDEATHSIG, SIGKILL);
		execvp(argv[0], argv);
		_exit(127);
	}

	close(fds[1]);
	s->fd = fds[0];

	return 0;
}

/* Takes over data, also when the session cannot start */
int diag_start(sr_session_ctx_t *session, const struct session_ops *ops, void *data,
	       const char *target, char *argv[], struct lyd_node *output)
{
	const char *user, *via;
	struct session *s;
	int own = 0;
	int rc;

	if (getpid() != main_pid) {
		rc = rpc_failed(session, "The system is still starting");
		goto fail;
	}

	user = caller(session, &via);
	TAILQ_FOREACH(s, &sessions, link) {
		if (!strcmp(user ?: "", s->user))
			own++;
	}
	if (own >= MAX_USER) {
		rc = rpc_failed(session, "You have too many sessions running");
		goto fail;
	}

	s = calloc(1, sizeof(*s));
	if (!s) {
		rc = SR_ERR_NO_MEMORY;
		goto fail;
	}
	s->ops = ops;
	s->data = data;

	if (spawn(s, argv)) {
		free(s);
		rc = rpc_failed(session, "Failed starting the session");
		goto fail;
	}

	if (!++last_id)
		last_id = 1;
	s->id = last_id;

	if (user)
		strlcpy(s->user, user, sizeof(s->user));

	fcntl(s->fd, F_SETFL, fcntl(s->fd, F_GETFL) | O_NONBLOCK);
	ev_io_init(&s->watcher, session_cb, s->fd, EV_READ);
	s->watcher.data = s;
	ev_io_start(EV_DEFAULT_ &s->watcher);
	TAILQ_INSERT_TAIL(&sessions, s, link);

	AUDIT("%s of %s started by user \"%s\" over %s, session %u.", ops->what, target,
	      user ?: "unknown", via, s->id);

	diag_term(output, "id", "%u", s->id);

	return SR_ERR_OK;
fail:
	free(data);

	return rc;
}

static bool is_admin(sr_session_ctx_t *session, const char *user)
{
	sr_session_ctx_t *cfg;
	bool admin;

	if (sr_session_start(sr_session_get_connection(session), SR_DS_RUNNING, &cfg))
		return false;

	admin = is_admin_user(cfg, user);
	sr_session_stop(cfg);

	return admin;
}

static int rpc_stop(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		    const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		    struct lyd_node *output, void *priv)
{
	uint32_t id = diag_uint(input, "id");
	const char *user, *via;
	struct session *s;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	TAILQ_FOREACH(s, &sessions, link) {
		if (s->id == id)
			break;
	}
	if (!s)
		return SR_ERR_OK;

	user = caller(session, &via);
	if (user && strcmp(user, s->user) && !is_admin(session, user))
		return rpc_failed(session, "The session belongs to another user");

	AUDIT("Session %u stopped by user \"%s\" over %s.", id, user ?: "unknown", via);

	s->stopped = true;
	kill(s->pid, SIGINT);

	return SR_ERR_OK;
}

static int rpc_start(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		     const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		     struct lyd_node *output, void *priv)
{
	const struct session_ops *ops = priv;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	return ops->start(session, input, output);
}

int diagnostics_rpc_init(struct confd *confd)
{
	static const struct session_ops *tools[] = {
		&diag_reachability_ops,
		&diag_path_ops,
		&diag_lookup_ops,
		&diag_scan_ops,
	};
	char path[64];
	int rc;

	main_pid = getpid();

	for (size_t i = 0; i < NELEMS(tools); i++) {
		snprintf(path, sizeof(path), "/" DIAG_MODULE ":%s", tools[i]->rpc);
		rc = register_rpc_tree(confd->session, path, rpc_start, (void *)tools[i], &confd->sub);
		if (rc)
			return rc;
	}

	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":stop", rpc_stop, NULL, &confd->sub);
}
