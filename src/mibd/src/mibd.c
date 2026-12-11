/* SPDX-License-Identifier: BSD-3-Clause */

#include <getopt.h>
#include <signal.h>
#include <stdio.h>

#include "mibd.h"

/* Seconds the master waits for an answer, and between our attempts to reach it */
#define AGENTX_TIMEOUT 10
#define AGENTX_PING    15

int debug;

static volatile sig_atomic_t running = 1;

static void sig_cb(int signo)
{
	(void)signo;
	running = 0;
}

static int usage(int rc)
{
	fprintf(stderr,
		"Usage: mibd [-dh] [-x SOCKET]\n"
		"\n"
		"  -d         Log debug messages\n"
		"  -h         Show this help text\n"
		"  -x SOCKET  AgentX socket of the master agent\n"
		"\n"
		"Serves MIBs net-snmp has no module for from the operational\n"
		"datastore, as an AgentX sub-agent.  Read-only.\n");

	return rc;
}

int main(int argc, char *argv[])
{
	const char *sock = NULL;
	int c;

	while ((c = getopt(argc, argv, "dhx:")) != EOF) {
		switch (c) {
		case 'd':
			debug = 1;
			break;
		case 'h':
			return usage(0);
		case 'x':
			sock = optarg;
			break;
		default:
			return usage(1);
		}
	}

	openlog("mibd", LOG_PID, LOG_DAEMON);
	setlogmask(LOG_UPTO(debug ? LOG_DEBUG : LOG_NOTICE));
	snmp_enable_syslog_ident("mibd", LOG_DAEMON);

	netsnmp_ds_set_boolean(NETSNMP_DS_APPLICATION_ID, NETSNMP_DS_AGENT_ROLE, 1);
	netsnmp_ds_set_boolean(NETSNMP_DS_APPLICATION_ID, NETSNMP_DS_AGENT_NO_CONNECTION_WARNINGS, 1);
	netsnmp_ds_set_boolean(NETSNMP_DS_LIBRARY_ID, NETSNMP_DS_LIB_DONT_PERSIST_STATE, 1);
	netsnmp_ds_set_int(NETSNMP_DS_APPLICATION_ID, NETSNMP_DS_AGENT_AGENTX_TIMEOUT,
			   AGENTX_TIMEOUT * ONE_SEC);
	netsnmp_ds_set_int(NETSNMP_DS_APPLICATION_ID, NETSNMP_DS_AGENT_AGENTX_PING_INTERVAL,
			   AGENTX_PING);
	if (sock)
		netsnmp_ds_set_string(NETSNMP_DS_APPLICATION_ID, NETSNMP_DS_AGENT_X_SOCKET, sock);

	if (data_init())
		return 1;

	init_agent("mibd");
	bridge_mib_init();
	q_bridge_mib_init();
	entity_mib_init();
	init_snmp("mibd");

	signal(SIGHUP, SIG_IGN);
	signal(SIGTERM, sig_cb);
	signal(SIGINT, sig_cb);

	NOTE("started");
	while (running)
		agent_check_and_process(1);

	snmp_shutdown("mibd");
	data_exit();

	return 0;
}
