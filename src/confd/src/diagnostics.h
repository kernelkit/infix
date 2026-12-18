/* SPDX-License-Identifier: BSD-3-Clause */
#ifndef CONFD_DIAGNOSTICS_H_
#define CONFD_DIAGNOSTICS_H_

#include <arpa/inet.h>
#include <ev.h>
#include <net/if.h>

#include "core.h"

#define DIAG_MODULE	"infix-diagnostics"
#define DIAG_ADDRLEN	(INET6_ADDRSTRLEN + IF_NAMESIZE + 1)

struct session;

struct session_ops {
	const char *what;
	const char *op;

	void (*parse)  (struct session *s, char *line);
	void (*raw)    (struct session *s, const uint8_t *buf, size_t len);
	void (*finish) (struct session *s);
	void (*summary)(struct session *s, struct lyd_node *notif);
};

/*
 * With raw set the output of the tool goes there, and only its errors to parse.
 * A session without ok set that has err ends as failed.
 */
struct session {
	TAILQ_ENTRY(session) link;

	const struct session_ops *ops;
	void     *data;

	uint32_t  id;
	char      user[64];
	char      target[128];
	time_t    started;
	unsigned  unwatched;
	pid_t     pid;
	int       fd;
	int       rawfd;
	ev_io     watcher, raw_watcher;
	ev_timer  timer;
	bool      stopped;
	bool      ok;
	char      err[128];

	char     *line;
	size_t    len, size;
};

int              diag_start(sr_session_ctx_t *session, const struct session_ops *ops, void *data,
			    const char *target, char *argv[], unsigned int limit,
			    struct lyd_node *output);

struct lyd_node *diag_notif(struct session *s, const char *name);
void             diag_term (struct lyd_node *parent, const char *name, const char *fmt, ...)
	__attribute__ ((format (printf, 3, 4)));
void             diag_send (struct lyd_node *notif);

const char      *diag_str  (const struct lyd_node *input, const char *name);
uint32_t         diag_uint (const struct lyd_node *input, const char *name, uint32_t def);
void             diag_addr (char *addr, size_t size, const char *str, size_t len);

int diag_reachability_init(struct confd *confd);
int diag_path_init        (struct confd *confd);
int diag_lookup_init      (struct confd *confd);
int diag_scan_init        (struct confd *confd);
int diag_capture_init     (struct confd *confd);

#endif /* CONFD_DIAGNOSTICS_H_ */
