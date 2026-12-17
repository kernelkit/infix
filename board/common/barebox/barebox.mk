ifeq ($(IX_IMAGE_BAREBOX_ESP),y)

IX_BAREBOX_DIR   := $(BR2_EXTERNAL_INFIX_PATH)/board/common/barebox
IX_BAREBOX_BUILD := $(BUILD_DIR)/infix-bareboxenv

define BAREBOX_PRE_BUILD_CREATE_ENV
	@$(call IXMSG,"Creating Barebox environment")
	rsync -a $(IX_BAREBOX_DIR)/env/ $(IX_BAREBOX_BUILD)
	$(HOST_DIR)/bin/dtc -i $(IX_BAREBOX_DIR) -Wno-alias_paths <$(IX_BAREBOX_DIR)/state.dtso \
		>$(IX_BAREBOX_BUILD)/state.dtbo
endef
BAREBOX_PRE_BUILD_HOOKS += BAREBOX_PRE_BUILD_CREATE_ENV

define BAREBOX_POST_BUILD_INSTALL_STATE
	@$(call IXMSG,"Installing state.dtb in rootfs")
	mkdir -p $(TARGET_DIR)/etc/barebox \
		&& $(HOST_DIR)/bin/dtc -i $(IX_BAREBOX_DIR) <$(IX_BAREBOX_DIR)/state.dts \
			>$(TARGET_DIR)/etc/barebox/state.dtb
endef
BAREBOX_POST_BUILD_HOOKS += BAREBOX_POST_BUILD_INSTALL_STATE

# Too late for barebox.mk to pick up, add it to the configure step too
BAREBOX_DEPENDENCIES += host-dtc
$(BAREBOX_TARGET_CONFIGURE): | host-dtc

endif
