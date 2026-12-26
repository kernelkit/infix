/* SPDX-License-Identifier: BSD-3-Clause */

#ifndef REACHD_H_
#define REACHD_H_

#include <net/if.h>
#include <netinet/in.h>
#include <stdint.h>
#include <sys/socket.h>
#include <syslog.h>
#include <ev.h>
#include <libite/queue.h>

extern int debug;

#define LOG(level, fmt, args...) syslog(level, fmt, ##args)
#define ERROR(fmt, args...)      LOG(LOG_ERR, fmt, ##args)
#define INFO(fmt, args...)       LOG(LOG_INFO, fmt, ##args)
#define DEBUG(fmt, args...)      do { if (debug) LOG(LOG_DEBUG, fmt, ##args); } while (0)

#define CONF_FILE       "/etc/reachd.conf"
#define DEFAULT_GATEWAY "default-gateway"

union addr {
	struct sockaddr     sa;
	struct sockaddr_in  sin;
	struct sockaddr_in6 sin6;
};

struct target {
	char       name[INET6_ADDRSTRLEN];
	union addr addr;	/* AF_UNSPEC when not known */
	ev_io      io;		/* TCP connect in progress */
};

struct check {
	TAILQ_ENTRY(check) link;

	char          *name;
	char           ifname[IFNAMSIZ];
	uint16_t       port;	/* TCP connect when set, otherwise ICMP echo */
	double         interval;	/* seconds */
	double         timeout;	/* seconds */
	unsigned int   down;	/* failed probes in a row to raise */
	unsigned int   up;	/* successful probes in a row to clear */
	struct target *targets;
	size_t         num;

	uint16_t       id;
	uint16_t       seq;
	uint64_t       cookie;	/* payload, tells our replies from others' */

	int            pending;	/* probe in progress */
	unsigned int   lost;	/* failed probes in a row */
	unsigned int   ok;	/* successful probes in a row */
	int            raised;

	ev_timer       probe;
	ev_timer       deadline;
	ev_io          io4;
	ev_io          io6;
};

TAILQ_HEAD(check_head, check);

/* alarm.c */
int  alarm_is_raised(const struct check *check);
void alarm_raise(struct check *check);
void alarm_clear(struct check *check);
void alarm_prune(struct check_head *checks);

/* config.c */
int  config_load(struct check_head *checks);
void config_free(struct check_head *checks);

/* gateway.c */
int  gateway_lookup(const char *ifname, union addr *gw);

#endif /* REACHD_H_ */
