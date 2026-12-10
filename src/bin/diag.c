/* SPDX-License-Identifier: ISC */
#include <err.h>
#include <getopt.h>
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include <libyang/libyang.h>
#include <sysrepo.h>

#include "session.h"
#include "util.h"

#define MODULE "infix-diagnostics"

struct early {
	struct early    *next;
	struct lyd_node *notif;
};

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static volatile sig_atomic_t interrupted;
static const char *destination;
static struct early *early, **early_end = &early;
static uint32_t id;
static int done, failed, received;

static const char *leaf(const struct lyd_node *parent, const char *name)
{
	struct lyd_node *node;

	if (lyd_find_path(parent, name, 0, &node))
		return NULL;

	return lyd_get_value(node);
}

/* The model has round-trip times in microseconds */
static double msec(const struct lyd_node *parent, const char *name)
{
	return strtod(leaf(parent, name) ?: "0", NULL) / 1000;
}

static void probe(const struct lyd_node *notif)
{
	const char *result = leaf(notif, "result") ?: "";
	const char *addr = leaf(notif, "address") ?: destination;
	const char *seq = leaf(notif, "sequence");
	const char *ttl = leaf(notif, "ttl");

	if (!strcmp(result, "reply") || !strcmp(result, "duplicate")) {
		printf("Reply from %s: icmp_seq=%s", addr, seq);
		if (ttl)
			printf(" ttl=%s", ttl);
		printf(" time=%.3f ms%s\n", msec(notif, "round-trip-time"),
		       result[0] == 'd' ? " (duplicate)" : "");
	} else if (!strcmp(result, "unreachable")) {
		printf("Destination unreachable for icmp_seq=%s\n", seq);
	} else {
		printf("No answer for icmp_seq=%s\n", seq);
	}
}

static void ended(const struct lyd_node *notif)
{
	const char *reason = leaf(notif, "reason") ?: "";
	const char *rx = leaf(notif, "summary/received");

	if (!strcmp(reason, "failed")) {
		fprintf(stderr, ERRMSG "%s\n", leaf(notif, "text") ?: "ping failed");
		failed = 1;
		return;
	}

	received = rx ? atoi(rx) : 0;
	printf("\n--- %s ping statistics ---\n", destination);
	printf("%s probes sent, %s received, %s%% loss\n", leaf(notif, "summary/sent") ?: "0",
	       rx ?: "0", leaf(notif, "summary/loss") ?: "0");
	if (received)
		printf("Round-trip min/avg/max = %.3f/%.3f/%.3f ms\n", msec(notif, "summary/min"),
		       msec(notif, "summary/avg"), msec(notif, "summary/max"));
}

static void handle(const struct lyd_node *notif)
{
	const char *val = leaf(notif, "id");

	if (done || !val || strtoul(val, NULL, 10) != id)
		return;

	if (!strcmp(LYD_NAME(notif), "probe")) {
		probe(notif);
	} else if (!strcmp(LYD_NAME(notif), "session-ended")) {
		ended(notif);
		done = 1;
	}
	fflush(stdout);
}

/* Never waits for main(), the device cannot send to anyone until this returns */
static void notif_cb(sr_session_ctx_t *session, uint32_t sub_id, const sr_ev_notif_type_t type,
		     const struct lyd_node *notif, struct timespec *timestamp, void *priv)
{
	struct early *e;

	(void)session;
	(void)sub_id;
	(void)timestamp;
	(void)priv;

	if (type != SR_EV_NOTIF_REALTIME || !notif)
		return;

	pthread_mutex_lock(&lock);
	if (id)
		handle(notif);
	else if (!done && (e = calloc(1, sizeof(*e)))) {
		lyd_dup_single(notif, NULL, LYD_DUP_RECURSIVE, &e->notif);
		*early_end = e;
		early_end = &e->next;
	}
	pthread_mutex_unlock(&lock);
}

/* What arrived before the id of the session was known */
static void catch_up(void)
{
	struct early *e;

	while ((e = early)) {
		early = e->next;
		if (e->notif && id)
			handle(e->notif);
		lyd_free_all(e->notif);
		free(e);
	}
	early_end = &early;
}

static int add(const struct ly_ctx *ctx, struct lyd_node **input, const char *rpc,
	       const char *name, const char *val)
{
	char path[128];

	snprintf(path, sizeof(path), "/" MODULE ":%s/%s", rpc, name);
	if (lyd_new_path(*input, ctx, path, val, 0, *input ? NULL : input)) {
		warnx("invalid %s: %s", name, val);
		return -1;
	}

	return 0;
}

static int stop(sr_session_ctx_t *sess, const struct ly_ctx *ctx)
{
	struct lyd_node *input = NULL;
	sr_data_t *output = NULL;
	char val[16];
	int rc;

	snprintf(val, sizeof(val), "%u", id);
	if (add(ctx, &input, "stop", "id", val))
		return -1;

	rc = sr_rpc_send_tree(sess, input, 0, &output);
	if (rc)
		sysrepo_print_error(sess);
	sr_release_data(output);
	lyd_free_all(input);

	return rc;
}

static void sigcb(int signo)
{
	(void)signo;
	interrupted++;
}

static int usage(int rc)
{
	printf("Usage: %s [-46] [-c COUNT] [-i MSEC] [-I IFNAME] [-s SIZE] [-t TTL] [-W SEC] HOST\n"
	       "\n"
	       "Options:\n"
	       "  -4                 Use IPv4 only\n"
	       "  -6                 Use IPv6 only\n"
	       "  -c COUNT           Number of probes to send, default: no limit\n"
	       "  -i MSEC            Time between two probes, default: 1000\n"
	       "  -I IFNAME          Send the probes out of this interface\n"
	       "  -s SIZE            Payload carried by each probe, default: 56\n"
	       "  -t TTL             Time to live, or hop limit, set in each probe\n"
	       "  -W SEC             How long to wait for an answer, default: 1\n"
	       "  -h                 This help text\n", prognm);

	return rc;
}

static int ping(int argc, char *argv[])
{
	struct lyd_node *input = NULL, *node;
	sr_subscription_ctx_t *nacm = NULL, *sub = NULL;
	struct sigaction sa = { .sa_handler = sigcb };
	sr_session_ctx_t *sess = NULL;
	sr_data_t *output = NULL;
	const struct ly_ctx *ctx;
	const char *count = NULL;
	sr_conn_ctx_t *conn;
	int stopped = 0;
	int rc = 1;
	int c;

	if (sysrepo_init(&conn, &sess, &nacm))
		return 1;

	ctx = sr_acquire_context(conn);

	while ((c = getopt(argc, argv, "46c:hi:I:s:t:W:")) != EOF) {
		const char *name = NULL, *val = optarg;

		switch (c) {
		case '4':
			name = "address-family";
			val = "ipv4";
			break;
		case '6':
			name = "address-family";
			val = "ipv6";
			break;
		case 'c':
			count = optarg;
			break;
		case 'h':
			rc = usage(0);
			goto done;
		case 'i':
			name = "interval";
			break;
		case 'I':
			name = "source-interface";
			break;
		case 's':
			name = "size";
			break;
		case 't':
			name = "ttl";
			break;
		case 'W':
			name = "timeout";
			break;
		default:
			usage(1);
			goto done;
		}

		if (name && add(ctx, &input, "start-reachability", name, val))
			goto done;
	}

	if (optind != argc - 1) {
		usage(1);
		goto done;
	}
	destination = argv[optind];

	if (add(ctx, &input, "start-reachability", "destination", destination) ||
	    (count && add(ctx, &input, "start-reachability", "count", count)))
		goto done;

	if (sr_notif_subscribe_tree(sess, MODULE, "/" MODULE ":probe | /" MODULE ":session-ended",
				    NULL, NULL, notif_cb, NULL, 0, &sub)) {
		sysrepo_print_error(sess);
		goto done;
	}

	sigaction(SIGINT, &sa, NULL);
	sigaction(SIGTERM, &sa, NULL);
	sigaction(SIGHUP, &sa, NULL);

	if (sr_rpc_send_tree(sess, input, 0, &output)) {
		sysrepo_print_error(sess);
	} else if (lyd_find_path(output->tree, "id", 1, &node)) {
		warnx("no session id in the reply");
	} else {
		pthread_mutex_lock(&lock);
		id = strtoul(lyd_get_value(node), NULL, 10);
		printf("PING %s, press Ctrl-C to stop\n", destination);
		catch_up();
		fflush(stdout);
		pthread_mutex_unlock(&lock);
		rc = 0;
	}

	while (!rc) {
		int over;

		pthread_mutex_lock(&lock);
		over = done;
		pthread_mutex_unlock(&lock);
		if (over)
			break;

		/* One Ctrl-C may arrive as several signals */
		if (stopped && ++stopped < 20)
			interrupted = 0;
		if (interrupted) {
			if (stopped)
				break;
			stopped = 1;
			if (stop(sess, ctx))
				break;
		}

		usleep(50000);
	}

	if (!rc)
		rc = failed || !received;
done:
	pthread_mutex_lock(&lock);
	done = 1;
	catch_up();
	pthread_mutex_unlock(&lock);

	if (sub)
		sr_unsubscribe(sub);
	sr_release_data(output);
	lyd_free_all(input);
	sr_release_context(conn);
	sysrepo_exit(nacm, sess);

	return rc;
}

int main(int argc, char *argv[])
{
	setup(argv[0]);

	if (strcmp(prognm, "diag-ping")) {
		fprintf(stderr, "Run as diag-ping\n");
		return 1;
	}

	return ping(argc, argv);
}
