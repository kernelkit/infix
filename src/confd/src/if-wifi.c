/* SPDX-License-Identifier: BSD-3-Clause */
/*
 * WiFi Interface Management
 *
 * This file handles virtual WiFi interface creation/deletion and
 * station mode configuration (wpa_supplicant). Access point mode
 * configuration (hostapd) is handled by hardware.c.
 */

#include <ctype.h>
#include <stdint.h>
#include <stdlib.h>
#include <jansson.h>
#include <net/if.h>

#include <srx/lyx.h>
#include <srx/srx_val.h>

#include "interfaces.h"
#include "base64.h"

#define WPA_SUPPLICANT_CONF      "/etc/wpa_supplicant-%s.conf"
#define WPA_SUPPLICANT_PID       "/var/run/wpa_supplicant-%s.pid"


/*
 * Validate one wifi security block's referenced keystore secret.  The
 * decoded passphrase is written verbatim into wpa_supplicant/hostapd
 * config, so it must be 8-63 printable characters (no newline, which
 * would inject an unrelated directive).  Applies to station, access
 * point and mesh alike.
 */
static int validate_wifi_secret(sr_session_ctx_t *session, const char *ifname,
				struct lyd_node *cif, struct lyd_node *security)
{
	const char *secret_name, *security_mode, *b64;
	struct lyd_node *secret_node;
	unsigned char *decoded;
	size_t len;

	if (!security)
		return SR_ERR_OK;

	security_mode = lydx_get_cattr(security, "mode");
	secret_name = lydx_get_cattr(security, "secret");

	if (!secret_name || (security_mode && !strcmp(security_mode, "disabled")))
		return SR_ERR_OK;

	secret_node = lydx_get_xpathf(cif,
		"../../keystore/symmetric-keys/symmetric-key[name='%s']",
		secret_name);
	b64 = lydx_get_cattr(secret_node, "cleartext-symmetric-key");
	if (!b64 || !*b64)
		return SR_ERR_OK;

	decoded = base64_decode((const unsigned char *)b64, strlen(b64), &len);
	if (!decoded)
		return SR_ERR_OK;

	if (len < 8 || len > 63) {
		if (session)
			sr_session_set_error_message(session,
				"%s: WiFi passphrase must be 8-63 characters, got %zu",
				ifname, len);
		free(decoded);
		return SR_ERR_VALIDATION_FAILED;
	}

	for (size_t i = 0; i < len; i++) {
		if (!isprint((unsigned char)decoded[i])) {
			if (session)
				sr_session_set_error_message(session,
					"%s: WiFi passphrase contains non-printable "
					"character at position %zu",
					ifname, i + 1);
			free(decoded);
			return SR_ERR_VALIDATION_FAILED;
		}
	}

	free(decoded);
	return SR_ERR_OK;
}

int wifi_validate_secret(sr_session_ctx_t *session, struct lyd_node *cif)
{
	static const char *const modes[] = {
		"station", "access-point", "mesh-point"
	};
	const char *ifname;
	struct lyd_node *wifi;

	ifname = lydx_get_cattr(cif, "name");
	wifi = lydx_get_child(cif, "wifi");
	if (!wifi)
		return SR_ERR_OK;

	for (size_t i = 0; i < sizeof(modes) / sizeof(modes[0]); i++) {
		struct lyd_node *node = lydx_get_child(wifi, modes[i]);
		int rc;

		if (!node)
			continue;

		rc = validate_wifi_secret(session, ifname, cif,
					  lydx_get_child(node, "security"));
		if (rc)
			return rc;
	}

	return SR_ERR_OK;
}

wifi_mode_t wifi_get_mode(struct lyd_node *iface)
{
	struct lyd_node *ap, *mesh, *wds, *wifi;

	wifi = lydx_get_child(iface, "wifi");
	if (!wifi)
		return wifi_unknown;

	ap = lydx_get_child(wifi, "access-point");
	if (ap) {
		if (lydx_get_op(ap) != LYDX_OP_DELETE)
			return wifi_ap;
	}

	mesh = lydx_get_child(wifi, "mesh-point");
	if (mesh) {
		if (lydx_get_op(mesh) != LYDX_OP_DELETE)
			return wifi_mesh;
	}

	wds = lydx_get_child(wifi, "wds-link");
	if (wds) {
		if (lydx_get_op(wds) != LYDX_OP_DELETE)
			return wifi_wds;
	}

	/*
	 * An interface without a mode is a managed netdev with nothing
	 * running on it, handled with the stations.
	 */
	return wifi_station;
}

int wifi_mode_changed(struct lyd_node *wifi)
{
	enum lydx_op op = LYDX_OP_DELETE;
	struct lyd_node *node;

	if (!wifi)
		return 0;

	node = lydx_get_child(wifi, "access-point");
	if (node)
		op = lydx_get_op(node);
	if (node && (op == LYDX_OP_CREATE || op == LYDX_OP_DELETE))
		return 1;

	node = lydx_get_child(wifi, "mesh-point");
	if (node)
		op = lydx_get_op(node);
	if (node && (op == LYDX_OP_CREATE || op == LYDX_OP_DELETE))
		return 1;

	node = lydx_get_child(wifi, "wds-link");
	if (node)
		op = lydx_get_op(node);
	if (node && (op == LYDX_OP_CREATE || op == LYDX_OP_DELETE))
		return 1;

	/* Moved to another radio, dependency passes add the leaf without orig-value */
	node = lydx_get_child(wifi, "radio");
	if (node && lydx_get_mattr(node, "yang:orig-value"))
		return 1;

	/* No mode <-> station, and the 4-address flag is set at creation */
	node = lydx_get_child(wifi, "station");
	if (node)
		op = lydx_get_op(node);
	if (node && (op == LYDX_OP_CREATE || op == LYDX_OP_DELETE))
		return 1;
	if (node && lydx_get_child(node, "wds"))
		return 1;

	return 0;
}

/*
 * The mode's wpa_supplicant runs only while the interface is enabled,
 * another station on the radio may be the enabled one.  A running
 * station keeps stale driver state on a recreated netdev, so restart.
 */
static void wifi_gen_service(FILE *fp, const char *svc, const char *ifname,
			     struct lyd_node *cif, bool restart)
{
	if (!lydx_is_enabled(cif, "enabled")) {
		fprintf(fp, "initctl -bfq disable %s@%s\n", svc, ifname);
		fprintf(fp, "initctl -bnq stop %s:%s\n", svc, ifname);
		fprintf(fp, "if pid=$(cat " WPA_SUPPLICANT_PID " 2>/dev/null); then\n"
			"\ttimeout 5 sh -c \"while kill -0 $pid 2>/dev/null; do sleep 0.1; done\"\n"
			"fi\n", ifname);
		return;
	}

	fprintf(fp, "initctl -bfq enable %s@%s\n", svc, ifname);
	fprintf(fp, "initctl -bfq touch %s@%s\n", svc, ifname);
	if (restart)
		fprintf(fp, "initctl -bnq restart %s:%s\n", svc, ifname);
}

/*
 * A changed wpa_supplicant config only takes effect when the daemon
 * reloads it, so touch the service whenever the wifi subtree changed.
 */
static int wifi_gen_reload(struct lyd_node *dif, struct lyd_node *cif, struct dagger *net)
{
	const char *ifname = lydx_get_cattr(cif, "name");
	const char *svc;
	FILE *fp;

	if (!lydx_get_child(dif, "wifi") && !lydx_get_child(dif, "enabled"))
		return SR_ERR_OK;

	switch (wifi_get_mode(cif)) {
	case wifi_station:
		if (!lydx_get_descendant(lyd_child(cif), "wifi", "station", NULL))
			return SR_ERR_OK;
		svc = "station";
		break;
	case wifi_mesh:
		svc = "mesh";
		break;
	default:
		return SR_ERR_OK;
	}

	fp = dagger_fopen_net_init(net, ifname, NETDAG_INIT_DAEMON, "wifi-reload.sh");
	if (!fp)
		return SR_ERR_INTERNAL;

	wifi_gen_service(fp, svc, ifname, cif, false);
	fclose(fp);

	return SR_ERR_OK;
}

/* Settings of an existing station or mesh point changed */
int wifi_gen_settings(sr_session_ctx_t *session, struct lyd_node *dif,
		      struct lyd_node *cif, struct dagger *net)
{
	int rc;

	switch (wifi_get_mode(cif)) {
	case wifi_station:
		rc = wifi_validate_secret(session, cif) ? : wifi_gen_station(cif);
		break;
	case wifi_mesh:
		rc = wifi_gen_mesh(cif);
		break;
	default:
		return SR_ERR_OK;
	}

	return rc ? : wifi_gen_reload(dif, cif, net);
}

/*
 * Generate wpa_supplicant config for station mode
 */
int wifi_gen_station(struct lyd_node *cif)
{
	const char *ifname, *ssid, *secret_name, *security_mode;
	struct lyd_node *security, *secret_node, *station, *roaming, *wifi;
	const char *bssid = NULL;
	char bgscan[32] = "";
	unsigned char *secret = NULL;
	FILE *wpa_supplicant = NULL;
	char *security_str = NULL;
	const char *country;
	int rc = SR_ERR_OK;
	mode_t oldmask;

	ifname = lydx_get_cattr(cif, "name");
	wifi = lydx_get_child(cif, "wifi");
	if (!wifi)
		return SR_ERR_OK;

	station = lydx_get_child(wifi, "station");
	if (!station) {
		/* No mode configured, nothing for wpa_supplicant to do */
		erasef(WPA_SUPPLICANT_CONF, ifname);
		return SR_ERR_OK;
	}

	ssid = lydx_get_cattr(station, "ssid");
	bssid = lydx_get_cattr(station, "peer-bssid");
	roaming = lydx_get_child(station, "roaming");
	if (!bssid && lydx_is_enabled(roaming, "enabled"))
		snprintf(bgscan, sizeof(bgscan), "simple:30:%s:600",
			 lydx_get_cattr(roaming, "signal-threshold"));
	security = lydx_get_child(station, "security");
	security_mode = lydx_get_cattr(security, "mode");
	secret_name = lydx_get_cattr(security, "secret");

	country = lydx_get_cattr(lydx_get_xpathf(cif, "/ietf-hardware:hardware/infix-hardware:wifi"),
				 "country-code");

	if (secret_name && strcmp(security_mode, "disabled") != 0) {
		const char *b64;

		secret_node = lydx_get_xpathf(cif,
			"../../keystore/symmetric-keys/symmetric-key[name='%s']",
			secret_name);
		b64 = lydx_get_cattr(secret_node, "cleartext-symmetric-key");
		if (b64)
			secret = base64_decode((const unsigned char *)b64, strlen(b64), NULL);
	}

	oldmask = umask(0077);
	wpa_supplicant = fopenf("w", WPA_SUPPLICANT_CONF, ifname);
	if (!wpa_supplicant) {
		rc = SR_ERR_INTERNAL;
		goto out;
	}

	/* autoscan scans every 10s while unassociated, bgscan once associated */
	fprintf(wpa_supplicant,
		"ctrl_interface=/run/wpa_supplicant\n"
		"autoscan=periodic:10\n"
		"ap_scan=1\n");

	if (country)
		fprintf(wpa_supplicant, "country=%s\n", country);

	if (!strcmp(security_mode, "disabled"))
		asprintf(&security_str, "key_mgmt=NONE");
	else if (secret)
		/* ieee80211w=1: MFP capable.  WPA3-only APs, and every
		 * AP on 6 GHz, require it and are skipped as candidates
		 * without it; WPA2 APs without MFP still work. */
		asprintf(&security_str,
			 "key_mgmt=FT-SAE FT-PSK SAE WPA-PSK\n"
			 "  ieee80211w=1\n"
			 "  psk=\"%s\"", secret);

	fprintf(wpa_supplicant,
		"network={\n"
		"  bgscan=\"%s\"\n"
		"  scan_ssid=1\n"
		"  ssid=\"%s\"\n", bgscan, ssid);
	if (bssid)
		fprintf(wpa_supplicant, "  bssid=%s\n", bssid);
	fprintf(wpa_supplicant,
		"  %s\n"
		"}\n", security_str);
	free(security_str);

out:
	free(secret);
	if (wpa_supplicant)
		fclose(wpa_supplicant);
	umask(oldmask);

	return rc;
}



/*
 * Center channel for 80MHz VHT/HE operation.
 * 5GHz 80MHz channel groups and their center channels:
 *   36-48(42), 52-64(58), 100-112(106),
 *                    116-128(122), 132-144(138), 149-161(155)
 */
int wifi_center_chan_80(int ch)
{
	static const int grp[][2] = {
		{36, 42}, {52, 58}, {100, 106}, {116, 122}, {132, 138}, {149, 155}
	};
	int i;

	for (i = 0; i < 6; i++)
		if (ch >= grp[i][0] && ch < grp[i][0] + 16)
			return grp[i][1];
	return 0;
}

/*
 * Center channel for 160MHz VHT/HE operation.
 * 5GHz 160MHz groups: 36-64(50), 100-128(114)
 */
int wifi_center_chan_160(int ch)
{
	if (ch >= 36 && ch <= 64)
		return 50;
	if (ch >= 100 && ch <= 128)
		return 114;
	return 0;
}

/*
 * Convert WiFi channel number to frequency in MHz.
 * Band is determined from channel range:
 *   2.4GHz: channels 1-14
 *   5GHz:   channels 32-177
 *   6GHz:   channels 1-233 (identified by band string)
 */
static int wifi_chan_to_freq(int channel, const char *band)
{
	if (band && !strcmp(band, "6GHz"))
		return 5950 + channel * 5;

	if (channel >= 1 && channel <= 13)
		return 2407 + channel * 5;
	if (channel == 14)
		return 2484;

	/* 5GHz */
	return 5000 + channel * 5;
}

/*
 * Generate wpa_supplicant config for 802.11s mesh mode
 */
int wifi_gen_mesh(struct lyd_node *cif)
{
	const char *ifname, *mesh_id, *secret_name, *radio;
	struct lyd_node *mesh, *security, *secret_node, *radio_node, *wifi;
	const char *country, *band, *width;
	FILE *wpa_supplicant = NULL;
	unsigned char *secret = NULL;
	int rc = SR_ERR_OK;
	int channel, freq;
	mode_t oldmask;
	bool forwarding;

	ifname = lydx_get_cattr(cif, "name");
	wifi = lydx_get_child(cif, "wifi");
	if (!wifi)
		return SR_ERR_OK;

	radio = lydx_get_cattr(wifi, "radio");
	mesh = lydx_get_child(wifi, "mesh-point");
	if (!mesh)
		return SR_ERR_OK;

	mesh_id = lydx_get_cattr(mesh, "mesh-id");
	forwarding = lydx_is_enabled(mesh, "forwarding");

	security = lydx_get_child(mesh, "security");
	secret_name = lydx_get_cattr(security, "secret");

	radio_node = lydx_get_xpathf(cif,
		"/ietf-hardware:hardware/component[name='%s']/infix-hardware:wifi-radio", radio);
	country = lydx_get_cattr(lydx_get_xpathf(cif, "/ietf-hardware:hardware/infix-hardware:wifi"),
				 "country-code");
	band = lydx_get_cattr(radio_node, "band");
	width = lydx_get_cattr(radio_node, "channel-width");
	channel = atoi(lydx_get_cattr(radio_node, "channel") ? : "0");
	if (!channel && band && width && !strcmp(width, "auto")) {
		if (!strcmp(band, "2.4GHz"))
			channel = 6;
		else if (!strcmp(band, "5GHz"))
			channel = 36;
		else if (!strcmp(band, "6GHz"))
			channel = 1;
	}

	freq = wifi_chan_to_freq(channel, band);

	if (secret_name) {
		const char *b64;

		secret_node = lydx_get_xpathf(cif,
			"../../keystore/symmetric-keys/symmetric-key[name='%s']",
			secret_name);
		b64 = lydx_get_cattr(secret_node, "cleartext-symmetric-key");
		if (b64)
			secret = base64_decode((const unsigned char *)b64, strlen(b64), NULL);
	}

	oldmask = umask(0077);
	wpa_supplicant = fopenf("w", WPA_SUPPLICANT_CONF, ifname);
	if (!wpa_supplicant) {
		rc = SR_ERR_INTERNAL;
		goto out;
	}

	fprintf(wpa_supplicant, "ctrl_interface=/run/wpa_supplicant\n");
	if (country)
		fprintf(wpa_supplicant, "country=%s\n", country);

	/* Global scope only (maps to peer_link_timeout): raise the 300s
	 * default so a fixed backhaul peer is not idled out and re-peered
	 * (MESH_CLOSE, reason 55), which briefly breaks forwarding. */
	fprintf(wpa_supplicant, "mesh_max_inactivity=3600\n");

	fprintf(wpa_supplicant, "\nnetwork={\n");
	fprintf(wpa_supplicant, "  mode=5\n");
	fprintf(wpa_supplicant, "  ssid=\"%s\"\n", mesh_id);
	fprintf(wpa_supplicant, "  frequency=%d\n", freq);
	/* No pre-join scan, it can swap the primary and secondary channel */
	fprintf(wpa_supplicant, "  noscan=1\n");

	if (band && !strcmp(band, "6GHz") && (!width || !strcmp(width, "auto"))) {
		int center = wifi_center_chan_80(channel);

		fprintf(wpa_supplicant, "  ht40=1\n");
		fprintf(wpa_supplicant, "  he=1\n");
		fprintf(wpa_supplicant, "  max_oper_chwidth=1\n");
		if (center)
			fprintf(wpa_supplicant, "  vht_center_freq1=%d\n", wifi_chan_to_freq(center, band));
	} else if (width && strcmp(width, "auto")) {
		if (!strcmp(width, "20MHz")) {
			fprintf(wpa_supplicant, "  disable_ht40=1\n");
		} else if (!strcmp(width, "40MHz")) {
			fprintf(wpa_supplicant, "  ht40=1\n");
		} else if (!strcmp(width, "80MHz")) {
			int center = wifi_center_chan_80(channel);

			fprintf(wpa_supplicant, "  ht40=1\n");
			if (band && !strcmp(band, "6GHz"))
				fprintf(wpa_supplicant, "  he=1\n");
			else
				fprintf(wpa_supplicant, "  vht=1\n");
			fprintf(wpa_supplicant, "  max_oper_chwidth=1\n");
			if (center)
				fprintf(wpa_supplicant, "  vht_center_freq1=%d\n", wifi_chan_to_freq(center, band));
		} else if (!strcmp(width, "160MHz")) {
			int center = wifi_center_chan_160(channel);

			fprintf(wpa_supplicant, "  ht40=1\n");
			if (band && !strcmp(band, "6GHz"))
				fprintf(wpa_supplicant, "  he=1\n");
			else
				fprintf(wpa_supplicant, "  vht=1\n");
			fprintf(wpa_supplicant, "  max_oper_chwidth=2\n");
			if (center)
				fprintf(wpa_supplicant, "  vht_center_freq1=%d\n", wifi_chan_to_freq(center, band));
		}
	}
	fprintf(wpa_supplicant, "  mesh_fwding=%d\n", forwarding ? 1 : 0);

	fprintf(wpa_supplicant, "  key_mgmt=SAE\n");
	fprintf(wpa_supplicant, "  ieee80211w=2\n");
	if (secret)
		fprintf(wpa_supplicant, "  sae_password=\"%s\"\n", secret);

	fprintf(wpa_supplicant, "}\n");

out:
	free(secret);
	if (wpa_supplicant)
		fclose(wpa_supplicant);
	umask(oldmask);

	return rc;
}
/*
 * Get probe-timeout for a radio from sysrepo config.
 * Returns 0 if not set.
 */
static int wifi_get_probe_timeout(sr_session_ctx_t *session, const char *radio)
{
	char *timeout_str;
	int timeout = 0;

	timeout_str = srx_get_str(session,
		"/ietf-hardware:hardware/component[name='%s']/infix-hardware:wifi-radio/probe-timeout",
		radio);
	if (timeout_str) {
		timeout = atoi(timeout_str);
		free(timeout_str);
	}
	return timeout;
}

/*
 * Add WiFi virtual interface using iw
 */
int wifi_add_deps(struct lyd_node *cif)
{
	struct lyd_node *wds;
	const char *ap;
	int err;

	wds = lydx_get_descendant(lyd_child(cif), "wifi", "wds-link", NULL);
	if (!wds)
		return 0;

	ap = lydx_get_cattr(wds, "access-point");
	err = dagger_add_dep(&confd.netdag, lydx_get_cattr(cif, "name"), ap);
	if (err)
		return ERR_IFACE(cif, err, "Unable to depend on \"%s\"", ap);

	return 0;
}

/*
 * Default address for a VIF without custom-phys-address.  Every VIF
 * on a radio would otherwise inherit the radio's own address, and on
 * boards without a per-unit EEPROM that address is the vendor default,
 * shared by every unit of the model.  Derive from the chassis MAC
 * instead, numbered per radio the way hostapd numbers its BSSes.  The
 * port addresses are chassis + N in the low octets, and the chassis
 * may already be locally administered, so keep to the high octets:
 * the interface's position among those on its radio, sorted by name,
 * plus one goes in bits 2-7 of the first octet along with the locally
 * administered bit, the radio's index is added to the second.  On
 * chassis 00:53:00:c0:ff:ee, wifi0 and wifi1 on radio0 become
 * 06:53:00:c0:ff:ee and 0a:53:00:c0:ff:ee, the first interface on
 * radio1 06:54:00:c0:ff:ee.
 *
 * The position moves when an interface is added to or removed from
 * the radio, so dep_wifi_interfaces() has the others on that radio
 * recreated then.  hostapd restarts all of them anyway.
 */
static int wifi_default_addr(struct lyd_node *cif, char *buf, size_t len)
{
	const char *ifname = lydx_get_cattr(cif, "name");
	const char *radio = lydx_get_cattr(lydx_get_child(cif, "wifi"), "radio");
	const char *chassis = get_chassis_addr();
	unsigned int pos = 1, idx = 0;
	struct lyd_node *sib;
	struct ly_set *set;
	uint8_t mac[6];
	uint32_t i;

	if (!chassis || !radio)
		return -1;

	if (sscanf(chassis, "%hhx:%hhx:%hhx:%hhx:%hhx:%hhx",
		   &mac[0], &mac[1], &mac[2], &mac[3], &mac[4], &mac[5]) != 6)
		return -1;

	set = lydx_find_xpathf(cif, "/ietf-hardware:hardware/component[class='infix-hardware:wifi']/name");
	for (i = 0; set && i < set->count; i++) {
		if (strcmp(lyd_get_value(set->dnodes[i]), radio) < 0)
			idx++;
	}
	ly_set_free(set, NULL);

	LYX_LIST_FOR_EACH(lyd_child(lyd_parent(cif)), sib, "interface") {
		const char *r = lydx_get_cattr(lydx_get_child(sib, "wifi"), "radio");

		if (r && !strcmp(r, radio) &&
		    strcmp(lydx_get_cattr(sib, "name"), ifname) < 0)
			pos++;
	}

	/* Locally administered, unicast whatever the chassis says */
	mac[0] = 0x02 | ((pos & 0x3f) << 2);
	mac[1] += idx;

	snprintf(buf, len, " addr %02x:%02x:%02x:%02x:%02x:%02x",
		 mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]);
	return 0;
}

int wifi_add_iface(struct lyd_node *cif, struct dagger *net)
{
	const char *ifname, *radio;
	struct lyd_node *wifi;
	wifi_mode_t mode;
	int probe_timeout;
	char addr[32] = "";
	char custom[18];
	FILE *iw;
	int rc = SR_ERR_OK;

	ifname = lydx_get_cattr(cif, "name");
	wifi = lydx_get_child(cif, "wifi");

	if (!wifi) {
		ERROR("WiFi interface %s: no wifi container", ifname);
		return SR_ERR_INVAL_ARG;
	}

	mode = wifi_get_mode(cif);
	if (mode == wifi_wds) {
		/* A WDS link has no radio of its own, it is a port of its AP */
		const char *ap = lydx_get_cattr(lydx_get_child(wifi, "wds-link"), "access-point");

		radio = lydx_get_cattr(lydx_get_xpathf(cif, "../interface[name='%s']/wifi", ap), "radio");
	} else {
		radio = lydx_get_cattr(wifi, "radio");
	}

	iw = dagger_fopen_net_init(net, ifname, NETDAG_INIT_PRE, "wifi-iface.sh");
	if (!iw) {
		ERRNO("Failed to open dagger file for WiFi interface creation");
		return SR_ERR_INTERNAL;
	}

	probe_timeout = wifi_get_probe_timeout(net->session, radio);

	fprintf(iw, "# Generated by Infix confd - WiFi Interface Creation\n");
	fprintf(iw, "# Create %s interface %s on radio %s\n",
		mode == wifi_station ? "station" :
		mode == wifi_mesh ? "mesh" :
		mode == wifi_wds ? "wds-link" : "access point", ifname, radio);

	/* Wait for PHY if probe-timeout is set (slow USB dongles) */
	if (probe_timeout > 0) {
		fprintf(iw, "\n# Wait for PHY (USB dongle may be slow to initialize)\n");
		fprintf(iw, "timeout=%d\n", probe_timeout);
		fprintf(iw, "while [ $timeout -gt 0 ]; do\n");
		fprintf(iw, "    iw phy %s info >/dev/null 2>&1 && break\n", radio);
		fprintf(iw, "    sleep 1\n");
		fprintf(iw, "    timeout=$((timeout - 1))\n");
		fprintf(iw, "done\n");
	}

	/*
	 * If radio doesn't exist, create a dummy interface as placeholder.  This allows all
	 * downstream config (IP addresses, etc.) to work.  User must reboot when radio becomes
	 * available.
	 */
	fprintf(iw, "if ! iw phy %s info >/dev/null 2>&1; then\n", radio);
	fprintf(iw, "    logger -t wifi \"%s: radio %s not available, creating dummy placeholder\"\n", ifname, radio);
	fprintf(iw, "    ip link add %s type dummy\n", ifname);
	fprintf(iw, "    exit 0\n");
	fprintf(iw, "fi\n\n");

	/* A WDS link is created with its AP's address, see below */
	if (mode != wifi_wds && interface_get_phys_addr(cif, custom))
		wifi_default_addr(cif, addr, sizeof(addr));

	switch(mode) {
	case wifi_station: {
		struct lyd_node *station = lydx_get_child(wifi, "station");

		/* iw takes addr before 4addr, whatever its usage text says */
		fprintf(iw, "iw phy %s interface add %s type managed%s%s\n", radio, ifname,
			addr, station && lydx_is_enabled(station, "wds") ? " 4addr on" : "");
		if (!station)
			break;	/* No mode yet, the netdev is created but idle */
		wifi_gen_station(cif);
		wifi_gen_service(iw, "station", ifname, cif, true);
		break;
	}
	case wifi_wds: {
		const char *ap = lydx_get_cattr(lydx_get_child(wifi, "wds-link"), "access-point");

		/* An AP_VLAN pairs with the AP of the same MAC address, and
		 * hostapd brings it up when the station associates. */
		fprintf(iw, "iw dev %s interface add %s type __ap_vlan"
			" addr $(cat /sys/class/net/%s/address) 4addr on\n", ap, ifname, ap);
		break;
	}
	case wifi_ap:
		fprintf(iw, "iw phy %s interface add %s type __ap%s\n", radio, ifname, addr);
		break;
	case wifi_mesh:
		fprintf(iw, "iw phy %s interface add %s type mesh%s\n", radio, ifname, addr);
		wifi_gen_mesh(cif);
		wifi_gen_service(iw, "mesh", ifname, cif, false);
		break;
	default:
		ERROR("WiFi mode %d unknown", mode);
		rc = SR_ERR_INVAL_ARG;
		goto out;
	}
out:
	fclose(iw);
	return rc;
}

/*
 * Delete WiFi virtual interface using iw
 */
int wifi_del_iface(struct lyd_node *dif, struct dagger *net)
{
	const char *ifname;
	FILE *iw;

	ifname = lydx_get_cattr(dif, "name");

	iw = dagger_fopen_net_exit(net, ifname, NETDAG_EXIT_POST, "wifi-iface.sh");
	if (!iw) {
		ERRNO("Failed to open dagger file for WiFi interface deletion");
		return SR_ERR_INTERNAL;
	}

	fprintf(iw, "# Generated by Infix confd - WiFi Interface Deletion\n");

	erasef(WPA_SUPPLICANT_CONF, ifname);
	fprintf(iw, "initctl -bfq disable mesh@%s\n", ifname);
	fprintf(iw, "initctl -bfq disable station@%s\n", ifname);

	/* Still running, it adopts the recreated netdev as a station */
	fprintf(iw, "initctl -bnq stop station:%s\n", ifname);
	fprintf(iw, "initctl -bnq stop mesh:%s\n", ifname);
	fprintf(iw, "if pid=$(cat " WPA_SUPPLICANT_PID " 2>/dev/null); then\n"
		"\ttimeout 5 sh -c \"while kill -0 $pid 2>/dev/null; do sleep 0.1; done\"\n"
		"fi\n", ifname);

	/* hostapd adopts a re-added netdev of a name it still holds and
	 * turns it back into an AP, so make it forget the name first.
	 * hostapd_cli cannot talk to the global socket, wpa_cli can. */
	fprintf(iw, "wpa_cli -g /run/hostapd.global raw \"REMOVE %s\" >/dev/null 2>&1\n", ifname);
	fprintf(iw, "ip link set %s down\n", ifname);
	fprintf(iw, "iw dev %s disconnect 2>/dev/null\n", ifname);
	fprintf(iw, "iw dev %s del 2>/dev/null || ip link del %s 2>/dev/null || true\n", ifname, ifname);
	fclose(iw);

	return SR_ERR_OK;
}

#define IFACE "/ietf-interfaces:interfaces/interface"
#define RADIO "/ietf-hardware:hardware/component[name='%s']/infix-hardware:wifi-radio"

/* True if dif is a WiFi interface, cif is set to its entry in config, if any */
static bool wifi_iface(struct dep *d, struct lyd_node *dif, struct lyd_node **cif)
{
	enum iftype type;

	*cif = lydx_get_xpathf(d->config, IFACE "[name='%s']", lydx_get_cattr(dif, "name"));

	type = iftype_from_iface(dif);
	if (type == IFT_UNKNOWN)
		type = iftype_from_iface(*cif);

	return type == IFT_WIFI;
}

/* A WDS link has no radio of its own, it follows its access point */
static const char *wifi_radio(struct dep *d, const char *ifname)
{
	struct lyd_node *radio, *ap;

	radio = lydx_get_xpathf(d->config, IFACE "[name='%s']/infix-interfaces:wifi/radio", ifname);
	if (!radio) {
		ap = lydx_get_xpathf(d->config, IFACE "[name='%s']/infix-interfaces:wifi/wds-link/access-point", ifname);
		if (ap)
			radio = lydx_get_xpathf(d->config, IFACE "[name='%s']/infix-interfaces:wifi/radio",
						lyd_get_value(ap));
	}

	return radio ? lyd_get_value(radio) : NULL;
}

/*
 * A derived address is the interface's position on its radio, see
 * wifi_default_addr(), so adding or removing one moves the others.
 * Flag those without a fixed address the way a custom-phys-address
 * change is, netdag then recreates them.  A deleted interface is only
 * in the diff, so take the radio from there.
 */
static void wifi_dep_siblings(struct dep *d)
{
	struct lyd_node *difs, *dif, *cif;

	difs = lydx_get_descendant(*d->diff, "interfaces", "interface", NULL);
	LYX_LIST_FOR_EACH(difs, dif, "interface") {
		const char *ifname = lydx_get_cattr(dif, "name");
		enum lydx_op op = lydx_get_op(dif);
		struct lyd_node *radio;
		struct ly_set *ifaces;
		uint32_t i;

		if (op != LYDX_OP_CREATE && op != LYDX_OP_DELETE)
			continue;

		radio = lydx_get_descendant(lyd_child(dif), "wifi", "radio", NULL);
		if (!radio || !wifi_iface(d, dif, &cif))
			continue;

		ifaces = lydx_find_xpathf(d->config, IFACE "[infix-interfaces:wifi/radio='%s']",
					  lyd_get_value(radio));
		for (i = 0; ifaces && i < ifaces->count; i++) {
			const char *name = lydx_get_cattr(ifaces->dnodes[i], "name");
			char mac[18];

			if (!strcmp(name, ifname) || !interface_get_phys_addr(ifaces->dnodes[i], mac))
				continue;

			dep_add(d, NULL, IFACE "[name='%s']/infix-interfaces:custom-phys-address", name);
		}
		ly_set_free(ifaces, NULL);
	}
}

/*
 * A changed WiFi interface regenerates its radio.  The band steering
 * directive of a 2.4 GHz radio names the same-SSID access point on
 * another radio, so a changed access point regenerates every radio
 * that has one.
 */
static void wifi_dep_radios(struct dep *d)
{
	struct lyd_node *difs, *dif, *cif;

	difs = lydx_get_descendant(*d->diff, "interfaces", "interface", NULL);
	LYX_LIST_FOR_EACH(difs, dif, "interface") {
		struct ly_set *radios;
		const char *radio;
		uint32_t i;

		if (!wifi_iface(d, dif, &cif))
			continue;

		radio = wifi_radio(d, lydx_get_cattr(dif, "name"));
		if (!radio)
			continue;

		dep_add(d, radio, RADIO, radio);

		if (!lydx_get_descendant(lyd_child(dif), "wifi", "access-point", NULL) &&
		    !(cif && lydx_get_descendant(lyd_child(cif), "wifi", "access-point", NULL)))
			continue;

		radios = lydx_find_xpathf(d->config, IFACE "/infix-interfaces:wifi[access-point]/radio");
		for (i = 0; radios && i < radios->count; i++)
			dep_add(d, lyd_get_value(radios->dnodes[i]), RADIO, lyd_get_value(radios->dnodes[i]));
		ly_set_free(radios, NULL);
	}
}

void wifi_dep(struct dep *d)
{
	wifi_dep_siblings(d);
	wifi_dep_radios(d);
}

static void mesh_path_add(struct lyd_node *output, json_t *row)
{
	static const struct {
		const char *json;
		const char *yang;
	} nums[] = {
		{ "hop_count",    "hop-count"    },
		{ "metric",       "metric"       },
		{ "expires",      "expires"      },
		{ "path_changes", "path-changes" },
	};
	const char *dst, *hop;
	struct lyd_node *path;
	char buf[32];
	json_t *val;
	size_t i;

	dst = json_string_value(json_object_get(row, "destination"));
	if (!dst)
		return;

	if (lyd_new_list(output, NULL, "path", LYD_NEW_VAL_OUTPUT, &path, dst)) {
		ERROR("get-mesh-paths: failed adding %s", dst);
		return;
	}

	hop = json_string_value(json_object_get(row, "next_hop"));
	if (hop)
		lyd_new_term(path, NULL, "next-hop", hop, LYD_NEW_VAL_OUTPUT, NULL);

	for (i = 0; i < NELEMS(nums); i++) {
		val = json_object_get(row, nums[i].json);
		if (!json_is_integer(val))
			continue;

		snprintf(buf, sizeof(buf), "%lld", json_integer_value(val));
		lyd_new_term(path, NULL, nums[i].yang, buf, LYD_NEW_VAL_OUTPUT, NULL);
	}

	val = json_object_get(row, "active");
	if (json_is_boolean(val))
		lyd_new_term(path, NULL, "active", json_is_true(val) ? "true" : "false",
			     LYD_NEW_VAL_OUTPUT, NULL);
}

/* The get-mesh-paths action, the helper reads the table, see iw.py mpath */
static int wifi_mesh_paths(sr_session_ctx_t *session, uint32_t sub_id, const char *op_path,
			   const struct lyd_node *input, sr_event_t event, uint32_t request_id,
			   struct lyd_node *output, void *priv)
{
	struct lyd_node *iface;
	const char *ifname;
	json_t *root, *row;
	json_error_t jerr;
	size_t i;
	FILE *pp;

	if (event != SR_EV_RPC)
		return SR_ERR_OK;

	iface = lyd_parent(lyd_parent(lyd_parent(input)));
	ifname = iface ? lydx_get_cattr(iface, "name") : NULL;
	if (!ifname || !if_nametoindex(ifname))
		return rpc_failed(session, "No such mesh point");

	pp = popenf("r", "/usr/libexec/infix/iw.py mpath %s", ifname);
	if (!pp)
		return rpc_failed(session, "Failed reading mesh paths");
	root = json_loadf(pp, 0, &jerr);
	pclose(pp);
	if (!json_is_array(root)) {
		json_decref(root);
		return rpc_failed(session, "The interface has not joined a mesh");
	}

	json_array_foreach(root, i, row)
		mesh_path_add(output, row);
	json_decref(root);

	return SR_ERR_OK;
}

int wifi_rpc_init(struct confd *confd)
{
	int rc;

	if (!wifi_feature_enabled(confd, "infix-interfaces"))
		return SR_ERR_OK;

	REGISTER_RPC_TREE(confd->session, IF_XPATH "/infix-interfaces:wifi/mesh-point/get-mesh-paths",
			  wifi_mesh_paths, NULL, &confd->sub);

	return SR_ERR_OK;
fail:
	ERROR("Init wifi rpc failed: %s", sr_strerror(rc));
	return rc;
}
