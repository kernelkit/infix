/* SPDX-License-Identifier: BSD-3-Clause */
#include <time.h>

#include "base64.h"
#include "diagnostics.h"

#define MAX_TEXT	4096
#define MAX_PACKET	262144
#define PCAP_MAGIC	0xa1b2c3d4

struct pcap_file {
	uint32_t  magic;
	uint16_t  major, minor;
	uint32_t  zone, sigfigs, snaplen, linktype;
};

struct pcap_packet {
	uint32_t  sec, usec, caplen, len;
};

struct capture {
	char      time[40];
	char      text[MAX_TEXT];
	size_t    len;
	uint32_t  packets, dropped;
	bool      counted;
	bool      verbose;

	uint8_t  *raw;
	size_t    have, size;
	uint32_t  linktype;
	bool      started, broken;
};

static void flush(struct session *s)
{
	struct capture *c = s->data;
	struct lyd_node *notif;

	if (!c->len)
		return;
	c->len = 0;

	notif = diag_notif(s, "packet");
	if (!notif)
		return;

	diag_term(notif, "time", "%s", c->time);
	if (lyd_new_term(notif, NULL, "text", c->text, 0, NULL))
		ERROR("failed setting text of a packet");
	diag_send(notif);
}

/* What is not printable would not pass as a YANG string */
static void append(struct capture *c, const char *str)
{
	for (; *str && c->len + 1 < sizeof(c->text); str++) {
		unsigned char ch = *str;

		c->text[c->len++] = (ch >= ' ' && ch < 0x7f) || ch == '\n' || ch == '\t' ? ch : '.';
	}
	c->text[c->len] = 0;
}

/* 1700000000.123456 IP 192.0.2.1 > 192.0.2.2: ICMP echo request, ... */
static bool packet(struct capture *c, char *line)
{
	unsigned long long sec;
	char *end;

	sec = strtoull(line, &end, 10);
	if (end == line || end[0] != '.' || strspn(&end[1], "0123456789") != 6 || end[7] != ' ')
		return false;

	diag_time(c->time, sizeof(c->time), sec, strtoul(&end[1], NULL, 10));

	append(c, &end[8]);
	c->packets++;

	return true;
}

/* A line that starts with white space belongs to the packet above it */
static void parse(struct session *s, char *line)
{
	struct capture *c = s->data;
	bool own;

	if (line[0] == ' ' || line[0] == '\t') {
		if (c->len) {
			append(c, "\n");
			append(c, line);
		}
		return;
	}

	flush(s);
	if (packet(c, line)) {
		s->ok = true;
		if (!c->verbose)
			flush(s);
		return;
	}

	if (strstr(line, " packets captured")) {
		c->packets = strtoul(line, NULL, 10);
		c->counted = true;
		return;
	}
	if (strstr(line, " packets dropped by kernel")) {
		c->dropped = strtoul(line, NULL, 10);
		return;
	}

	own = !strncmp(line, "tcpdump: ", 9);
	if (own)
		line += 9;

	if (!strncmp(line, "listening on ", 13))
		s->ok = true;
	else if (own && strncmp(line, "verbose output ", 15) && strncmp(line, "WARNING", 7) &&
		 strncmp(line, "data link type ", 15))
		strlcpy(s->err, line, sizeof(s->err));
}

static void raw_packet(struct session *s, const struct pcap_packet *hdr, const uint8_t *data)
{
	struct capture *c = s->data;
	struct lyd_node *notif;
	unsigned char *b64;
	char when[40];

	if (!c->counted)
		c->packets++;

	b64 = base64_encode(data, hdr->caplen, NULL);
	if (!b64)
		return;
	strip_lf(b64);

	notif = diag_notif(s, "packet");
	if (notif) {
		diag_time(when, sizeof(when), hdr->sec, hdr->usec);
		diag_term(notif, "time", "%s", when);
		if (lyd_new_term(notif, NULL, "data", (char *)b64, 0, NULL))
			ERROR("failed setting data of a packet");
		diag_term(notif, "length", "%u", hdr->len);
		diag_term(notif, "link-type", "%u", c->linktype);
		diag_send(notif);
	}
	free(b64);
}

/* A pcap file as tcpdump writes it, which is in the byte order of the device */
static void raw(struct session *s, const uint8_t *buf, size_t len)
{
	struct capture *c = s->data;
	struct pcap_packet hdr;
	struct pcap_file file;
	size_t pos = 0;

	if (c->broken)
		return;

	if (c->have + len > c->size) {
		uint8_t *raw = realloc(c->raw, c->have + len);

		if (!raw)
			goto fail;
		c->raw = raw;
		c->size = c->have + len;
	}
	memcpy(&c->raw[c->have], buf, len);
	c->have += len;

	if (!c->started) {
		if (c->have < sizeof(file))
			return;

		memcpy(&file, c->raw, sizeof(file));
		if (file.magic != PCAP_MAGIC)
			goto fail;
		c->linktype = file.linktype;
		c->started = true;
		pos = sizeof(file);
	}

	while (c->have - pos >= sizeof(hdr)) {
		memcpy(&hdr, &c->raw[pos], sizeof(hdr));
		if (hdr.caplen > MAX_PACKET)
			goto fail;
		if (c->have - pos < sizeof(hdr) + hdr.caplen)
			break;

		raw_packet(s, &hdr, &c->raw[pos + sizeof(hdr)]);
		pos += sizeof(hdr) + hdr.caplen;
	}

	c->have -= pos;
	memmove(c->raw, &c->raw[pos], c->have);

	return;
fail:
	c->broken = true;
	s->ok = false;
	strlcpy(s->err, "The capture could not be read", sizeof(s->err));
	kill(s->pid, SIGINT);
}

static void finish(struct session *s)
{
	struct capture *c = s->data;

	flush(s);
	free(c->raw);
}

static void summary(struct session *s, struct lyd_node *notif)
{
	struct capture *c = s->data;
	struct lyd_node *sum;

	if (!s->ok || lyd_new_inner(notif, NULL, "capture", 0, &sum))
		return;

	diag_term(sum, "packets", "%u", c->packets);
	if (c->counted)
		diag_term(sum, "dropped", "%u", c->dropped);
}

static const struct session_ops raw_ops = {
	.what    = "Capture",
	.op      = "capture",
	.nothing = "The capture could not run",
	.parse   = parse,
	.raw     = raw,
	.finish  = finish,
	.summary = summary,
};

static int start(sr_session_ctx_t *session, const struct lyd_node *input, struct lyd_node *output)
{
	const char *ifname = diag_str(input, "interface");
	const char *filter = diag_str(input, "filter");
	const char *format = diag_str(input, "format");
	bool raw = format && !strcmp(format, "raw");
	uint32_t count = diag_uint(input, "count");
	char cnt[16];
	struct capture *c;
	char *argv[16];
	int i = 0;

	c = calloc(1, sizeof(*c));
	if (!c)
		return SR_ERR_NO_MEMORY;

	snprintf(cnt, sizeof(cnt), "%u", count);

	argv[i++] = "tcpdump";
	if (raw) {
		argv[i++] = "-U";
		argv[i++] = "-w";
		argv[i++] = "-";
	} else {
		argv[i++] = "-l";
		argv[i++] = "-n";
		argv[i++] = "-tt";
	}
	diag_arg(argv, &i, "-c", count ? cnt : NULL);
	diag_arg(argv, &i, "-s", diag_str(input, "snap-length"));
	if (!raw && lydx_get_bool((struct lyd_node *)input, "verbose")) {
		argv[i++] = "-vvv";
		c->verbose = true;
	}
	diag_arg(argv, &i, "-i", ifname);
	diag_arg(argv, &i, "--", filter);
	argv[i] = NULL;

	return diag_start(session, raw ? &raw_ops : &diag_capture_ops, c, ifname, argv,
			  diag_uint(input, "duration"), output);
}

const struct session_ops diag_capture_ops = {
	.what    = "Capture",
	.op      = "capture",
	.rpc     = "start-capture",
	.nothing = "The capture could not run",
	.start   = start,
	.parse   = parse,
	.finish  = finish,
	.summary = summary,
};
