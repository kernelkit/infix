################################################################################
#
# reachd
#
################################################################################

REACHD_VERSION = 1.0.0
REACHD_SITE_METHOD = local
REACHD_SITE = $(BR2_EXTERNAL_INFIX_PATH)/src/reachd
REACHD_LICENSE = BSD-3-Clause
REACHD_LICENSE_FILES = LICENSE
REACHD_REDISTRIBUTE = NO
REACHD_DEPENDENCIES = host-pkgconf jansson libconfuse libev libite
REACHD_AUTORECONF = YES

REACHD_CONF_ENV = CFLAGS="$(INFIX_CFLAGS)"

REACHD_CONF_OPTS = --prefix= --disable-silent-rules

define REACHD_INSTALL_EXTRA
	cp $(REACHD_PKGDIR)/reachd.conf $(FINIT_D)/available/reachd.conf
endef

REACHD_TARGET_FINALIZE_HOOKS += REACHD_INSTALL_EXTRA

$(eval $(autotools-package))
