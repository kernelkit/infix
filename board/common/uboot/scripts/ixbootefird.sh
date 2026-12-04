echo "${slot}: Booting EFI payload..."

# EFI boot requires image size be a multiple of 2MB
setexpr rdblks ${filesize} + 0x1fffff
setexpr rdblks ${rdblks}   / 0x200000
setexpr rdblks ${rdblks}   *   0x1000

blkmap create efidisk
blkmap get efidisk dev efidisknum
blkmap map efidisk 0 ${rdblks} mem ${ramdisk_addr_r} preserve

bootefi label "blkmap ${efidisknum}"

blkmap destroy efidisk
