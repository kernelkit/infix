"""Where ixcont keeps things.

Per-container runtime state lives in tmpfs and is rebuilt on every start.
Only images and named volumes live on flash.  An image is there for one
of two reasons, with a directory each, see image.py.
"""
import os

RUN = "/run/containers"               # confd writes <name>.json here
NETCONF = "/run/container-networks"   # confd writes <ifname>.json here
NETNS = "/run/netns"

VAR = "/var/lib/containers"
IMAGES = os.path.join(VAR, "images")  # loaded or pulled, kept until pruned
CACHE = os.path.join(VAR, "cache")    # fetched or converted for a container
VOLUMES = os.path.join(VAR, "volumes")
PODMAN = os.path.join(VAR, "storage")  # what podman left, see cli.py
BUILTIN = "/lib/oci"                  # images in the system image

CGROUP_ROOT = "/sys/fs/cgroup"

RESOLV_CONF = "/etc/resolv.conf"
RESOLVER_UPSTREAM = "/var/lib/misc/resolv.conf"  # what dnsmasq forwards to


def conf(name):
    return os.path.join(RUN, name + ".json")


def rundir(name):
    return os.path.join(RUN, name)


def state(name):
    return os.path.join(rundir(name), "state.json")


def cgroup(name):
    return f"system/container@{name}/payload"
