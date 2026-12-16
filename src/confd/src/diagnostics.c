/* SPDX-License-Identifier: BSD-3-Clause */
#include <signal.h>
#include <sys/wait.h>

#include "diagnostics.h"

#define MAX_USER	4
#define MAX_LINE	(64 * 1024)
#define WATCH_PERIOD	15
#define WATCH_MISSES	4

#define SESSIONS_XPATH	"/" DIAG_MODULE ":diagnostics"
#define FOLLOWERS_XPATH	"/sysrepo-monitoring:sysrepo-state/module[name='" DIAG_MODULE "']" \
			"/subscriptions/notification-sub"

static TAILQ_HEAD(, session) sessions = TAILQ_HEAD_INITIALIZER(sessions);
static uint32_t last_id;
static pid_t main_pid;
static sr_session_ctx_t *oper;
static ev_timer watch;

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

uint32_t diag_uint(const struct lyd_node *input, const char *name, uint32_t def)
{
	const char *val = diag_str(input, name);

	return val ? strtoul(val, NULL, 10) : def;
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

/* Returns 0 at end of file */
static ssize_t drain_raw(struct session *s)
{
	uint8_t buf[16384];
	ssize_t n;

	n = read(s->rawfd, buf, sizeof(buf));
	if (n > 0)
		s->ops->raw(s, buf, n);

	return n;
}

static void raw_cb(struct ev_loop *loop, ev_io *w, int revents)
{
	if (!drain_raw(w->data))
		ev_io_stop(loop, w);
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

/* The running sessions, as operational data */
static void publish(void)
{
	struct session *s;

	if (!oper)
		return;

	sr_discard_oper_changes(oper, DIAG_MODULE, 0);
	TAILQ_FOREACH(s, &sessions, link) {
		char path[128], when[64];
		struct tm tm;

		gmtime_r(&s->started, &tm);
		strftime(when, sizeof(when), "%Y-%m-%dT%H:%M:%SZ", &tm);

		snprintf(path, sizeof(path), SESSIONS_XPATH "/session[id='%u']/operation", s->id);
		sr_set_item_str(oper, path, s->ops->op, NULL, 0);
		snprintf(path, sizeof(path), SESSIONS_XPATH "/session[id='%u']/target", s->id);
		sr_set_item_str(oper, path, s->target, NULL, 0);
		snprintf(path, sizeof(path), SESSIONS_XPATH "/session[id='%u']/user", s->id);
		if (s->user[0])
			sr_set_item_str(oper, path, s->user, NULL, 0);
		snprintf(path, sizeof(path), SESSIONS_XPATH "/session[id='%u']/started", s->id);
		sr_set_item_str(oper, path, when, NULL, 0);
	}

	if (sr_apply_changes(oper, 0))
		ERROR("failed publishing the running sessions");
}

/* Number of subscribers to the notifications, -1 when it cannot be told */
static int followers(void)
{
	sr_data_t *data = NULL;
	struct ly_set *set;
	int num = -1;

	if (!oper || sr_get_data(oper, FOLLOWERS_XPATH, 0, 0, 0, &data))
		return -1;
	if (!data)
		return 0;

	if (!lyd_find_xpath(data->tree, FOLLOWERS_XPATH, &set)) {
		num = set->count;
		ly_set_free(set, NULL);
	}
	sr_release_data(data);

	return num;
}

/* The results of a session are only notifications, one that nobody follows is stopped */
static void watch_cb(struct ev_loop *loop, ev_timer *w, int revents)
{
	int num = followers();
	struct session *s;

	TAILQ_FOREACH(s, &sessions, link) {
		if (num) {
			s->unwatched = 0;
			continue;
		}
		if (++s->unwatched < WATCH_MISSES || s->stopped)
			continue;

		AUDIT("Session %u stopped, nobody follows it.", s->id);
		s->stopped = true;
		kill(s->pid, SIGINT);
	}
}

static void session_end(struct session *s)
{
	struct lyd_node *notif;
	ssize_t n;
	int status;

	ev_io_stop(EV_DEFAULT_ &s->watcher);
	ev_timer_stop(EV_DEFAULT_ &s->timer);
	close(s->fd);
	status = collect(s);
	if (s->ops->raw) {
		ev_io_stop(EV_DEFAULT_ &s->raw_watcher);
		while ((n = drain_raw(s)) > 0 || (n < 0 && errno == EINTR))
			;
		close(s->rawfd);
	}

	if (s->ops->finish)
		s->ops->finish(s);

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

	if (TAILQ_EMPTY(&sessions))
		ev_timer_stop(EV_DEFAULT_ &watch);
	publish();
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

static void limit_cb(struct ev_loop *loop, ev_timer *w, int revents)
{
	struct session *s = w->data;

	kill(s->pid, SIGINT);
}

static int spawn(struct session *s, char *argv[])
{
	int fds[2], raw[2] = { -1, -1 };

	if (pipe2(fds, O_CLOEXEC))
		return -1;
	if (s->ops->raw && pipe2(raw, O_CLOEXEC))
		goto fail;

	s->pid = fork();
	if (s->pid < 0)
		goto fail;

	if (!s->pid) {
		dup2(raw[1] < 0 ? fds[1] : raw[1], STDOUT_FILENO);
		dup2(fds[1], STDERR_FILENO);
		setenv("LC_ALL", "C", 1);
		execvp(argv[0], argv);
		_exit(127);
	}

	close(fds[1]);
	s->fd = fds[0];
	if (s->ops->raw) {
		close(raw[1]);
		s->rawfd = raw[0];
	}

	return 0;
fail:
	close(fds[0]);
	close(fds[1]);
	if (raw[0] >= 0) {
		close(raw[0]);
		close(raw[1]);
	}

	return -1;
}

/* Takes over data, also when the session cannot start.  Ends after limit seconds, if set */
int diag_start(sr_session_ctx_t *session, const struct session_ops *ops, void *data,
	       const char *target, char *argv[], unsigned int limit, struct lyd_node *output)
{
	const char *user, *via;
	struct session *s;
	int own = 0;

	if (getpid() != main_pid) {
		free(data);
		return rpc_failed(session, "The system is still starting");
	}

	user = caller(session, &via);
	TAILQ_FOREACH(s, &sessions, link) {
		if (!strcmp(user ?: "", s->user))
			own++;
	}
	if (own >= MAX_USER) {
		free(data);
		return rpc_failed(session, "You have too many sessions running");
	}

	s = calloc(1, sizeof(*s));
	if (!s) {
		free(data);
		return SR_ERR_NO_MEMORY;
	}
	s->ops = ops;
	s->data = data;

	if (spawn(s, argv)) {
		free(data);
		free(s);
		return rpc_failed(session, "Failed starting the session");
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
	if (ops->raw) {
		fcntl(s->rawfd, F_SETFL, fcntl(s->rawfd, F_GETFL) | O_NONBLOCK);
		ev_io_init(&s->raw_watcher, raw_cb, s->rawfd, EV_READ);
		s->raw_watcher.data = s;
		ev_io_start(EV_DEFAULT_ &s->raw_watcher);
	}
	ev_timer_init(&s->timer, limit_cb, limit, 0);
	s->timer.data = s;
	if (limit)
		ev_timer_start(EV_DEFAULT_ &s->timer);
	strlcpy(s->target, target, sizeof(s->target));
	s->started = time(NULL);
	TAILQ_INSERT_TAIL(&sessions, s, link);
	if (!ev_is_active(&watch)) {
		ev_timer_init(&watch, watch_cb, WATCH_PERIOD, WATCH_PERIOD);
		ev_timer_start(EV_DEFAULT_ &watch);
	}
	publish();

	AUDIT("%s of %s started by user \"%s\" over %s, session %u.", ops->what, target,
	      user ?: "unknown", via, s->id);

	diag_term(output, "id", "%u", s->id);

	return SR_ERR_OK;
}

static int rpc_stop(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		    const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		    struct lyd_node *output, void *priv)
{
	uint32_t id = diag_uint(input, "id", 0);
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
	AUDIT("Session %u stopped by user \"%s\" over %s.", id, user ?: "unknown", via);

	/* The child ends on SIGINT, session_cb() takes it from there */
	s->stopped = true;
	kill(s->pid, SIGINT);

	return SR_ERR_OK;
}

int diagnostics_rpc_init(struct confd *confd)
{
	int rc;

	main_pid = getpid();
	if (sr_session_start(confd->conn, SR_DS_OPERATIONAL, &oper))
		ERROR("no session for the operational data");

	rc = diag_reachability_init(confd);
	if (!rc)
		rc = diag_path_init(confd);
	if (!rc)
		rc = diag_lookup_init(confd);
	if (!rc)
		rc = diag_scan_init(confd);
	if (!rc)
		rc = diag_capture_init(confd);
	if (rc)
		return rc;

	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":stop", rpc_stop, NULL, &confd->sub);
}
