pkglibexec_SCRIPTS = bareboxcfg check-config gen-config gen-hostname gen-interfaces gen-motd \
		     gen-hardware gen-version mstpd-wait-online wait-dad wait-interface
if PPPOE
pkglibexec_PROGRAMS = pppmon
pppmon_SOURCES     = pppmon.c
pppmon_CFLAGS      = $(libite_CFLAGS)
pppmon_LDADD       = $(libite_LIBS)
endif
sbin_SCRIPTS       = dagger migrate firewall
