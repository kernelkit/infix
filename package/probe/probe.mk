PROBE_VERSION = 1.0
PROBE_SITE_METHOD = local
PROBE_SITE = $(BR2_EXTERNAL_INFIX_PATH)/src/probe
PROBE_LICENSE = GPL-2.0
PROBE_LICENSE_FILES = COPYING
PROBE_DEPENDENCIES = host-python3 python3 host-python-poetry-core
PROBE_SETUP_TYPE = pep517 # poetry

define PROBE_INSTALL_INITD
	$(INSTALL) -D -m 0755 $(@D)/00-probe \
		$(TARGET_DIR)/usr/libexec/infix/init.d/00-probe
endef
PROBE_POST_INSTALL_TARGET_HOOKS += PROBE_INSTALL_INITD

$(eval $(python-package))
