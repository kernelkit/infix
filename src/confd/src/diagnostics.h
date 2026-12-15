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
	const char *rpc;
	const char *nothing;

	int  (*start)  (sr_session_ctx_t *session, const struct lyd_node *input,
			struct lyd_node *output);
	void (*parse)  (struct session *s, char *line);
	void (*finish) (struct session *s);
	void (*summary)(struct session *s, struct lyd_node *notif);
};

/*
 * A session without ok set that has err ends as failed, nothing is the err of
 * one that has neither.
 */
struct session {
	TAILQ_ENTRY(session) link;

	const struct session_ops *ops;
	void     *data;

	uint32_t  id;
	char      user[64];
	pid_t     pid;
	int       fd;
	ev_io     watcher;
	bool      stopped;
	bool      ok;
	char      err[128];

	char     *line;
	size_t    len, size;
};

int              diag_start(sr_session_ctx_t *session, const struct session_ops *ops, void *data,
			    const char *target, char *argv[], struct lyd_node *output);

struct lyd_node *diag_notif(struct session *s, const char *name);
void             diag_term (struct lyd_node *parent, const char *name, const char *fmt, ...)
	__attribute__ ((format (printf, 3, 4)));
void             diag_send (struct lyd_node *notif);

const char      *diag_str  (const struct lyd_node *input, const char *name);
uint32_t         diag_uint (const struct lyd_node *input, const char *name);
void             diag_addr (char *addr, size_t size, const char *str, size_t len);
void             diag_arg  (char *argv[], int *i, const char *flag, const char *val);

extern const struct session_ops diag_reachability_ops;
extern const struct session_ops diag_path_ops;
extern const struct session_ops diag_lookup_ops;
extern const struct session_ops diag_scan_ops;

#endif /* CONFD_DIAGNOSTICS_H_ */
