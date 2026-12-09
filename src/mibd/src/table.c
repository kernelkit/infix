/* SPDX-License-Identifier: BSD-3-Clause */

#include <stdlib.h>

#include "mibd.h"

static struct mib_row *row_alloc(size_t num)
{
	struct mib_row *row;

	row = calloc(1, sizeof(*row) + num * sizeof(row->val[0]));
	if (row)
		row->num = num;

	return row;
}

static bool val_is_buf(const struct mib_val *val)
{
	return val->type == ASN_OCTET_STR || val->type == ASN_OBJECT_ID;
}

static void row_clear(struct mib_row *row)
{
	size_t i;

	for (i = 0; i < row->num; i++) {
		if (val_is_buf(&row->val[i]))
			free(row->val[i].ptr);
	}
	memset(row->val, 0, row->num * sizeof(row->val[0]));
}

static void row_free(struct mib_row *row)
{
	row_clear(row);
	free(row);
}

static void answer(netsnmp_agent_request_info *reqinfo, netsnmp_request_info *req,
		   struct mib_row *row, unsigned col, int missing)
{
	struct mib_val *val;

	if (!row || col >= row->num || !row->val[col].type) {
		netsnmp_set_request_error(reqinfo, req, missing);
		return;
	}

	val = &row->val[col];
	if (val_is_buf(val))
		snmp_set_var_typed_value(req->requestvb, val->type, val->ptr, val->len);
	else
		snmp_set_var_typed_value(req->requestvb, val->type, &val->num, sizeof(val->num));
}

static void row_drop(void *tdata, void *ctx)
{
	(void)ctx;
	row_free(netsnmp_tdata_delete_row(tdata));
}

static void source_clear(struct mib_source *src)
{
	struct mib_scalars *group;
	struct mib_table *table;

	for (table = src->tables; table; table = table->next)
		CONTAINER_CLEAR(table->tdata->container, row_drop, NULL);
	for (group = src->groups; group; group = group->next)
		row_clear(group->row);

	src->stamp = 0;
}

/* A walk has no end the agent can see, so the rows go when they are stale */
static void source_expire(unsigned int id, void *arg)
{
	struct mib_source *src = arg;

	(void)id;
	src->alarm = 0;
	source_clear(src);
}

void mib_source_refresh(struct mib_source *src)
{
	if (src->needs)
		mib_source_refresh(src->needs);
	if (src->stamp && data_uptime() - src->stamp < src->ttl)
		return;

	if (src->alarm)
		snmp_alarm_unregister(src->alarm);
	source_clear(src);

	src->load();
	src->stamp = data_uptime();
	src->alarm = snmp_alarm_register(src->ttl, 0, source_expire, src);
}

static int source_handler(netsnmp_mib_handler *handler, netsnmp_handler_registration *reginfo,
			  netsnmp_agent_request_info *reqinfo, netsnmp_request_info *requests)
{
	mib_source_refresh(handler->myvoid);

	return netsnmp_call_next_handler(handler, reginfo, reqinfo, requests);
}

static netsnmp_mib_handler *source_handler_get(struct mib_source *src)
{
	netsnmp_mib_handler *handler;

	handler = netsnmp_create_handler("mib_source", source_handler);
	if (handler)
		handler->myvoid = src;

	return handler;
}

static int table_handler(netsnmp_mib_handler *handler, netsnmp_handler_registration *reginfo,
			 netsnmp_agent_request_info *reqinfo, netsnmp_request_info *requests)
{
	netsnmp_request_info *req;

	(void)handler;
	(void)reginfo;

	if (reqinfo->mode != MODE_GET)
		return SNMP_ERR_NOERROR;

	for (req = requests; req; req = req->next) {
		netsnmp_table_request_info *info = netsnmp_extract_table_info(req);

		if (req->processed)
			continue;

		answer(reqinfo, req, netsnmp_tdata_extract_entry(req),
		       info ? info->colnum : 0, SNMP_NOSUCHINSTANCE);
	}

	return SNMP_ERR_NOERROR;
}

int mib_table_register(struct mib_source *src, struct mib_table *table)
{
	netsnmp_table_registration_info *info;
	netsnmp_handler_registration *reg;
	size_t i;

	reg = netsnmp_create_handler_registration(table->name, table_handler, table->oid,
						  table->oid_len, HANDLER_CAN_RONLY);
	info = SNMP_MALLOC_TYPEDEF(netsnmp_table_registration_info);
	table->tdata = netsnmp_tdata_create_table(table->name, 0);
	if (!reg || !info || !table->tdata)
		goto fail;

	for (i = 0; i < NELEMS(table->index) && table->index[i]; i++)
		netsnmp_table_helper_add_index(info, table->index[i]);
	info->min_column = table->min_col ?: 1;
	info->max_column = table->max_col;

	if (netsnmp_tdata_register(reg, table->tdata, info) != MIB_REGISTERED_OK)
		goto fail;
	/* First in line, the table helpers look up the row before we are called */
	if (netsnmp_inject_handler(reg, source_handler_get(src)))
		goto fail;

	table->next = src->tables;
	src->tables = table;

	return 0;
fail:
	ERROR("failed registering table %s", table->name);
	return -1;
}

static int scalar_handler(netsnmp_mib_handler *handler, netsnmp_handler_registration *reginfo,
			  netsnmp_agent_request_info *reqinfo, netsnmp_request_info *requests)
{
	struct mib_scalars *group = handler->myvoid;
	netsnmp_request_info *req;

	(void)reginfo;

	if (reqinfo->mode != MODE_GET)
		return SNMP_ERR_NOERROR;

	for (req = requests; req; req = req->next) {
		if (req->processed)
			continue;

		/* oid.N.0 */
		answer(reqinfo, req, group->row, req->requestvb->name[group->oid_len],
		       SNMP_NOSUCHINSTANCE);
	}

	return SNMP_ERR_NOERROR;
}

/* One registration per scalar: a group at oid would overlap a table below it */
static int scalar_register(struct mib_source *src, struct mib_scalars *group, oid id)
{
	netsnmp_handler_registration *reg;
	oid name[MAX_OID_LEN];

	memcpy(name, group->oid, group->oid_len * sizeof(oid));
	name[group->oid_len] = id;

	reg = netsnmp_create_handler_registration(group->name, scalar_handler, name,
						  group->oid_len + 1, HANDLER_CAN_RONLY);
	if (!reg)
		return -1;

	reg->handler->myvoid = group;
	if (netsnmp_inject_handler(reg, source_handler_get(src)))
		return -1;

	return netsnmp_register_scalar(reg) != MIB_REGISTERED_OK;
}

int mib_scalars_register(struct mib_source *src, struct mib_scalars *group)
{
	oid max = 0;
	size_t i;

	for (i = 0; i < NELEMS(group->ids) && group->ids[i]; i++)
		max = MAX(max, group->ids[i]);

	group->row = row_alloc(max + 1);
	if (!group->row)
		goto fail;

	for (i = 0; i < NELEMS(group->ids) && group->ids[i]; i++) {
		if (scalar_register(src, group, group->ids[i]))
			goto fail;
	}

	group->next = src->groups;
	src->groups = group;

	return 0;
fail:
	ERROR("failed registering scalars %s", group->name);
	return -1;
}

struct mib_row *mib_row_new(struct mib_table *table)
{
	struct mib_row *row;

	row = row_alloc(table->max_col + 1);
	if (!row)
		return NULL;

	row->tdata = netsnmp_tdata_create_row();
	if (!row->tdata) {
		free(row);
		return NULL;
	}
	row->tdata->data = row;

	return row;
}

void mib_row_index_num(struct mib_row *row, u_char type, long num)
{
	netsnmp_tdata_row_add_index(row->tdata, type, &num, sizeof(num));
}

void mib_row_index_buf(struct mib_row *row, u_char type, const void *buf, size_t len)
{
	netsnmp_tdata_row_add_index(row->tdata, type, buf, len);
}

/* Takes the row, also when it cannot be added. */
int mib_row_add(struct mib_table *table, struct mib_row *row)
{
	if (netsnmp_tdata_add_row(table->tdata, row->tdata) == SNMPERR_SUCCESS)
		return 0;

	netsnmp_tdata_delete_row(row->tdata);
	row_free(row);

	return -1;
}

void mib_set_num(struct mib_row *row, unsigned col, u_char type, long num)
{
	if (col >= row->num)
		return;

	row->val[col].type = type;
	row->val[col].num  = num;
}

void mib_set_buf(struct mib_row *row, unsigned col, u_char type, const void *buf, size_t len)
{
	struct mib_val *val;

	if (col >= row->num)
		return;

	val = &row->val[col];
	if (val_is_buf(val))
		free(val->ptr);

	val->ptr = malloc(len ?: 1);
	if (!val->ptr) {
		val->type = 0;
		return;
	}
	memcpy(val->ptr, buf, len);
	val->type = type;
	val->len  = len;
}

void mib_set_str(struct mib_row *row, unsigned col, const char *str)
{
	str = str ?: "";
	mib_set_buf(row, col, ASN_OCTET_STR, str, strlen(str));
}

void mib_set_zero_oid(struct mib_row *row, unsigned col)
{
	static const oid zero[] = { 0, 0 };

	mib_set_buf(row, col, ASN_OBJECT_ID, zero, sizeof(zero));
}

/* Leaves the cell unset when parent has no such leaf. */
void mib_set_leaf(struct mib_row *row, unsigned col, u_char type,
		  struct lyd_node *parent, const char *name, long scale)
{
	if (parent && lydx_get_cattr(parent, name))
		mib_set_num(row, col, type, leaf_num(parent, name, 0) * scale);
}
