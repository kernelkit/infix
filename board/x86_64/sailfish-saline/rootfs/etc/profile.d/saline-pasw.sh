export PASW_DEV=$(ls /sys/bus/pci/drivers/pasw-saline/[0-9a-f]*:[0-9a-f]*:[0-9a-f]*.[0-9-af]/resource0 | head -n1)
export PASW_OFFSET=0xc0000
export PASW_SPEC=/etc/pasw/saline-regs.yml
