DISTCLEANFILES   = *~ *.d
ACLOCAL_AMFLAGS  = -I m4

bin_PROGRAMS     = copy diag erase files rename

# Bash completion
bashcompdir      = $(datadir)/bash-completion/completions
dist_bashcomp_DATA = bash_completion.d/copy bash_completion.d/erase \
                     bash_completion.d/rename bash_completion.d/rpc \
                     bash_completion.d/show

copy_SOURCES     = copy.c session.c session.h util.c util.h
copy_CPPFLAGS    = -D_DEFAULT_SOURCE -D_GNU_SOURCE
copy_CFLAGS      = -W -Wall -Wextra
copy_CFLAGS     += $(libite_CFLAGS) $(libyang_CFLAGS) $(sysrepo_CFLAGS) $(libsrx_CFLAGS)
copy_LDADD       = $(libite_LIBS)   $(libyang_LIBS)   $(sysrepo_LIBS)   $(libsrx_LIBS)

diag_SOURCES     = diag.c session.c session.h util.c util.h
diag_CPPFLAGS    = -D_DEFAULT_SOURCE -D_GNU_SOURCE
diag_CFLAGS      = -W -Wall -Wextra
diag_CFLAGS     += $(libite_CFLAGS) $(libyang_CFLAGS) $(sysrepo_CFLAGS) $(libsrx_CFLAGS)
diag_LDADD       = $(libite_LIBS)   $(libyang_LIBS)   $(sysrepo_LIBS)   $(libsrx_LIBS)

erase_SOURCES    = erase.c util.c util.h
erase_CPPFLAGS   = -D_DEFAULT_SOURCE -D_GNU_SOURCE
erase_CFLAGS     = -W -Wall -Wextra
erase_CFLAGS    += $(libite_CFLAGS) $(sysrepo_CFLAGS)
erase_LDADD      = $(libite_LIBS)   $(sysrepo_LIBS)

rename_SOURCES   = rename.c util.c util.h
rename_CPPFLAGS  = -D_DEFAULT_SOURCE -D_GNU_SOURCE
rename_CFLAGS    = -W -Wall -Wextra
rename_CFLAGS   += $(libite_CFLAGS) $(sysrepo_CFLAGS)
rename_LDADD     = $(libite_LIBS)   $(sysrepo_LIBS)

files_SOURCES    = files.c util.c util.h
files_CPPFLAGS   = -D_DEFAULT_SOURCE -D_GNU_SOURCE
files_CFLAGS     = -W -Wall -Wextra
files_CFLAGS    += $(libite_CFLAGS) $(sysrepo_CFLAGS)
files_LDADD      = $(libite_LIBS)   $(sysrepo_LIBS)

# One program under several names
install-exec-hook:
	cd $(DESTDIR)$(bindir) && $(LN_S) -f copy$(EXEEXT) rpc$(EXEEXT)
	cd $(DESTDIR)$(bindir) && for cmd in ping traceroute capture; do \
		$(LN_S) -f diag$(EXEEXT) diag-$$cmd$(EXEEXT); \
	done
