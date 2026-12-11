################################################################################
#
# mibd
#
################################################################################

MIBD_VERSION = 1.0.0
MIBD_SITE_METHOD = local
MIBD_SITE = $(BR2_EXTERNAL_INFIX_PATH)/src/mibd
MIBD_LICENSE = BSD-3-Clause
MIBD_LICENSE_FILES = LICENSE
MIBD_REDISTRIBUTE = NO
MIBD_DEPENDENCIES = netsnmp sysrepo libyang libsrx libite
MIBD_AUTORECONF = YES

MIBD_CONF_ENV = CFLAGS="$(INFIX_CFLAGS)"

MIBD_CONF_OPTS = --prefix= --disable-silent-rules

define MIBD_INSTALL_EXTRA
	cp $(MIBD_PKGDIR)/mibd.conf $(FINIT_D)/available/mibd.conf
endef

MIBD_TARGET_FINALIZE_HOOKS += MIBD_INSTALL_EXTRA

$(eval $(autotools-package))
