/* SPDX-License-Identifier: BSD-3-Clause */

#ifndef CONFD_CORE_H_
#define CONFD_CORE_H_

#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdio.h>
#include <syslog.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/param.h>
#include <unistd.h>
#include <stdbool.h>

#include <libite/lite.h>
#include <libite/queue.h>
#include <libyang/libyang.h>
#include <sysrepo.h>
#include <sysrepo/error_format.h>
#include <sysrepo/values.h>
#include <sysrepo/xpath.h>

#include <jansson.h>

#include <srx/lyx.h>
#include <srx/common.h>
#include <srx/helpers.h>
#include <srx/systemv.h>

#include "dagger.h"

#define FINIT_RCSD        "/etc/finit.d"

#define SSH_HOSTKEYS      "/etc/ssh/hostkeys"
#define SSH_HOSTKEYS_NEXT SSH_HOSTKEYS"+"
#define SSL_CERT_DIR      "/etc/ssl/certs"
#define SSL_KEY_DIR       "/etc/ssl/private"

#define CB_PRIO_PRIMARY   65535
#define CB_PRIO_PASSIVE   65000

struct snippet {
	FILE *fp;
	char *data;
	size_t size;
};

static inline int snippet_close(struct snippet *s, FILE *out)
{
	int err = 0;

	if (s->fp)
		fclose(s->fp);

	if (!s->size)
		return 0;

	if (out)
		if (fwrite(s->data, s->size, 1, out) != 1)
			err = -EIO;

	free(s->data);
	return err;
}

static inline int snippet_open(struct snippet *s)
{
	memset(s, 0, sizeof(*s));

	s->fp = open_memstream(&s->data, &s->size);
	if (!s->fp)
		return -ENOMEM;

	return 0;
}

extern struct confd confd;


static inline void print_val(sr_val_t *val)
{
	char *str;

	if (sr_print_val_mem(&str, val))
		return;
	ERROR("%s", str);
	free(str);
}

static inline char *xpath_base(const char *xpath)
{
	char *path, *ptr;

	if (!xpath)
		return NULL;

	path = strdup(xpath);
	if (!path)
		return NULL;

	if (!(ptr = strstr(path, "]/"))) {
		free(path);
		return NULL;
	}
	ptr[1] = 0;

	return path;
}
#define REGISTER_CHANGE(s,m,x,f,c,a,u)				\
	if ((rc = register_change(s, m, x, f, c, a, u)))	\
		goto fail

#define REGISTER_MONITOR(s,m,x,f,c,a,u)				\
	if ((rc = register_monitor(s, m, x, f, c, a, u)))	\
		goto fail

#define REGISTER_OPER(s,m,x,c,a,f,u)				\
	if ((rc = register_oper(s, m, x, c, a, f, u)))		\
		goto fail

#define REGISTER_RPC(s,x,c,a,u)					\
	if ((rc = register_rpc(s, x, c, a, u)))			\
		goto fail

#define REGISTER_RPC_TREE(s,x,c,a,u)				\
	if ((rc = register_rpc_tree(s, x, c, a, u)))		\
		goto fail

#define REGISTER_NOTIF(s,m,x,c,a,u)				\
	if ((rc = register_notif(s, m, x, c, a, u)))		\
		goto fail

struct confd {
	sr_session_ctx_t       *session; /* running datastore */
	sr_session_ctx_t       *startup; /* startup datastore */
	sr_session_ctx_t       *cand;    /* candidate datastore */
	sr_conn_ctx_t          *conn;
	sr_subscription_ctx_t  *sub;
	sr_subscription_ctx_t  *fsub;    /* factory-default sub */
	json_t                 *root;
	json_t                 *ifquirks;
	struct dagger		netdag;
};


static inline int register_change(sr_session_ctx_t *session, const char *module, const char *xpath,
	int flags, sr_module_change_cb cb, void *arg, sr_subscription_ctx_t **sub)
{
	int rc = sr_module_change_subscribe(session, module, xpath, cb, arg,
				CB_PRIO_PRIMARY, flags | SR_SUBSCR_NO_THREAD, sub);
	if (rc) {
		ERROR("failed subscribing to changes of %s: %s", xpath, sr_strerror(rc));
		return rc;
	}

	return 0;
}

/* Seconday callbacks, not responsible for the main property. */
static inline int register_monitor(sr_session_ctx_t *session, const char *module, const char *xpath,
	int flags, sr_module_change_cb cb, void *arg, sr_subscription_ctx_t **sub)
{
	int rc = sr_module_change_subscribe(session, module, xpath, cb, arg,
					    0, flags | SR_SUBSCR_PASSIVE | SR_SUBSCR_NO_THREAD, sub);
	if (rc) {
		ERROR("failed subscribing to monitor %s: %s", xpath, sr_strerror(rc));
		return rc;
	}

	return 0;
}

static inline int register_oper(sr_session_ctx_t *session, const char *module, const char *xpath,
	sr_oper_get_items_cb cb, void *arg, int flags, sr_subscription_ctx_t **sub)
{
	int rc = sr_oper_get_subscribe(session, module, xpath, cb, arg,
				flags | SR_SUBSCR_NO_THREAD, sub);
	if (rc)
		ERROR("failed subscribing to %s oper: %s", xpath, sr_strerror(rc));
	return rc;
}

static inline int register_rpc(sr_session_ctx_t *session, const char *xpath,
	sr_rpc_cb cb, void *arg, sr_subscription_ctx_t **sub)
{
	int rc = sr_rpc_subscribe(session, xpath, cb, arg, 0, SR_SUBSCR_NO_THREAD, sub);
	if (rc)
		ERROR("failed subscribing to %s rpc: %s", xpath, sr_strerror(rc));
	return rc;
}

/* Fail an RPC/action with MSG as the NETCONF error message */
static inline int rpc_failed(sr_session_ctx_t *session, const char *msg)
{
	sr_session_set_netconf_error(session, "application", "operation-failed",
				     NULL, NULL, msg, 0);
	return SR_ERR_OPERATION_FAILED;
}

static inline int register_rpc_tree(sr_session_ctx_t *session, const char *xpath,
	sr_rpc_tree_cb cb, void *arg, sr_subscription_ctx_t **sub)
{
	int rc = sr_rpc_subscribe_tree(session, xpath, cb, arg, 0, SR_SUBSCR_NO_THREAD, sub);
	if (rc)
		ERROR("failed subscribing to %s rpc: %s", xpath, sr_strerror(rc));
	return rc;
}

static inline int register_notif(sr_session_ctx_t *session, const char *module, const char *xpath,
	sr_event_notif_cb cb, void *arg, sr_subscription_ctx_t **sub)
{
	int rc = sr_notif_subscribe(session, module, xpath,
				    NULL, NULL, /* forever */
				    cb, arg, SR_SUBSCR_NO_THREAD, sub);
	if (rc)
		ERROR("failed subscribing to %s notification: %s", xpath, sr_strerror(rc));
	return rc;
}


/* core.c */
int finit_enable(const char *svc);
int finit_disable(const char *svc);
int finit_delete(const char *svc);
int finit_reload(const char *svc);
int finit_enablef(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
int finit_disablef(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
int finit_deletef(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
int finit_reloadf(const char *fmt, ...) __attribute__((format(printf, 1, 2)));

const char *rpc_user(sr_session_ctx_t *session, const char **via);
bool valid_ifname(const char *name);
int fputq(const char *str, FILE *fp);
void fputsq(const char *str, FILE *fp);
void fputqw(const char *str, FILE *fp);
FILE *fopenp(const char *path, mode_t mode, const char *group);
FILE *fopenfp(mode_t mode, const char *group, const char *fmt, ...) __attribute__((format(printf, 3, 4)));

/* dep.c */
struct dep {
	struct lyd_node **diff;
	struct lyd_node  *config;
	int               added;
	int               err;
};
int  dep_resolve(struct lyd_node **diff, struct lyd_node *config);
void dep_add(struct dep *d, const char *value, const char *fmt, ...) __attribute__ ((format (printf, 3, 4)));
void dep_add_node(struct dep *d, struct lyd_node *node);
void wifi_dep(struct dep *d);
void bridge_dep(struct dep *d);
void schedule_dep(struct dep *d);

/* interfaces.c */
int interfaces_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
int interfaces_cand_init(struct confd *confd);

/* syslog.c */
int syslog_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
int syslog_rpc_init(struct confd *confd);

/* system.c */
int system_rpc_init (struct confd *confd);
int hostnamefmt      (struct confd *confd, const char *fmt, char *hostnm, size_t hostlen, char *domain, size_t domlen);
int system_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* schedule.c */
int schedule_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* containers.c */
#ifdef CONTAINERS
int containers_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
int containers_rpc_init(struct confd *confd);
#else
static inline int containers_rpc_init(struct confd *confd) { return 0; }
static inline int containers_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd) { return 0; }
#endif

/* dhcp-client.c */
int dhcp_client_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* dhcpv6-client.c */
int dhcpv6_client_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* dhcp-relay.c */
int dhcp_relay_candidate_init(struct confd *confd);
int dhcp_relay_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* dhcp-server.c */
int dhcp_server_candidate_init(struct confd *confd);
int dhcp_server_rpc_init(struct confd *confd);
int dhcp_server_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* ietf-routing */
int routing_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
int routing_rpc_init(struct confd *confd);

/* factory.c */
int factory_rpc_init(struct confd *confd);

/* ietf-factory-default */
int factory_default_rpc_init(struct confd *confd);

/* meta.c */
int meta_set_version(sr_session_ctx_t *session);
int meta_change_cb(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* system-software.c */
int system_sw_rpc_init(struct confd *confd);

/* support.c */
int support_rpc_init(struct confd *confd);

/* locate.c */
int locate_rpc_init(struct confd *confd);

/* alarm.c */
int alarm_rpc_init(struct confd *confd);
int alarm_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* connectivity.c */
int connectivity_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* services.c */
int services_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* hardware.c */
int hardware_candidate_init(struct confd *confd);
int hardware_rpc_init(struct confd *confd);
bool wifi_feature_enabled(struct confd *confd, const char *module);
int hardware_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
int hardware_wifi_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* keystore.c */
int keystore_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* firewall.c */
int firewall_rpc_init(struct confd *confd);
int firewall_candidate_init(struct confd *confd);
int firewall_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* ntp.c */
int ntp_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
int ntp_cand(sr_session_ctx_t *session, uint32_t sub_id, const char *module,
	     const char *path, sr_event_t event, unsigned request_id, void *priv);
int ntp_candidate_init(struct confd *confd);

/* ptp.c */
int ptp_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);

/* snmp.c */
#ifdef HAVE_SNMP
int snmp_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd);
#else
static inline int snmp_change(sr_session_ctx_t *session, struct lyd_node *config, struct lyd_node *diff, sr_event_t event, struct confd *confd) { return 0; }
#endif

/* modem.c */
int modem_init(struct confd *confd);

#endif	/* CONFD_CORE_H_ */
