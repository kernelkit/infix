import os


def fallback_base_mac():
    """Find lowest valid MAC address from all interfaces."""
    base_path = '/sys/class/net'
    macs = []

    for iface in os.listdir(base_path):
        try:
            fn = os.path.join(base_path, iface, 'address')
            with open(fn, 'r', encoding='ascii') as f:
                mac = f.read().strip()

            # Skip invalid/empty/unset MAC addresses
            if not mac or len(mac) < 17 or mac == '00:00:00:00:00:00':
                continue

            # Validate MAC address format
            parts = mac.split(':')
            if len(parts) != 6:
                continue

            macs.append(mac)
        except (FileNotFoundError, ValueError):
            continue

    if macs:
        macs.sort()
        return macs[0]

    return None
