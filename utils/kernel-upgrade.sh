#!/bin/bash
#
# Automated kernel upgrade test script for stable kernels
# Run from the infix directory and specify the path to the linux kernel tree
#
# Usage: ./utils/kernel-upgrade.sh <path-to-linux-dir> [base-branch] [branch-name]
#
# The kernel series, e.g. 6.18, is read from the defconfigs on the base
# branch, which is main or a release branch like v26.08.x.
#

set -e -o pipefail

# Parse arguments
if [ $# -lt 1 ] || [ $# -gt 3 ]; then
    echo "Usage: $0 <path-to-linux-dir> [base-branch] [branch-name]"
    exit 1
fi

LINUX_DIR="$1"
BASE_BRANCH="${2:-main}"
INFIX_BRANCH="${3:-kernel-upgrade}"

# Configuration
SCRIPT_DIR="$(dirname "$(readlink -f "$0")")"
INFIX_DIR="$(git rev-parse --show-toplevel)"
UPSTREAM_REMOTE="upstream"
UPSTREAM_URL="https://git.kernel.org/pub/scm/linux/kernel/git/stable/linux.git"
KKIT_REMOTE="origin"

# Detect if running in CI (GitHub Actions sets CI=true)
if [ "${CI:-false}" = "true" ]; then
    KKIT_URL="https://github.com/kernelkit/linux.git"
else
    KKIT_URL="git@github.com:kernelkit/linux.git"
fi

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

log_info() {
    echo -e "${GREEN}[INFO]${NC} $1"
}

log_warn() {
    echo -e "${YELLOW}[WARN]${NC} $1"
}

log_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Check if directories exist
check_directories() {
    log_info "Checking directories..."

    if [ ! -d "$LINUX_DIR" ]; then
        log_info "Linux directory '$LINUX_DIR' not found, cloning..."
        # Clone to parent directory if LINUX_DIR is a relative path without slashes
        if [[ "$LINUX_DIR" != */* ]]; then
            CLONE_TARGET="../$LINUX_DIR"
            log_info "Cloning to $CLONE_TARGET (parent directory)"
        else
            CLONE_TARGET="$LINUX_DIR"
        fi

        if git clone "$KKIT_URL" "$CLONE_TARGET"; then
            log_info "Successfully cloned linux repository"
            # Update LINUX_DIR to the actual path
            LINUX_DIR="$CLONE_TARGET"
        else
            log_error "Failed to clone linux repository"
            exit 1
        fi
    fi

    if [ ! -d "$INFIX_DIR" ]; then
        log_error "Infix directory '$INFIX_DIR' not found"
        exit 1
    fi

    if [ ! -f "$SCRIPT_DIR/kernel-refresh.sh" ]; then
        log_error "Kernel refresh script not found at $SCRIPT_DIR/kernel-refresh.sh"
        exit 1
    fi
}

# Setup remotes for linux kernel tree
setup_linux_remotes() {
    log_info "Setting up linux kernel remotes..."

    # Add or update upstream remote (kernel.org via HTTPS)
    if git -C "$LINUX_DIR" remote get-url "$UPSTREAM_REMOTE" &>/dev/null; then
        log_info "Updating $UPSTREAM_REMOTE remote URL"
        git -C "$LINUX_DIR" remote set-url "$UPSTREAM_REMOTE" "$UPSTREAM_URL"
    else
        log_info "Adding $UPSTREAM_REMOTE remote"
        git -C "$LINUX_DIR" remote add "$UPSTREAM_REMOTE" "$UPSTREAM_URL"
    fi

    # Add or update kkit remote (github via SSH)
    if git -C "$LINUX_DIR" remote get-url "$KKIT_REMOTE" &>/dev/null; then
        log_info "Updating $KKIT_REMOTE remote URL"
        git -C "$LINUX_DIR" remote set-url "$KKIT_REMOTE" "$KKIT_URL"
    else
        log_info "Adding $KKIT_REMOTE remote"
        git -C "$LINUX_DIR" remote add "$KKIT_REMOTE" "$KKIT_URL"
    fi
}

# Update linux kernel tree
update_linux_kernel() {
    log_info "Processing linux kernel tree..."

    # Ensure we're on the correct branch
    log_info "Checking out branch $LINUX_BRANCH"
    git -C "$LINUX_DIR" checkout "$LINUX_BRANCH"

    # Get current version before update
    CURRENT_VERSION=$(git -C "$LINUX_DIR" describe --tags 2>/dev/null || echo "unknown")
    log_info "Current version: $CURRENT_VERSION"

    # Fetch from upstream (kernel.org)
    log_info "Fetching latest kernel updates from upstream..."
    git -C "$LINUX_DIR" fetch "$UPSTREAM_REMOTE"

    # Fetch from kkit remote
    log_info "Fetching from kkit remote..."
    git -C "$LINUX_DIR" fetch "$KKIT_REMOTE"

    # Pull changes from kkit remote
    log_info "Pulling latest changes from $KKIT_REMOTE..."
    git -C "$LINUX_DIR" pull "$KKIT_REMOTE" "$LINUX_BRANCH"
}

# Rebase on new kernel
rebase_kernel() {
    log_info "Rebasing on new kernel release..."

    # Find the latest tag from upstream matching requested major
    LATEST_TAG=$(git -C "$LINUX_DIR" tag -l "v${SERIES}.*" | sort -V | tail -n1)

    if [ -z "$LATEST_TAG" ]; then
        log_error "No tags found matching v${SERIES}.*"
        exit 1
    fi

    log_info "Latest kernel tag: $LATEST_TAG"
    log_info "Rebasing $LINUX_BRANCH on $LATEST_TAG..."

    if git -C "$LINUX_DIR" rebase "$LATEST_TAG"; then
        log_info "Rebase successful"
    else
        log_error "Rebase failed. Manual intervention required."
        log_info "Run 'git rebase --abort' to cancel or resolve conflicts manually"
        exit 1
    fi
}

# Create the infix branch and find out which kernel series it tracks
prepare_infix() {
    log_info "Processing infix tree..."

    # Fetch latest changes
    log_info "Fetching latest changes..."
    git fetch origin

    # Update base branch
    log_info "Updating $BASE_BRANCH branch..."
    git checkout "$BASE_BRANCH"
    git pull origin "$BASE_BRANCH"

    # Check if branch exists and remove it
    if git show-ref --verify --quiet "refs/heads/$INFIX_BRANCH"; then
        log_info "Branch $INFIX_BRANCH exists, removing it..."
        git branch -D "$INFIX_BRANCH"
    fi

    # Create fresh branch from base
    log_info "Creating fresh $INFIX_BRANCH from $BASE_BRANCH..."
    git checkout -b "$INFIX_BRANCH"

    # Get old kernel version from defconfig
    OLD_VERSION=$(grep 'BR2_LINUX_KERNEL_CUSTOM_VERSION_VALUE=' configs/aarch64_defconfig | cut -d'"' -f2)

    if [ -z "$OLD_VERSION" ]; then
        log_error "Could not determine old kernel version from configs/aarch64_defconfig"
        exit 1
    fi

    log_info "Old kernel version: $OLD_VERSION"

    SERIES="${OLD_VERSION%.*}"
    LINUX_BRANCH="kkit-linux-$SERIES.y"
    log_info "Kernel series: $SERIES"
}

# Run kernel refresh and commit the result
update_infix() {
    # Get new kernel version from linux tree
    NEW_VERSION=$(cd "$LINUX_DIR" && git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//')

    if [ -z "$NEW_VERSION" ]; then
        log_error "Could not determine new kernel version"
        exit 1
    fi

    log_info "New kernel version: $NEW_VERSION"

    # Check if versions are the same
    if [ "$OLD_VERSION" = "$NEW_VERSION" ]; then
        log_info "Kernel version unchanged ($OLD_VERSION), nothing to do"
        exit 0
    fi

    # Run kernel refresh script
    KERNEL_PATH="$(cd "$LINUX_DIR" && pwd)"
    PATCH_DIR="$INFIX_DIR/patches/linux/$NEW_VERSION"
    DEFCONFIG_DIR="$INFIX_DIR/configs"

    log_info "bash $SCRIPT_DIR/kernel-refresh.sh -k \"$KERNEL_PATH\" -o \"$OLD_VERSION\" -t \"v$NEW_VERSION\" -p \"$PATCH_DIR\" -d \"$DEFCONFIG_DIR\""
    log_info "Running kernel refresh script..."
    if bash "$SCRIPT_DIR/kernel-refresh.sh" -k "$KERNEL_PATH" -o "$OLD_VERSION" -t "v$NEW_VERSION" -p "$PATCH_DIR" -d "$DEFCONFIG_DIR"; then
        log_info "Kernel refresh completed successfully"
    else
        log_error "Kernel refresh failed"
        exit 1
    fi

    # Update changelog
    update_changelog "$NEW_VERSION"

    # Commit all changes
    log_info "Committing changes to infix..."
    git -C "$INFIX_DIR" add -A
    if git -C "$INFIX_DIR" diff-index --quiet HEAD --; then
        log_info "No changes to commit"
    else
        git -C "$INFIX_DIR" commit -m "Upgrade Linux kernel to $NEW_VERSION"
        log_info "Changes committed"
    fi
}

# Open an UNRELEASED section for the release following the latest one,
# the next patch release on a release branch, else the next month
add_unreleased_section() {
    local LAST NEXT YY MM PATCH

    LAST=$(echo "$1" | sed -n 's/^\[\(v[0-9]\+\.[0-9]\+\.[0-9]\+\)\].*/\1/p')
    if [ -z "$LAST" ]; then
        log_error "Could not parse the latest release from ChangeLog.md: $1"
        exit 1
    fi

    IFS=. read -r YY MM PATCH <<< "${LAST#v}"
    if [[ "$BASE_BRANCH" =~ ^v[0-9]+\.[0-9]+\.x$ ]]; then
        NEXT=$(printf 'v%s.%s.%d' "$YY" "$MM" $((PATCH + 1)))
    elif [ "$MM" = "12" ]; then
        NEXT=$(printf 'v%d.01.0' $((YY + 1)))
    else
        NEXT=$(printf 'v%s.%02d.0' "$YY" $((10#$MM + 1)))
    fi

    log_info "No UNRELEASED section in ChangeLog.md, adding one for $NEXT"
    awk -v next_ver="$NEXT" '
        /^\[v[0-9]/ && !done {
            print "[" next_ver "][UNRELEASED]"
            print "-------------------------"
            print ""
            print "### Changes"
            print ""
            print ""
            done=1
        }
        {print}
    ' doc/ChangeLog.md > doc/ChangeLog.md.tmp && mv doc/ChangeLog.md.tmp doc/ChangeLog.md
    sed -i "s|^\(\[UNRELEASED\]: .*/compare/\).*\.\.\.HEAD|\1$LAST...HEAD|" doc/ChangeLog.md
}

# Update ChangeLog.md with new kernel version
update_changelog() {
    local NEW_VERSION="$1"

    log_info "Updating ChangeLog.md..."
    if [ ! -f "doc/ChangeLog.md" ]; then
        log_warn "doc/ChangeLog.md not found, skipping changelog update"
        return 0
    fi

    # Check if the latest release is UNRELEASED (first release header in file)
    FIRST_RELEASE=$(grep -m1 "^\[v" doc/ChangeLog.md)
    if ! echo "$FIRST_RELEASE" | grep -q "\[UNRELEASED\]"; then
        add_unreleased_section "$FIRST_RELEASE"
    fi

    # Extract just the UNRELEASED section (from start until next version header)
    UNRELEASED_SECTION=$(awk '/^\[v[0-9]/ { count++; if (count == 2) exit } { print }' doc/ChangeLog.md)

    # Check if there's already a kernel upgrade entry in the UNRELEASED section
    # Match both plain and bold formats: "- Upgrade Linux" or "- Upgrade **Linux"
    if echo "$UNRELEASED_SECTION" | grep -qE "^- Upgrade (\*\*)?Linux kernel to"; then
        # Update existing kernel upgrade line using sed (first match only)
        sed -i '0,/^- Upgrade \(\*\*\)\?Linux kernel to .*/s//- Upgrade Linux kernel to '"$NEW_VERSION"' (LTS)/' doc/ChangeLog.md
        log_info "Updated existing kernel version entry to $NEW_VERSION"
    else
        # Add new kernel upgrade entry after the first "### Changes" in the UNRELEASED section.
        # Use getline to peek at the line following "### Changes" so we can preserve it:
        # - blank line: print it, then insert kernel entry (normal case)
        # - non-blank line: insert kernel entry first, then print the consumed line
        #   (guards against silently dropping existing entries, e.g. a Buildroot upgrade)
        awk -v new_line="- Upgrade Linux kernel to $NEW_VERSION (LTS)" '
            /^### Changes/ && !done {
                print
                getline
                if (NF == 0) {
                    print
                    print new_line
                } else {
                    print new_line
                    print
                }
                done=1
                next
            }
            {print}
        ' doc/ChangeLog.md > doc/ChangeLog.md.tmp && mv doc/ChangeLog.md.tmp doc/ChangeLog.md
        log_info "Added new kernel version entry: $NEW_VERSION"
    fi
}

# Check for uncommitted changes
check_clean_working_tree() {
    log_info "Checking for uncommitted changes..."

    # Check infix directory
    if ! git -C "$INFIX_DIR" diff-index --quiet HEAD --; then
        log_error "Infix directory has uncommitted changes. Please commit or stash them first."
        exit 1
    fi

    # Check linux directory if it exists
    if [ -d "$LINUX_DIR" ]; then
        if ! git -C "$LINUX_DIR" diff-index --quiet HEAD --; then
            log_error "Linux directory has uncommitted changes. Please commit or stash them first."
            exit 1
        fi
    fi

    log_info "Working tree is clean"
}

# Push changes to both repositories
push_changes() {
    # Push rebased linux branch
    log_info "Pushing linux branch to $KKIT_REMOTE..."
    if git -C "$LINUX_DIR" push "$KKIT_REMOTE" "$LINUX_BRANCH" --force-with-lease; then
        log_info "Successfully pushed linux branch to $KKIT_REMOTE"
    else
        log_error "Push to linux remote failed"
        exit 1
    fi

    # Push infix changes
    log_info "Pushing infix branch to origin..."
    if git -C "$INFIX_DIR" push origin "$INFIX_BRANCH"; then
        log_info "Successfully pushed infix branch to origin"
    else
        log_error "Push to infix remote failed"
        exit 1
    fi
}

# Main execution
main() {
    log_info "Starting automated kernel upgrade test..."
    log_info "Working directory: $(pwd)"

    check_clean_working_tree
    check_directories
    prepare_infix
    setup_linux_remotes
    update_linux_kernel
    rebase_kernel
    update_infix
    push_changes

    log_info "Kernel upgrade completed successfully!"
}

# Run main function
main
