# Bootloaders
#
# A board keeps its bootloader configs next to the rest of its files,
# in board/<arch>/<board>/boot/.  A board with a single bootloader has
# a plain defconfig, named <board>-boot.  A board with several, e.g. one
# per boot media, has <variant>_defconfig, named <board>-<variant>-boot.
# They are all found here, without any Buildroot config:
#
#   make list-bootloaders                 List them, one per line
#   make <name>                           Build it in $(BOOT_O)/<name>
#   make bootloaders                      Build all of them
#   make <name>_defconfig                 Only configure it, in $(O)
BOOT_O ?= x-boot
override BOOT_O := $(if $(filter /%,$(BOOT_O)),$(BOOT_O),$(CURDIR)/$(BOOT_O))

boot-defconfigs := $(sort $(wildcard $(CURDIR)/board/*/*/boot/defconfig \
				     $(CURDIR)/board/*/*/boot/*_defconfig))
boot-board       = $(notdir $(patsubst %/boot/,%,$(dir $1)))
boot-name        = $(call boot-board,$1)-$(subst _,-,$(patsubst %defconfig,%,$(notdir $1)))boot
boot-names      := $(foreach c,$(boot-defconfigs),$(call boot-name,$c))

# $1: name, $2: defconfig
define boot-rules
.PHONY: $1 $1_defconfig
$1_defconfig: | buildroot/Makefile
	@+$$(call bmake,BR2_DEFCONFIG=$2 defconfig)

$$(BOOT_O)/$1/.config: $2 | buildroot/Makefile
	@+$$(MAKE) -C buildroot O=$$(@D) BR2_DEFCONFIG=$2 defconfig

$1: $$(BOOT_O)/$1/.config
	@+$$(MAKE) -C buildroot O=$$(<D) all
endef
$(foreach c,$(boot-defconfigs),$(eval $(call boot-rules,$(call boot-name,$c),$c)))

bootloaders: $(boot-names)

list-bootloaders:
	@$(foreach n,$(boot-names),echo $n;)

.PHONY: bootloaders list-bootloaders
