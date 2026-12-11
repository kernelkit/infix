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

#include "util.h"

#define MODULE "infix-diagnostics"

extern const char *prognm;

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static volatile sig_atomic_t interrupted;
static const char *destination;
static uint32_t id;
static int done, failed, received;

static const char *leaf(const struct lyd_node *parent, const char *name)
{
	struct lyd_node *node;

	if (lyd_find_path(parent, name, 0, &node))
		return NULL;

	return lyd_get_value(node);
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
		printf(" time=%s ms%s\n", leaf(notif, "round-trip-time"),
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
		printf("Round-trip min/avg/max = %s/%s/%s ms\n", leaf(notif, "summary/min"),
		       leaf(notif, "summary/avg"), leaf(notif, "summary/max"));
}

/* Holds until main() knows the id of the session it started */
static void notif_cb(sr_session_ctx_t *session, uint32_t sub_id, const sr_ev_notif_type_t type,
		     const struct lyd_node *notif, struct timespec *timestamp, void *priv)
{
	const char *val;

	(void)session;
	(void)sub_id;
	(void)timestamp;
	(void)priv;

	if (type != SR_EV_NOTIF_REALTIME || !notif)
		return;

	pthread_mutex_lock(&lock);

	val = leaf(notif, "id");
	if (!done && val && strtoul(val, NULL, 10) == id) {
		if (!strcmp(LYD_NAME(notif), "ping-probe")) {
			probe(notif);
		} else if (!strcmp(LYD_NAME(notif), "session-ended")) {
			ended(notif);
			done = 1;
		}
		fflush(stdout);
	}

	pthread_mutex_unlock(&lock);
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
	printf("Usage: %s ping [-46] [-c COUNT] [-i MSEC] [-I IFNAME] [-s SIZE] [-t TTL] [-W SEC] HOST\n"
	       "\n"
	       "Options:\n"
	       "  -4                 Use IPv4 only\n"
	       "  -6                 Use IPv6 only\n"
	       "  -c COUNT           Number of probes to send, default: 3600\n"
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
	const char *count = "3600";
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

		if (name && add(ctx, &input, "start-ping", name, val))
			goto done;
	}

	if (optind != argc - 1) {
		usage(1);
		goto done;
	}
	destination = argv[optind];

	if (add(ctx, &input, "start-ping", "destination", destination) ||
	    add(ctx, &input, "start-ping", "count", count))
		goto done;

	if (sr_notif_subscribe_tree(sess, MODULE, NULL, NULL, NULL, notif_cb, NULL, 0, &sub)) {
		sysrepo_print_error(sess);
		goto done;
	}

	sigaction(SIGINT, &sa, NULL);
	sigaction(SIGTERM, &sa, NULL);

	pthread_mutex_lock(&lock);
	if (sr_rpc_send_tree(sess, input, 0, &output)) {
		sysrepo_print_error(sess);
		done = 1;
	} else if (lyd_find_path(output->tree, "id", 1, &node)) {
		warnx("no session id in the reply");
		done = 1;
	} else {
		id = strtoul(lyd_get_value(node), NULL, 10);
		printf("PING %s, press Ctrl-C to stop\n", destination);
		fflush(stdout);
		rc = 0;
	}
	pthread_mutex_unlock(&lock);

	while (!rc) {
		int over;

		pthread_mutex_lock(&lock);
		over = done;
		pthread_mutex_unlock(&lock);
		if (over || interrupted > 1)
			break;

		if (interrupted && !stopped) {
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
	pthread_mutex_unlock(&lock);

	if (sub)
		sr_unsubscribe(sub);
	sr_release_data(output);
	lyd_free_all(input);
	sr_release_context(conn);
	sysrepo_exit(nacm, sess);

	return rc;
}

int diag_main(int argc, char *argv[])
{
	if (argc < 2 || strcmp(argv[1], "ping"))
		return usage(argc < 2 || strcmp(argv[1], "-h"));

	return ping(argc - 1, &argv[1]);
}
