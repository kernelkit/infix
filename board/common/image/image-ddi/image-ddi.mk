################################################################################
#
# image-ddi
#
################################################################################

IMAGE_DDI_DEPENDENCIES := host-dracut host-genimage rootfs-squashfs
IMAGE_DDI_CONFIG_VARS := SECT_4K KEY CERT

$(eval $(ix-image))
