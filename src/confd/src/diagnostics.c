/* SPDX-License-Identifier: BSD-3-Clause */
#include <arpa/inet.h>
#include <ev.h>
#include <net/if.h>
#include <signal.h>
#include <sys/wait.h>

#include "core.h"

#define MODULE		"infix-diagnostics"
#define MAX_SESSIONS	8
#define MAX_COUNT	3600

struct ping {
	TAILQ_ENTRY(ping) link;

	uint32_t  id;
	char      user[64];
	pid_t     pid;
	int       fd;
	ev_io     watcher;
	bool      stopped;

	char      line[256];
	size_t    len;

	char      addr[INET6_ADDRSTRLEN + IF_NAMESIZE + 1];
	char      err[128];
	uint8_t   seen[MAX_COUNT / 8 + 1];
	uint8_t   answered[MAX_COUNT / 8 + 1];
	uint32_t  high, sent, received;
	double    min, max, sum;
};

static void session_probe(struct ping *p, uint32_t seq, const char *result, const char *from,
			  double rtt, int ttl);

static TAILQ_HEAD(, ping) sessions = TAILQ_HEAD_INITIALIZER(sessions);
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

/* A reply to a probe already given up on is dropped, the totals have it as lost */
static void report(struct ping *p, uint32_t seq, const char *result, const char *from,
		   double rtt, int ttl)
{
	uint8_t bit = 1 << (seq % 8);
	bool reply = !strcmp(result, "reply");

	if (seq < 1 || seq > MAX_COUNT)
		return;

	if (p->seen[seq / 8] & bit) {
		if (reply && p->answered[seq / 8] & bit)
			session_probe(p, seq, "duplicate", from, rtt, ttl);
		return;
	}

	p->seen[seq / 8] |= bit;
	if (seq > p->high)
		p->high = seq;

	if (reply) {
		p->answered[seq / 8] |= bit;
		if (!p->received || rtt < p->min)
			p->min = rtt;
		if (!p->received || rtt > p->max)
			p->max = rtt;
		p->sum += rtt;
		p->received++;
	}

	session_probe(p, seq, result, from, rtt, ttl);
}

/* Empty unless the text is an address, with or without a zone */
static void get_addr(char *addr, size_t size, const char *str, size_t len)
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

static void parse(struct ping *p, const char *line)
{
	const char *ptr;
	unsigned int n;

	if (!strncmp(line, "PING ", 5)) {
		ptr = strchr(line, '(');
		if (ptr)
			get_addr(p->addr, sizeof(p->addr), ptr + 1, strcspn(ptr + 1, ")"));
	} else if (!strncmp(line, "ping: ", 6)) {
		strlcpy(p->err, line + 6, sizeof(p->err));
	} else if ((ptr = strstr(line, "icmp_seq="))) {
		uint32_t seq = strtoul(ptr + 9, NULL, 10);
		char addr[sizeof(p->addr)] = "";
		const char *from, *end;
		double rtt = 0;
		int ttl = 0;

		if (!strncmp(line, "no answer yet", 13)) {
			report(p, seq, "lost", p->addr, 0, 0);
		} else if (!strncmp(line, "From ", 5)) {
			report(p, seq, "unreachable", p->addr, 0, 0);
		} else if ((from = strstr(line, " bytes from "))) {
			from += 12;
			end = strstr(from, ": icmp_seq=");
			if (end)
				get_addr(addr, sizeof(addr), from, end - from);
			if (!p->addr[0])
				strlcpy(p->addr, addr, sizeof(p->addr));

			ptr = strstr(line, "ttl=");
			if (ptr)
				ttl = atoi(ptr + 4);
			ptr = strstr(line, "time=");
			if (ptr)
				rtt = strtod(ptr + 5, NULL);

			report(p, seq, "reply", addr, rtt, ttl);
		}
	} else if (sscanf(line, "%u packets transmitted", &n) == 1) {
		p->sent = n;
	}
}

/* Returns 0 at end of file */
static ssize_t drain(struct ping *p)
{
	char buf[512];
	ssize_t n;

	n = read(p->fd, buf, sizeof(buf));
	if (n <= 0)
		return n;

	for (ssize_t i = 0; i < n; i++) {
		if (buf[i] != '\n') {
			if (p->len < sizeof(p->line) - 1)
				p->line[p->len++] = buf[i];
			continue;
		}

		p->line[p->len] = 0;
		p->len = 0;
		parse(p, p->line);
	}

	return n;
}

/* A child that closed its output is about to exit, one that lingers is killed */
static void collect(pid_t pid)
{
	for (int i = 0; i < 200; i++) {
		if (waitpid(pid, NULL, WNOHANG))
			return;
		if (i == 100)
			kill(pid, SIGKILL);
		usleep(1000);
	}

	ERROR("ping[%d] does not exit, leaving it", pid);
}

/* The last probes of a run are lost without a word from ping */
static void reap(struct ping *p)
{
	close(p->fd);
	collect(p->pid);

	if (p->sent < p->high)
		p->sent = p->high;
	if (p->sent > MAX_COUNT)
		p->sent = MAX_COUNT;

	for (uint32_t seq = 1; seq <= p->sent; seq++)
		report(p, seq, "lost", p->addr, 0, 0);
}

static void term(struct lyd_node *parent, const char *name, uint32_t opts, const char *fmt, ...)
{
	char val[64];
	va_list ap;

	va_start(ap, fmt);
	vsnprintf(val, sizeof(val), fmt, ap);
	va_end(ap);

	if (lyd_new_term(parent, NULL, name, val, opts, NULL))
		ERROR("failed setting %s to %s", name, val);
}

static void add_summary(struct lyd_node *parent, struct ping *p)
{
	struct lyd_node *sum;

	if (lyd_new_inner(parent, NULL, "summary", 0, &sum))
		return;

	term(sum, "sent", 0, "%u", p->sent);
	term(sum, "received", 0, "%u", p->received);
	if (p->sent)
		term(sum, "loss", 0, "%u", (p->sent - p->received) * 100 / p->sent);
	if (p->received) {
		term(sum, "min", 0, "%.3f", p->min);
		term(sum, "avg", 0, "%.3f", p->sum / p->received);
		term(sum, "max", 0, "%.3f", p->max);
	}
}

static struct lyd_node *notif_new(const char *name, uint32_t id)
{
	const struct ly_ctx *ctx = sr_acquire_context(confd.conn);
	struct lyd_node *notif = NULL;
	char path[64], val[16];

	snprintf(path, sizeof(path), "/" MODULE ":%s/id", name);
	snprintf(val, sizeof(val), "%u", id);
	if (lyd_new_path(NULL, ctx, path, val, 0, &notif)) {
		ERROR("failed creating %s notification", name);
		sr_release_context(confd.conn);
	}

	return notif;
}

static void notif_send(struct lyd_node *notif)
{
	int rc;

	rc = sr_notif_send_tree(confd.session, notif, 0, 0);
	if (rc)
		ERROR("failed sending %s notification: %s", LYD_NAME(notif), sr_strerror(rc));

	lyd_free_all(notif);
	sr_release_context(confd.conn);
}

static void session_probe(struct ping *p, uint32_t seq, const char *result, const char *from,
			  double rtt, int ttl)
{
	struct lyd_node *notif;

	notif = notif_new("ping-probe", p->id);
	if (!notif)
		return;

	if (from[0])
		term(notif, "address", 0, "%s", from);
	term(notif, "sequence", 0, "%u", seq);
	term(notif, "result", 0, "%s", result);
	if (!strcmp(result, "reply") || !strcmp(result, "duplicate")) {
		term(notif, "round-trip-time", 0, "%.3f", rtt);
		if (ttl > 0)
			term(notif, "ttl", 0, "%d", ttl);
	}

	notif_send(notif);
}

static void session_end(struct ping *p)
{
	struct lyd_node *notif;

	ev_io_stop(EV_DEFAULT_ &p->watcher);
	reap(p);

	notif = notif_new("session-ended", p->id);
	if (notif) {
		if (p->stopped) {
			term(notif, "reason", 0, "stopped");
		} else if (p->err[0] && !p->sent) {
			term(notif, "reason", 0, "failed");
			term(notif, "text", 0, "%s", p->err);
		} else {
			term(notif, "reason", 0, "completed");
		}
		add_summary(notif, p);
		notif_send(notif);
	}

	TAILQ_REMOVE(&sessions, p, link);
	free(p);
}

static void session_cb(struct ev_loop *loop, ev_io *w, int revents)
{
	struct ping *p = w->data;
	ssize_t n;

	n = drain(p);
	if (n < 0 && (errno == EAGAIN || errno == EINTR))
		return;
	if (n <= 0)
		session_end(p);
}

static uint32_t input_uint(const struct lyd_node *input, const char *name, uint32_t def)
{
	const char *val = lydx_get_cattr((struct lyd_node *)input, name);

	return val ? strtoul(val, NULL, 10) : def;
}

static int spawn(struct ping *p, const struct lyd_node *input, uint32_t count, uint32_t interval)
{
	const char *dst = lydx_get_cattr((struct lyd_node *)input, "destination");
	const char *family = lydx_get_cattr((struct lyd_node *)input, "address-family");
	const char *ifname = lydx_get_cattr((struct lyd_node *)input, "source-interface");
	const char *ttl = lydx_get_cattr((struct lyd_node *)input, "ttl");
	char cnt[16], ival[16], size[16], timeout[16];
	char *argv[24];
	int fds[2];
	int i = 0;

	if (!dst)
		return -1;

	snprintf(cnt, sizeof(cnt), "%u", count);
	snprintf(ival, sizeof(ival), "%u.%03u", interval / 1000, interval % 1000);
	snprintf(size, sizeof(size), "%u", input_uint(input, "size", 56));
	snprintf(timeout, sizeof(timeout), "%u", input_uint(input, "timeout", 1));

	argv[i++] = "ping";
	argv[i++] = "-n";
	argv[i++] = "-O";
	argv[i++] = "-c";
	argv[i++] = cnt;
	argv[i++] = "-i";
	argv[i++] = ival;
	argv[i++] = "-s";
	argv[i++] = size;
	argv[i++] = "-W";
	argv[i++] = timeout;
	if (family)
		argv[i++] = !strcmp(family, "ipv6") ? "-6" : "-4";
	if (ifname) {
		argv[i++] = "-I";
		argv[i++] = (char *)ifname;
	}
	if (ttl) {
		argv[i++] = "-t";
		argv[i++] = (char *)ttl;
	}
	argv[i++] = "--";
	argv[i++] = (char *)dst;
	argv[i] = NULL;

	if (pipe2(fds, O_CLOEXEC))
		return -1;

	p->pid = fork();
	if (p->pid < 0) {
		close(fds[0]);
		close(fds[1]);
		return -1;
	}

	if (!p->pid) {
		dup2(fds[1], STDOUT_FILENO);
		dup2(fds[1], STDERR_FILENO);
		setenv("LC_ALL", "C", 1);
		execvp(argv[0], argv);
		_exit(127);
	}

	close(fds[1]);
	p->fd = fds[0];

	return 0;
}

static int rpc_start_ping(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
			  const struct lyd_node *input, sr_event_t event, uint32_t request_id,
			  struct lyd_node *output, void *priv)
{
	const char *user, *via;
	struct ping *p;
	int num = 0;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	if (getpid() != main_pid)
		return rpc_failed(session, "The system is still starting");

	TAILQ_FOREACH(p, &sessions, link)
		num++;
	if (num >= MAX_SESSIONS)
		return rpc_failed(session, "Too many sessions are running");

	p = calloc(1, sizeof(*p));
	if (!p)
		return SR_ERR_NO_MEMORY;

	if (spawn(p, input, input_uint(input, "count", 60), input_uint(input, "interval", 1000))) {
		free(p);
		return rpc_failed(session, "Failed starting ping");
	}

	if (!++last_id)
		last_id = 1;
	p->id = last_id;

	user = caller(session, &via);
	if (user)
		strlcpy(p->user, user, sizeof(p->user));

	fcntl(p->fd, F_SETFL, fcntl(p->fd, F_GETFL) | O_NONBLOCK);
	ev_io_init(&p->watcher, session_cb, p->fd, EV_READ);
	p->watcher.data = p;
	ev_io_start(EV_DEFAULT_ &p->watcher);
	TAILQ_INSERT_TAIL(&sessions, p, link);

	AUDIT("Ping of %s started by user \"%s\" over %s, session %u.",
	      lydx_get_cattr((struct lyd_node *)input, "destination"), user ?: "unknown", via, p->id);

	term(output, "id", LYD_NEW_VAL_OUTPUT, "%u", p->id);

	return SR_ERR_OK;
}

static int rpc_stop(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		    const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		    struct lyd_node *output, void *priv)
{
	uint32_t id = input_uint(input, "id", 0);
	const char *user, *via;
	struct ping *p;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	TAILQ_FOREACH(p, &sessions, link) {
		if (p->id == id)
			break;
	}
	if (!p)
		return SR_ERR_OK;

	user = caller(session, &via);
	if (user && strcmp(user, p->user) && !is_admin_user(confd.session, user)) {
		sr_session_set_netconf_error(session, "application", "access-denied", NULL, NULL,
					     "The session belongs to another user", 0);
		return SR_ERR_UNAUTHORIZED;
	}

	AUDIT("Session %u stopped by user \"%s\" over %s.", id, user ?: "unknown", via);

	/* ping prints its totals on SIGINT, session_cb() takes it from there */
	p->stopped = true;
	kill(p->pid, SIGINT);

	return SR_ERR_OK;
}

int diagnostics_rpc_init(struct confd *confd)
{
	int rc;

	main_pid = getpid();

	rc = register_rpc_tree(confd->session, "/" MODULE ":start-ping", rpc_start_ping, NULL, &confd->sub);
	if (rc)
		return rc;

	return register_rpc_tree(confd->session, "/" MODULE ":stop", rpc_stop, NULL, &confd->sub);
}
