Developer's Guide
=================

Please note, by default the `root` account is disabled in Infix NETCONF
builds.  Meaning, the only way to access the system is with the `admin`
account, which is created based on credentials found in the VPD area --
for Qemu devices this is emulated using `qemu_fw_cfg`.

For developers this can be quite frustrating to be blocked from logging
in to debug the system.  The quickest way to enable root login is to
apply the `dev` configuration snippet:

    make apply-dev

See [Configuration Snippets](#configuration-snippets) for more details.

> [!IMPORTANT]
> Please see the [Contributing](#contributing) section, below, for
> details on how to fork and clone when contributing to Infix.

Cloning
-------

When [pre-built releases][0] are not enough, for instance when you want
to add or modify some Open Source components, you can clone the Infix
tree to your PC:

```bash
$ mkdir ~/Projects; cd ~/Projects
$ git clone https://github.com/kernelkit/infix.git
..
$ cd infix/
$ git submodule update --init
..
```

### Customer Builds

Customer builds add product specific device trees, more OSS packages,
e.g., Frr and crun, and sometimes integrates proprietary software.
What's *important to remember*, however, is that they are all made by
setting up Infix as a GIT submodule, similar to how Infix set up a GIT
submodule for Buildroot.

So, in addition to using the customer's specific defconfig(s), one must
also make sure to update *all submodules*, otherwise you will likely end
up with a broken build.

```bash
$ ...
$ git submodule update --init --recursive
                              ~~~~~~~~~~~
```

Other caveats should be documented in the customer specific trees.


Building
--------

> [!TIP]
> For more details, see the Getting Started and System Requirements
> sections of the [excellent Buildroot manual][1].

Buildroot is almost stand-alone, it needs a few locally installed tools
to bootstrap itself.  The most common ones are usually part of the base
install of the OS, but specific ones for building need the following.
The instructions here are for Debian/Ubuntu based systems (YMMV):

```bash
$ sudo apt install bc binutils build-essential bzip2 cpio \
                   diffutils file findutils git gzip      \
                   libncurses-dev libssl-dev perl patch   \
                   python3 rsync sed tar unzip wget       \
                   autopoint bison flex autoconf automake \
                   mtools sbsigntool cryptsetup-bin
```

To build an Infix image; select the target and then make:

    make x86_64_defconfig
    make

Online help is available:

    make help

To see available defconfigs for supported targets, use:

    make list-defconfigs


### Test

Working with the regression test framework, *Infamy*, a few more tools
and services are required on your system:

```bash
$ sudo apt install jq graphviz qemu-system-x86 qemu-system-arm \
				   ethtool gdb-multiarch tcpdump tshark
..
```

The tests themselves run in a container, so `make test` also needs
Docker, or podman:

```bash
$ sudo apt install docker.io
..
```

To be able to build the test specification you also need:

```bash
$ sudo apt-get install python3-graphviz python3-yaml ruby-asciidoctor-pdf
..
```

### Documentation

The documentation is written in Markdown, with GitHub extensions, and
published using [MkDocs, material theme][11].  This means some features
require MkDocs *hinting* which may not render fully when previewing on
GitHub -- this is OK.

MkDocs is packaged and available to install via `apt`, but not all of
the plugins and extensions we rely on are available, so instead we do
recommend using `pipx` to install the necessary tooling:

```bash
$ sudo apt install pipx
$ pipx install mkdocs
$ pipx inject mkdocs mkdocs-material pymdown-extensions mkdocs-callouts mike mkdocs-to-pdf mkdocs-glightbox
```

The `mike` and `mkdocs-to-pdf` packages are used for online versioning
and PDF generation by GitHub Actions, but since every plugin is listed
in `mkdocs.yml`, anyone who wants to preview the documentation has to
install all the tooling.

> [!IMPORTANT]
> MkDocs is also required to **build a WebUI image**.  The build bundles
> the User's Guide into the image (served on-device at `/guide/`), so
> `make` runs `mkdocs build` from `post-build.sh` when the `webui`
> package is selected.  If MkDocs is missing the build still succeeds,
> but the image ships without the on-device guide.  Minimal images and
> any build without the `webui` package skip this step entirely.

A new page in `doc/` is listed in two places, the index in
`doc/README.md` and the `nav` in `mkdocs.yml`, or it is missing from the
online guide.  The manual does not use the product name, write "the
device" or "the system" instead.

CLI examples use the prompt `admin@example`.  Do not paste the hostname
of the device the example was run on, like `admin@test-00-01-00`.  A
real hostname is fine when the example is about the name itself, as in
the mDNS section of `doc/discovery.md`.

Preview with:

```
$ cd ~/src/infix/
$ mkdocs serve
```


Development
-----------

Developing with Infix is the same as [developing with Buildroot][4].
When working with a package, be it locally kept sources, or when using
[`local.mk`](override-package.md), you only want to rebuild the parts
you have modified:

    make foo-rebuild

or

    make foo-reconfigure

or, as a last resort when nothing seems to bite:

    make foo-dirclean foo-rebuild

As shown here, you can combine multiple build targets and steps in one
go, like this:

    make foo-rebuild bar-rebuild all run

This rebuilds (and installs) `foo` and `bar`, the `all` target calls
on Buildroot to finalize the target filesystem and generate the images.
The final `run` argument is explained below.

To keep a build for a second board, give it its own output directory,
every target takes `O=`:

    make O=output_x86 x86_64_defconfig
    make O=output_x86

The virtual test environment only boots x86_64 images, see
[Regression Testing](testing.md).

Do not remove `output/images/` to get fresh images, a plain `make`
already regenerates them.  The kernel and the bootloader are installed
there only once, so without them the next build stops on a missing
file, e.g., `barebox.efi`.  To recover, have the packages install their
images again:

    rm output/build/*/.stamp_images_installed
    make

Settings from `make run-menuconfig` and the configuration saved in a
`make run` instance are also kept in `output/images/`, and are lost
with it.

#### Patching a Package

Patches in `patches/foo/`, and kernel patches in `patches/linux/<ver>/`,
are applied when the package is extracted.  A new or changed patch is
therefore only picked up by `make foo-dirclean foo`, not by
`foo-rebuild`.

Every patch series is maintained as commits on a branch in a Kernelkit
[fork][12] of the upstream project, never as hand-edited files in
`patches/`.  The branch is based on the exact version the package pins
and named after it with a `-kkit` suffix, e.g. `v4.4-kkit` in
`kernelkit/linuxptp`.  Forks of projects we already track, the kernel,
Buildroot and FRR, have their own naming, see below.

The package recipe always pins the upstream site and version, never a
commit on the fork.  The fork only hosts the branch; a release that
pins a fork commit stops building the day that branch is rebased.

To add or change a patch:

1. Fork the project under the `kernelkit` organization if it is not
   there yet, and add the fork as a remote in your clone

1. Check out the `-kkit` branch, or create it from the pinned version
   tag when the package has no patches yet

        git checkout -b v4.4-kkit v4.4

1. Make the change as one commit per fix, with a commit message that
   says why, as for any other commit.  Fold fixes to an earlier patch
   into that commit rather than adding a patch on top

1. Regenerate the whole series, then push the branch

        rm patches/linuxptp/*.patch
        git -C ../linuxptp format-patch --no-signoff --no-encode-email-headers \
            --no-cover-letter --no-signature -o patches/linuxptp v4.4..v4.4-kkit
        git -C ../linuxptp push kkit v4.4-kkit

1. Rebuild from scratch and commit the new series in Infix

        make linuxptp-dirclean linuxptp

When the package is bumped, rebase the `-kkit` branch onto the new
version, drop patches that landed upstream, and push it under the new
name.  The patches `patches/` holds are then always a plain export of
the branch, so a reviewer can read the series as commits on GitHub.


### Configuration Snippets

Infix ships a set of Kconfig fragments in `configs/snippets/` that can
be merged into your active `.config` on demand.  This avoids polluting
defconfigs with settings that are only useful during development.

To see what snippets are available:

    make list-snippets

To apply a single snippet to the current output directory:

    make apply-dev          # enable root login
    make apply-ext4         # build an ext4 rootfs (needed for boards
                            # whose bootloader lacks squashfs support,
                            # e.g. Marvell ESPRESSObin)
    make apply-mirror       # prefer an internal download mirror
                            # (BR2_PRIMARY_SITE) over upstream sites,
                            # see utils/mirror-sync.sh for populating it
    make apply-aarch64-ddi  # build DDI images booted by Barebox as an
                            # EFI payload, instead of FIT images
                            # (aarch64 only)
    make apply-ddi-4k       # generate DDI images for storage with
                            # 4096 byte sectors, e.g. some UFS and
                            # NVMe disks

The `apply-*` targets require an existing `.config` (i.e. you must have
already run a `make <board>_defconfig`).  The snippet is merged using
Buildroot's `merge_config.sh`, so it behaves like `make menuconfig`:
unrelated settings are preserved, conflicting ones are overridden.

To apply **all** snippets at once and then build:

    make dev

This is the recommended one-shot command for setting up a development
build from a freshly selected defconfig.


### Interface Quirks

What a network interface cannot do, or does differently, is kept out of
the code in `/etc/interface-quirks.json`, shipped from
`board/common/rootfs`, and the product's `/etc/product/interface-quirks.json`
from its `board/<arch>/<board>/rootfs/usr/share/product/<compatible>/`
directory, which overrides the former entry by entry.  Each entry names
an interface, or a pattern matching several, and holds its quirks:

```json
{
    "sfp1": {
        "comment": "Reports it supports autoneg, but if setting it, dagger crashes",
        "broken-autoneg": true
    },
    "@driver=sparx5-switch": {
        "qos-trust-order": ["pcp", "dscp", "dscp-pcp"],
        "qos-root-qdisc": ["ets", "mqprio", "taprio"]
    }
}
```

An `@driver=<name>` entry matches every interface whose device is bound
to that kernel driver, as `/sys/class/net/<if>/device/uevent` names it,
which is how the ports of a switch chip are told apart from the rest.
An `@ethtool:<field>=<value>;...` entry matches on the `ethtool -i`
output of a running interface, for pluggable hardware such as Wi-Fi
cards.  A quirk is a flag when its value is `true`, read with
`iface_has_quirk()` in `confd` and `has-quirk` from shell, and a value,
a list or a number, when the code needs more than a yes, read with
`iface_quirk()` and from the `quirks` package of `yangerd`.  Boards
with the same chip share an entry by symlinking their product file.

### YANG Model

When making changes to the `confd` and `statd` services, you will often
need to update the YANG models.  If you are adding a new YANG module,
it's best to follow the structure of an existing one.  However, before
making any changes, **always discuss them with the Infix core team**.
This helps avoid issues later in development and makes pull request
reviews smoother.

Each `infix-*.yang` model has a companion symlink named after its
current revision, e.g., `infix-system@2025-01-01.yang -> infix-system.yang`.
Add a new revision at most once per release cycle; further changes in
the same cycle go into that revision.  When you do add one, re-point the
symlink and update the dated filename in `src/confd/yang/confd.inc`,
otherwise the confd package fails to install its modules.  Submodules,
like `infix-if-wifi`, are not listed there.

The CLI help text is the first line of a node's description, so start
every description with a short, complete sentence, followed by a blank
line and any details:

```yang
leaf ssid {
  type string;
  description
    "Network name.

     Absent for a hidden network, which does not announce its name.";
}
```

Descriptions are read by operators, keep daemon and driver names out
of them.

### Configuration Migration

> [!IMPORTANT]
> Whenever a YANG model change makes existing `startup-config` files
> incompatible — removing a node, renaming a key, restructuring a
> container — you **must** include a migration script so that devices
> upgrading in the field are not left unbootable.

Migration scripts live in `src/confd/share/migrate/<version>/` where
`<version>` is the confd version (defined in `src/confd/configure.ac`)
that introduces the breaking change.  Each script receives the path to
the startup configuration file as its first argument and must edit it
in-place.  Scripts are run in lexicographic order, so prefix them with
a number (e.g. `40-my-change.sh`).

Static configuration files in the tree, e.g., the per-product
`factory-config.cfg`, must follow suit.  Do not edit their version by
hand, that skips the syntax changes.  Instead, run them through the
same migration scripts and review the result with `git diff`:

    make migrate-configs

This covers all `*-config.cfg` files in every br2-external tree listed
in `BR2_EXTERNAL`.  A spin of Infix can therefore forward the target to
the Infix `Makefile` to have its own static configurations migrated.

See `src/confd/share/migrate/1.6/40-bridge-port-remove-ip.sh` for a
worked example, and the [Configuration Migration][upgrade-migration]
section of the Upgrade documentation for the user-facing side of this
mechanism.

[upgrade-migration]: upgrade.md#configuration-migration

### `confd`

The Infix `src/confd/` is the engine of the system.  Currently it is a
plugin for `systemd-plugind` and contains XPath subscriptions to all the
supported YANG models.

There are essentially two ways of adding support for a new YANG model:

 - The [sysrepo way][3], or
 - The Infix way, using libsrx (the `lydx_*()` functions)

The former is well documented in sysrepo, and the latter is best taught
by example, e.g., `src/confd/src/dhcp-client.c`.  Essentially libsrx is a
way of traversing the libyang tree instead of fetching changes by XPath.

When working with `confd` you likely want to enable full debug mode,
this is how you do it:

 1. Open the file `package/confd/confd.conf`
 2. Uncomment the first line `set DEBUG=1`
 3. Change the following line to add `-v3` at the end

        [S12345] sysrepo-plugind -f -p /run/confd.pid -n -- Configuration daemon

to:

    [S12345] sysrepo-plugind -f -p /run/confd.pid -n -v3 -- Configuration daemon

Now you can rebuild `confd`, just as described above, and restart Infix:

    make confd-rebuild all run

`confd` owns all configuration: it is the only daemon that creates
interfaces and writes files in `/etc`.  A missing or wrong interface is
therefore a `confd` bug, while missing or stale operational data is a
`statd` bug.  A few things that are easy to get wrong:

 - The change diff for a deleted node carries only its keys, so tear
   down from the running configuration or the system state
 - The generated `*.ip` scripts run with `ip -batch`, the first failing
   line skips the rest of that interface's script
 - Interfaces are ordered explicitly, a type that needs its parent first
   gets a `<type>_add_deps()`, see `vlan_add_deps()`


### `statd` and `yangerd`

Operational data comes from two daemons.  `yangerd`, in `src/yangerd`,
collects it: it follows netlink, D-Bus, inotify and the daemons' own
event channels, and keeps every module ready as YANG-shaped JSON.
`statd`, in `src/statd`, owns the sysrepo side: it subscribes to the
`operational` datastore per module, asks yangerd over
`/run/yangerd.sock` when a client reads, and hands the answer to
libyang.  New data goes in yangerd.  Read `src/yangerd/README.md`
before changing it, it says what is event driven, what is polled and
why a new poll needs agreement first.

Operational data replaces the running configuration rather than being
merged with it, so a leaf that exists only in the configuration is absent
from operational data.  Only add a leaf to a collector when the live
system can report it.

To apply changes, rebuild the image:

    make yangerd-rebuild statd-rebuild all

The Go unit tests run on the host, from `src/yangerd`:

    go test ./...

On a DUT, `yangerctl` shows what yangerd has, without sysrepo in
between:

    admin@example:~$ sudo yangerctl get /ietf-interfaces:interfaces
    admin@example:~$ sudo yangerctl health

When a GET comes back empty or incomplete, look in `/var/log/syslog`.
statd logs every value libyang rejects as `yangerd: dropping ...`, and
yangerd logs failed queries.  For more, set `YANGERD_LOG_LEVEL=debug` in
`/etc/default/yangerd` and run `initctl restart yangerd`.

Values that are expensive to read, or that change the system, are not
operational data but YANG actions handled by confd, for example the Wi-Fi
`scan` and the bridge `get-forwarding-database`.


## Upgrading Packages

The steps below describe upgrading on `main`.  Maintained release
branches take the same kernel and Buildroot patch bumps, ported from
`main` when a patch release is scheduled.  See [Releases &
Support](releases.md) for what may go into such a release.

### Buildroot

The Kernelkit team maintains an internal [fork of Buildroot][9], with
branches following the naming scheme `YYYY.MM.patch-kkit`
e.g. `2025.02.1-kkit`, which means a new branch should be created
whenever Buildroot is updated. These branches should contain **only**
changes to existing packages (but no new patches), modifications to
Buildroot itself or upstream backports.

The team tracks the latest Buildroot LTS (Long-Term Support) release and
updates.  The impact of minor LTS release upgrades is expected to have a
very low impact and should be done as soon there is a patch release of a
Buildroot LTS available.

Besides upstream backports, the `-kkit` branches carry upgrades of a few
critical packages, FRR in particular, kept newer than the Buildroot LTS
itself provides.  They ride along when the branch is rebased onto the
next upstream release, which is why the order matters:

> [!IMPORTANT]
> Upgrade the packages the fork owns **before** bumping Buildroot, each
> as its own commit with its own ChangeLog entry.  Bumping Buildroot
> alone pulls them in as a side effect of moving the submodule pointer,
> where neither the reviewer nor the release notes see them.

I.e., two separate commits in Infix, in this order:

    Bump FRR to 10.5.5
    Bump buildroot to 2025.02.18

> **Depending on your setup, follow the appropriate steps below.**

#### Repo locally cloned already

1. Navigate to the Buildroot directory

        cd buildroot/

1. Pull the latest changes from KernelKit

        git pull

1. Fetch the latest tags from upstream

        git fetch upstream --tags

#### No local repo yet

1. Clone the Kernelkit Buildroot repository

        git clone git@github.com:kernelkit/buildroot.git

1. Add the upstream remote

        git remote add upstream https://gitlab.com/buildroot.org/buildroot.git

1. Checkout old KernelKit branch
 
        git checkout 2025.02.1-kkit
 
> [!NOTE] 
> Below, it is **not** allowed to rebase the branch when bumped in Infix.

#### Continue Here

1. Upgrade any packages the fork owns, e.g. FRR, on the **current**
   `-kkit` branch, then bump the submodule in Infix and land that on
   its own.  The rebase below carries the upgrade to the new branch

1. Create a new branch based on the **previous** KernelKit Buildroot
   release (e.g.  `2025.02.1-kkit`) and name it according to the naming
   scheme (e.g. `2025.02.2-kkit`)

        git checkout -b 2025.02.2-kkit

1. Rebase the new branch onto the corresponding upstream release

        git rebase 2025.02.2

1. Push the new branch and tags

        git push origin 2025.02.2-kkit --tags

1. In Infix, checkout new branch of Buildroot

        cd buildroot
        git fetch
        git checkout 2025.02.2-kkit

1. Commit and push the changes.  *Remember to update the ChangeLog!*

1. Create a pull request.

> [!NOTE] 
> Remember to set the pull request label to `ci:main` to ensure full CI
> coverage.


### Linux kernel

The KernelKit team maintains an internal [fork of Linux kernel][10],
with branches following the naming scheme `kkit-linux-[version].y`,
e.g. `kkit-6.12.y`, which means a new branch should be created whenever
the major kernel version is updated. This branch should contain *all*
kernel patches used by Infix.

The team tracks the latest Linux kernel LTS (Long-Term Support) release
and updates.  The upgrade of LTS minor releases is expected to have low
impact and should be done as soon as a patch release of the LTS Linux
kernel is available.

#### Repo locally cloned already

- ./utils/kernel-upgrade.sh /path/to/linux/tree [base-branch]
- Update Changelog
- push and create a pull request

> [!NOTE] 
> Remember to set the pull request label to `ci:main` to ensure full CI
> coverage.

The kernel series is read from the defconfigs on the base branch, which
defaults to `main`.  A nightly workflow runs the same script for `main`
and for the two newest `vYY.MM.x` release branches, and opens a pull
request against each when kernel.org has a newer patch level.


Testing
-------

Manual testing can be done using Qemu by calling <kbd>make run</kbd>,
see also [Infix in Virtual Environments](virtual.md), or on a physical
device by upgrading to the latest build or "[netbooting](netboot.md)"
and running the image from RAM.  The latter is how most board porting
work is done -- **much quicker** change-load-test cycles.

The Infix automated test suite is built around Qemu and [Qeneth][2], see:

 * [Regression Testing with Infamy](testing.md)
 * [Docker Image](https://github.com/kernelkit/infix/blob/main/test/docker/README.md)

With any new feature added to Infix, it is essential to include relevant
test case(s).  See the [Test Development](testing.md#test-development)
section for guidance on adding test cases.


Reviewing
---------

While reviewing a pull request, you might find yourself wanting to play
around with a VM running that _exact_ version.  For such occasions,
[gh-dl-artifact.sh][8] is your friend in need!  It employs the [GitHub
CLI (gh)](https://cli.github.com) to locate a prebuilt image from our CI
workflow, download it, and prepare a local output directory from which
you can launch both `make run` instances, and run regression tests with
`make test` and friends.

For example, if you are curious about how PR 666 behaves in some
particular situation, you can use `gh` to switch to that branch, from
which `gh-dl-artifact.sh` can then download and prepare the
corresponding image for execution with our normal tooling:

    gh pr checkout 666
    ./utils/gh-dl-artifact.sh
    cd x-artifact-a1b2c3d4-x86_64
    make run

> [!NOTE]
> CI artifacts are built from a merge commit of the source and target
> branches.  Therefore, the version in the Infix banner will not match
> the SHA of the commit you have checked out.

Contributing
------------

Infix is built from many components, when contributing you need to set
up your own fork, create a local branch for your change, push to your
fork, and then use GitHub to create a *Pull Reqeuest*.

For this to work as *painlessly as possible* for everyone involved:

 1. Fork Infix to your own user or organization[^1]
 1. Fork all the Infix submodules, e.g., `kernelkit/buildroot` to your
    own user or organization as well
 1. Clone your fork of Infix to your laptop/workstation
 1. [Deactivate the Actions][6] you don't want in your fork
 1. Please read the [Contributing Guidelines][5] as well!

```bash
$ cd ~/Projects
$ git clone https://github.com/YOUR_USER_NAME/infix.git
...
$ cd infix/
$ git submodule update --init
...
```

> [!NOTE]
> When updating/synchronizing with upstream Infix changes you may have
> to synchronize your forks as well.  GitHub have a `Sync fork` button
> in the GUI for your fork for this purpose.  A cronjob on your server
> of choice can do this for you with the [GitHub CLI tool][7].

CI on a pull request is controlled with two labels.  With neither, the
minimal images are built and the default tests run.

 - `ci:main` builds the full images and runs the complete test suite
 - `ci:skip` builds nothing, for changes that cannot affect the image,
   e.g. a ChangeLog fixup after another branch landed.  Adding it to an
   open pull request also stops a build already running

[^1]: Organizations should make sure to lock the `main` (or `master`)
    branch of their clones to ensure members do not accidentally merge
    changes there.  Keeping these branches in sync with upstream Infix
    is highly recommended as a baseline and reference.  For integration
    of local changes another company-specific branch can be used instead.

[0]: https://github.com/kernelkit/infix/releases
[1]: https://buildroot.org/downloads/manual/manual.html
[2]: https://github.com/wkz/qeneth
[3]: https://netopeer.liberouter.org/doc/sysrepo/master/html/
[4]: https://buildroot.org/downloads/manual/manual.html#_developer_guide
[5]: https://github.com/kernelkit/infix/blob/main/.github/CONTRIBUTING.md
[6]: https://docs.github.com/en/actions/managing-workflow-runs-and-deployments/managing-workflow-runs/disabling-and-enabling-a-workflow
[7]: https://cli.github.com/
[8]: https://github.com/kernelkit/infix/blob/main/utils/gh-dl-artifact.sh
[9]: https://github.com/kernelkit/buildroot
[10]: https://github.com/kernelkit/linux
[11]: https://squidfunk.github.io/mkdocs-material/
[12]: https://github.com/kernelkit
