// Package dhcpmonitor keeps the lease state of the DHCP clients, the
// lease container of infix-dhcp-client and infix-dhcpv6-client, in sync
// with the clients.  Their scripts replace a state file per interface
// and address family with rename() on every client event, so the
// directory is watched with inotify and never polled.
package dhcpmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kernelkit/infix/src/yangerd/internal/inotify"
)

const (
	stateDir = "/run/dhcp-client"
	suffix   = ".json"

	// infinite is the lifetime of a prefix that never expires.
	infinite = 0xffffffff
)

// prefix is a delegated prefix, lifetimes in seconds from Updated.
type prefix struct {
	Prefix    string `json:"prefix"`
	Preferred string `json:"preferred"`
	Valid     string `json:"valid"`
}

// lease is a state file.  The scripts write every value as a string,
// times in seconds since boot.
type lease struct {
	State     string   `json:"state"`
	Server    string   `json:"server"`
	LeaseTime string   `json:"lease-time"`
	Acquired  string   `json:"acquired"`
	Renewed   string   `json:"renewed"`
	Updated   string   `json:"updated"`
	Prefixes  []prefix `json:"prefixes"`

	// Options from the server, lists are space separated.
	Router   string `json:"router"`
	DNS      string `json:"dns"`
	Search   string `json:"search"`
	NTP      string `json:"ntp"`
	Hostname string `json:"hostname"`
}

// Monitor watches the state files of the DHCP clients.
type Monitor struct {
	log      *slog.Logger
	onUpdate func()

	mu     sync.Mutex
	leases map[string]lease // by file name

	// dir and uptime are overridable in tests.
	dir    string
	uptime func() time.Duration
}

// New creates a Monitor.
func New(log *slog.Logger) *Monitor {
	if log == nil {
		log = slog.Default()
	}
	return &Monitor{
		log:    log,
		leases: make(map[string]lease),
		dir:    stateDir,
		uptime: uptime,
	}
}

// SetOnUpdate sets the function called when a lease changed.
func (m *Monitor) SetOnUpdate(fn func()) {
	m.onUpdate = fn
}

// uptime is the time since boot, the clock /proc/uptime shows.
func uptime() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}

// Run follows the state files until ctx is cancelled.
func (m *Monitor) Run(ctx context.Context) error {
	w, err := inotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("inotify: %w", err)
	}
	defer w.Close()

	// The first client to get an event creates the directory, which
	// may be after us, or never.
	if err := os.MkdirAll(m.dir, 0755); err != nil {
		return fmt.Errorf("create %s: %w", m.dir, err)
	}
	if err := w.Add(m.dir); err != nil {
		return fmt.Errorf("watch %s: %w", m.dir, err)
	}

	m.scan()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case ev, ok := <-w.Events:
			if !ok {
				return fmt.Errorf("watcher closed")
			}
			// The temporary file a lease is written to is not of interest
			if strings.HasSuffix(ev.Name, suffix) {
				m.load(filepath.Base(ev.Name))
				m.updated()
			}

		case err, ok := <-w.Errors:
			if !ok {
				return fmt.Errorf("watcher error channel closed")
			}
			if !errors.Is(err, inotify.ErrEventOverflow) {
				m.log.Warn("dhcp monitor: inotify error", "err", err)
			}
			m.scan()
		}
	}
}

func (m *Monitor) updated() {
	if m.onUpdate != nil {
		m.onUpdate()
	}
}

// scan replaces all leases with what the directory holds.
func (m *Monitor) scan() {
	m.mu.Lock()
	m.leases = make(map[string]lease)
	m.mu.Unlock()

	entries, err := os.ReadDir(m.dir)
	if err != nil {
		m.log.Warn("dhcp monitor: read directory", "err", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			m.load(e.Name())
		}
	}
	m.updated()
}

// load reads one state file, a file that is gone drops its lease.
func (m *Monitor) load(name string) {
	var l lease

	data, err := os.ReadFile(filepath.Join(m.dir, name))
	if err == nil {
		err = json.Unmarshal(data, &l)
		if err != nil {
			m.log.Warn("dhcp monitor: state file", "name", name, "err", err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		delete(m.leases, name)
		return
	}
	m.leases[name] = l
}

// Leases returns the lease container of every client, by interface
// name and then "ipv4" or "ipv6".  The times are as of now: a lease
// records them in seconds since boot, so they follow the wall clock as
// it is now, not as it was when the client got its answer.
func (m *Monitor) Leases(now time.Time) map[string]map[string]any {
	boot := now.Add(-m.uptime())

	m.mu.Lock()
	defer m.mu.Unlock()

	out := make(map[string]map[string]any)
	for name, l := range m.leases {
		base := strings.TrimSuffix(name, suffix)
		var node map[string]any
		var family string

		if ifname, ok := strings.CutSuffix(base, "-ipv4"); ok {
			base, family, node = ifname, "ipv4", l.ipv4(boot)
		} else if ifname, ok := strings.CutSuffix(base, "-ipv6"); ok {
			base, family, node = ifname, "ipv6", l.ipv6(boot)
		}
		if node == nil || base == "" {
			continue
		}

		if out[base] == nil {
			out[base] = make(map[string]any)
		}
		out[base][family] = node
	}
	return out
}

// stamp is a time in seconds since boot as a date-and-time, "" when
// the value is not a number.
func stamp(boot time.Time, secs string, add uint64) string {
	n, err := strconv.ParseUint(secs, 10, 32)
	if err != nil {
		return ""
	}
	at := boot.Add(time.Duration(n+add) * time.Second)
	return at.UTC().Format("2006-01-02T15:04:05+00:00")
}

func set(node map[string]any, leaf, value string) {
	if value != "" {
		node[leaf] = value
	}
}

// address is the first address of a list, "" unless it is of the
// wanted family.
func address(list string, v4 bool) string {
	fields := strings.Fields(list)
	if len(fields) == 0 {
		return ""
	}
	addr, err := netip.ParseAddr(fields[0])
	if err != nil || addr.Is4() != v4 || addr.Zone() != "" {
		return ""
	}
	return addr.String()
}

// addresses are the addresses of the wanted family in a list, each
// one once.
func addresses(list string, v4 bool) []string {
	var out []string
	seen := make(map[string]bool)
	for _, field := range strings.Fields(list) {
		if addr := address(field, v4); addr != "" && !seen[addr] {
			seen[addr] = true
			out = append(out, addr)
		}
	}
	return out
}

// domains are the domain names in a list, each one once.
func domains(list string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, field := range strings.Fields(list) {
		name := strings.TrimSuffix(field, ".")
		if name == "" || len(name) > 253 || seen[name] {
			continue
		}
		valid := true
		for _, label := range strings.Split(name, ".") {
			if label == "" || len(label) > 63 || strings.Trim(label, labelChars) != "" ||
				label[0] == '-' || label[len(label)-1] == '-' {
				valid = false
				break
			}
		}
		if valid {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

const labelChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"

func setList(node map[string]any, leaf string, values []string) {
	if len(values) > 0 {
		node[leaf] = values
	}
}

func (l lease) ipv4(boot time.Time) map[string]any {
	node := map[string]any{}

	switch l.State {
	case "no-lease":
		node["state"] = l.State
		return node
	case "bound":
		node["state"] = l.State
	default:
		return nil
	}

	set(node, "server", address(l.Server, true))
	set(node, "acquired", stamp(boot, l.Acquired, 0))
	set(node, "renewed", stamp(boot, l.Renewed, 0))

	if secs, err := strconv.ParseUint(l.LeaseTime, 10, 32); err == nil {
		node["lease-time"] = secs

		from := l.Renewed
		if from == "" {
			from = l.Acquired
		}
		set(node, "expires", stamp(boot, from, secs))
	}

	setList(node, "router", addresses(l.Router, true))
	setList(node, "dns-server", addresses(l.DNS, true))
	setList(node, "search", domains(l.Search))
	setList(node, "ntp-server", addresses(l.NTP, true))
	set(node, "hostname", strings.TrimSpace(l.Hostname))
	return node
}

func (l lease) ipv6(boot time.Time) map[string]any {
	node := map[string]any{}

	switch l.State {
	case "no-lease":
		node["state"] = l.State
		return node
	case "bound", "informed":
		node["state"] = l.State
	default:
		return nil
	}

	set(node, "server", address(l.Server, false))
	set(node, "updated", stamp(boot, l.Updated, 0))

	var prefixes []map[string]any
	for _, p := range l.Prefixes {
		pfx, err := netip.ParsePrefix(p.Prefix)
		if err != nil || !pfx.Addr().Is6() {
			continue
		}

		entry := map[string]any{"prefix": pfx.Masked().String()}
		if secs, err := strconv.ParseUint(p.Preferred, 10, 32); err == nil && secs != infinite {
			set(entry, "preferred-until", stamp(boot, l.Updated, secs))
		}
		if secs, err := strconv.ParseUint(p.Valid, 10, 32); err == nil && secs != infinite {
			set(entry, "valid-until", stamp(boot, l.Updated, secs))
		}
		prefixes = append(prefixes, entry)
	}
	if prefixes != nil {
		node["delegated-prefix"] = prefixes
	}

	setList(node, "dns-server", addresses(l.DNS, false))
	setList(node, "search", domains(l.Search))
	setList(node, "ntp-server", addresses(l.NTP, false))
	return node
}
