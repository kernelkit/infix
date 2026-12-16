package main

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kernelkit/infix/src/features"
	"github.com/kernelkit/infix/src/yangerd/internal/alarm"
	"github.com/kernelkit/infix/src/yangerd/internal/alarmmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/backoff"
	"github.com/kernelkit/infix/src/yangerd/internal/collector"
	"github.com/kernelkit/infix/src/yangerd/internal/config"
	"github.com/kernelkit/infix/src/yangerd/internal/containermonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/ctrnet"
	"github.com/kernelkit/infix/src/yangerd/internal/dbusmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/dhcpmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/ethmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/frrvty"
	"github.com/kernelkit/infix/src/yangerd/internal/fswatcher"
	"github.com/kernelkit/infix/src/yangerd/internal/ipbatch"
	"github.com/kernelkit/infix/src/yangerd/internal/ipc"
	"github.com/kernelkit/infix/src/yangerd/internal/iwmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/kernelrib"
	"github.com/kernelkit/infix/src/yangerd/internal/lldpmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/mcd"
	"github.com/kernelkit/infix/src/yangerd/internal/mmmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/monitor"
	"github.com/kernelkit/infix/src/yangerd/internal/ptpmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/qosmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/quirks"
	"github.com/kernelkit/infix/src/yangerd/internal/relaymonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/sysalarm"
	"github.com/kernelkit/infix/src/yangerd/internal/sysreaders"
	"github.com/kernelkit/infix/src/yangerd/internal/tftpmonitor"
	"github.com/kernelkit/infix/src/yangerd/internal/tree"
	"github.com/kernelkit/infix/src/yangerd/internal/wgquery"
	"github.com/kernelkit/infix/src/yangerd/internal/zapiwatcher"
)

// osFileChecker implements iface.FileChecker using the real filesystem.
type osFileChecker struct{}

func (osFileChecker) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (osFileChecker) ReadFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (osFileChecker) ListDir(path string) []string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func main() {
	cfg := config.Load()
	log.SetFlags(0)

	// What the model carries is what is built in, see src/features.
	feat, err := features.LoadSysrepoModules(features.SysrepoModulesPath)
	if err != nil {
		log.Printf("%v, assuming every feature", err)
		feat = features.All()
	}

	t := tree.New()
	ready := &atomic.Bool{}

	srv := ipc.NewServer(t, ready)
	if err := srv.Listen(cfg.Socket); err != nil {
		log.Fatalf("listen %s: %v", cfg.Socket, err)
	}
	defer os.Remove(cfg.Socket)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	slogLog := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slogLevel(cfg.LogLevel)}))

	var wg sync.WaitGroup
	// spawn runs a monitor until ctx ends; an exit before that is a bug
	// worth a log line, the monitor itself owns its restarts.
	spawn := func(name string, run func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := backoff.Guard(ctx, run); err != nil && ctx.Err() == nil {
				slogLog.Error(name+" exited", "err", err)
			}
		}()
	}
	cmd := collector.ExecRunner{}
	fs := collector.OSFileReader{}
	hardware := collector.NewHardwareCollector(cmd, fs, cfg.PollHardware, feat.On(features.WiFi), feat.On(features.GPS))
	var modems *mmmonitor.Monitor
	if feat.On(features.Modem) {
		modems = mmmonitor.New(slogLog)
		spawn("mmmonitor", modems.Run)
		hardware.SetModemSource(modems.Modems)
	}
	ntp := collector.NewNTPCollector(cmd, cfg.PollNTP)
	t.RegisterProvider("ietf-ntp:ntp", ntp.Live)
	t.RegisterProvider("ietf-hardware:hardware", hardware.Live)
	collectors := []collector.Collector{
		ntp,
		hardware,
	}
	if feat.On(features.Routing) {
		collectors = append(collectors, collector.NewRoutingCollector(cfg.PollRouting))
	}
	pokes := collector.RunAll(ctx, &wg, t, collectors)

	inst := collector.DBusInstaller{}
	services := collector.NewServices(cmd)
	t.RegisterProvider("ietf-system:system-state", func() json.RawMessage {
		live := tree.ShallowMerge(collector.LiveSystemState(fs), ntp.LiveSources())
		live = tree.ShallowMerge(live, services.Live())
		installerOverlay := collector.MergeInstaller(t.GetCached("ietf-system:system-state"), inst)
		if installerOverlay == nil {
			return live
		}
		return tree.ShallowMerge(live, installerOverlay)
	})

	if data := collector.BootPlatform(fs); data != nil {
		t.Merge("ietf-system:system-state", data)
	}
	if data := collector.BootSoftware(ctx, cmd); data != nil {
		t.Merge("ietf-system:system-state", data)
	}

	linkBatch, err := ipbatch.New(ctx, slogLog, ipbatch.WithStats(), ipbatch.WithDetails())
	if err != nil {
		log.Fatalf("start link batch: %v", err)
	}
	defer linkBatch.Close()

	addrBatch, err := ipbatch.New(ctx, slogLog, ipbatch.WithDetails())
	if err != nil {
		log.Fatalf("start addr batch: %v", err)
	}
	defer addrBatch.Close()

	neighBatch, err := ipbatch.New(ctx, slogLog)
	if err != nil {
		log.Fatalf("start neigh batch: %v", err)
	}
	defer neighBatch.Close()

	brBatch, err := ipbatch.NewBridge(ctx, slogLog)
	if err != nil {
		log.Fatalf("start bridge batch: %v", err)
	}
	defer brBatch.Close()

	nlmon := monitor.New(linkBatch, addrBatch, neighBatch, brBatch, t, osFileChecker{}, slogLog)
	t.RegisterProvider("ietf-interfaces:interfaces", nlmon.OnDemand)
	if modems != nil {
		nlmon.SetWwanSource(hardware.WwanStates)
	}
	// Without mcd every bridge reports its querier off.
	nlmon.SetQuerierSource(func() []mcd.Querier {
		qs, err := mcd.Read(mcd.SocketPath, 500*time.Millisecond)
		if err != nil {
			slogLog.Debug("mcd: no querier state", "err", err)
			return []mcd.Querier{}
		}
		return qs
	})

	if qosMon := startQoS(ctx, feat, nlmon.Links, slogLog); qosMon != nil {
		qosMon.SetOnUpdate(nlmon.SetQoSData)
		nlmon.SetLinkRefresh(qosMon.Refresh)
		spawn("qosmonitor", func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-nlmon.WaitReady():
			}
			return qosMon.Run(ctx)
		})
	}

	// inotify says nothing when a /proc/sys/net/*/conf/<if> directory
	// comes or goes, so follow the interface set from netlink instead.
	linkSetCh := make(chan struct{}, 1)
	nlmon.SetLinkAlarm(func(name string, down bool) {
		var err error
		if down {
			err = alarm.Raise("link-down", name, "", alarm.Major, "No link on "+name)
		} else {
			err = alarm.Clear("link-down", name, "")
		}
		if err != nil {
			slogLog.Warn("link-down alarm", "ifname", name, "err", err)
		}
	})
	nlmon.SetLinkSetChange(func() {
		select {
		case linkSetCh <- struct{}{}:
		default:
		}
	})

	ethMon := ethmonitor.New(slogLog, cmd)
	ethMon.SetOnUpdate(nlmon.SetEthernetData)
	nlmon.SetEthRefresh(ethMon.RefreshInterface)
	spawn("ethmonitor", ethMon.Run)

	spawn("wireguard", poll(nlmon.WaitReady(), 10*time.Second, func() {
		nlmon.SetWireguardAll(wgquery.Query(nlmon.Links()))
	}))
	spawn("stp", poll(nlmon.WaitReady(), cfg.PollSTP, nlmon.RefreshSTP))
	spawn("nlmonitor", func(ctx context.Context) error {
		return backoff.Retry(ctx, slogLog, "nlmonitor", nlmon.Run)
	})

	if feat.On(features.WiFi) {
		iwmon := iwmonitor.New(slogLog)
		iwmon.SetOnUpdate(nlmon.SetWifiData)
		iwmon.SetOnRadioChange(hardware.RequestRadioRefresh)
		nlmon.SetWifiStationSource(iwmon.LiveStations)
		spawn("iwmonitor", iwmon.Run)
	}

	spawn("radios", hardware.RunRadios)

	lldpmon := lldpmonitor.New(t, slogLog)
	spawn("lldpmonitor", lldpmon.Run)

	if feat.On(features.Containers) {
		ctrmon := containermonitor.New(t, cmd, fs, slogLog)
		// An interface moved into a container's netns leaves the host
		// netlink stream, so the container set and the netlink events
		// inside those namespaces are the events: collect again after
		// each, and once at start for the containers already running.
		ctrNetCh := make(chan struct{}, 1)
		kick := func() {
			select {
			case ctrNetCh <- struct{}{}:
			default:
			}
		}
		ctrmon.SetOnUpdate(kick)
		spawn("containermonitor", ctrmon.Run)
		t.RegisterProvider("infix-containers:containers", func() json.RawMessage {
			return collector.LiveContainers(fs)
		})
		spawn("ctrnet", func(ctx context.Context) error {
			watcher := ctrnet.NewWatcher(kick, slogLog)
			defer watcher.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-nlmon.WaitReady():
			}
			for {
				cctx, ccancel := context.WithTimeout(ctx, ctrnetTimeout)
				ifaces, namespaces, err := ctrnet.Collect(cctx, cmd.Run, collector.ContainerNetworks(fs))
				ccancel()
				if err != nil {
					// Keep what we have: a netns vanishing under
					// us is transient.
					slogLog.Debug("container network interfaces", "err", err)
				} else {
					nlmon.SetContainerInterfaces(ifaces)
					watcher.Follow(namespaces)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ctrNetCh:
				}
				// One collection for a burst, a link coming up
				// and its address arrive together.
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(ctrnetSettle):
				}
				select {
				case <-ctrNetCh:
				default:
				}
			}
		})
	}

	tftpmon := tftpmonitor.New(t, slogLog)
	spawn("tftpmonitor", tftpmon.Run)

	relaymon := relaymonitor.New(t, slogLog)
	spawn("relaymonitor", relaymon.Run)

	dhcpmon := dhcpmonitor.New(slogLog)
	dhcpmon.SetOnUpdate(nlmon.Rebuild)
	nlmon.SetDHCPSource(dhcpmon.Leases)
	spawn("dhcpmonitor", dhcpmon.Run)

	alarmMon := alarmmonitor.New(t, slogLog)
	spawn("alarmmonitor", alarmMon.Run)
	spawn("sysalarm", func(ctx context.Context) error {
		return sysalarm.RunStartupConfig(ctx, slogLog)
	})

	ptpmon := ptpmonitor.New(t, slogLog)
	spawn("ptpmonitor", ptpmon.Run)

	// The RIB comes from zebra when built with FRR, otherwise straight
	// from the kernel table that netd installs into.
	if feat.On(features.Routing) {
		zapi := zapiwatcher.New(t, frrvty.New(""), slogLog)
		zapi.SetOnChange(func() { pokes.Poke("routing") })
		spawn("zapiwatcher", zapi.Run)
	} else {
		rib := kernelrib.New(t, slogLog)
		spawn("kernelrib", rib.Run)
	}

	dbusMon := dbusmonitor.New(t, slogLog)
	dbusMon.SetRaucHook(func(raucData map[string]interface{}) {
		sysalarm.BootFallback(raucData, slogLog)
	})
	spawn("dbusmonitor", dbusMon.Run)

	fsw, err := fswatcher.New(t, slogLog)
	if err != nil {
		log.Fatalf("start fswatcher: %v", err)
	}

	fwdAgg := sysreaders.NewForwardingAggregator()
	forwardingPaths := []string{
		"/proc/sys/net/ipv4/conf/*/forwarding",
		"/proc/sys/net/ipv6/conf/*/forwarding",
		"/proc/sys/net/ipv6/conf/*/force_forwarding",
	}
	forwarding := fswatcher.WatchHandler{
		TreeKey:  routingTreeKey,
		ReadFunc: fwdAgg.HandleForwardingChange,
		Debounce: 100 * time.Millisecond,
		UseMerge: true,
	}
	syncForwarding := func() {
		for _, pattern := range forwardingPaths {
			if _, _, err := fsw.SyncGlob(pattern, forwarding); err != nil {
				slogLog.Warn("fswatcher glob failed", "pattern", pattern, "err", err)
			}
		}
	}
	syncForwarding()

	spawn("forwarding-sync", func(ctx context.Context) error {
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-linkSetCh:
				syncForwarding()
			}
		}
	})

	if err := fsw.Watch("/etc/hostname", fswatcher.WatchHandler{
		TreeKey:  "ietf-system:system",
		ReadFunc: sysreaders.ReadHostname,
		Debounce: 200 * time.Millisecond,
		UseMerge: true,
	}); err != nil {
		slogLog.Warn("fswatcher watch failed", "path", "/etc/hostname", "err", err)
	}
	if err := fsw.WatchSymlink("/etc/localtime", fswatcher.WatchHandler{
		TreeKey:  "ietf-system:system",
		ReadFunc: sysreaders.ReadTimezone,
		Debounce: 200 * time.Millisecond,
		UseMerge: true,
	}); err != nil {
		slogLog.Warn("fswatcher watch failed", "path", "/etc/localtime", "err", err)
	}
	usersHandler := fswatcher.WatchHandler{
		TreeKey:  "ietf-system:system",
		ReadFunc: sysreaders.ReadUsers,
		Debounce: 200 * time.Millisecond,
		UseMerge: true,
	}
	if err := fsw.Watch("/etc/shadow", usersHandler); err != nil {
		slogLog.Warn("fswatcher watch failed", "path", "/etc/shadow", "err", err)
	}
	if err := fsw.WatchDir(sysreaders.SSHDKeysDir, usersHandler); err != nil {
		slogLog.Warn("fswatcher watch failed", "path", sysreaders.SSHDKeysDir, "err", err)
	}
	bootOrderHandler := fswatcher.WatchHandler{
		TreeKey:  "ietf-system:system-state",
		ReadFunc: makeBootOrderReader(t, cmd),
		Debounce: 200 * time.Millisecond,
		UseMerge: true,
	}
	// Watch the parent directory, not the file: fw_setenv (U-Boot) may
	// rewrite the env via a temp file + rename, which gives it a new
	// inode that a direct file watch never sees.  Watching the directory
	// catches the Create/Rename (and still catches in-place writes), so a
	// boot-order change after a RAUC install is reflected without waiting
	// for a reboot.
	if err := fsw.WatchSymlink("/mnt/aux/uboot.env", bootOrderHandler); err != nil {
		slogLog.Debug("fswatcher boot-order watch skipped", "path", "/mnt/aux/uboot.env", "err", err)
	}
	// barebox-state writes the partition in place through its device
	// node, so watch the node behind the link the initramfs set up for
	// the medium we were booted from.
	const stateLink = "/dev/disk/by-designation/barebox-state"
	if dev, err := filepath.EvalSymlinks(stateLink); err != nil {
		slogLog.Debug("fswatcher boot-order watch skipped", "path", stateLink, "err", err)
	} else if err := fsw.Watch(dev, bootOrderHandler); err != nil {
		slogLog.Warn("fswatcher watch failed", "path", dev, "err", err)
	}
	dnsHandler := fswatcher.WatchHandler{
		TreeKey:  "ietf-system:system-state",
		ReadFunc: sysreaders.ReadDNSResolver,
		Debounce: 200 * time.Millisecond,
		UseMerge: true,
	}
	for _, path := range []string{"/etc/resolv.conf.head", "/var/lib/misc/resolv.conf"} {
		if err := fsw.WatchSymlink(path, dnsHandler); err != nil {
			slogLog.Warn("fswatcher dns watch failed", "path", path, "err", err)
		}
	}
	// Container operational data is handled by containermonitor (inotify
	// on the ixcont state files), not the fswatcher.
	fsw.InitialRead()
	spawn("fswatcher", fsw.Run)

	go func() {
		<-nlmon.WaitReady()
		ready.Store(true)
		// finit's notify:pid marks the service ready when this appears
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0644); err != nil {
			slogLog.Warn("write pidfile", "path", pidFile, "err", err)
		}
	}()
	defer os.Remove(pidFile)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	go func() {
		for sig := range sigCh {
			if sig == syscall.SIGHUP {
				log.Printf("SIGHUP: triggering immediate re-poll")
				pokes.PokeAll()
				// finit keeps <pid/yangerd> in flux after a reload until the pidfile is touched
				if ready.Load() {
					now := time.Now()
					_ = os.Chtimes(pidFile, now, now)
				}
				continue
			}
			cancel()
			return
		}
	}()

	if err := srv.Serve(ctx); err != nil {
		log.Fatalf("serve: %v", err)
	}

	wg.Wait()
}

// poll runs fn once ready is closed and then every interval until the
// context ends.
func poll(ready <-chan struct{}, every time.Duration, fn func()) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ready:
		}
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			fn()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}
}

func slogLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

const (
	routingTreeKey = "ietf-routing:routing"
	pidFile        = "/run/yangerd.pid"
	// ctrnetTimeout bounds one walk of the named netns,
	// ctrnetSettle collects the events of a burst into one walk.
	ctrnetTimeout = 30 * time.Second
	ctrnetSettle  = 200 * time.Millisecond
)

func makeBootOrderReader(t *tree.Tree, cmd collector.CommandRunner) func(string) (json.RawMessage, error) {
	return func(_ string) (json.RawMessage, error) {
		bootOrder := collector.ReadBootOrder(context.TODO(), cmd)

		raw := t.GetCached("ietf-system:system-state")
		var state map[string]interface{}
		if raw != nil {
			json.Unmarshal(raw, &state)
		}
		if state == nil {
			state = make(map[string]interface{})
		}

		sw, _ := state["infix-system:software"].(map[string]interface{})
		if sw == nil {
			sw = make(map[string]interface{})
		}

		if bootOrder != nil {
			sw["boot-order"] = bootOrder
		} else {
			delete(sw, "boot-order")
		}

		return json.Marshal(map[string]interface{}{"infix-system:software": sw})
	}
}

// startQoS starts the QoS monitor, its tc batch and DCB reader.  Without
// them the ports carry no QoS state, which is no reason to stop.
func startQoS(ctx context.Context, feat *features.Set, links func() json.RawMessage, log *slog.Logger) *qosmonitor.Monitor {
	tc, err := ipbatch.NewTC(ctx, log)
	if err != nil {
		log.Warn("no QoS state, tc batch did not start", "err", err)
		return nil
	}
	dcb, err := qosmonitor.DialDCB()
	if err != nil {
		log.Warn("no QoS state, DCB socket did not open", "err", err)
		tc.Close()
		return nil
	}
	return qosmonitor.New(tc, dcb, qosmonitor.Modules{
		Sched: feat.HasModule("ieee802-dot1dc-sched-if"),
		CBSA:  feat.HasModule("ieee802-dot1dc-cbsa-if"),
	}, quirks.Load(quirks.Files...), links, log)
}
