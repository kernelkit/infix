#!/usr/bin/env python3
"""
iw command wrapper that returns structured JSON data

Usage:
    iw.py list                  - List all PHY devices
    iw.py dev                   - List all interfaces grouped by PHY
    iw.py info <device>         - Get PHY or interface information
    iw.py survey <interface>    - Get channel survey data
    iw.py survey-scan <radio> [passive]
                                - Scan all channels, then get survey data
    iw.py scan <radio>          - Scan all channels, list the networks heard
"""

import os
import sys
import json
import subprocess
import re
import secrets
import select
import time
def decode_iw_ssid(ssid):
    """Decode iw escaped SSID (\\xHH) to UTF-8, stripping non-printable chars."""
    try:
        ssid = ssid.encode().decode('unicode_escape').encode('latin-1').decode('utf-8')
    except (UnicodeDecodeError, UnicodeEncodeError):
        return ssid
    return ''.join(c for c in ssid if c.isprintable())


SCAN_BUDGET = 40  # seconds for one channel survey, scan included


def run_iw(*args):
    """Run iw command and return output"""
    try:
        result = subprocess.run(
            ['iw'] + list(args),
            capture_output=True,
            text=True,
            timeout=5
        )
        if result.returncode == 0:
            return result.stdout
        return None
    except Exception:
        return None


def normalize_phy_name(name):
    """
    Convert radioN to phyN or vice versa based on what exists in sysfs.
    Returns the actual phy name that exists.
    """
    import os

    # Try the name as-is first
    if os.path.exists(f'/sys/class/ieee80211/{name}'):
        return name

    # Try converting radioN <-> phyN
    if name.startswith('radio'):
        phy_name = 'phy' + name[5:]
        if os.path.exists(f'/sys/class/ieee80211/{phy_name}'):
            return phy_name
    elif name.startswith('phy'):
        radio_name = 'radio' + name[3:]
        if os.path.exists(f'/sys/class/ieee80211/{radio_name}'):
            return radio_name

    # Return original if nothing found
    return name


def parse_phy_info(phy_name):
    """
    Parse 'iw phy <name> info' output or 'iw <name> info' output
    Returns: {bands, driver, manufacturer, max_txpower, num_virtual_interfaces, interface_combinations}
    """
    # Normalize the phy name
    actual_phy = normalize_phy_name(phy_name)

    # Try 'iw phy <name> info' first
    output = run_iw('phy', actual_phy, 'info')

    # If that fails, try 'iw <name> info' (some systems support this)
    if not output:
        output = run_iw(actual_phy, 'info')

    if not output:
        return {}

    result = {
        'name': phy_name,
        'bands': [],
        'driver': None,
        'manufacturer': None,
        'max_txpower': None,
        'num_virtual_interfaces': 0,
        'interface_combinations': []
    }

    current_band = None
    band_num = 0
    in_combinations = False
    max_power = None

    for line in output.splitlines():
        stripped = line.strip()

        # Detect band sections
        if stripped.startswith('Band '):
            if current_band and current_band.get('frequencies'):
                result['bands'].append(current_band)
            band_num += 1
            current_band = {
                'band': band_num,
                'frequencies': [],
                'name': None,
                'ht_capable': False,
                'vht_capable': False,
                'he_capable': False
            }
            in_combinations = False

        # Parse frequencies (handle both "2412 MHz" and "2412.0 MHz" formats)
        elif current_band and not in_combinations:
            freq_match = re.match(r'\* ([0-9.]+) MHz.*?\(([0-9.]+) dBm\)', stripped)
            if freq_match:
                freq = int(float(freq_match.group(1)))  # Convert "2412.0" to 2412
                power = float(freq_match.group(2))

                current_band['frequencies'].append(freq)

                # Track max power
                if max_power is None or power > max_power:
                    max_power = power

            # Check capabilities
            if 'HT ' in stripped or 'High Throughput' in stripped:
                current_band['ht_capable'] = True
            if 'VHT' in stripped or 'Very High Throughput' in stripped:
                current_band['vht_capable'] = True
            if 'HE ' in stripped or 'High Efficiency' in stripped:
                current_band['he_capable'] = True

        # Detect interface combinations section
        if 'valid interface combinations:' in stripped.lower():
            in_combinations = True
            continue

        # Parse interface combinations
        if in_combinations:
            if stripped.startswith('*'):
                # Parse combination line
                comb_info = {'limits': []}

                # Parse limits: #{ type } <= max
                limit_matches = re.findall(r'#\{\s*([^}]+)\s*\}\s*<=\s*(\d+)', stripped)
                for types_str, max_val in limit_matches:
                    types = [t.strip() for t in types_str.split(',')]
                    comb_info['limits'].append({
                        'max': int(max_val),
                        'types': types
                    })

                # Parse total
                total_match = re.search(r'total\s*<=\s*(\d+)', stripped)
                if total_match:
                    comb_info['max_total'] = int(total_match.group(1))

                # Parse channels
                channels_match = re.search(r'#channels\s*<=\s*(\d+)', stripped)
                if channels_match:
                    comb_info['num_channels'] = int(channels_match.group(1))

                if comb_info.get('limits') or comb_info.get('max_total'):
                    result['interface_combinations'].append(comb_info)

            elif not stripped.startswith('#') and ':' in stripped and not stripped.startswith('*'):
                # End of combinations section
                in_combinations = False

    # Add last band
    if current_band and current_band.get('frequencies'):
        result['bands'].append(current_band)

    # Keep only the bands Infix supports (2.4/5/6 GHz), naming them by their
    # first frequency.  Hardware may expose others (e.g. S1G on hwsim) that we
    # neither configure nor report.
    bands = []
    for band in result['bands']:
        freq = band['frequencies'][0]
        if 2400 <= freq <= 2500:
            band['name'] = '2.4GHz'
            band['band'] = 1
        elif 5150 <= freq <= 5900:
            band['name'] = '5GHz'
            band['band'] = 2
        elif 5955 <= freq <= 7115:
            band['name'] = '6GHz'
            band['band'] = 3
        else:
            continue
        bands.append(band)
    result['bands'] = bands

    # Set max TX power
    if max_power is not None:
        result['max_txpower'] = int(max_power)

    # Get driver and manufacturer from sysfs
    try:
        driver_link = subprocess.run(
            ['readlink', '-f', f'/sys/class/ieee80211/{actual_phy}/device/driver'],
            capture_output=True, text=True, timeout=1
        ).stdout.strip()

        if driver_link:
            driver_name = driver_link.split('/')[-1]
            result['driver'] = driver_name

            # Map driver to manufacturer
            driver_lower = driver_name.lower()
            if 'hwsim' in driver_lower:
                result['manufacturer'] = 'Virtual (hwsim)'
            elif 'mt' in driver_lower or 'mediatek' in driver_lower:
                result['manufacturer'] = 'MediaTek Inc.'
            elif 'rtw' in driver_lower or 'realtek' in driver_lower:
                result['manufacturer'] = 'Realtek Semiconductor Corp.'
            elif 'ath' in driver_lower or 'qca' in driver_lower:
                result['manufacturer'] = 'Qualcomm Atheros'
            elif 'iwl' in driver_lower or 'intel' in driver_lower:
                result['manufacturer'] = 'Intel Corporation'
            elif 'brcm' in driver_lower or 'broadcom' in driver_lower:
                result['manufacturer'] = 'Broadcom Inc.'
    except Exception:
        pass

    # Count virtual interfaces
    dev_output = run_iw('dev')
    if dev_output:
        # Extract phy number from actual phy name
        phy_num = None
        if actual_phy.startswith('radio'):
            phy_num = actual_phy[5:]
        elif actual_phy.startswith('phy'):
            phy_num = actual_phy[3:]

        if phy_num:
            count = 0
            current_phy = None
            for line in dev_output.splitlines():
                if line.startswith('phy#'):
                    current_phy = line.replace('phy#', '').strip()
                elif current_phy == phy_num and 'Interface' in line:
                    count += 1
            result['num_virtual_interfaces'] = count

    return result


def parse_interface_info(ifname):
    """
    Parse 'iw dev <name> info' output
    Returns: {ifname, iftype, mac, ssid, frequency, channel, txpower, channel_width}
    """
    output = run_iw('dev', ifname, 'info')
    if not output:
        return {}

    result = {'ifname': ifname}

    for line in output.splitlines():
        stripped = line.strip()

        # Interface type (can be multi-word, e.g. "mesh point")
        if stripped.startswith('type '):
            result['iftype'] = ' '.join(stripped.split()[1:])

        # MAC address
        elif stripped.startswith('addr '):
            result['mac'] = stripped.split()[1]

        # SSID, only reported for AP and station interfaces
        elif stripped.startswith('ssid '):
            result['ssid'] = decode_iw_ssid(' '.join(stripped.split()[1:]))

        # Channel/frequency
        elif stripped.startswith('channel '):
            parts = stripped.split()
            if len(parts) >= 2:
                result['channel'] = int(parts[1])
            if 'MHz' in stripped:
                freq_match = re.search(r'\((\d+) MHz', stripped)
                if freq_match:
                    result['frequency'] = int(freq_match.group(1))
            # Channel width
            if 'width:' in stripped:
                width_match = re.search(r'width:\s*(\d+)\s*MHz', stripped)
                if width_match:
                    result['channel_width'] = f"{width_match.group(1)} MHz"

        # TX power
        elif stripped.startswith('txpower '):
            power_match = re.search(r'([0-9.]+) dBm', stripped)
            if power_match:
                result['txpower'] = float(power_match.group(1))

        # wiphy index -> phy/radio name
        elif stripped.startswith('wiphy '):
            try:
                wiphy_idx = int(stripped.split()[1])
                result['phy'] = normalize_phy_name(f'phy{wiphy_idx}')
            except (ValueError, IndexError):
                pass

    return result


def parse_stations(ifname):
    """
    Parse 'iw dev <name> station dump' output
    Returns: list of connected stations with stats
    """
    output = run_iw('dev', ifname, 'station', 'dump')
    if not output:
        return []

    stations = []
    current = None

    for line in output.splitlines():
        stripped = line.strip()

        # New station entry: "Station aa:bb:cc:dd:ee:ff (on wifiX)"
        if stripped.startswith('Station '):
            if current:
                stations.append(current)
            parts = stripped.split()
            if len(parts) >= 2:
                current = {'mac-address': parts[1].lower()}
            else:
                current = None
            continue

        if not current or ':' not in stripped:
            continue

        key, _, value = stripped.partition(':')
        key = key.strip()
        value = value.strip()

        try:
            if key == 'signal':
                # Format: "-42 dBm" or "-42 [-44, -45] dBm"
                current['signal-strength'] = int(value.split()[0])
            elif key == 'connected time':
                # Format: "123 seconds"
                current['connected-time'] = int(value.split()[0])
            elif key == 'rx bytes':
                current['rx-bytes'] = value  # counter64: string-encoded
            elif key == 'tx bytes':
                current['tx-bytes'] = value  # counter64: string-encoded
            elif key == 'rx packets':
                current['rx-packets'] = value  # counter64: string-encoded
            elif key == 'tx packets':
                current['tx-packets'] = value  # counter64: string-encoded
            elif key == 'tx bitrate':
                # Format: "866.7 MBit/s ..." - convert to 100kbit/s units
                speed_mbps = float(value.split()[0])
                current['tx-speed'] = int(speed_mbps * 10)
            elif key == 'rx bitrate':
                speed_mbps = float(value.split()[0])
                current['rx-speed'] = int(speed_mbps * 10)
            elif key == 'inactive time':
                # Format: "1234 ms"
                current['inactive-time'] = int(value.split()[0])
        except (ValueError, IndexError):
            continue

    if current:
        stations.append(current)

    return stations


def parse_survey(ifname):
    """
    Parse 'iw dev <name> survey dump' output
    Returns: list of {frequency, in_use, noise, active_time, busy_time, receive_time, transmit_time}
    """
    output = run_iw('dev', ifname, 'survey', 'dump')
    if not output:
        return []

    channels = []
    current_channel = None

    for line in output.splitlines():
        stripped = line.strip()

        # New survey entry
        if stripped.startswith('Survey data from'):
            if current_channel:
                channels.append(current_channel)
            current_channel = None

        # Frequency
        elif stripped.startswith('frequency:'):
            parts = stripped.split()
            if len(parts) >= 2:
                freq = int(parts[1])
                in_use = '[in use]' in stripped
                current_channel = {
                    'frequency': freq,
                    'in_use': in_use
                }

        # Channel metrics
        elif current_channel:
            if stripped.startswith('noise:'):
                noise_match = re.search(r'(-?\d+) dBm', stripped)
                if noise_match:
                    current_channel['noise'] = int(noise_match.group(1))

            elif stripped.startswith('channel active time:'):
                time_match = re.search(r'(\d+) ms', stripped)
                if time_match:
                    current_channel['active_time'] = int(time_match.group(1))

            elif stripped.startswith('channel busy time:'):
                time_match = re.search(r'(\d+) ms', stripped)
                if time_match:
                    current_channel['busy_time'] = int(time_match.group(1))

            elif stripped.startswith('channel receive time:'):
                time_match = re.search(r'(\d+) ms', stripped)
                if time_match:
                    current_channel['receive_time'] = int(time_match.group(1))

            elif stripped.startswith('channel transmit time:'):
                time_match = re.search(r'(\d+) ms', stripped)
                if time_match:
                    current_channel['transmit_time'] = int(time_match.group(1))

    # Add last channel
    if current_channel:
        channels.append(current_channel)

    return channels


def parse_list():
    """
    Parse 'iw list' output
    Returns: list of PHY names
    """
    output = run_iw('list')
    if not output:
        return []

    phys = []
    for line in output.splitlines():
        match = re.match(r'Wiphy (phy\d+|radio\d+)', line)
        if match:
            phys.append(match.group(1))

    return phys


def parse_dev():
    """
    Parse 'iw dev' output
    Returns: dict mapping PHY numbers to list of interfaces
    """
    output = run_iw('dev')
    if not output:
        return {}

    result = {}
    current_phy = None

    for line in output.splitlines():
        # PHY line: "phy#0" or "phy#1"
        if line.startswith('phy#'):
            current_phy = line.replace('phy#', '').strip()
            if current_phy not in result:
                result[current_phy] = []
        # Interface line: "    Interface wlan0"
        elif current_phy and 'Interface' in line:
            ifname = line.split('Interface')[1].strip()
            result[current_phy].append(ifname)

    return result


def parse_dev_types():
    """
    Parse 'iw dev' output
    Returns: dict mapping PHY numbers to list of (interface, type) tuples
    """
    output = run_iw('dev')
    if not output:
        return {}

    result = {}
    current_phy = None
    current_if = None

    for line in output.splitlines():
        stripped = line.strip()
        if line.startswith('phy#'):
            current_phy = line.replace('phy#', '').strip()
            result.setdefault(current_phy, [])
            current_if = None
        elif current_phy and stripped.startswith('Interface '):
            current_if = stripped.split(None, 1)[1]
            result[current_phy].append([current_if, None])
        elif current_if and stripped.startswith('type '):
            result[current_phy][-1][1] = stripped.split(None, 1)[1]

    return {phy: [tuple(e) for e in entries] for phy, entries in result.items()}


def wait_scan_done(events, ifname, deadline):
    """
    Read 'iw event' output until the scan on ifname finishes or aborts.
    Returns 'finished', 'aborted' or None at the deadline.

    The pipe is read unbuffered: a second line that arrives in the same
    read would otherwise sit in a buffer that select() knows nothing of.
    """
    fd = events.stdout.fileno()
    buf = getattr(events, 'leftover', b'')
    while True:
        while b'\n' in buf:
            line, buf = buf.split(b'\n', 1)
            events.leftover = buf
            line = line.decode(errors='replace')
            if not line.startswith(f'{ifname} '):
                continue
            if 'scan finished' in line:
                return 'finished'
            if 'scan aborted' in line:
                return 'aborted'
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return None
        ready, _, _ = select.select([fd], [], [], remaining)
        if not ready:
            return None
        chunk = os.read(fd, 4096)
        if not chunk:
            return None
        buf += chunk


def scan_iface(radio):
    """
    Pick an interface of the radio to scan with, (ifname, iftype), and
    the name of a temporary one to delete afterwards, or None.

    A station or mesh point is preferred over an access point since
    those can scan without extra flags.  A radio nobody has configured
    yet has no interface to scan with, which is exactly when a scan or
    survey helps pick a network, band and channel.  Borrow one for the
    duration, under a name no one would configure.
    """
    try:
        with open(f'/sys/class/ieee80211/{radio}/index') as f:
            phy = f.read().strip()
    except OSError:
        raise RuntimeError(f'no such radio: {radio}')

    ifaces = parse_dev_types().get(phy, [])
    order = ['managed', 'mesh point', 'AP']
    ifaces = sorted((i for i in ifaces if i[1] != 'AP/VLAN'),
                    key=lambda i: order.index(i[1]) if i[1] in order else len(order))
    if ifaces:
        return ifaces[0], None

    tmp = 'survey-' + secrets.token_hex(3)
    try:
        subprocess.run(['iw', 'phy', radio, 'interface', 'add', tmp, 'type', 'managed'],
                       capture_output=True, text=True, timeout=5, check=True)
        subprocess.run(['ip', 'link', 'set', tmp, 'up'],
                       capture_output=True, text=True, timeout=5, check=True)
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as e:
        subprocess.run(['iw', 'dev', tmp, 'del'], capture_output=True)
        err = getattr(e, 'stderr', '') or ''
        raise RuntimeError(f'no interface on {radio} to scan with: {err.strip() or e}')
    return (tmp, 'managed'), tmp


def survey_scan(radio, passive=False):
    """
    Scan every channel on the radio, then dump the survey.

    Returns the parse_survey() list, or {'error': ...}.
    """
    try:
        iface, tmp = scan_iface(radio)
    except RuntimeError as e:
        return {'error': str(e)}

    try:
        return survey_scan_on(iface, passive)
    finally:
        if tmp:
            subprocess.run(['iw', 'dev', tmp, 'del'], capture_output=True)


def network_scan(radio):
    """
    Scan every channel on the radio and list the networks heard.

    Returns a list of networks, best signal first, or {'error': ...}.
    """
    try:
        iface, tmp = scan_iface(radio)
    except RuntimeError as e:
        return {'error': str(e)}

    try:
        start = time.monotonic()
        err = trigger_scan(iface, False)
        if err:
            return err
        # The kernel keeps results for 30 s, report only this scan's
        return parse_scan_dump(iface[0], (time.monotonic() - start) * 1000)
    finally:
        if tmp:
            subprocess.run(['iw', 'dev', tmp, 'del'], capture_output=True)


def frequency_to_channel(freq):
    """Channel number of a center frequency in MHz, 0 if unknown"""
    if 2412 <= freq <= 2484:
        return 14 if freq == 2484 else (freq - 2412) // 5 + 1
    if 5170 <= freq <= 5895:
        return (freq - 5000) // 5
    if 5955 <= freq <= 7115:
        return (freq - 5950) // 5
    return 0


def scan_encryption(rsn, wpa, privacy):
    """
    Name the security of a scanned network from the authentication
    suites of its RSN and WPA information elements, in the terms a
    user knows: 'WPA2-Personal', 'WPA3-Personal', 'WPA2-Enterprise',
    'WPA-Personal', 'Enhanced-Open', 'WEP' or 'Open'.
    """
    result = []

    if rsn is not None:
        if 'SAE' in rsn:
            result.append('WPA3-Personal')
        if 'PSK' in rsn:
            result.append('WPA2-Personal')
        if '802.1X' in rsn:
            result.append('WPA2-Enterprise')
        if 'OWE' in rsn:
            result.append('Enhanced-Open')
    if wpa is not None:
        if 'PSK' in wpa:
            result.append('WPA-Personal')
        if '802.1X' in wpa:
            result.append('WPA-Enterprise')

    if result:
        return result
    if privacy:
        return ['WEP']
    return ['Open']


def parse_scan_dump(ifname, max_age=None):
    """
    Parse 'iw dev <name> scan dump' into a list of networks, best
    signal first.  Hidden networks have no ssid, mesh points are left
    out.  With max_age, in ms, networks last heard before that are left
    out.
    """
    output = run_iw('dev', ifname, 'scan', 'dump')
    if output is None:
        return {'error': f'scan dump on {ifname} failed'}

    networks = []
    bss = None
    ie = None

    for line in output.splitlines():
        stripped = line.strip()
        if line.startswith('BSS '):
            match = re.match(r'BSS ([0-9a-f:]{17})', line)
            if not match:
                bss = None
                continue
            bss = {'bssid': match.group(1), 'privacy': False, 'rsn': None, 'wpa': None}
            networks.append(bss)
            ie = None
            continue
        if bss is None:
            continue

        if stripped.startswith('freq:'):
            try:
                bss['frequency'] = int(float(stripped.split(':', 1)[1].strip()))
            except ValueError:
                pass
        elif stripped.startswith('last seen:'):
            match = re.search(r'(\d+) ms ago', stripped)
            if match:
                bss['age'] = int(match.group(1))
        elif stripped.startswith('signal:'):
            match = re.search(r'(-?[0-9.]+) dBm', stripped)
            if match:
                bss['signal'] = int(float(match.group(1)))
        elif stripped.startswith('capability:'):
            bss['privacy'] = ' Privacy' in stripped or stripped.startswith('capability: Privacy')
        elif stripped.startswith('SSID:'):
            ssid = decode_iw_ssid(stripped[5:].strip())
            if ssid:
                bss['ssid'] = ssid
        elif stripped.startswith('MESH ID:'):
            bss['mesh'] = True
        elif stripped.startswith('RSN:'):
            ie = 'rsn'
            bss[ie] = ''
        elif stripped.startswith('WPA:'):
            ie = 'wpa'
            bss[ie] = ''
        elif ie is not None and stripped.startswith('* Authentication suites:'):
            bss[ie] = stripped.split(':', 1)[1].strip()
        elif not stripped.startswith('*'):
            ie = None

    result = []
    for bss in networks:
        if 'frequency' not in bss or bss.get('mesh'):
            continue
        if max_age is not None and bss.get('age', 0) > max_age:
            continue
        net = {
            'bssid': bss['bssid'],
            'frequency': bss['frequency'],
            'channel': frequency_to_channel(bss['frequency']),
            'encryption': scan_encryption(bss['rsn'], bss['wpa'], bss['privacy']),
        }
        if 'ssid' in bss:
            net['ssid'] = bss['ssid']
        if 'signal' in bss:
            net['signal'] = bss['signal']
        result.append(net)

    result.sort(key=lambda n: n.get('signal', -1000), reverse=True)
    return result


def trigger_scan(iface, passive):
    """
    Scan on one (ifname, iftype) and wait for it to finish.  Returns
    None when done, else {'error': ...}.

    The scan is triggered and then waited for over 'iw event', the
    combined 'iw scan' spins on the netlink socket for minutes on some
    kernels.  A trigger fails with EBUSY while wpa_supplicant runs its
    own scan, so wait for that one to finish and try again.
    """
    ifname, iftype = iface
    args = ['iw', 'dev', ifname, 'scan', 'trigger']
    if iftype == 'AP':
        args.append('ap-force')
    if passive:
        args.append('passive')

    # The action runs on the configuration daemon's thread, which has a
    # minute per request, so the whole scan gets well under that.
    deadline = time.monotonic() + SCAN_BUDGET
    events = subprocess.Popen(['iw', 'event'], stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL)
    try:
        err = 'scan failed'
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                return {'error': f'scan on {ifname} timed out'}
            result = subprocess.run(args, capture_output=True, text=True,
                                    timeout=min(10, remaining))
            if result.returncode == 0:
                break
            err = result.stderr.strip() or err
            if '(-95)' in err and iftype == 'AP':
                return {'error': 'this radio cannot scan while it runs an access point'}
            if '(-16)' not in err:
                return {'error': f'scan on {ifname} failed: {err}'}
            # Another scan is running, wait for it to end and try again
            if wait_scan_done(events, ifname, deadline) is None:
                return {'error': f'scan on {ifname} failed: {err}'}

        state = wait_scan_done(events, ifname, deadline)
        if state is None:
            return {'error': f'scan on {ifname} timed out'}
        if state == 'aborted':
            return {'error': f'scan on {ifname} was aborted'}
    except subprocess.TimeoutExpired:
        return {'error': f'scan on {ifname} timed out'}
    finally:
        events.kill()
        events.wait()

    return None


def survey_scan_on(iface, passive):
    """Scan on one (ifname, iftype), then dump the survey, see survey_scan()."""
    ifname = iface[0]
    err = trigger_scan(iface, passive)
    if err:
        return err

    channels = parse_survey(ifname)
    if not channels:
        return {'error': 'the driver reports no per-channel survey data'}
    if not any(ch['in_use'] for ch in channels):
        # Not every driver flags the operating channel, mac80211_hwsim
        # does not, take it from the interface instead.
        freq = parse_interface_info(ifname).get('frequency')
        for ch in channels:
            ch['in_use'] = ch['frequency'] == freq

    return channels


def parse_wds_ports(ifname):
    """
    List the WDS ports of an access point: the AP/VLAN interfaces on the
    same PHY that carry its MAC address.
    Returns: [ifname, ...]
    """
    info = parse_interface_info(ifname)
    mac = info.get('mac')
    ports = []

    for phy, ifaces in parse_dev().items():
        if ifname not in ifaces:
            continue
        for dev in ifaces:
            if dev == ifname:
                continue
            devinfo = parse_interface_info(dev)
            if devinfo.get('iftype') == 'AP/VLAN' and devinfo.get('mac') == mac:
                ports.append(dev)

    return ports


def parse_link(ifname):
    """
    Parse 'iw dev <name> link' output for station mode
    Returns: {connected, bssid, ssid, frequency, signal, tx_bitrate, rx_bitrate}
    """
    output = run_iw('dev', ifname, 'link')
    if not output:
        return {'connected': False}

    if 'Not connected' in output:
        return {'connected': False}

    result = {'connected': True}

    for line in output.splitlines():
        stripped = line.strip()

        # Connected to aa:bb:cc:dd:ee:ff
        if stripped.startswith('Connected to '):
            parts = stripped.split()
            if len(parts) >= 3:
                result['bssid'] = parts[2].lower()

        # SSID: NetworkName
        elif stripped.startswith('SSID: '):
            result['ssid'] = decode_iw_ssid(stripped[6:])

        # freq: 5180
        elif stripped.startswith('freq: '):
            try:
                result['frequency'] = int(stripped[6:])
            except ValueError:
                pass

        # signal: -42 dBm
        elif stripped.startswith('signal: '):
            try:
                result['signal-strength'] = int(stripped.split()[1])
            except (ValueError, IndexError):
                pass

        # tx bitrate: 866.7 MBit/s ...
        elif stripped.startswith('tx bitrate: '):
            try:
                speed = float(stripped.split()[2])
                result['tx-speed'] = int(speed * 10)  # 100kbit/s units
            except (ValueError, IndexError):
                pass

        # rx bitrate: 780.0 MBit/s ...
        elif stripped.startswith('rx bitrate: '):
            try:
                speed = float(stripped.split()[2])
                result['rx-speed'] = int(speed * 10)
            except (ValueError, IndexError):
                pass

    return result


def parse_phy_caps(phy_name):
    """
    Parse 'iw phy <name> info' for HT and VHT capability bitmasks,
    and whether the PHY supports HE (802.11ax).
    Returns: {ht_cap: int, vht_cap: int, he: bool}

    iw phy info output format:
        Capabilities: 0x1ef
            ...
        VHT Capabilities (0x339071b2):
            ...
    """
    actual_phy = normalize_phy_name(phy_name)
    output = run_iw('phy', actual_phy, 'info')
    if not output:
        output = run_iw(actual_phy, 'info')
    if not output:
        return {'ht_cap': 0, 'vht_cap': 0, 'he': False}

    ht_cap = 0
    vht_cap = 0
    he = False

    for line in output.splitlines():
        stripped = line.strip()

        # HT Capabilities: "Capabilities: 0x1ef"
        ht_match = re.match(r'Capabilities:\s+(0x[0-9a-fA-F]+)', stripped)
        if ht_match:
            ht_cap = int(ht_match.group(1), 16)

        # VHT Capabilities: "VHT Capabilities (0x339071b2):"
        vht_match = re.match(r'VHT Capabilities\s+\((0x[0-9a-fA-F]+)\)', stripped)
        if vht_match:
            vht_cap = int(vht_match.group(1), 16)

        # HE support: "HE Iftypes: AP, ..." under a band
        if stripped.startswith('HE Iftypes:'):
            he = True

    return {'ht_cap': ht_cap, 'vht_cap': vht_cap, 'he': he}


def parse_mesh_param(ifname):
    """
    Parse 'iw dev <name> mesh_param dump' output for mesh point mode
    Returns: {param: value}, values as int where they are numeric

    Lines are 'mesh_fwding = 1' or 'mesh_retry_timeout = 100 milliseconds',
    the unit is dropped.
    """
    output = run_iw('dev', ifname, 'mesh_param', 'dump')
    if not output:
        return {}

    result = {}
    for line in output.splitlines():
        key, sep, value = line.partition('=')
        if not sep:
            continue
        key, value = key.strip(), value.split()
        if not key or not value:
            continue
        try:
            result[key] = int(value[0])
        except ValueError:
            result[key] = value[0]

    return result


MPATH_ACTIVE = 0x1


def parse_mpath(ifname):
    """
    Parse 'iw dev <name> mpath dump' output for mesh point mode
    Returns: [{destination, next_hop, metric, ...}]

    A header names the columns, the first two are 'DEST ADDR' and
    'NEXT HOP', then one line per path:
      02:00:00:00:02:00 02:00:00:00:02:00 wifi0  5  171  0  4930  0  0  0x15  1  1
    """
    output = run_iw('dev', ifname, 'mpath', 'dump')
    if output is None:
        return {'error': f'{ifname} is not a mesh point'}

    lines = output.splitlines()
    if not lines:
        return []
    columns = [c.lower() for c in lines[0].split()[4:]]

    result = []
    for line in lines[1:]:
        fields = line.split()
        if len(fields) < 3:
            continue
        row = dict(zip(columns, fields[2:]))

        path = {'destination': fields[0].lower(), 'next_hop': fields[1].lower()}
        for key, column in (('metric', 'metric'), ('expires', 'exptime'),
                            ('hop_count', 'hop_count'), ('path_changes', 'path_change')):
            try:
                path[key] = int(row[column])
            except (KeyError, ValueError):
                pass
        try:
            path['active'] = bool(int(row['flags'], 16) & MPATH_ACTIVE)
        except (KeyError, ValueError):
            pass
        result.append(path)

    return result


def main():
    if len(sys.argv) < 2:
        print(json.dumps({
            'error': 'Usage: iw.py <command> [device]',
            'commands': {
                'list': 'List all PHY devices',
                'dev': 'List all interfaces grouped by PHY',
                'info': 'Get PHY or interface information (requires device)',
                'survey': 'Get channel survey data (requires interface)',
                'survey-scan': 'Scan all channels, then get survey data (requires radio)',
                'scan': 'Scan all channels, list the networks heard (requires radio)',
                'station': 'Get connected stations in AP mode (requires interface)',
                'link': 'Get link info in station mode (requires interface)',
                'mesh': 'Get mesh parameters in mesh point mode (requires interface)',
                'mpath': 'List the mesh paths of a mesh point (requires interface)',
                'wds': 'List the WDS ports of an access point (requires interface)',
                'caps': 'Get HT/VHT capability bitmasks (requires PHY/radio)'
            },
            'examples': [
                'iw.py list',
                'iw.py dev',
                'iw.py info radio0',
                'iw.py info wlan0',
                'iw.py station wifi0',
                'iw.py link wlan0',
                'iw.py mesh wifi0',
                'iw.py mpath wifi0',
                'iw.py survey wlan0',
                'iw.py survey-scan radio0 passive',
                'iw.py scan radio0',
                'iw.py caps radio0'
            ]
        }, indent=2))
        sys.exit(1)

    command = sys.argv[1]

    try:
        if command == 'list':
            data = parse_list()
        elif command == 'dev':
            data = parse_dev()
        elif command == 'info':
            if len(sys.argv) < 3:
                data = {'error': 'info command requires device argument'}
            else:
                device = sys.argv[2]
                # Auto-detect if device is a PHY (phy*/radio*) or interface
                if device.startswith('phy') or device.startswith('radio'):
                    data = parse_phy_info(device)
                else:
                    data = parse_interface_info(device)
        elif command == 'station':
            if len(sys.argv) < 3:
                data = {'error': 'station command requires interface argument'}
            else:
                data = parse_stations(sys.argv[2])
        elif command == 'link':
            if len(sys.argv) < 3:
                data = {'error': 'link command requires interface argument'}
            else:
                data = parse_link(sys.argv[2])
        elif command == 'mesh':
            if len(sys.argv) < 3:
                data = {'error': 'mesh command requires interface argument'}
            else:
                data = parse_mesh_param(sys.argv[2])
        elif command == 'mpath':
            if len(sys.argv) < 3:
                data = {'error': 'mpath command requires interface argument'}
            else:
                data = parse_mpath(sys.argv[2])
        elif command == 'wds':
            if len(sys.argv) < 3:
                data = {'error': 'wds command requires interface argument'}
            else:
                data = parse_wds_ports(sys.argv[2])
        elif command == 'survey':
            if len(sys.argv) < 3:
                data = {'error': 'survey command requires interface argument'}
            else:
                data = parse_survey(sys.argv[2])
        elif command == 'survey-scan':
            if len(sys.argv) < 3:
                data = {'error': 'survey-scan command requires radio argument'}
            else:
                data = survey_scan(sys.argv[2], 'passive' in sys.argv[3:])
        elif command == 'scan':
            if len(sys.argv) < 3:
                data = {'error': 'Radio name required for scan command'}
            else:
                data = network_scan(sys.argv[2])
        elif command == 'caps':
            if len(sys.argv) < 3:
                data = {'error': 'caps command requires PHY/radio argument'}
            else:
                data = parse_phy_caps(sys.argv[2])
        else:
            data = {'error': f'Unknown command: {command}'}

        print(json.dumps(data, indent=2, ensure_ascii=False))
        if command in ('survey-scan', 'scan') and isinstance(data, dict) and 'error' in data:
            sys.exit(1)

    except Exception as e:
        print(json.dumps({'error': str(e)}))
        sys.exit(1)


if __name__ == '__main__':
    main()
