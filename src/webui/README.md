# Infix WebUI

A lightweight web management interface for [Infix][1] network devices,
built with Go and [htmx][2].

The WebUI communicates with the device over [RESTCONF][3] (RFC 8040),
presenting the same operational data available through the Infix CLI in
a browser-friendly format.

## Features

- **Dashboard** -- system info, hardware, sensors, and interface summary
  with bridge member grouping
- **Interfaces** -- list with status, addresses, and per-type detail;
  click through to a detail page with live-updating counters, Wi-Fi
  station and mesh peer tables, WireGuard peers, and
  ethernet frame statistics
- **Firewall** -- zone-to-zone policy matrix
- **QoS** -- per-port classification, traffic classes and offload;
  profiles shared by ports, and on TSN products the credit-based
  shaper and gate control list per port
- **Keystore** -- symmetric and asymmetric key display
- **Changes pane** -- staged changes as a diff against running-config
  with Apply and Abort, unsaved changes as a diff against
  startup-config with Save, both in the format of the CLI `diff`
  command; hides to an icon at the right edge
- **Firmware** -- slot overview, install from URL with live progress
- **Reboot** -- two-phase status polling (wait down, wait up)
- **Config download** -- startup datastore as JSON


## Building

Requires Go 1.22 or later.

```sh
make build
```

Produces a statically linked `webui` binary with all templates,
CSS, and JS embedded.

Cross-compile for the target:

```sh
GOOS=linux GOARCH=arm64 make build
```


## Running

```sh
./webui --restconf https://192.168.0.1/restconf --listen :10000
```

| **Flag**          | **Default**                       | **Description**                           |
|-------------------|-----------------------------------|-------------------------------------------|
| `--listen`        | `:10000`                          | Address to listen on                      |
| `--restconf`      | `http://localhost:8080/restconf`  | RESTCONF base URL of the device           |
| `--insecure-tls`  | `false`                           | Disable TLS certificate verification      |
| `--yang-cache-dir` | `/var/cache/webui/yang`          | YANG files fetched from the device        |
| `--schema`        | `/usr/share/webui/schema.json`    | Compiled schema, used when the file exists |
| `--compile-schema` |                                  | Compile the YANG files in a directory to the `--schema` file and exit |
| `--netbrowse`     |                                   | Address the mDNS network browser listens on, off when empty |

The RESTCONF URL can also be set via the `RESTCONF_URL` environment
variable.


## Pages from a br2-external

A product built on Infix can give some users a page of its own instead
of the dashboard.  Nothing in the WebUI has to change for that.  nginx
serves the page as plain files, from a snippet in `/etc/nginx/app/`,
and `/etc/default/webui` says who gets it:

```sh
WEBUI_HOME=operator=/panel/ @guest=/stats/ @service=/service/
```

An entry is `user=/path`, or `@group=/path` for all members of a NACM
group.  Anyone listed lands on their page after login and cannot leave
it.  Everyone else gets the regular pages.  A group suits users that
are created after the image is built: the factory configuration ships
the group and its NACM rules, and every user added to it later gets
the page.

An entry for a user wins over one for a group.  A user in more than one
listed group gets the page of the group that comes first in the list.
A group entry never applies to an administrator, i.e. a user allowed to
read the NACM configuration.  Group membership is read at login, so a
change takes effect the next time the user logs in.

The groups come from the `infix-system:whoami` RPC, called as the user.
The NACM rules must permit the members of a listed group to call it,
like the factory rules do for `guest`, otherwise their login is refused.

The page uses the same login as the WebUI, and two endpoints:

| **Endpoint**           | **Use**                                                    |
|------------------------|------------------------------------------------------------|
| `GET /api/session`     | The logged-in `username` and the `csrf` token              |
| `/api/restconf/...`    | RESTCONF `data`, `operations` and `ds`, as that user       |

Every request except GET must carry the token in an `X-CSRF-Token`
header.  The form that posts to `/logout` sends it as a `csrf` field.
NACM on the device decides what the user may do, as it does for the
regular pages.  Background polls should send `X-Auto-Refresh: 1`,
otherwise an open page keeps the session alive forever.  A request
without a session is redirected to `/login`.


## Schema

The configure pages are driven by the YANG schema of the device.  An
image carries it compiled, in `/usr/share/webui/schema.json`.  The build
makes that file from the modules installed in sysrepo, with the `webui`
program itself built for the build machine:

```sh
./webui --compile-schema output/target/etc/sysrepo/yang --schema schema.json
```

Without the file, as when developing against a device, the YANG modules
are fetched over RESTCONF after login, cached in `--yang-cache-dir` and
compiled at start.  Where the default directory cannot be created, as
for anyone but root, they go to `infix-webui/yang` in the user's cache
directory, `~/.cache` unless `XDG_CACHE_HOME` says otherwise.  That
directory is emptied at every start, so a module that changed on the
device is always fetched again.

Either way the features the device enables are read over RESTCONF after
login, and nodes behind the others are hidden.


## Development

Point `RESTCONF_URL` at a running Infix device and start the dev
server:

```sh
make dev ARGS="--restconf https://192.168.0.1/restconf"
```

This runs `go run .` on port 10000 with `--insecure-tls` already set.

A few things to keep in mind:

- The YANG schema is the source for everything a page knows about the
  model: the values of a select (`schema.OptionsFor`), their labels
  and help (`IdentityOption.Description`, `schema.DescriptionOf`), the
  default a form shows for a leaf the config leaves out
  (`IsDefault`, `Manager.Default`), and the bounds of a number input
  (`TypeInfo.Range`).  Never copy a value, a default, a name or a
  description from a YANG file into Go or a template.  If the schema
  lacks a description or a default, fix the model
- Saving a form never stores a default that nobody chose.  For a
  setting that is not set, a form shows the YANG default
  (`shownLeaf`), and may say so with a muted `(default)` beside it
  (class `yt-default-hint`).  On save, a value equal to that default is
  not written: leave the leaf out of a body that replaces its
  container (`pruneDefaults`), and remove it when the body is merged
  (`formLeafDefault`).  The leaf then stays unset and the pending
  changes list only what the user changed.  A form writes the settings
  it shows and no others, so it merges into a container that holds
  more.  Mind a presence container whose presence means something,
  e.g., multicast snooping on a bridge: there the unset form shows the
  feature off, whatever default the leaf has.  A reset button removes
  the leaf and never writes the default.  Keep the plain checkbox,
  select or text field: the reset button is the way back to the
  default, a control needs no third state for it
- No keywords in a text field.  When the model takes a word in place
  of a value, e.g., `auto` for an address, show a checkbox for the
  word, with the label and help of the schema, and the text field only
  when the box is cleared.  Tick the box in a form that adds an entry
  when the word is what most users want
- Make a select with more than ten options searchable.  Give it the
  `data-searchable` attribute, and `app.js` replaces it with a text
  field that filters the options as the user types.  Sort the options
  by name in the handler, except when their order in the model means
  something, e.g., severities or priorities
- A new field that takes several values is a `<select multiple>` in
  the template, and `app.js` replaces it with one checkbox per option,
  so a click changes that value and no other.  With more than ten
  options it lists the chosen ones only, and a search field adds
  another.  Never show the browser's own multiple select: a plain
  click there drops every other choice, and keeping them takes a Ctrl
  or Shift click that nobody finds.  Give the select an `aria-label`
  when its `name` is not the label on the page, screen readers
  announce it for the group
- Status pages show operational data only.  When a value is missing
  there, collect it from the live system, or leave it on the configure
  page.  Never fill the gap from the running configuration
- Test forms in a browser, not with curl.  A hidden field that is
  `required` and empty blocks the submit without any message, and curl
  skips that validation
- Parse the whole form before the first write, so a field that fails
  late does not leave a half-applied edit behind
- Several files already fail `gofmt -l`.  Do not `gofmt -w` a file you
  touch, check only your own changes
- Handler tests render the real templates, see `realTemplates()` in
  `internal/handlers/wifi_mesh_test.go`, and stub RESTCONF with
  `testutil.NewMockFetcher()`
- Whole-tree operational GETs take seconds on real hardware, fetch
  specific paths


## Architecture

```
Browser ──htmx──▶ Go server ──RESTCONF──▶ Infix device (rousette/sysrepo)
```

- **Single binary** -- templates, CSS, JS, and images are embedded via
  `go:embed`
- **Server-side rendering** -- Go `html/template` with per-page parsing
  to avoid `{{define "content"}}` collisions
- **htmx SPA navigation** -- sidebar links use `hx-get` / `hx-target`
  for partial page updates with `hx-push-url` for browser history; the
  Status, Configuration and Maintenance tabs in the top bar select
  which links the sidebar lists
- **Stateless sessions** -- AES-256-GCM encrypted cookies carry
  credentials (needed for every RESTCONF call); no server-side session
  store
- **Live polling** -- counters update every 5s, firmware progress every
  3s, all via htmx triggers; status pages auto-refresh at the interval
  in the user menu, morphed in place with [idiomorph][4] so only changed
  values are touched

```
main.go                          Entry point, flags, embedded FS
internal/
  auth/                          Login, logout, session (AES-GCM cookies)
  restconf/                      HTTP client (Get, GetRaw, Post, PostJSON)
  handlers/                      Page handlers
    dashboard.go                   Dashboard, hardware, sensors
    interfaces.go                  Interface list, detail, counters
    firewall.go                    Zone matrix
    qos.go                         QoS status table
    configure_qos.go               QoS profile editor
    configure_interfaces_qos.go    Per-port profile, egress shaper, shapers, gates
    keystore.go                    Key display
    system.go                      Firmware, reboot, config download
  schema/                        Compiled YANG schema and its queries
  clidiff/                       Diff of two configurations, as the CLI prints it
  netbrowse/                     mDNS network browser, on its own listener
  server/
    server.go                    Route registration, template wiring, middleware
templates/
  layouts/                       base.html (shell), sidebar.html
  pages/                         Per-page templates (one per route)
  fragments/                     htmx partial fragments
static/
  css/style.css                  All styles
  js/htmx.min.js                htmx library
  js/idiomorph-ext.min.js       idiomorph htmx extension (morph swaps)
  js/app.js                     Auto-refresh, user menu, toggles
  img/                           Logo, favicon
```


## Dependencies

Both are vendored under `static/js/` and embedded in the binary, no
build step or CDN.

- **htmx 2.0.4** -- drives navigation, polling and form submission
  from attributes in the templates.
- **idiomorph 0.8.0** (htmx extension) -- the `morph` swap used for the
  auto-refresh and the polled fragments.  The default htmx swap
  replaces the target subtree with the new HTML, which drops focus,
  scroll position and any element the user has interacted with, and
  repaints the whole page.  idiomorph diffs the new HTML against the
  live DOM and only touches nodes whose attributes or text changed, so
  a refresh looks like a value update rather than a page load, and
  elements marked `hx-preserve` (WiFi scan and survey results) survive
  it.  Loaded in `layouts/base.html` and enabled with `hx-ext="morph"`
  on `<body>`.

## License

See [LICENSE](LICENSE).

[1]: https://github.com/kernelkit/infix
[2]: https://htmx.org
[3]: https://datatracker.ietf.org/doc/html/rfc8040
[4]: https://github.com/bigskysoftware/idiomorph
