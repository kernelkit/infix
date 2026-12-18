/* SPDX-License-Identifier: ISC */
#ifndef BIN_SESSION_H_
#define BIN_SESSION_H_
#include <sysrepo.h>

extern const char *prognm;
extern int debug;

void        setup              (char *arg0);
const char *getuser            (void);
int         sysrepo_init       (sr_conn_ctx_t **conn, sr_session_ctx_t **sess, sr_subscription_ctx_t **sub);
void        sysrepo_exit       (sr_subscription_ctx_t *sub, sr_session_ctx_t *sess);
void        sysrepo_print_error(sr_session_ctx_t *sess);

#endif /* BIN_SESSION_H_ */
