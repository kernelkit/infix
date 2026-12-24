import glob


def lowest_mac(pattern):
    """Find lowest valid MAC address in files matching pattern."""
    macs = []

    for fn in glob.glob(pattern):
        try:
            with open(fn, 'r', encoding='ascii') as f:
                mac = f.read().strip()
        except (OSError, ValueError):
            continue

        # Skip invalid/empty/unset MAC addresses
        if len(mac.split(':')) != 6 or len(mac) < 17 or mac == '00:00:00:00:00:00':
            continue

        macs.append(mac)

    return min(macs, default=None)


def fallback_base_mac():
    """Lowest MAC address of all interfaces, or else of all Wi-Fi radios."""
    return (lowest_mac('/sys/class/net/*/address') or
            lowest_mac('/sys/class/ieee80211/*/macaddress'))
