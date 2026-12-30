AC_PREREQ(2.61)
AC_INIT([reachd], [1.0.0], [https://github.com/kernelkit/infix/issues])
AM_INIT_AUTOMAKE(1.11 foreign subdir-objects)
AM_SILENT_RULES(yes)

AC_CONFIG_FILES([
	Makefile
])

AC_PROG_CC
AC_PROG_INSTALL

PKG_PROG_PKG_CONFIG

PKG_CHECK_MODULES([libite],     [libite     >= 2.6.1])
PKG_CHECK_MODULES([libconfuse], [libconfuse >= 3.0])
PKG_CHECK_MODULES([jansson],    [jansson    >= 2.0])

AC_CHECK_HEADER([ev.h],
    [saved_LIBS="$LIBS"
     AC_CHECK_LIB([ev], [ev_loop_new],
        [EV_LIBS="-lev"],
        [AC_MSG_ERROR("libev not found")])
     LIBS="$saved_LIBS"],
    [AC_MSG_ERROR("ev.h not found")]
)
AC_SUBST([EV_LIBS])

AC_OUTPUT
