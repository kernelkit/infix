"""Minimal ethtool netlink client, names and values as 'ethtool --json' prints them."""

import socket
import struct

NETLINK_GENERIC = 16
NLMSG_ERROR = 2
NLM_F_REQUEST = 1
NLA_F_NESTED = 0x8000
NLA_TYPE_MASK = 0x3fff

GENL_ID_CTRL = 16
CTRL_CMD_GETFAMILY = 3
CTRL_ATTR_FAMILY_ID = 1
CTRL_ATTR_FAMILY_NAME = 2

ETHTOOL_MSG_TSINFO_GET = 25
ETHTOOL_A_HEADER_DEV_NAME = 2
ETHTOOL_A_BITSET_NOMASK = 1
ETHTOOL_A_BITSET_BITS = 3
ETHTOOL_A_BITSET_BITS_BIT = 1
ETHTOOL_A_BITSET_BIT_INDEX = 1
ETHTOOL_A_BITSET_BIT_NAME = 2
ETHTOOL_A_BITSET_BIT_VALUE = 3
ETHTOOL_A_TSINFO_HEADER = 1
ETHTOOL_A_TSINFO_TIMESTAMPING = 2
ETHTOOL_A_TSINFO_TX_TYPES = 3
ETHTOOL_A_TSINFO_RX_FILTERS = 4
ETHTOOL_A_TSINFO_PHC_INDEX = 5
ETHTOOL_A_TSINFO_HWTSTAMP_PROVIDER = 7
ETHTOOL_A_TS_HWTSTAMP_PROVIDER_INDEX = 1
ETHTOOL_A_TS_HWTSTAMP_PROVIDER_QUALIFIER = 2

HWTSTAMP_QUALIFIERS = {
    0: "Precise (IEEE 1588 quality)",
    1: "Approximate",
}


def _attr(kind, data):
    alen = 4 + len(data)
    return struct.pack("HH", alen, kind) + data + b"\0" * (-alen % 4)


def _attrs(data):
    out = []
    while len(data) >= 4:
        alen, kind = struct.unpack_from("HH", data)
        if alen < 4:
            break
        out.append((kind & NLA_TYPE_MASK, data[4:alen]))
        data = data[(alen + 3) & ~3:]
    return out


def _u32(data):
    return struct.unpack("I", data)[0]


def _bits(data):
    """Names of the bits set in an ethtool bitset"""
    tb = dict(_attrs(data))
    is_list = ETHTOOL_A_BITSET_NOMASK in tb
    names = []
    for kind, data in _attrs(tb.get(ETHTOOL_A_BITSET_BITS, b"")):
        if kind != ETHTOOL_A_BITSET_BITS_BIT:
            continue

        bit = dict(_attrs(data))
        if not is_list and ETHTOOL_A_BITSET_BIT_VALUE not in bit:
            continue

        name = bit.get(ETHTOOL_A_BITSET_BIT_NAME)
        if name:
            names.append(name.rstrip(b"\0").decode())
        else:
            names.append(f"bit{_u32(bit[ETHTOOL_A_BITSET_BIT_INDEX])}")
    return names


class Ethtool:
    def __init__(self):
        self.sock = socket.socket(socket.AF_NETLINK, socket.SOCK_RAW,
                                  NETLINK_GENERIC)
        self.sock.settimeout(5)
        self.sock.bind((0, 0))

        name = _attr(CTRL_ATTR_FAMILY_NAME, b"ethtool\0")
        tb = self._request(GENL_ID_CTRL, CTRL_CMD_GETFAMILY, name)
        self.family = struct.unpack("H", tb[CTRL_ATTR_FAMILY_ID])[0]

    def close(self):
        self.sock.close()

    def _request(self, family, cmd, attrs):
        msg = struct.pack("IHHIIBBH", 20 + len(attrs), family, NLM_F_REQUEST,
                          0, 0, cmd, 1, 0)
        self.sock.send(msg + attrs)

        data = self.sock.recv(65536)
        mlen, kind = struct.unpack_from("IH", data)
        if kind == NLMSG_ERROR:
            raise OSError(-struct.unpack_from("i", data, 16)[0],
                          "netlink request failed")
        return dict(_attrs(data[20:mlen]))

    def tsinfo(self, ifname):
        """Time stamping capabilities of ifname, see 'ethtool -T'"""
        dev = _attr(ETHTOOL_A_HEADER_DEV_NAME, ifname.encode() + b"\0")
        hdr = _attr(ETHTOOL_A_TSINFO_HEADER | NLA_F_NESTED, dev)
        tb = self._request(self.family, ETHTOOL_MSG_TSINFO_GET, hdr)

        caps = {
            "capabilities": _bits(tb.get(ETHTOOL_A_TSINFO_TIMESTAMPING, b"")),
            "tx-types":     _bits(tb.get(ETHTOOL_A_TSINFO_TX_TYPES, b"")),
            "rx-filters":   _bits(tb.get(ETHTOOL_A_TSINFO_RX_FILTERS, b"")),
        }

        # Like ethtool, a provider replaces phc-index
        if ETHTOOL_A_TSINFO_HWTSTAMP_PROVIDER in tb:
            prov = dict(_attrs(tb[ETHTOOL_A_TSINFO_HWTSTAMP_PROVIDER]))
            qual = _u32(prov[ETHTOOL_A_TS_HWTSTAMP_PROVIDER_QUALIFIER])
            caps["hwtstamp-provider-index"] = \
                _u32(prov[ETHTOOL_A_TS_HWTSTAMP_PROVIDER_INDEX])
            caps["hwtstamp-provider-qualifier"] = \
                HWTSTAMP_QUALIFIERS.get(qual, "unsupported")
        elif ETHTOOL_A_TSINFO_PHC_INDEX in tb:
            caps["phc-index"] = _u32(tb[ETHTOOL_A_TSINFO_PHC_INDEX])

        return caps
