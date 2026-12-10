################################################################################
#
# confd
#
################################################################################

CONFD_VERSION = 1.8
CONFD_SITE_METHOD = local
CONFD_SITE = $(BR2_EXTERNAL_INFIX_PATH)/src/confd
CONFD_LICENSE = BSD-3-Clause
CONFD_LICENSE_FILES = LICENSE
CONFD_REDISTRIBUTE = NO
CONFD_DEPENDENCIES = host-sysrepo sysrepo rousette netopeer2 jansson libite sysrepo libsrx libglib2 libev sysklogd watchdogd
CONFD_AUTORECONF = YES
CONFD_CONF_OPTS += --disable-silent-rules --with-crypt=$(BR2_PACKAGE_CONFD_DEFAULT_CRYPT)
CONFD_SYSREPO_SHM_PREFIX = sr_buildroot$(subst /,_,$(CONFIG_DIR))_confd

define CONFD_CONF_ENV
	CFLAGS="$(INFIX_CFLAGS)"
endef

ifeq ($(BR2_PACKAGE_PODMAN),y)
CONFD_CONF_OPTS += --enable-containers
else
CONFD_CONF_OPTS += --disable-containers
endif

ifeq ($(BR2_PACKAGE_FRR),y)
CONFD_CONF_OPTS += --enable-frr
else
CONFD_CONF_OPTS += --disable-frr
endif

ifeq ($(BR2_PACKAGE_FEATURE_WIFI),y)
CONFD_CONF_OPTS += --enable-wifi
else
CONFD_CONF_OPTS += --disable-wifi
endif
ifeq ($(BR2_PACKAGE_FEATURE_GPS),y)
CONFD_CONF_OPTS += --enable-gps
else
CONFD_CONF_OPTS += --disable-gps
endif
ifeq ($(BR2_PACKAGE_FEATURE_PPPOE),y)
CONFD_CONF_OPTS += --enable-pppoe
else
CONFD_CONF_OPTS += --disable-pppoe
endif
ifeq ($(BR2_PACKAGE_TTYD),y)
CONFD_CONF_OPTS += --enable-console
else
CONFD_CONF_OPTS += --disable-console
endif
ifeq ($(BR2_PACKAGE_NETBROWSE),y)
CONFD_CONF_OPTS += --enable-netbrowse
else
CONFD_CONF_OPTS += --disable-netbrowse
endif
ifeq ($(BR2_PACKAGE_WEBUI),y)
CONFD_CONF_OPTS += --enable-webui
else
CONFD_CONF_OPTS += --disable-webui
endif
ifeq ($(BR2_PACKAGE_NETSNMP),y)
CONFD_CONF_OPTS += --enable-snmp
else
CONFD_CONF_OPTS += --disable-snmp
endif
ifeq ($(BR2_PACKAGE_LIBNETCONF2_SSH_SUBSYSTEM),y)
CONFD_CONF_OPTS += --enable-netconf-subsystem
else
CONFD_CONF_OPTS += --disable-netconf-subsystem
endif
define CONFD_INSTALL_EXTRA
	for fn in confd.conf crond.conf netconf.conf rcd.conf resolvconf.conf; do \
		cp $(CONFD_PKGDIR)/$$fn  $(FINIT_D)/available/; \
	done
	for fn in confd.conf rcd.conf resolvconf.conf; do \
		ln -sf ../available/$$fn $(FINIT_D)/enabled/$$fn; \
	done
	cp $(CONFD_PKGDIR)/tmpfiles.conf $(TARGET_DIR)/etc/tmpfiles.d/confd.conf
	mkdir -p $(TARGET_DIR)/etc/avahi/services
	cp $(CONFD_PKGDIR)/netconf.service $(TARGET_DIR)/etc/avahi/services/
endef

# NETCONF as an OpenSSH subsystem: sshd runs the libnetconf2 helper, which
# connects to the UNIX socket netopeer2-server listens on.
ifeq ($(BR2_PACKAGE_LIBNETCONF2_SSH_SUBSYSTEM),y)
define CONFD_INSTALL_NETCONF_SUBSYSTEM
	$(SED) 's|-v 1 \\|-v 1 -U /run/netconf.sock \\|' $(FINIT_D)/available/netconf.conf
	mkdir -p $(TARGET_DIR)/etc/ssh/sshd_config.d
	cp $(CONFD_PKGDIR)/sshd-netconf.conf $(TARGET_DIR)/etc/ssh/sshd_config.d/netconf.conf
endef
else
define CONFD_INSTALL_NETCONF_SERVER
	cp $(CONFD_PKGDIR)/netopeer2.pam $(TARGET_DIR)/etc/pam.d/netopeer2.conf
endef
define CONFD_INSTALL_YANG_MODULES_NETCONF_SERVER
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/netconf-server.inc
endef
endif

NETOPEER2_SEARCHPATH=$(TARGET_DIR)/usr/share/yang/modules/netopeer2/
SYSREPO_SEARCHPATH=$(TARGET_DIR)/usr/share/yang/modules/sysrepo/
LIBNETCONF2_SEARCHPATH=$(TARGET_DIR)/usr/share/yang/modules/libnetconf2/
CONFD_SEARCHPATH=$(TARGET_DIR)/usr/share/yang/modules/confd/
TEST_MODE_SEARCHPATH=$(TARGET_DIR)/usr/share/yang/modules/test-mode/
ROUSETTE_SEARCHPATH=$(TARGET_DIR)/usr/share/yang/modules/rousette/
COMMON_SYSREPO_ENV = \
	SYSREPO_SHM_PREFIX=$(CONFD_SYSREPO_SHM_PREFIX) \
	SYSREPOCTL_EXECUTABLE="$(HOST_DIR)/bin/sysrepoctl" \
	SYSREPOCFG_EXECUTABLE="$(HOST_DIR)/bin/sysrepocfg" \
	SEARCH_PATH="$(NETOPEER2_SEARCHPATH) $(SYSREPO_SEARCHPATH) $(LIBNETCONF2_SEARCHPATH) $(TEST_MODE_SEARCHPATH) $(CONFD_SEARCHPATH) $(ROUSETTE_SEARCHPATH)"


define CONFD_INSTALL_YANG_MODULES
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/sysrepo.inc
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/libnetconf2.inc
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/netopeer2.inc
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/rousette.inc
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/test-mode.inc
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/confd.inc
endef

ifeq ($(BR2_PACKAGE_PODMAN),y)
define CONFD_INSTALL_YANG_MODULES_CONTAINERS
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/containers.inc
endef
endif
ifeq ($(BR2_PACKAGE_PODMAN),y)
define CONFD_INSTALL_CONTAINERS
	$(INSTALL) -D -m 0755 $(CONFD_PKGDIR)/container $(TARGET_DIR)/usr/sbin/container
	$(INSTALL) -D -m 0644 $(CONFD_PKGDIR)/container@.conf $(FINIT_D)/available/container@.conf
endef
endif
ifeq ($(BR2_PACKAGE_FRR),y)
define CONFD_INSTALL_YANG_MODULES_FRR
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/frr.inc
endef
endif
ifeq ($(BR2_PACKAGE_PPPD),y)
define CONFD_INSTALL_PPP
	$(INSTALL) -D -m 0644 $(CONFD_PKGDIR)/ppp/modules.conf $(TARGET_DIR)/etc/modules-load.d/ppp.conf
	for script in ip-up ip-down; do \
		$(INSTALL) -D -m 0755 $(CONFD_PKGDIR)/ppp/$$script $(TARGET_DIR)/etc/ppp/$$script; \
	done
endef
endif
ifeq ($(BR2_PACKAGE_FEATURE_PPPOE),y)
define CONFD_INSTALL_PPPOE
	$(INSTALL) -D -m 0644 $(CONFD_PKGDIR)/ppp/pppd@.conf $(FINIT_D)/available/pppd@.conf
	$(INSTALL) -D -m 0644 $(CONFD_PKGDIR)/ppp/pppoe.conf $(TARGET_DIR)/etc/modules-load.d/pppoe.conf
	$(INSTALL) -d -m 0755 $(TARGET_DIR)/etc/ppp/peers
endef
define CONFD_INSTALL_YANG_MODULES_PPP
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/ppp.inc
endef
endif
ifeq ($(BR2_PACKAGE_FEATURE_WIFI),y)
define CONFD_INSTALL_YANG_MODULES_WIFI
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/wifi.inc
endef
endif
ifeq ($(BR2_PACKAGE_FEATURE_GPS),y)
define CONFD_INSTALL_YANG_MODULES_GPS
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/gps.inc
endef
endif
ifeq ($(BR2_PACKAGE_WEBUI),y)
define CONFD_INSTALL_YANG_MODULES_WEBUI
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/web.inc
endef
endif
ifeq ($(BR2_PACKAGE_NETSNMP),y)
define CONFD_INSTALL_YANG_MODULES_SNMP
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/snmp.inc
endef
endif
ifeq ($(BR2_PACKAGE_FEATURE_MODEM),y)
define CONFD_INSTALL_YANG_MODULES_MODEM
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/modem.inc
endef
endif
ifeq ($(BR2_PACKAGE_FEATURE_TSN),y)
define CONFD_INSTALL_YANG_MODULES_TSN
	$(COMMON_SYSREPO_ENV) \
	$(BR2_EXTERNAL_INFIX_PATH)/utils/srload $(@D)/yang/tsn.inc
endef
endif

# Installed modules and their enabled features, for check-config
define CONFD_INSTALL_MODULES_LIST
	$(COMMON_SYSREPO_ENV) $(HOST_DIR)/bin/sysrepoctl -l \
		| awk -F'|' 'NF >= 7 && $$3 ~ /I/ { gsub(/ /, "", $$1); gsub(/ /, "", $$2); \
			gsub(/^ +| +$$/, "", $$7); print $$1 "@" $$2, $$7 }' \
		> $(TARGET_DIR)/usr/share/confd/modules.list
endef

# PER_PACKAGE_DIR
# Since the last package in the dependency chain that runs sysrepoctl is confd, we need to
# manually copy the *real* content here from host-sysrepo.
ifeq ($(BR2_PER_PACKAGE_DIRECTORIES),y)
define CONFD_INSTALL_IN_ROMFS
	cp -a $(PER_PACKAGE_DIR)/host-sysrepo/target/etc/sysrepo/* $(PER_PACKAGE_DIR)/confd/target/etc/sysrepo/
endef
endif

# PER_PACKAGE_DIR
# Need to do some special stuff if using per-packet (parallel) since sysrepo install the submodules in
# $(PER_PACKAGE_DIR)/host-sysrepo/target/etc/sysrepo/ but $(PER_PACKAGE_DIR)/confd/target/etc/sysrepo/ contains remains
# of other packets that have installed its models (netopeer2), we want the result in $(PER_PACKAGE_DIR)/host-sysrepo/target/etc/sysrepo/
define CONFD_EMPTY_SYSREPO
	rm -rf $(TARGET_DIR)/etc/sysrepo/*
	if [ "$(BR2_PER_PACKAGE_DIRECTORIES)" = "y" ]; then \
		rm -rf $(PER_PACKAGE_DIR)/host-sysrepo/target/etc/sysrepo/* $(PER_PACKAGE_DIR)/confd/target/etc/sysrepo/*; \
	fi
endef
define CONFD_CLEANUP
	rm -f /dev/shm/$(CONFD_SYSREPO_SHM_PREFIX)*
endef
CONFD_PRE_BUILD_HOOKS += CONFD_EMPTY_SYSREPO
CONFD_PRE_BUILD_HOOKS += CONFD_CLEANUP
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_EXTRA
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_NETCONF_SUBSYSTEM
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_NETCONF_SERVER
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_NETCONF_SERVER
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_CONTAINERS
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_CONTAINERS
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_FRR
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_PPP
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_PPPOE
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_PPP
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_WIFI
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_GPS
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_WEBUI
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_SNMP
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_MODEM
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_YANG_MODULES_TSN
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_MODULES_LIST
CONFD_POST_INSTALL_TARGET_HOOKS += CONFD_INSTALL_IN_ROMFS
CONFD_TARGET_FINALIZE_HOOKS += CONFD_CLEANUP

$(eval $(autotools-package))
