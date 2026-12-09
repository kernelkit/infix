/* SPDX-License-Identifier: BSD-3-Clause */
/* ENTITY-MIB, RFC 6933, and ENTITY-SENSOR-MIB, RFC 3433, from ietf-hardware */

#include <stdio.h>
#include <stdlib.h>

#include "mibd.h"

#define XPATH_HARDWARE "/ietf-hardware:hardware"

static struct mib_table physical = {
	.name = "entPhysicalTable", MIB_OID(1, 3, 6, 1, 2, 1, 47, 1, 1, 1),
	.index = { ASN_INTEGER }, .min_col = 2, .max_col = 19,
};
static struct mib_table sensors = {
	.name = "entPhySensorTable", MIB_OID(1, 3, 6, 1, 2, 1, 99, 1, 1),
	.index = { ASN_INTEGER }, .max_col = 8,
};

/* Position in the list is the value in the MIB, starting at 1 */
static const char *const classes[] = {
	"other", "unknown", "chassis", "backplane", "container", "power-supply",
	"fan", "sensor", "module", "port", "stack", "cpu", "energy-object",
	"battery",
};
static const char *const sensor_types[] = {
	"other", "unknown", "volts-AC", "volts-DC", "amperes", "watts", "hertz",
	"celsius", "percent-RH", "rpm", "cmm", "truth-value",
};
static const char *const sensor_scales[] = {
	"yocto", "zepto", "atto", "femto", "pico", "nano", "micro", "milli",
	"units", "kilo", "mega", "giga", "tera", "exa", "peta", "zetta", "yotta",
};
static const char *const sensor_states[] = {
	"ok", "unavailable", "nonoperational",
};

/* An identity the MIB has no value for, like infix-hardware:wifi, is other(1) */
static int class_of(struct lyd_node *comp)
{
	const char *class = leaf_str(comp, "class");
	size_t i;

	if (strncmp(class, "iana-hardware:", 14))
		return 1;

	for (i = 0; i < NELEMS(classes); i++) {
		if (!strcmp(classes[i], &class[14]))
			return i + 1;
	}

	return 1;
}

static int name_cmp(const void *a, const void *b)
{
	return strcmp(leaf_str(*(struct lyd_node **)a, "name"),
		      leaf_str(*(struct lyd_node **)b, "name"));
}

/* entPhysicalIndex: position among the component names, sorted */
static int index_of(struct lyd_node **comp, size_t num, const char *name)
{
	size_t i;

	for (i = 0; name && i < num; i++) {
		if (!strcmp(leaf_str(comp[i], "name"), name))
			return i + 1;
	}

	return 0;
}

/* DateAndTime, all zero when unknown */
static void mfg_date(struct lyd_node *comp, uint8_t date[8])
{
	struct tm tm;
	time_t when;

	memset(date, 0, 8);
	if (!leaf_time(comp, "mfg-date", &when) || !gmtime_r(&when, &tm))
		return;

	date[0] = (tm.tm_year + 1900) >> 8;
	date[1] = (tm.tm_year + 1900) & 0xff;
	date[2] = tm.tm_mon + 1;
	date[3] = tm.tm_mday;
	date[4] = tm.tm_hour;
	date[5] = tm.tm_min;
	date[6] = tm.tm_sec;
}

/* UUIDorZero, 16 octets or none */
static size_t uuid(struct lyd_node *comp, uint8_t id[16])
{
	const char *str = leaf_str(comp, "uuid");
	size_t len = 0;

	for (; *str && len < 16; str += 2) {
		if (*str == '-')
			str++;
		if (sscanf(str, "%2hhx", &id[len++]) != 1)
			return 0;
	}

	return len == 16 ? len : 0;
}

static void load_physical(struct lyd_node **comp, size_t num, size_t i)
{
	struct lyd_node *node = comp[i];
	struct mib_row *row;
	uint8_t date[8], id[16];

	row = mib_row_new(&physical);
	if (!row)
		return;

	mib_row_index_num(row, ASN_INTEGER, i + 1);
	mib_set_str(row, 2, leaf_str(node, "description"));
	mib_set_zero_oid(row, 3);
	mib_set_num(row, 4, ASN_INTEGER32, index_of(comp, num, lydx_get_cattr(node, "parent")));
	mib_set_num(row, 5, ASN_INTEGER, class_of(node));
	mib_set_num(row, 6, ASN_INTEGER32, leaf_num(node, "parent-rel-pos", -1));
	mib_set_str(row, 7, leaf_str(node, "name"));
	mib_set_str(row, 8, leaf_str(node, "hardware-rev"));
	mib_set_str(row, 9, leaf_str(node, "firmware-rev"));
	mib_set_str(row, 10, leaf_str(node, "software-rev"));
	mib_set_str(row, 11, leaf_str(node, "serial-num"));
	mib_set_str(row, 12, leaf_str(node, "mfg-name"));
	mib_set_str(row, 13, leaf_str(node, "model-name"));
	mib_set_str(row, 14, leaf_str(node, "alias"));
	mib_set_str(row, 15, leaf_str(node, "asset-id"));
	mib_set_num(row, 16, ASN_INTEGER, lydx_get_bool(node, "is-fru") ? 1 : 2);
	mfg_date(node, date);
	mib_set_buf(row, 17, ASN_OCTET_STR, date, sizeof(date));
	mib_set_str(row, 18, leaf_str(node, "uri"));
	mib_set_buf(row, 19, ASN_OCTET_STR, id, uuid(node, id));
	mib_row_add(&physical, row);
}

static void load_sensor(struct lyd_node *node, size_t i)
{
	struct lyd_node *data = lydx_get_child(node, "sensor-data");
	struct mib_row *row;
	time_t when;

	if (!data || !lydx_get_cattr(data, "value"))
		return;

	row = mib_row_new(&sensors);
	if (!row)
		return;

	mib_row_index_num(row, ASN_INTEGER, i + 1);
	mib_set_num(row, 1, ASN_INTEGER, leaf_enum(data, "value-type", sensor_types,
						   NELEMS(sensor_types), 2));
	mib_set_num(row, 2, ASN_INTEGER, leaf_enum(data, "value-scale", sensor_scales,
						   NELEMS(sensor_scales), 9));
	mib_set_num(row, 3, ASN_INTEGER32, leaf_num(data, "value-precision", 0));
	mib_set_num(row, 4, ASN_INTEGER32, leaf_num(data, "value", 0));
	mib_set_num(row, 5, ASN_INTEGER, leaf_enum(data, "oper-status", sensor_states,
						   NELEMS(sensor_states), 1));
	mib_set_str(row, 6, leaf_str(data, "units-display"));
	if (leaf_time(data, "value-timestamp", &when)) {
		long up = netsnmp_get_agent_uptime();
		long age = (time(NULL) - when) * 100;

		/* sysUpTime when the value was read */
		mib_set_num(row, 7, ASN_TIMETICKS, up - MAX(0, MIN(age, up)));
	}
	mib_set_leaf(row, 8, ASN_UNSIGNED32, data, "value-update-rate", 1);
	mib_row_add(&sensors, row);
}

static void hardware_load(void)
{
	struct lyd_node **comp = NULL, *node;
	size_t num = 0, i;
	sr_data_t *data;

	data = data_get(XPATH_HARDWARE);
	if (!data)
		return;

	LYX_LIST_FOR_EACH(lyd_child(data->tree), node, "component") {
		struct lyd_node **tmp = realloc(comp, (num + 1) * sizeof(*comp));

		if (!tmp)
			break;
		comp = tmp;
		comp[num++] = node;
	}
	if (num)
		qsort(comp, num, sizeof(*comp), name_cmp);

	for (i = 0; i < num; i++) {
		load_physical(comp, num, i);
		load_sensor(comp[i], i);
	}

	free(comp);
	sr_release_data(data);
}

static struct mib_source hardware_source = { .ttl = 10, .load = hardware_load };

void entity_mib_init(void)
{
	mib_table_register(&hardware_source, &physical);
	mib_table_register(&hardware_source, &sensors);
}
