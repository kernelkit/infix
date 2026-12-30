DISTCLEANFILES      = *~ *.d

sbin_PROGRAMS       = reachd
reachd_SOURCES      = src/reachd.c src/reachd.h src/alarm.c src/config.c src/gateway.c
reachd_CPPFLAGS     = -D_DEFAULT_SOURCE -D_GNU_SOURCE -I$(srcdir)/src
reachd_CFLAGS       = -W -Wall -Wextra
reachd_CFLAGS      += $(libite_CFLAGS) $(libconfuse_CFLAGS) $(jansson_CFLAGS)
reachd_LDADD        = $(libite_LIBS) $(libconfuse_LIBS) $(jansson_LIBS) $(EV_LIBS)
