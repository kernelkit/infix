AC_PREREQ(2.61)
AC_INIT([mibd], [1.0.0], [https://github.com/kernelkit/infix/issues])
AM_INIT_AUTOMAKE(1.11 foreign subdir-objects)
AM_SILENT_RULES(yes)

AC_CONFIG_FILES([
	Makefile
])

AC_PROG_CC
AC_PROG_INSTALL

PKG_PROG_PKG_CONFIG

PKG_CHECK_MODULES([libite],  [libite        >= 2.6.1])
PKG_CHECK_MODULES([libyang], [libyang       >= 2.1.80])
PKG_CHECK_MODULES([sysrepo], [sysrepo       >= 2.2.36])
PKG_CHECK_MODULES([libsrx],  [libsrx        >= 1.0.0])
PKG_CHECK_MODULES([netsnmp], [netsnmp-agent >= 5.9])

AC_OUTPUT
