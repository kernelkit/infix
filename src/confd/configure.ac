AC_PREREQ(2.61)
# confd version is same as system YANG model version, step on breaking changes
AC_INIT([confd], [1.15], [https://github.com/kernelkit/infix/issues])
AM_INIT_AUTOMAKE(1.11 foreign subdir-objects)
AM_SILENT_RULES(yes)

AC_CONFIG_FILES([
	Makefile
	bin/Makefile
	bin/gen-version
	share/Makefile
	share/factory.d/Makefile
	share/failure.d/Makefile
	share/test.d/Makefile
	share/migrate/Makefile
	share/migrate/1.0/Makefile
	share/migrate/1.1/Makefile
	share/migrate/1.2/Makefile
	share/migrate/1.3/Makefile
	share/migrate/1.4/Makefile
	share/migrate/1.5/Makefile
	share/migrate/1.6/Makefile
	share/migrate/1.7/Makefile
	share/migrate/1.8/Makefile
	share/migrate/1.9/Makefile
	share/migrate/1.10/Makefile
	share/migrate/1.11/Makefile
	share/migrate/1.12/Makefile
	share/migrate/1.13/Makefile
	share/migrate/1.14/Makefile
	share/migrate/1.15/Makefile
	yang/Makefile
	yang/confd/Makefile
	yang/test-mode/Makefile
	src/Makefile
])

AC_PROG_CC
AC_PROG_INSTALL
LT_INIT

AC_CONFIG_LIBOBJ_DIR(lib)
AC_REPLACE_FUNCS(vasprintf)
AC_REPLACE_FUNCS(asprintf)

#
# Check feature flags
#
AC_ARG_ENABLE(containers,
        AS_HELP_STRING([--enable-containers], [Enable support for containers]),,[
	enable_containers=no])

AC_ARG_ENABLE(frr,
        AS_HELP_STRING([--enable-frr], [Enable dynamic routing (OSPF, RIP, BFD) with FRR]),,[
	enable_frr=no])

AC_ARG_ENABLE(wifi,
        AS_HELP_STRING([--enable-wifi], [Enable support for Wi-Fi]),,[
	enable_wifi=no])

AC_ARG_ENABLE(gps,
        AS_HELP_STRING([--enable-gps], [Enable support for GPS receivers]),,[
	enable_gps=no])

AC_ARG_ENABLE(pppoe,
        AS_HELP_STRING([--enable-pppoe], [Enable support for the PPPoE client]),,[
	enable_pppoe=no])

AC_ARG_ENABLE(console,
        AS_HELP_STRING([--enable-console], [Enable support for web console (ttyd)]),,[
	enable_console=no])

AC_ARG_ENABLE(netbrowse,
        AS_HELP_STRING([--enable-netbrowse], [Enable support for mDNS network browser]),,[
	enable_netbrowse=no])

AC_ARG_ENABLE(webui,
        AS_HELP_STRING([--enable-webui], [Enable support for web management interface]),,[
	enable_webui=no])

AC_ARG_ENABLE(snmp,
        AS_HELP_STRING([--enable-snmp], [Enable support for the SNMP agent]),,[
	enable_snmp=no])

AC_ARG_ENABLE(netconf-subsystem,
        AS_HELP_STRING([--enable-netconf-subsystem], [NETCONF is an OpenSSH subsystem, not netopeer2 with libssh]),,[
	enable_netconf_subsystem=no])

AC_ARG_WITH(login-shell,
        AS_HELP_STRING([--with-login-shell=shell], [Login shell for new users, default: /bin/false]),
	[login_shell=$withval], [login_shell=yes])

AC_ARG_WITH(crypt,
        AS_HELP_STRING([--with-crypt=crypt], [Default crypt for $0$cleartext, default: yescrypt]),
	[crypt=$withval], [crypt="yescrypt"])

AS_IF([test "x$enable_containers" = "xyes"], [
        AC_DEFINE(CONTAINERS, 1, [Built with container support])])

AS_IF([test "x$enable_frr" = "xyes"], [
        AC_DEFINE(HAVE_FRR, 1, [Built with FRR dynamic routing support])])

AS_IF([test "x$enable_wifi" = "xyes"], [
        AC_DEFINE(HAVE_WIFI, 1, [Built with Wi-Fi support])])

AS_IF([test "x$enable_gps" = "xyes"], [
        AC_DEFINE(HAVE_GPS, 1, [Built with GPS receiver support])])

AS_IF([test "x$enable_pppoe" = "xyes"], [
        AC_DEFINE(HAVE_PPPOE, 1, [Built with PPPoE client support])])

AS_IF([test "x$enable_console" = "xyes"], [
        AC_DEFINE(HAVE_CONSOLE, 1, [Built with web console (ttyd) support])])

AS_IF([test "x$enable_netbrowse" = "xyes"], [
        AC_DEFINE(HAVE_NETBROWSE, 1, [Built with mDNS network browser support])])

AS_IF([test "x$enable_webui" = "xyes"], [
        AC_DEFINE(HAVE_WEBUI, 1, [Built with web management interface support])])

AS_IF([test "x$enable_snmp" = "xyes"], [
        AC_DEFINE(HAVE_SNMP, 1, [Built with SNMP agent support])])

AS_IF([test "x$enable_netconf_subsystem" = "xyes"], [
        AC_DEFINE(HAVE_NETCONF_SUBSYSTEM, 1, [NETCONF is served by OpenSSH, not netopeer2 with libssh])])

AS_IF([test "x$with_login_shell" != "xno"], [
	AS_IF([test "x$login_shell" = "xyes"], [login_shell=/bin/false])
	AC_DEFINE_UNQUOTED(LOGIN_SHELL, "$login_shell", [Default: /bin/false])],[
	AC_DEFINE_UNQUOTED(LOGIN_SHELL, "/bin/false")])

AS_IF([test "x$with_crypt" != "xno"], [
	AS_IF([test "x$crypt" = "xyes"], [crypt=yescrypt])
	AC_DEFINE_UNQUOTED(DEFAULT_CRYPT, "$crypt", [Default: yescrypt])],[
	AC_DEFINE_UNQUOTED(DEFAULT_CRYPT, "yescrypt")])

# Check for pkg-config first, warn if it's not installed
PKG_PROG_PKG_CONFIG

PKG_CHECK_MODULES([crypt],   [libxcrypt >= 4.4.27])
PKG_CHECK_MODULES([glib],    [glib-2.0 >= 2.50 gio-2.0 gio-unix-2.0])
PKG_CHECK_MODULES([jansson], [jansson >= 2.0.0])
PKG_CHECK_MODULES([libite],  [libite >= 2.6.1])
PKG_CHECK_MODULES([sysrepo], [sysrepo >= 4.2.10])
PKG_CHECK_MODULES([libyang], [libyang >= 4.2.2])
PKG_CHECK_MODULES([libsrx],  [libsrx >= 1.0.0])
PKG_CHECK_MODULES([libsyslog], [libsyslog >= 2.7.0])
PKG_CHECK_MODULES([libcrypto], [libcrypto])
PKG_CHECK_MODULES([libwdog], [libwdog >= 4.0])

AC_CHECK_HEADER([ev.h],
    [saved_LIBS="$LIBS"
     AC_CHECK_LIB([ev], [ev_loop_new],
        [EV_LIBS="-lev"],
        [AC_MSG_ERROR("libev not found")])
     LIBS="$saved_LIBS"],
    [AC_MSG_ERROR("ev.h not found")])
AC_SUBST([EV_LIBS])

# Control build with automake flags
AM_CONDITIONAL(CONTAINERS,   [test "x$enable_containers" != "xno"])
AM_CONDITIONAL(PPPOE,        [test "x$enable_pppoe" != "xno"])
AM_CONDITIONAL(SNMP,         [test "x$enable_snmp" != "xno"])
AM_CONDITIONAL(NETCONF_SUBSYSTEM, [test "x$enable_netconf_subsystem" != "xno"])

# Plugin installation path for sysrepo-plugind
PKG_CHECK_VAR([srpdplugindir], [sysrepo], [SRPD_PLUGINS_PATH])
AC_SUBST(srpdplugindir)

test "x$prefix" = xNONE && prefix=$ac_default_prefix
test "x$exec_prefix" = xNONE && exec_prefix='${prefix}'

DATAROOTDIR=`eval echo $datarootdir`
DATAROOTDIR=`eval echo $DATAROOTDIR`
AC_SUBST(DATAROOTDIR)

YANGDIR=`eval echo $datarootdir/yang/modules`
AC_SUBST(YANGDIR)

LIBDIR=`eval echo $libdir`
LIBDIR=`eval echo $LIBDIR`
AC_SUBST(LIBDIR)

LOCALSTATEDIR=`eval echo $localstatedir`
LOCALSTATEDIR=`eval echo $LOCALSTATEDIR`
AC_SUBST(LOCALSTATEDIR)

RUNSTATEDIR=`eval echo $runstatedir`
RUNSTATEDIR=`eval echo $RUNSTATEDIR`
AC_SUBST(RUNSTATEDIR)

SYSCONFDIR=`eval echo $sysconfdir`
SYSCONFDIR=`eval echo $SYSCONFDIR`
AC_SUBST(SYSCONFDIR)

AC_OUTPUT

cat <<EOF

------------------ Summary ------------------
 $PACKAGE_NAME version $PACKAGE_VERSION
  Prefix................: $prefix
  Exec prefix...........: $eprefix
  Sysconfdir............: `eval echo $sysconfdir`
  Localstatedir.........: `eval echo $localstatedir`
  Default fstab.........: `eval echo $fstab`
  System environment....: ${sysconfig_path:-${sysconfig}}
  C Compiler............: $CC $CFLAGS $CPPFLAGS $LDFLAGS $LIBS
  Linker................: $LD $LLDP_LDFLAGS $LLDP_BIN_LDFLAGS $LDFLAGS $LIBS

Optional features:
  Container support ....: $enable_containers
  FRR routing support ..: $enable_frr
  Wi-Fi support ........: $enable_wifi
  GPS support ..........: $enable_gps
  PPPoE client .........: $enable_pppoe
  SNMP support .........: $enable_snmp
  Login shell ..........: $login_shell
  Default crypt algo ...: $crypt

------------- Compiler version --------------
$($CC --version || true)
-------------- Linker version ---------------
$($LD --version || true)
---------------------------------------------

Check the above options and compile with:
 ${MAKE-make}

EOF
