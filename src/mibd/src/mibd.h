/* SPDX-License-Identifier: BSD-3-Clause */

#ifndef MIBD_H_
#define MIBD_H_

#include <stdbool.h>
#include <stdint.h>
#include <string.h>
#include <syslog.h>
#include <time.h>

#include <net-snmp/net-snmp-config.h>
#include <net-snmp/net-snmp-includes.h>
#include <net-snmp/agent/net-snmp-agent-includes.h>

#include <libyang/libyang.h>
#include <sysrepo.h>
#include <libite/lite.h>
#include <srx/common.h>
#include <srx/lyx.h>

/* SMI types net-snmp has no name of its own for */
#define ASN_INTEGER32        ASN_INTEGER
#define ASN_UNSIGNED32       ASN_UNSIGNED
#define ASN_INDEX_FIXED_STR  ASN_PRIV_IMPLIED_OCTET_STR

#define MIB_OID(...)         .oid = { __VA_ARGS__ }, .oid_len = NELEMS(((oid[]){ __VA_ARGS__ }))

/*
 * A row of values, cell N is column N of a table or scalar N of a
 * group.  A cell never set reads as noSuchInstance.
 */
struct mib_val {
	u_char  type;
	size_t  len;
	union {
		long  num;
		void *ptr;
	};
};

struct mib_row {
	netsnmp_tdata_row *tdata;
	size_t             num;
	struct mib_val     val[];
};

/*
 * Where tables and scalar groups get their values.  load() fills all of
 * them, and is called when a request arrives and the values are older
 * than ttl seconds.  A source that builds on another one names it in
 * needs.
 */
struct mib_source {
	int                ttl;
	void             (*load)(void);
	struct mib_source *needs;

	time_t              stamp;
	unsigned            alarm;
	struct mib_table   *tables;
	struct mib_scalars *groups;
};

struct mib_table {
	const char *name;
	oid         oid[MAX_OID_LEN];
	size_t      oid_len;
	u_char      index[4];
	unsigned    min_col;
	unsigned    max_col;

	netsnmp_tdata    *tdata;
	struct mib_table *next;
};

/* The scalars oid.N.0 for each N in ids, their values are in group->row. */
struct mib_scalars {
	const char *name;
	oid         oid[MAX_OID_LEN];
	size_t      oid_len;
	u_char      ids[16];

	struct mib_row     *row;
	struct mib_scalars *next;
};

int  mib_table_register  (struct mib_source *src, struct mib_table *table);
int  mib_scalars_register(struct mib_source *src, struct mib_scalars *group);
void mib_source_refresh  (struct mib_source *src);

struct mib_row *mib_row_new(struct mib_table *table);
void mib_row_index_num(struct mib_row *row, u_char type, long num);
void mib_row_index_buf(struct mib_row *row, u_char type, const void *buf, size_t len);
int  mib_row_add      (struct mib_table *table, struct mib_row *row);

void mib_set_num(struct mib_row *row, unsigned col, u_char type, long num);
void mib_set_buf(struct mib_row *row, unsigned col, u_char type, const void *buf, size_t len);
void mib_set_str(struct mib_row *row, unsigned col, const char *str);
void mib_set_zero_oid(struct mib_row *row, unsigned col);
void mib_set_leaf(struct mib_row *row, unsigned col, u_char type,
		  struct lyd_node *parent, const char *name, long scale);

int        data_init  (void);
void       data_exit  (void);
sr_data_t *data_get   (const char *xpath);
sr_data_t *data_action(const char *xpath, struct lyd_node **output);
time_t     data_uptime(void);

long        leaf_num (struct lyd_node *parent, const char *name, long def);
const char *leaf_str (struct lyd_node *parent, const char *name);
bool        leaf_mac (struct lyd_node *parent, const char *name, uint8_t mac[6]);
bool        leaf_time(struct lyd_node *parent, const char *name, time_t *when);
int         leaf_enum(struct lyd_node *parent, const char *name,
		      const char *const *list, size_t num, int def);

void bridge_mib_init  (void);
void q_bridge_mib_init(void);
void entity_mib_init  (void);

#endif /* MIBD_H_ */
