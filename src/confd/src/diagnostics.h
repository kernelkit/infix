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
	const char *rpc;
	const char *nothing;

	int  (*start)  (sr_session_ctx_t *session, const struct lyd_node *input,
			struct lyd_node *output);
	void (*parse)  (struct session *s, char *line);
	void (*raw)    (struct session *s, const uint8_t *buf, size_t len);
	void (*finish) (struct session *s);
	void (*summary)(struct session *s, struct lyd_node *notif);
};

/*
 * With raw set the output of the tool goes there, and only its errors to parse.
 * A session without ok set that has err ends as failed, nothing is the err of
 * one that has neither.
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
uint32_t         diag_uint (const struct lyd_node *input, const char *name);
void             diag_addr (char *addr, size_t size, const char *str, size_t len);
void             diag_time (char *buf, size_t size, time_t sec, uint32_t usec);
void             diag_arg  (char *argv[], int *i, const char *flag, const char *val);

extern const struct session_ops diag_reachability_ops;
extern const struct session_ops diag_path_ops;
extern const struct session_ops diag_lookup_ops;
extern const struct session_ops diag_scan_ops;
extern const struct session_ops diag_capture_ops;

#endif /* CONFD_DIAGNOSTICS_H_ */
