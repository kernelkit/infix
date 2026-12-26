/* SPDX-License-Identifier: BSD-3-Clause */

#include <arpa/inet.h>
#include <errno.h>
#include <getopt.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>
#include <netinet/icmp6.h>
#include <libite/lite.h>

#include "reachd.h"

#include <linux/icmp.h>	/* after net/if.h, or they clash */

/* The echo header is the same in ICMP and ICMPv6 */
struct echo {
	uint8_t  type;
	uint8_t  code;
	uint16_t csum;
	uint16_t id;
	uint16_t seq;
	uint64_t cookie;
} __attribute__((packed));

int debug;

static struct check_head checks = TAILQ_HEAD_INITIALIZER(checks);

static uint16_t checksum(const void *data, size_t len)
{
	const uint8_t *p = data;
	uint32_t sum = 0;
	uint16_t word;

	for (; len > 1; len -= 2, p += 2) {
		memcpy(&word, p, sizeof(word));
		sum += word;
	}
	while (sum >> 16)
		sum = (sum & 0xffff) + (sum >> 16);

	return ~sum;
}

static ev_io *check_io(struct check *check, int family)
{
	return family == AF_INET ? &check->io4 : &check->io6;
}

static void io_close(struct ev_loop *loop, ev_io *io)
{
	if (!ev_is_active(io))
		return;

	ev_io_stop(loop, io);
	close(io->fd);
}

static void io_close_all(struct ev_loop *loop, struct check *check)
{
	io_close(loop, &check->io4);
	io_close(loop, &check->io6);
	for (size_t i = 0; i < check->num; i++)
		io_close(loop, &check->targets[i].io);
}

static void probe_end(struct ev_loop *loop, struct check *check, int success)
{
	check->pending = 0;
	ev_timer_stop(loop, &check->deadline);
	io_close_all(loop, check);

	DEBUG("%s: probe %u %s", check->name, check->seq, success ? "ok" : "lost");

	if (success) {
		check->lost = 0;
		if (check->ok < check->up)
			check->ok++;
		if (check->raised && check->ok == check->up)
			alarm_clear(check);
	} else {
		check->ok = 0;
		if (check->lost < check->down)
			check->lost++;
		/* Also when the alarm was purged while the check is down */
		if (check->lost == check->down && !alarm_is_raised(check))
			alarm_raise(check);
	}
}

static int is_reply(struct check *check, const struct echo *echo, uint8_t type)
{
	return echo->type == type && echo->id == check->id &&
		echo->seq == htons(check->seq) && echo->cookie == check->cookie;
}

static void reply4_cb(struct ev_loop *loop, ev_io *w, int revents)
{
	struct check *check = w->data;
	struct echo echo;
	uint8_t buf[256];
	ssize_t len;

	(void)revents;
	while ((len = recv(w->fd, buf, sizeof(buf), 0)) > 0) {
		size_t hlen = (buf[0] & 0x0f) * 4;

		if ((size_t)len < hlen + sizeof(echo))
			continue;

		memcpy(&echo, &buf[hlen], sizeof(echo));
		if (is_reply(check, &echo, ICMP_ECHOREPLY)) {
			probe_end(loop, check, 1);
			return;
		}
	}
}

static void reply6_cb(struct ev_loop *loop, ev_io *w, int revents)
{
	struct check *check = w->data;
	struct echo echo;
	ssize_t len;

	(void)revents;
	while ((len = recv(w->fd, &echo, sizeof(echo), 0)) > 0) {
		if (len == sizeof(echo) && is_reply(check, &echo, ICMP6_ECHO_REPLY)) {
			probe_end(loop, check, 1);
			return;
		}
	}
}

/* Opened anew every probe, the interface may have been recreated */
static int io_open(struct ev_loop *loop, struct check *check, int family)
{
	ev_io *io = check_io(check, family);
	int sd;

	if (ev_is_active(io))
		return 0;

	sd = socket(family, SOCK_RAW | SOCK_NONBLOCK | SOCK_CLOEXEC,
		    family == AF_INET ? IPPROTO_ICMP : (int)IPPROTO_ICMPV6);
	if (sd < 0)
		return -1;

	if (check->ifname[0] &&
	    setsockopt(sd, SOL_SOCKET, SO_BINDTODEVICE, check->ifname, strlen(check->ifname) + 1))
		goto fail;

	if (family == AF_INET) {
		struct icmp_filter filter = { .data = ~(1U << ICMP_ECHOREPLY) };

		if (setsockopt(sd, SOL_RAW, ICMP_FILTER, &filter, sizeof(filter)))
			goto fail;
	} else {
		struct icmp6_filter filter;

		ICMP6_FILTER_SETBLOCKALL(&filter);
		ICMP6_FILTER_SETPASS(ICMP6_ECHO_REPLY, &filter);
		if (setsockopt(sd, IPPROTO_ICMPV6, ICMP6_FILTER, &filter, sizeof(filter)))
			goto fail;
	}

	ev_io_set(io, sd, EV_READ);
	ev_io_start(loop, io);

	return 0;
fail:
	close(sd);
	return -1;
}

static socklen_t resolve(struct check *check, const struct target *target, union addr *dst)
{
	*dst = target->addr;
	if (dst->sa.sa_family == AF_UNSPEC && gateway_lookup(check->ifname, dst)) {
		errno = ENETUNREACH;
		return 0;
	}

	if (dst->sa.sa_family == AF_INET) {
		dst->sin.sin_port = htons(check->port);
		return sizeof(dst->sin);
	}

	dst->sin6.sin6_port = htons(check->port);
	if (check->ifname[0] && IN6_IS_ADDR_LINKLOCAL(&dst->sin6.sin6_addr))
		dst->sin6.sin6_scope_id = if_nametoindex(check->ifname);

	return sizeof(dst->sin6);
}

static int send_echo(struct ev_loop *loop, struct check *check, const struct target *target)
{
	struct echo echo = {
		.id     = check->id,
		.seq    = htons(check->seq),
		.cookie = check->cookie,
	};
	union addr dst;
	socklen_t len;

	len = resolve(check, target, &dst);
	if (!len || io_open(loop, check, dst.sa.sa_family))
		return -1;

	if (dst.sa.sa_family == AF_INET) {
		echo.type = ICMP_ECHO;
		echo.csum = checksum(&echo, sizeof(echo));
	} else {
		echo.type = ICMP6_ECHO_REQUEST;
	}

	if (sendto(check_io(check, dst.sa.sa_family)->fd, &echo, sizeof(echo), 0, &dst.sa, len) < 0)
		return -1;

	return 0;
}

static void connect_cb(struct ev_loop *loop, ev_io *w, int revents)
{
	struct check *check = w->data;
	socklen_t len = sizeof(int);
	int err = 0;

	(void)revents;
	if (getsockopt(w->fd, SOL_SOCKET, SO_ERROR, &err, &len) || err) {
		DEBUG("%s: failed connecting: %s", check->name, strerror(err ?: errno));
		io_close(loop, w);
		return;
	}

	probe_end(loop, check, 1);
}

static int send_connect(struct ev_loop *loop, struct check *check, struct target *target)
{
	union addr dst;
	socklen_t len;
	int sd;

	len = resolve(check, target, &dst);
	if (!len)
		return -1;

	sd = socket(dst.sa.sa_family, SOCK_STREAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
	if (sd < 0)
		return -1;

	if (check->ifname[0] &&
	    setsockopt(sd, SOL_SOCKET, SO_BINDTODEVICE, check->ifname, strlen(check->ifname) + 1))
		goto fail;

	if (connect(sd, &dst.sa, len) && errno != EINPROGRESS)
		goto fail;

	ev_io_set(&target->io, sd, EV_WRITE);
	ev_io_start(loop, &target->io);

	return 0;
fail:
	close(sd);
	return -1;
}

static int send_probe(struct ev_loop *loop, struct check *check, struct target *target)
{
	if (check->port)
		return send_connect(loop, check, target);

	return send_echo(loop, check, target);
}

static void timeout_cb(struct ev_loop *loop, ev_timer *w, int revents)
{
	(void)revents;
	probe_end(loop, w->data, 0);
}

static void probe_cb(struct ev_loop *loop, ev_timer *w, int revents)
{
	struct check *check = w->data;

	(void)revents;
	if (check->pending)
		probe_end(loop, check, 0);

	check->seq++;
	check->pending = 1;
	for (size_t i = 0; i < check->num; i++) {
		if (send_probe(loop, check, &check->targets[i]))
			DEBUG("%s: failed sending to %s: %s", check->name,
			      check->targets[i].name, strerror(errno));
	}

	ev_timer_set(&check->deadline, check->timeout, 0.);
	ev_timer_start(loop, &check->deadline);
}

static void check_start(struct ev_loop *loop, struct check *check)
{
	check->raised = alarm_is_raised(check);

	ev_init(&check->io4, reply4_cb);
	ev_init(&check->io6, reply6_cb);
	ev_init(&check->deadline, timeout_cb);
	ev_timer_init(&check->probe, probe_cb, 0., check->interval);
	check->io4.data = check->io6.data = check;
	for (size_t i = 0; i < check->num; i++) {
		ev_init(&check->targets[i].io, connect_cb);
		check->targets[i].io.data = check;
	}
	check->deadline.data = check->probe.data = check;

	ev_timer_start(loop, &check->probe);
}

static void check_stop(struct ev_loop *loop, struct check *check)
{
	ev_timer_stop(loop, &check->probe);
	ev_timer_stop(loop, &check->deadline);
	io_close_all(loop, check);
}

static void stop(struct ev_loop *loop)
{
	struct check *check;

	TAILQ_FOREACH(check, &checks, link)
		check_stop(loop, check);
	config_free(&checks);
}

static void reload(struct ev_loop *loop)
{
	struct check_head next = TAILQ_HEAD_INITIALIZER(next);
	struct check *check;

	if (config_load(&next)) {
		ERROR("failed loading %s, keeping current checks", CONF_FILE);
	} else {
		stop(loop);
		TAILQ_CONCAT(&checks, &next, link);
		alarm_prune(&checks);
		TAILQ_FOREACH(check, &checks, link)
			check_start(loop, check);
	}

	pidfile(NULL);
}

static void sighup_cb(struct ev_loop *loop, ev_signal *w, int revents)
{
	(void)w; (void)revents;
	reload(loop);
}

static void sigterm_cb(struct ev_loop *loop, ev_signal *w, int revents)
{
	(void)w; (void)revents;
	ev_break(loop, EVBREAK_ALL);
}

static int usage(int rc)
{
	fprintf(stderr,
		"Usage: reachd [-dhv]\n"
		"  -d  Enable debug (log to stderr)\n"
		"  -h  Show this help text\n"
		"  -v  Show version and exit\n");
	return rc;
}

int main(int argc, char *argv[])
{
	struct ev_loop *loop = EV_DEFAULT;
	ev_signal sighup_w, sigterm_w, sigint_w;
	int log_opts = LOG_PID | LOG_NDELAY;
	int c;

	while ((c = getopt(argc, argv, "dhv")) != -1) {
		switch (c) {
		case 'd':
			log_opts |= LOG_PERROR;
			debug = 1;
			break;
		case 'h':
			return usage(0);
		case 'v':
			puts("v" PACKAGE_VERSION);
			return 0;
		default:
			return usage(1);
		}
	}

	openlog("reachd", log_opts, LOG_DAEMON);
	setlogmask(LOG_UPTO(debug ? LOG_DEBUG : LOG_INFO));

	ev_signal_init(&sighup_w, sighup_cb, SIGHUP);
	ev_signal_start(loop, &sighup_w);
	ev_signal_init(&sigterm_w, sigterm_cb, SIGTERM);
	ev_signal_start(loop, &sigterm_w);
	ev_signal_init(&sigint_w, sigterm_cb, SIGINT);
	ev_signal_start(loop, &sigint_w);

	reload(loop);
	ev_run(loop, 0);

	/* Stopped because the last check was removed, its alarm goes too */
	stop(loop);
	if (!config_load(&checks))
		alarm_prune(&checks);
	config_free(&checks);
	closelog();

	return 0;
}
