AM_CPPFLAGS             = -D_DEFAULT_SOURCE -D_XOPEN_SOURCE -D_GNU_SOURCE -DYANG_PATH_=\"$(YANGDIR)\"
AM_CPPFLAGS            +=  -DCONFD_VERSION=\"$(PACKAGE_VERSION)\"
CLEANFILES              = $(rauc_installer_sources)
plugindir               = $(srpdplugindir)
plugin_LTLIBRARIES      = confd-plugin.la

sbin_PROGRAMS           = confd
check_PROGRAMS          = base64-test shquote-test
TESTS                   = $(check_PROGRAMS)

confd_CFLAGS            = $(sysrepo_CFLAGS) $(libyang_CFLAGS) $(jansson_CFLAGS) $(libite_CFLAGS) $(libsrx_CFLAGS) $(libwdog_CFLAGS)
confd_LDADD             = $(sysrepo_LIBS)   $(libyang_LIBS)   $(jansson_LIBS)   $(libite_LIBS)   $(libsrx_LIBS) $(libwdog_LIBS) $(EV_LIBS) -ldl
confd_SOURCES           = main.c

base64_test_SOURCES     = base64-test.c
shquote_test_SOURCES    = shquote-test.c

confd_plugin_la_LDFLAGS = -module -avoid-version -shared

confd_plugin_la_CFLAGS  =			\
	$(crypt_CFLAGS)				\
	$(glib_CFLAGS)				\
	$(jansson_CFLAGS)			\
	$(libite_CFLAGS)			\
	$(libcrypto_CFLAGS)			\
	$(sysrepo_CFLAGS)			\
	$(libsrx_CFLAGS)			\
	$(libsyslog_CFLAGS)			\
	$(CFLAGS)

confd_plugin_la_LIBADD  =			\
	$(crypt_LIBS)				\
	$(glib_LIBS)				\
	$(jansson_LIBS)				\
	$(libite_LIBS)				\
	$(libcrypto_LIBS)			\
	$(sysrepo_LIBS)				\
	$(libsrx_LIBS)				\
	$(libsyslog_LIBS)			\
	$(EV_LIBS)

confd_plugin_la_SOURCES =			\
	base64.c		base64.h	\
	shquote.c				\
	core.c			core.h		\
	dep.c					\
	dagger.c		dagger.h	\
	interfaces.c interfaces.h		\
	  ieee802-ethernet-interface.c		\
	  ip.c					\
	  if-bridge.c				\
	  if-lag.c				\
	  if-bridge-mcd.c			\
	  if-bridge-port.c			\
	  if-veth.c				\
	  if-vlan.c				\
	  if-gre.c				\
	  if-vxlan.c				\
	  if-qos.c				\
	  if-wifi.c				\
          if-wireguard.c			\
	  if-modem.c				\
	  modem.c				\
	keystore.c				\
	system.c				\
	support.c				\
	locate.c				\
	diagnostics.c				\
	diagnostics.h				\
	diag-reachability.c			\
	diag-path.c				\
	diag-lookup.c				\
	diag-scan.c				\
	diag-capture.c				\
	schedule.c				\
	ntp.c					\
	ptp.c					\
	syslog.c				\
	alarm.c					\
	factory-default.c			\
	routing.c				\
	dhcp-common.c				\
	dhcp-client.c				\
	dhcpv6-client.c				\
	dhcp-relay.c				\
	dhcp-server.c				\
	factory.c				\
	firewall.c				\
	meta.c					\
	services.c				\
	system-software.c 			\
	hardware.c		hardware.h	\
	  hw-usb.c				\
	  hw-wifi-ap.c				\
	  hw-wifi.c				\
	  hw-modem.c				\
	  hw-gps.c

if CONTAINERS
confd_plugin_la_SOURCES += containers.c ctrnet.c ctrnet.h
endif

if PPPOE
confd_plugin_la_SOURCES += if-ppp.c
endif

if SNMP
confd_plugin_la_SOURCES += snmp.c
endif

rauc_installer_sources = 			\
	rauc-installer.c rauc-installer.h

BUILT_SOURCES = $(rauc_installer_sources)
EXTRA_DIST    = de.pengutronix.rauc.Installer.xml

$(rauc_installer_sources): de.pengutronix.rauc.Installer.xml
	$(AM_V_GEN) gdbus-codegen				\
		--generate-c-code rauc-installer		\
		--c-generate-autocleanup all			\
		--c-namespace Rauc				\
		--interface-prefix de.pengutronix.rauc.		\
		$<

nodist_confd_plugin_la_SOURCES = $(rauc_installer_sources)
