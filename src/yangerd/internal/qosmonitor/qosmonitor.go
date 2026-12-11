// Package qosmonitor keeps the QoS operational state of each port: its
// capabilities, the profile it runs, its classification, traffic classes
// and remarking, the egress shaper and the other shapers in effect, and
// where it mirrors its traffic to, a filter like the classification.  The
// qdisc tree and filters are read through a long-lived `tc` batch
// process and the DCB tables over rtnetlink, one query per port, on
// rtnetlink TC and DCB events, on link events and on changes to
// /run/qos, where confd records the profile a port runs.
package qosmonitor

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kernelkit/infix/src/yangerd/internal/backoff"
	"github.com/kernelkit/infix/src/yangerd/internal/inotify"
	"github.com/kernelkit/infix/src/yangerd/internal/quirks"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

const (
	runDir = "/run/qos"

	// settle lets a confd script finish its tc and dcb commands, each
	// one an event, before the ports are read.
	settle = 50 * time.Millisecond

	sizeofTcmsg   = 20
	sizeofDcbmsg  = 4
	dcbAttrIfname = 1
)

// Querier answers one batch command, see ipbatch.Batch.
type Querier interface {
	Query(command string) (json.RawMessage, error)
}

// DCBReader reads a port's DCB tables, see DCB.
type DCBReader interface {
	Tables(ifname string) (dcbTables, error)
}

// link is the part of an `ip -json -d link show` row used here.
type link struct {
	Name     string `json:"ifname"`
	Index    int    `json:"ifindex"`
	TxQueues int    `json:"num_tx_queues"`
}

// Monitor follows the QoS state of every port.
type Monitor struct {
	tc       Querier
	dcb      DCBReader
	mods     Modules
	quirks   quirks.Quirks
	links    func() json.RawMessage
	log      *slog.Logger
	onUpdate func(map[string]json.RawMessage)

	runDir string
	sysfs  string

	mu         sync.Mutex
	pending    map[string]struct{}
	pendingIdx map[int]struct{}
	last       map[string]string    // what onUpdate was last given, by port
	mirrors    map[string][2]string // where a port mirrors to, ingress and egress
	kick       chan struct{}
}

// New creates a Monitor reading qdiscs through tc and DCB tables through
// dcb, see DCB, for the interfaces in links, an `ip -json -d link show`
// dump.  What a port's fabric can do comes from its quirks.
func New(tc Querier, dcb DCBReader, mods Modules, q quirks.Quirks, links func() json.RawMessage, log *slog.Logger) *Monitor {
	return &Monitor{
		tc:         tc,
		dcb:        dcb,
		mods:       mods,
		quirks:     q,
		links:      links,
		log:        log,
		runDir:     runDir,
		sysfs:      "/sys/class/net",
		pending:    make(map[string]struct{}),
		pendingIdx: make(map[int]struct{}),
		last:       make(map[string]string),
		mirrors:    make(map[string][2]string),
		kick:       make(chan struct{}, 1),
	}
}

// SetOnUpdate sets the callback given, for every port that changed, its
// members of the interface entry as a JSON object, nil when it has none.
func (m *Monitor) SetOnUpdate(fn func(map[string]json.RawMessage)) {
	m.onUpdate = fn
}

// Refresh queues a re-read of one port.
func (m *Monitor) Refresh(ifname string) {
	m.mu.Lock()
	m.pending[ifname] = struct{}{}
	m.mu.Unlock()
	m.wake()
}

func (m *Monitor) refreshIndex(index int) {
	m.mu.Lock()
	m.pendingIdx[index] = struct{}{}
	m.mu.Unlock()
	m.wake()
}

func (m *Monitor) wake() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Sweep queues a re-read of every port, and of every port reported
// before, for start and a lost event stream.
func (m *Monitor) Sweep() {
	m.mu.Lock()
	for _, l := range m.linkTable() {
		m.pending[l.Name] = struct{}{}
	}
	for name := range m.last {
		m.pending[name] = struct{}{}
	}
	m.mu.Unlock()
	m.wake()
}

// Run serves refresh requests, the rtnetlink stream and the profile
// directory until ctx is cancelled.
func (m *Monitor) Run(ctx context.Context) error {
	go m.worker(ctx)
	go func() {
		if err := backoff.Retry(ctx, m.log, "qos profiles", m.watchProfiles); err != nil && ctx.Err() == nil {
			m.log.Warn("qosmonitor: profiles not watched", "err", err)
		}
	}()
	return backoff.Retry(ctx, m.log, "qosmonitor", m.receive)
}

func (m *Monitor) receive(ctx context.Context) error {
	conn, err := netlink.Dial(unix.NETLINK_ROUTE, &netlink.Config{
		Groups: 1<<(unix.RTNLGRP_TC-1) | 1<<(unix.RTNLGRP_DCB-1),
	})
	if err != nil {
		return fmt.Errorf("dial rtnetlink: %w", err)
	}
	defer conn.Close()

	// Receive has no deadline; closing the socket is what ends it.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	// Whatever changed before the subscription, or while it was down.
	m.Sweep()

	for {
		msgs, err := conn.Receive()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("receive rtnetlink message: %w", err)
		}
		for _, msg := range msgs {
			m.dispatch(msg)
		}
	}
}

// dispatch queues a refresh of the port a qdisc, filter or DCB
// notification is about.  Class notifications share the TC group and
// change nothing reported here.
func (m *Monitor) dispatch(msg netlink.Message) {
	switch msg.Header.Type {
	case unix.RTM_NEWQDISC, unix.RTM_DELQDISC, unix.RTM_NEWTFILTER, unix.RTM_DELTFILTER:
		if len(msg.Data) >= sizeofTcmsg {
			m.refreshIndex(int(int32(binary.NativeEndian.Uint32(msg.Data[4:8]))))
		}
	case unix.RTM_SETDCB, unix.RTM_GETDCB:
		if name := dcbIfname(msg.Data); name != "" {
			m.Refresh(name)
		} else {
			m.Sweep()
		}
	}
}

func dcbIfname(data []byte) string {
	if len(data) < sizeofDcbmsg {
		return ""
	}
	ad, err := netlink.NewAttributeDecoder(data[sizeofDcbmsg:])
	if err != nil {
		return ""
	}
	for ad.Next() {
		if ad.Type() == dcbAttrIfname {
			return ad.String()
		}
	}
	return ""
}

// watchProfiles refreshes a port when confd records, changes or removes
// its profile.  confd creates the directory on first use, so it is made
// here to have something to watch.
func (m *Monitor) watchProfiles(ctx context.Context) error {
	if err := os.MkdirAll(m.runDir, 0o755); err != nil {
		return err
	}
	w, err := inotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("inotify: %w", err)
	}
	defer w.Close()
	if err := w.Add(m.runDir); err != nil {
		return fmt.Errorf("watch %s: %w", m.runDir, err)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-w.Events:
			if !ok {
				return errors.New("watcher closed")
			}
			if filepath.Dir(ev.Name) == m.runDir {
				m.Refresh(filepath.Base(ev.Name))
			}
		case err, ok := <-w.Errors:
			if !ok {
				return errors.New("watcher error channel closed")
			}
			if errors.Is(err, inotify.ErrEventOverflow) {
				m.Sweep()
				continue
			}
			m.log.Warn("qosmonitor: inotify error", "err", err)
		}
	}
}

func (m *Monitor) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(settle):
		}
		m.drain()
	}
}

// drain reads every pending port and hands on what changed, at once.
func (m *Monitor) drain() {
	links := make(map[string]link)
	byIndex := make(map[int]string)
	for _, l := range m.linkTable() {
		links[l.Name] = l
		byIndex[l.Index] = l.Name
	}

	m.mu.Lock()
	names := m.pending
	m.pending = make(map[string]struct{})
	for index := range m.pendingIdx {
		if name, ok := byIndex[index]; ok {
			names[name] = struct{}{}
		}
	}
	m.pendingIdx = make(map[int]struct{})
	// A destination that went away takes the mirror with it, without
	// an event for the mirroring port.
	for name, dsts := range m.mirrors {
		for _, dst := range dsts {
			if _, ok := names[dst]; ok && dst != "" {
				names[name] = struct{}{}
			}
		}
	}
	m.mu.Unlock()

	changed := make(map[string]json.RawMessage)
	for name := range names {
		var raw json.RawMessage
		var dsts [2]string
		if l, ok := links[name]; ok {
			p := m.read(l, links)
			dsts = [2]string{p.MirrorIn, p.MirrorOut}
			if members := build(p, m.mods); members != nil {
				var err error
				if raw, err = json.Marshal(members); err != nil {
					m.log.Warn("qosmonitor: marshal", "ifname", name, "err", err)
					continue
				}
			}
		}

		m.mu.Lock()
		prev := m.last[name]
		if raw == nil {
			delete(m.last, name)
		} else {
			m.last[name] = string(raw)
		}
		if dsts == [2]string{} {
			delete(m.mirrors, name)
		} else {
			m.mirrors[name] = dsts
		}
		m.mu.Unlock()

		if prev != string(raw) {
			changed[name] = raw
		}
	}

	if len(changed) > 0 && m.onUpdate != nil {
		m.onUpdate(changed)
	}
}

func (m *Monitor) linkTable() []link {
	var rows []link
	json.Unmarshal(m.links(), &rows)
	return rows
}

// read asks the kernel about one port.
func (m *Monitor) read(l link, links map[string]link) port {
	q := m.quirks.For(l.Name, m.driver(l.Name))
	p := port{
		TxQueues:  l.TxQueues,
		Trust:     q.Strings("qos-trust-order"),
		Supported: q.Strings("qos-offload"),
		Sched: schedLimits{
			ListMax:     q.Int("sched-supported-list-max"),
			CycleMax:    q.Int("sched-supported-cycle-max"),
			IntervalMax: q.Int("sched-supported-interval-max"),
			Tick:        q.Int("sched-tick-granularity"),
		},
	}

	// By index: tc caches names for the life of the process, so a name
	// reused by a new interface would resolve to the old one.
	var err error
	if p.Qdiscs, err = m.tc.Query("qdisc show dev if" + strconv.Itoa(l.Index)); err != nil {
		m.log.Debug("qosmonitor: tc", "ifname", l.Name, "err", err)
	}
	if p.Trust != nil {
		json.Unmarshal(q.Get("qos-ets-table"), &p.ETSTable)
		if p.DCB, err = m.dcb.Tables(l.Name); err != nil {
			m.log.Debug("qosmonitor: dcb", "ifname", l.Name, "err", err)
		}
	}
	if hasClsact(p.Qdiscs) {
		dev := "filter show dev if" + strconv.Itoa(l.Index)
		p.Ingress, _ = m.tc.Query(dev + " ingress")
		egress, _ := m.tc.Query(dev + " egress")
		p.Remarks = remarksInSoftware(egress)
		if dst := mirrorTo(p.Ingress); links[dst].Name != "" {
			p.MirrorIn = dst
		}
		if dst := mirrorTo(egress); links[dst].Name != "" {
			p.MirrorOut = dst
		}
	}
	if data, err := os.ReadFile(filepath.Join(m.runDir, l.Name)); err == nil {
		p.Profile = string(bytes.TrimSpace(data))
	}
	return p
}

func (m *Monitor) driver(ifname string) string {
	data, err := os.ReadFile(filepath.Join(m.sysfs, ifname, "device", "uevent"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if drv, ok := strings.CutPrefix(line, "DRIVER="); ok {
			return strings.TrimSpace(drv)
		}
	}
	return ""
}
