DISTCLEANFILES      = *~ *.d

sbin_PROGRAMS       = mibd
mibd_SOURCES        = src/mibd.c src/mibd.h src/table.c src/data.c
mibd_SOURCES       += src/bridge.c src/bridge.h src/bridge-mib.c src/q-bridge-mib.c
mibd_SOURCES       += src/entity-mib.c
mibd_CPPFLAGS       = -D_DEFAULT_SOURCE -D_GNU_SOURCE -I$(srcdir)/src
mibd_CFLAGS         = -W -Wall -Wextra
mibd_CFLAGS        += $(libyang_CFLAGS) $(sysrepo_CFLAGS)
mibd_CFLAGS        += $(libsrx_CFLAGS) $(libite_CFLAGS) $(netsnmp_CFLAGS)
mibd_LDADD          = $(libyang_LIBS) $(sysrepo_LIBS)
mibd_LDADD         += $(libsrx_LIBS) $(libite_LIBS) $(netsnmp_LIBS)
