/* SPDX-License-Identifier: ISC */
#include <err.h>
#include <getopt.h>
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#include <libyang/libyang.h>
#include <sysrepo.h>

#include "session.h"
#include "util.h"

#define MODULE "infix-diagnostics"

#define MAX_HOPS 64

struct opt {
	int         c;
	const char *name;
	const char *val;
};

struct tool {
	const char       *name;
	const char       *rpc;
	const char       *target;
	const char       *extra;
	const struct opt *opts;
	const char       *count;
	const char       *count_def;
	const char       *banner;
	const char       *usage;
	void            (*end)(const struct lyd_node *notif);
};

struct early {
	struct early    *next;
	struct lyd_node *notif;
};

struct hop {
	char     addr[64];
	unsigned sent, recv;
	double   last, best, worst, sum;
};

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static volatile sig_atomic_t interrupted;
static const struct tool *tool;
static const char *destination;
static struct hop hops[MAX_HOPS];
static int rounds, printed, drawn;
static struct early *early, **early_end = &early;
static uint32_t id;
static int done, failed, received;
static int raw, started, broken;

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

static int failure(const struct lyd_node *notif)
{
	const char *reason = leaf(notif, "reason") ?: "";

	if (strcmp(reason, "failed"))
		return 0;

	fprintf(stderr, ERRMSG "%s\n", leaf(notif, "text") ?: "the session failed");
	failed = 1;

	return 1;
}

static void ping_end(const struct lyd_node *notif)
{
	const char *rx = leaf(notif, "summary/received");

	if (failure(notif))
		return;

	received = rx ? atoi(rx) : 0;
	printf("\n--- %s ping statistics ---\n", destination);
	printf("%s probes sent, %s received, %s%% loss\n", leaf(notif, "summary/sent") ?: "0",
	       rx ?: "0", leaf(notif, "summary/loss") ?: "0");
	if (received)
		printf("Round-trip min/avg/max = %.3f/%.3f/%.3f ms\n", msec(notif, "summary/min"),
		       msec(notif, "summary/avg"), msec(notif, "summary/max"));
}

/* A pcap file on stdout, whoever reads it may go away at any time */
static void raw_packet(const struct lyd_node *notif, struct lyd_node *data)
{
	const char *when = leaf(notif, "time") ?: "";
	const char *frac = strchr(when, '.');
	struct lyd_value_binary *bin;
	struct tm tm = { 0 };
	uint32_t hdr[6];

	if (broken || !frac || !strptime(when, "%Y-%m-%dT%H:%M:%S", &tm))
		return;

	LYD_VALUE_GET(&((struct lyd_node_term *)data)->value, bin);

	if (!started) {
		hdr[0] = 0xa1b2c3d4;
		hdr[2] = 0;
		hdr[3] = 0;
		hdr[4] = 262144;
		hdr[5] = strtoul(leaf(notif, "link-type") ?: "1", NULL, 10);
		memcpy(&hdr[1], (uint16_t []){ 2, 4 }, 4);
		fwrite(hdr, sizeof(hdr), 1, stdout);
		started = 1;
	}

	hdr[0] = timegm(&tm);
	hdr[1] = strtoul(&frac[1], NULL, 10);
	hdr[2] = bin->size;
	hdr[3] = strtoul(leaf(notif, "length") ?: "0", NULL, 10);
	fwrite(hdr, 4 * sizeof(hdr[0]), 1, stdout);
	fwrite(bin->data, bin->size, 1, stdout);
	if (fflush(stdout) || ferror(stdout)) {
		broken = 1;
		interrupted++;
	}
}

static void packet(const struct lyd_node *notif)
{
	const char *when = leaf(notif, "time") ?: "";
	const char *frac = strchr(when, '.');
	struct tm tm = { 0 };
	struct lyd_node *data;
	char clock[16] = "";
	time_t sec;

	if (!lyd_find_path(notif, "data", 0, &data)) {
		if (raw)
			raw_packet(notif, data);
		return;
	}
	if (raw)
		return;

	if (frac && strptime(when, "%Y-%m-%dT%H:%M:%S", &tm)) {
		sec = timegm(&tm);
		localtime_r(&sec, &tm);
		strftime(clock, sizeof(clock), "%H:%M:%S", &tm);
		printf("%s%.7s ", clock, frac);
	}
	printf("%s\n", leaf(notif, "text") ?: "");
}

static void capture_end(const struct lyd_node *notif)
{
	const char *dropped = leaf(notif, "capture/dropped");

	if (failure(notif))
		return;

	received = 1;
	fprintf(raw ? stderr : stdout, "\n%s packets captured", leaf(notif, "capture/packets") ?: "0");
	if (dropped && strcmp(dropped, "0"))
		fprintf(raw ? stderr : stdout, ", %s dropped", dropped);
	fprintf(raw ? stderr : stdout, "\n");
}

static int last_hop(void)
{
	int last = 0;

	for (int i = 0; i < MAX_HOPS; i++) {
		if (hops[i].sent)
			last = i + 1;
	}

	return last;
}

/* One round is listed hop by hop, in order, as the answers come in */
static void path_list(int all)
{
	int last = last_hop();

	for (; printed < last; printed++) {
		struct hop *hop = &hops[printed];

		if (!hop->sent && !all)
			break;

		if (hop->recv)
			printf("%2d  %s  %.3f ms\n", printed + 1, hop->addr, hop->last);
		else
			printf("%2d  *\n", printed + 1);
	}
}

/* Several rounds are a table, drawn over the last one on a terminal */
static void path_table(void)
{
	int last = last_hop();

	if (drawn)
		printf("\033[%dA", drawn);

	printf("%-3s  %-40s %6s %5s %9s %9s %9s %9s\033[K\n", "Hop", "Host", "Loss%", "Sent",
	       "Last", "Avg", "Best", "Worst");
	for (int i = 0; i < last; i++) {
		struct hop *hop = &hops[i];

		printf("%3d  %-40s %5.1f%% %5u", i + 1, hop->recv ? hop->addr : "???",
		       hop->sent ? 100.0 * (hop->sent - hop->recv) / hop->sent : 0.0, hop->sent);
		if (hop->recv)
			printf(" %9.3f %9.3f %9.3f %9.3f", hop->last, hop->sum / hop->recv,
			       hop->best, hop->worst);
		printf("\033[K\n");
	}

	drawn = last + 1;
}

static void path_probe(const struct lyd_node *notif)
{
	const char *result = leaf(notif, "result") ?: "";
	const char *addr = leaf(notif, "address");
	const char *rtt = leaf(notif, "round-trip-time");
	int idx = atoi(leaf(notif, "hop") ?: "0") - 1;
	struct hop *hop;

	if (idx < 0 || idx >= MAX_HOPS)
		return;
	hop = &hops[idx];

	hop->sent++;
	if (!strcmp(result, "reply") && rtt) {
		hop->last = msec(notif, "round-trip-time");
		if (!hop->recv || hop->last < hop->best)
			hop->best = hop->last;
		if (!hop->recv || hop->last > hop->worst)
			hop->worst = hop->last;
		hop->sum += hop->last;
		hop->recv++;
		if (addr)
			snprintf(hop->addr, sizeof(hop->addr), "%s", addr);
	}

	if (rounds == 1)
		path_list(0);
	else if (isatty(STDOUT_FILENO))
		path_table();
}

static void path_end(const struct lyd_node *notif)
{
	if (failure(notif))
		return;

	if (rounds == 1)
		path_list(1);
	else if (!isatty(STDOUT_FILENO))
		path_table();

	received = last_hop();
}

static void handle(const struct lyd_node *notif)
{
	const char *val = leaf(notif, "id");

	if (done || !val || strtoul(val, NULL, 10) != id)
		return;

	if (!strcmp(LYD_NAME(notif), "probe")) {
		probe(notif);
	} else if (!strcmp(LYD_NAME(notif), "hop-probe")) {
		path_probe(notif);
	} else if (!strcmp(LYD_NAME(notif), "packet")) {
		packet(notif);
	} else if (!strcmp(LYD_NAME(notif), "session-ended")) {
		tool->end(notif);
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

static const struct opt ping_opts[] = {
	{ '4', "address-family",   "ipv4" },
	{ '6', "address-family",   "ipv6" },
	{ 'i', "interval",         NULL   },
	{ 'I', "source-interface", NULL   },
	{ 's', "size",             NULL   },
	{ 't', "ttl",              NULL   },
	{ 'W', "timeout",          NULL   },
	{ 0 }
};

static const struct opt path_opts[] = {
	{ '4', "address-family",   "ipv4" },
	{ '6', "address-family",   "ipv6" },
	{ 'i', "interval",         NULL   },
	{ 'I', "source-interface", NULL   },
	{ 'm', "max-hops",         NULL   },
	{ 'W', "timeout",          NULL   },
	{ 0 }
};

static const struct opt capture_opts[] = {
	{ 'r', "format",           "raw"  },
	{ 's', "snap-length",      NULL   },
	{ 't', "duration",         NULL   },
	{ 'v', "verbose",          "true" },
	{ 0 }
};

static const struct tool tools[] = {
	{
		.name      = "ping",
		.rpc       = "start-reachability",
		.target    = "destination",
		.opts      = ping_opts,
		.count     = "count",
		.banner    = "PING %s, press Ctrl-C to stop\n",
		.usage     = "[-46] [-c COUNT] [-i MSEC] [-I IFNAME] [-s SIZE] [-t TTL] [-W SEC] HOST\n"
			     "\n"
			     "Options:\n"
			     "  -4                 Use IPv4 only\n"
			     "  -6                 Use IPv6 only\n"
			     "  -c COUNT           Number of probes to send, default: no limit\n"
			     "  -i MSEC            Time between two probes, default: 1000\n"
			     "  -I IFNAME          Send the probes out of this interface\n"
			     "  -s SIZE            Payload carried by each probe, default: 56\n"
			     "  -t TTL             Time to live, or hop limit, set in each probe\n"
			     "  -W SEC             How long to wait for an answer, default: 1\n",
		.end       = ping_end,
	},
	{
		.name      = "traceroute",
		.rpc       = "start-path-discovery",
		.target    = "destination",
		.opts      = path_opts,
		.count     = "rounds",
		.count_def = "1",
		.banner    = "Path to %s, press Ctrl-C to stop\n",
		.usage     = "[-46] [-c ROUNDS] [-i MSEC] [-I IFNAME] [-m HOPS] [-W SEC] HOST\n"
			     "\n"
			     "Options:\n"
			     "  -4                 Use IPv4 only\n"
			     "  -6                 Use IPv6 only\n"
			     "  -c ROUNDS          Number of times to probe the path, default: 1\n"
			     "  -i MSEC            Time between two rounds, default: 1000\n"
			     "  -I IFNAME          Send the probes out of this interface\n"
			     "  -m HOPS            Give up on a destination further away, default: 30\n"
			     "  -W SEC             How long to wait for an answer, default: 1\n",
		.end       = path_end,
	},
	{
		.name      = "capture",
		.rpc       = "start-capture",
		.target    = "interface",
		.extra     = "filter",
		.opts      = capture_opts,
		.count     = "count",
		.banner    = "Capturing on %s, press Ctrl-C to stop\n",
		.usage     = "[-c COUNT] [-r] [-s BYTES] [-t SEC] [-v] IFNAME [FILTER]\n"
			     "\n"
			     "Options:\n"
			     "  -c COUNT           Number of packets to capture, default: no limit\n"
			     "  -r                 Write the raw packets to stdout, as a pcap file\n"
			     "  -s BYTES           Look at no more than this much of each packet\n"
			     "  -t SEC             Stop the capture after this time\n"
			     "  -v                 Decode more of each packet\n",
		.end       = capture_end,
	},
};

static int usage(int rc)
{
	printf("Usage: %s %s"
	       "  -h                 This help text\n", prognm, tool->usage);

	return rc;
}

static int run(int argc, char *argv[])
{
	struct lyd_node *input = NULL, *node;
	sr_subscription_ctx_t *nacm = NULL, *sub = NULL;
	struct sigaction sa = { .sa_handler = sigcb };
	sr_session_ctx_t *sess = NULL;
	sr_data_t *output = NULL;
	const char *count = tool->count_def;
	const struct ly_ctx *ctx;
	char optstr[32] = "c:h";
	sr_conn_ctx_t *conn;
	int stopped = 0;
	int rc = 1;
	int c;

	for (const struct opt *opt = tool->opts; opt->c; opt++) {
		size_t len = strlen(optstr);

		snprintf(&optstr[len], sizeof(optstr) - len, "%c%s", opt->c, opt->val ? "" : ":");
	}

	if (sysrepo_init(&conn, &sess, &nacm))
		return 1;

	ctx = sr_acquire_context(conn);

	while ((c = getopt(argc, argv, optstr)) != EOF) {
		const struct opt *opt;

		if (c == 'c') {
			count = optarg;
			continue;
		}
		if (c == 'h') {
			rc = usage(0);
			goto done;
		}

		for (opt = tool->opts; opt->c && opt->c != c; opt++)
			;
		if (!opt->c) {
			usage(1);
			goto done;
		}

		if (add(ctx, &input, tool->rpc, opt->name, opt->val ?: optarg))
			goto done;
		if (c == 'r')
			raw = 1;
	}

	if (raw && isatty(STDOUT_FILENO)) {
		warnx("not writing raw packets to a terminal");
		goto done;
	}

	if (optind != argc - 1 && (!tool->extra || optind != argc - 2)) {
		usage(1);
		goto done;
	}
	destination = argv[optind++];
	rounds = count ? atoi(count) : 0;

	if (add(ctx, &input, tool->rpc, tool->target, destination) ||
	    (count && add(ctx, &input, tool->rpc, tool->count, count)))
		goto done;
	if (optind < argc && add(ctx, &input, tool->rpc, tool->extra, argv[optind]))
		goto done;

	if (sr_notif_subscribe_tree(sess, MODULE, NULL, NULL, NULL, notif_cb, NULL, 0, &sub)) {
		sysrepo_print_error(sess);
		goto done;
	}

	sigaction(SIGINT, &sa, NULL);
	sigaction(SIGTERM, &sa, NULL);
	sigaction(SIGHUP, &sa, NULL);
	signal(SIGPIPE, SIG_IGN);

	if (sr_rpc_send_tree(sess, input, 0, &output)) {
		sysrepo_print_error(sess);
	} else if (lyd_find_path(output->tree, "id", 1, &node)) {
		warnx("no session id in the reply");
	} else {
		pthread_mutex_lock(&lock);
		id = strtoul(lyd_get_value(node), NULL, 10);
		fprintf(raw ? stderr : stdout, tool->banner, destination);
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

	for (size_t i = 0; i < sizeof(tools) / sizeof(tools[0]); i++) {
		if (strncmp(prognm, "diag-", 5) || strcmp(&prognm[5], tools[i].name))
			continue;

		tool = &tools[i];
		return run(argc, argv);
	}

	fprintf(stderr, "Run as one of:");
	for (size_t i = 0; i < sizeof(tools) / sizeof(tools[0]); i++)
		fprintf(stderr, " diag-%s", tools[i].name);
	fprintf(stderr, "\n");

	return 1;
}
