################################################################################
#
# image-ddi-rauc
#
################################################################################

IMAGE_DDI_RAUC_DEPENDENCIES := host-rauc image-ddi $(if $(IX_IMAGE_BAREBOX_ESP),image-barebox-esp)
IMAGE_DDI_RAUC_CONFIG_VARS := KEY CERT

$(eval $(ix-image))
