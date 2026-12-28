################################################################################
#
# Wi-Fi support
#
################################################################################

FEATURE_WIFI_PACKAGE_VERSION = 1.0
FEATURE_WIFI_PACKAGE_LICENSE = MIT

define FEATURE_WIFI_LINUX_CONFIG_FIXUPS
	$(call KCONFIG_ENABLE_OPT,CONFIG_WLAN)
	$(call KCONFIG_ENABLE_OPT,CONFIG_RFKILL)
	$(call KCONFIG_SET_OPT,CONFIG_MAC80211,m)
	$(call KCONFIG_SET_OPT,CONFIG_CFG80211,m)
	$(call KCONFIG_ENABLE_OPT,CONFIG_MAC80211_MESH)

	# Virtual radio for automated testing (mac80211_hwsim), built as a
	# module and gated behind BR2_PACKAGE_FEATURE_WIFI_HWSIM so it is not
	# built on real boards.  When selected, the module is loaded early in
	# ixinit by 00-hwsim -- sized to the DUT's topology, so radio-less nodes
	# load nothing -- and bridged between QEMU guests by the wifimedium relay
	# (both installed by FEATURE_WIFI_INSTALL_HWSIM below).
	$(if $(BR2_PACKAGE_FEATURE_WIFI_HWSIM),
		$(call KCONFIG_SET_OPT,CONFIG_MAC80211_HWSIM,m))

	$(if $(filter y,$(BR2_PACKAGE_FEATURE_WIFI_MEDIATEK)),
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7601U)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT76x0U)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT76x0E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT76x2E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT76x2U)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7603E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7615E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7663U)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7915E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT798X_WMAC)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7921E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7921U)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7996E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7925E)
		$(call KCONFIG_ENABLE_OPT,CONFIG_MT7925U)
	)
	$(if $(filter y,$(BR2_PACKAGE_FEATURE_WIFI_REALTEK)),
		$(call KCONFIG_ENABLE_OPT,CONFIG_WLAN_VENDOR_REALTEK)
		$(call KCONFIG_SET_OPT,CONFIG_RTL_CARDS,m)
		$(call KCONFIG_SET_OPT,CONFIG_RTL8192CE,m)
		$(call KCONFIG_SET_OPT,CONFIG_RTL8723BE,m)
		$(call KCONFIG_SET_OPT,CONFIG_RTL8821AE,m)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTL8XXXU)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTL8XXXU_UNTESTED)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8703B)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8723CS)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8723D)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8723DE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8723DS)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8723DU)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8723X)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8821C)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8821CE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8821CS)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8821CU)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822B)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822BE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822BS)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822BU)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822C)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822CS)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822CU)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW88_8822CE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_8851BE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_8852AE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_8852BE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_8852BTE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_8852CE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_8922AE)
		$(call KCONFIG_ENABLE_OPT,CONFIG_RTW89_DEBUGMSG)
	)
	$(if $(filter y,$(BR2_PACKAGE_FEATURE_WIFI_QUALCOMM)),
		$(call KCONFIG_ENABLE_OPT,CONFIG_WLAN_VENDOR_ATH)
		$(call KCONFIG_SET_OPT,CONFIG_ATH9K,m)
		$(call KCONFIG_SET_OPT,CONFIG_ATH10K,m)
		$(call KCONFIG_SET_OPT,CONFIG_ATH10K_PCI,m)
		$(call KCONFIG_ENABLE_OPT,CONFIG_ATH11K)
		$(call KCONFIG_ENABLE_OPT,CONFIG_ATH11K_PCI)
	)
	$(if $(filter y,$(BR2_PACKAGE_FEATURE_WIFI_INTEL)),
		$(call KCONFIG_SET_OPT,CONFIG_IWLWIFI,m)
		$(call KCONFIG_SET_OPT,CONFIG_IWLMVM,m)
	)
endef

define FEATURE_WIFI_INSTALL_IN_ROMFS
        mkdir -p $(TARGET_DIR)/etc/modprobe.d $(TARGET_DIR)/etc/udev/rules.d $(TARGET_DIR)/usr/libexec
        cp $(FEATURE_WIFI_PKGDIR)/mt7915e.conf $(TARGET_DIR)/etc/modprobe.d/mt7915e.conf
        cp $(FEATURE_WIFI_PKGDIR)/60-rename-wifi-phy.rules $(TARGET_DIR)/etc/udev/rules.d/60-rename-wifi-phy.rules
        cp $(FEATURE_WIFI_PKGDIR)/70-remove-virtual-wifi-interfaces.rules $(TARGET_DIR)/etc/udev/rules.d/70-remove-virtual-wifi-interfaces.rules
        $(INSTALL) -D -m 0755 $(FEATURE_WIFI_PKGDIR)/wifi-vif-cleanup $(TARGET_DIR)/usr/libexec/infix/wifi-vif-cleanup
endef
FEATURE_WIFI_POST_INSTALL_TARGET_HOOKS += FEATURE_WIFI_INSTALL_IN_ROMFS

# Virtual-radio (mac80211_hwsim) runtime, installed only when the option is
# selected: the 00-hwsim ixinit script loads the module sized to the opt/wifi
# fw_cfg qeneth writes per node (no radios -> not loaded), and the wifimedium
# relay + its Finit service bridge hwsim frames between QEMU guests so they can
# associate "wirelessly".
ifeq ($(BR2_PACKAGE_FEATURE_WIFI_HWSIM),y)
define FEATURE_WIFI_INSTALL_HWSIM
	$(INSTALL) -D -m 0755 $(FEATURE_WIFI_PKGDIR)/00-hwsim $(TARGET_DIR)/usr/libexec/infix/init.d/00-hwsim
	$(INSTALL) -D -m 0755 $(FEATURE_WIFI_PKGDIR)/wifimedium $(TARGET_DIR)/usr/libexec/infix/wifimedium
	$(INSTALL) -D -m 0644 $(FEATURE_WIFI_PKGDIR)/wifimedium.conf $(TARGET_DIR)/etc/finit.d/available/wifimedium.conf
	ln -sf ../available/wifimedium.conf $(TARGET_DIR)/etc/finit.d/enabled/wifimedium.conf
endef
FEATURE_WIFI_POST_INSTALL_TARGET_HOOKS += FEATURE_WIFI_INSTALL_HWSIM
endif

# ath11k cards without a BR2_PACKAGE_LINUX_FIRMWARE_ATHEROS_11K_* option
ifeq ($(BR2_PACKAGE_FEATURE_WIFI_QUALCOMM),y)
FEATURE_WIFI_DEPENDENCIES += linux-firmware
define FEATURE_WIFI_INSTALL_QUALCOMM
	$(foreach dir,QCA6390/hw2.0 QCN9074/hw1.0,
		$(INSTALL) -d $(TARGET_DIR)/lib/firmware/ath11k/$(dir)
		$(INSTALL) -m 0644 -t $(TARGET_DIR)/lib/firmware/ath11k/$(dir) \
			$(LINUX_FIRMWARE_DIR)/ath11k/$(dir)/*.bin
	)
endef
FEATURE_WIFI_POST_INSTALL_TARGET_HOOKS += FEATURE_WIFI_INSTALL_QUALCOMM
endif

# Only the newest firmware the kernel supports, see *_UCODE_API_MAX, the
# BR2_PACKAGE_LINUX_FIRMWARE_IWLWIFI_* options install all versions
ifeq ($(BR2_PACKAGE_FEATURE_WIFI_INTEL),y)
FEATURE_WIFI_INTEL_FIRMWARE = cc-a0-77.ucode ty-a0-gf-a0-89.ucode ty-a0-gf-a0.pnvm

# Laptop cards, many are integrated in the Intel chipset
ifeq ($(BR2_x86_64),y)
# 7260, 3160, 7265, 3165, 3168, 8260, 8265, 9260 and 9560
FEATURE_WIFI_INTEL_FIRMWARE += 7260-17.ucode 3160-17.ucode 7265-17.ucode 7265D-29.ucode \
	3168-29.ucode 8000C-36.ucode 8265-36.ucode \
	9260-th-b0-jf-b0-46.ucode 9000-pu-b0-jf-b0-46.ucode \
	Qu-b0-jf-b0-77.ucode Qu-c0-jf-b0-77.ucode QuZ-a0-jf-b0-77.ucode so-a0-jf-b0-77.ucode
# AX201, AX101, AX203 and AX211
FEATURE_WIFI_INTEL_FIRMWARE += Qu-b0-hr-b0-77.ucode Qu-c0-hr-b0-77.ucode QuZ-a0-hr-b0-77.ucode \
	so-a0-hr-b0-89.ucode so-a0-gf-a0-89.ucode so-a0-gf-a0.pnvm
endif

FEATURE_WIFI_DEPENDENCIES += linux-firmware
define FEATURE_WIFI_INSTALL_INTEL
	$(INSTALL) -D -m 0644 -t $(TARGET_DIR)/lib/firmware \
		$(addprefix $(LINUX_FIRMWARE_DIR)/intel/iwlwifi/iwlwifi-,$(FEATURE_WIFI_INTEL_FIRMWARE))
endef
FEATURE_WIFI_POST_INSTALL_TARGET_HOOKS += FEATURE_WIFI_INSTALL_INTEL
endif

$(eval $(generic-package))
