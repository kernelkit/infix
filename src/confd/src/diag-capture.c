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
	char date[24], *end;
	struct tm tm;
	time_t when;

	sec = strtoull(line, &end, 10);
	if (end == line || end[0] != '.' || strspn(&end[1], "0123456789") != 6 || end[7] != ' ')
		return false;

	when = sec;
	gmtime_r(&when, &tm);
	strftime(date, sizeof(date), "%Y-%m-%dT%H:%M:%S", &tm);
	snprintf(c->time, sizeof(c->time), "%s.%.6sZ", date, &end[1]);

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
	time_t when = hdr->sec;
	char date[24], *b64;
	struct tm tm;
	size_t len;

	if (!c->counted)
		c->packets++;

	b64 = (char *)base64_encode(data, hdr->caplen, NULL);
	if (!b64)
		return;

	len = 0;
	for (char *ch = b64; *ch; ch++) {
		if (*ch != '\n')
			b64[len++] = *ch;
	}
	b64[len] = 0;

	notif = diag_notif(s, "packet");
	if (notif) {
		gmtime_r(&when, &tm);
		strftime(date, sizeof(date), "%Y-%m-%dT%H:%M:%S", &tm);
		diag_term(notif, "time", "%s.%06uZ", date, hdr->usec);
		if (lyd_new_term(notif, NULL, "data", b64, 0, NULL))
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

	if (!s->ok && !s->err[0])
		strlcpy(s->err, "The capture could not run", sizeof(s->err));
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

static const struct session_ops ops = {
	.what    = "Capture",
	.op      = "capture",
	.parse   = parse,
	.finish  = finish,
	.summary = summary,
};

static const struct session_ops raw_ops = {
	.what    = "Capture",
	.op      = "capture",
	.parse   = parse,
	.raw     = raw,
	.finish  = finish,
	.summary = summary,
};

static int rpc_start(sr_session_ctx_t *session, uint32_t sub_id, const char *path,
		     const struct lyd_node *input, sr_event_t event, uint32_t request_id,
		     struct lyd_node *output, void *priv)
{
	const char *verbose = diag_str(input, "verbose");
	const char *ifname = diag_str(input, "interface");
	const char *filter = diag_str(input, "filter");
	const char *format = diag_str(input, "format");
	bool raw = format && !strcmp(format, "raw");
	char count[16], snap[16];
	struct capture *c;
	char *argv[16];
	int i = 0;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	c = calloc(1, sizeof(*c));
	if (!c)
		return SR_ERR_NO_MEMORY;

	snprintf(count, sizeof(count), "%u", diag_uint(input, "count", 0));
	snprintf(snap, sizeof(snap), "%u", diag_uint(input, "snap-length", 0));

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
	if (strcmp(count, "0")) {
		argv[i++] = "-c";
		argv[i++] = count;
	}
	argv[i++] = "-s";
	argv[i++] = snap;
	if (!raw && verbose && !strcmp(verbose, "true")) {
		argv[i++] = "-vvv";
		c->verbose = true;
	}
	argv[i++] = "-i";
	argv[i++] = (char *)ifname;
	if (filter) {
		argv[i++] = "--";
		argv[i++] = (char *)filter;
	}
	argv[i] = NULL;

	return diag_start(session, raw ? &raw_ops : &ops, c, ifname, argv,
			  diag_uint(input, "duration", 0), output);
}

int diag_capture_init(struct confd *confd)
{
	return register_rpc_tree(confd->session, "/" DIAG_MODULE ":start-capture", rpc_start,
				 NULL, &confd->sub);
}
