// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

// Configure > Hardware: curated management of components in ietf-hardware /
// infix-hardware that have configurable leaves — USB ports (lock/unlock),
// WiFi radios (country code, channel, band) and GPS receivers (presence).
//
// The page mirrors the Configure > Interfaces model: the main table lists
// only components present in running/candidate config; an "Add hardware"
// picker offers detected-but-unconfigured components from operational.
// Status > Hardware shows the full detected inventory (sensors, chassis,
// VPD, …) — this page stays focused on what the user can configure.

const hwRoot = "/ietf-hardware:hardware"
const hwCandPath = candidatePath + hwRoot

// hwWiFiCountryPath is the schema path of the box-wide WiFi country code.
const hwWiFiCountryPath = hwRoot + "/infix-hardware:wifi/country-code"

// hwCompCfgRow is one configured component in the main table. Per-class
// fields are populated only for the matching Class. IsUSB/IsWiFi/IsGPS
// spare the template from dispatching on stringly-typed Class slugs.
type hwCompCfgRow struct {
	Name         string
	Class        string
	ClassDisplay string
	IsUSB        bool
	IsWiFi       bool
	IsGPS        bool

	// USB-specific.
	Unlocked bool // admin-state == "unlocked"

	// WiFi-specific.
	Channel string
	Band    string

	// Schema descriptions carried per-row so the fold-out forms are
	// self-contained — Go templates can't pass extra arguments through
	// {{template}}.
	BandOptions     []schema.IdentityOption
	DescAdminState  string
	DescBand        string
	DescChannel     string
	RadioCaps       string
}

// hwAvailable is a detected-but-unconfigured component shown in the Add
// picker. Class drives which class-specific Add fields the inline form
// renders.
type hwAvailable struct {
	Name         string
	Class        string
	ClassDisplay string
}

type cfgHardwarePageData struct {
	PageData
	Configured     []hwCompCfgRow
	AvailableUSB   []hwAvailable
	AvailableWiFi  []hwAvailable
	AvailableGPS   []hwAvailable
	// Box-wide WiFi country code, one setting for every radio.
	CountryCode    string
	CountryOptions []schema.IdentityOption
	DescCountry    string
	BandOptions    []schema.IdentityOption
	RadioCaps      string
	Desc           map[string]string
	Error          string
}

// HasAvailable reports whether any detected component can be added. Used
// by the template to hide the "+ Add hardware" affordance entirely when
// the user has already configured everything.
func (d cfgHardwarePageData) HasAvailable() bool {
	return len(d.AvailableUSB)+len(d.AvailableWiFi)+len(d.AvailableGPS) > 0
}

// ConfigureHardwareHandler serves the Configure > Hardware page.
type ConfigureHardwareHandler struct {
	Template *template.Template
	RC       restconf.Fetcher
	Schema   *schema.Cache
}

// Overview renders the Configure > Hardware page.
// GET /configure/hardware
func (h *ConfigureHardwareHandler) Overview(w http.ResponseWriter, r *http.Request) {
	data := cfgHardwarePageData{
		PageData: newPageData(w, r, "configure-hardware", "Hardware"),
	}

	mgr := data.awaitSchema(h.Schema, r)
	if mgr == nil {
		renderPage(w, r, h.Template, "configure-hardware.html", data)
		return
	}
	if mgr != nil {
		compPath := "/ietf-hardware:hardware/component"
		radioPath := compPath + "/infix-hardware:wifi-radio"
		data.Desc = map[string]string{
			"admin-state": schema.DescriptionOf(mgr, compPath+"/state/admin-state"),
			"channel":     schema.DescriptionOf(mgr, radioPath+"/channel"),
			"band":        schema.DescriptionOf(mgr, radioPath+"/band"),
		}
		data.DescCountry = schema.DescriptionOf(mgr, hwWiFiCountryPath)
		data.CountryOptions = schema.OptionsFor(mgr, hwWiFiCountryPath)
		data.BandOptions = schema.OptionsFor(mgr, radioPath+"/band")
	}

	var (
		cfgWrap  hardwareWrapper
		operWrap hardwareWrapper
		cfgErr   error
		operErr  error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() { defer wg.Done(); cfgErr = h.RC.Get(r.Context(), hwCandPath, &cfgWrap) }()
	go func() {
		defer wg.Done()
		operErr = h.RC.Get(r.Context(), "/data/ietf-hardware:hardware", &operWrap)
	}()
	wg.Wait()

	if cfgErr != nil && !restconf.IsNotFound(cfgErr) {
		// 404 just means nothing is configured yet — proceed with empty list.
		log.Printf("configure hardware: candidate fetch: %v", cfgErr)
		data.Error = "Could not read hardware configuration"
	}
	if operErr != nil {
		log.Printf("configure hardware: operational fetch: %v", operErr)
	}

	data.CountryCode = cfgWrap.wifiCountryCode()
	data.RadioCaps = wifiRadioCaps(operWrap.Hardware.Component)
	configured := make(map[string]bool, len(cfgWrap.Hardware.Component))
	for _, c := range cfgWrap.Hardware.Component {
		configured[c.Name] = true
		class := shortClass(c.Class)
		if !isConfigurableClass(class) {
			continue
		}
		data.Configured = append(data.Configured, h.buildRow(c, class, data))
	}
	sort.SliceStable(data.Configured, func(i, j int) bool {
		if data.Configured[i].Class != data.Configured[j].Class {
			return data.Configured[i].Class < data.Configured[j].Class
		}
		return data.Configured[i].Name < data.Configured[j].Name
	})

	for _, c := range operWrap.Hardware.Component {
		if configured[c.Name] {
			continue
		}
		class := shortClass(c.Class)
		if !isConfigurableClass(class) {
			continue
		}
		avail := hwAvailable{Name: c.Name, Class: class, ClassDisplay: hwClassDisplay(class)}
		switch class {
		case classUSB:
			data.AvailableUSB = append(data.AvailableUSB, avail)
		case classWiFi:
			data.AvailableWiFi = append(data.AvailableWiFi, avail)
		case classGPS:
			data.AvailableGPS = append(data.AvailableGPS, avail)
		}
	}
	sortAvail(data.AvailableUSB)
	sortAvail(data.AvailableWiFi)
	sortAvail(data.AvailableGPS)

	tmplName := "configure-hardware.html"
	if r.Header.Get("HX-Request") == "true" {
		tmplName = "content"
	}
	if err := h.Template.ExecuteTemplate(w, tmplName, data); err != nil {
		log.Printf("template error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func (h *ConfigureHardwareHandler) buildRow(c hwComponentJSON, class string, data cfgHardwarePageData) hwCompCfgRow {
	row := hwCompCfgRow{
		Name:            c.Name,
		Class:           class,
		ClassDisplay:    hwClassDisplay(class),
		DescAdminState:  data.Desc["admin-state"],
	}
	switch class {
	case classUSB:
		row.IsUSB = true
		row.Unlocked = c.State != nil && c.State.AdminState == adminStateUnlocked
	case classWiFi:
		row.IsWiFi = true
		row.BandOptions = data.BandOptions
		row.DescBand = data.Desc["band"]
		row.DescChannel = data.Desc["channel"]
		row.RadioCaps = data.RadioCaps
		if c.WiFiRadio != nil {
			row.Band = c.WiFiRadio.Band
			row.Channel = wifiChannelString(c.WiFiRadio.Channel)
		}
	case classGPS:
		row.IsGPS = true
	}
	return row
}

// SaveUSBPort writes admin-state for a USB component.
// Per-leaf PUT so the component-list entry is auto-created when it lived
// only in operational before — component-level PATCH 404s otherwise.
// POST /configure/hardware/usb/{name}
func (h *ConfigureHardwareHandler) SaveUSBPort(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	state := adminStateLocked
	if r.FormValue("enabled") == "true" {
		state = adminStateUnlocked
	}
	if err := h.putAdminState(r.Context(), name, state); err != nil {
		log.Printf("configure hardware usb %s state: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, name+" "+state, "/configure/hardware")
}

// SaveWiFiRadio writes the wifi-radio container.
// POST /configure/hardware/wifi/{name}
func (h *ConfigureHardwareHandler) SaveWiFiRadio(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	radio, err := parseWiFiRadio(r)
	if err != nil {
		renderSaveError(w, err)
		return
	}
	target := hwComponentTarget(name) + "/infix-hardware:wifi-radio"
	p := restconf.NewYangPatch(candidatePath).Merge(target, map[string]any{"infix-hardware:wifi-radio": radio})
	removeUnset(p, target, radio, "band", "channel")
	if err := h.RC.YangPatch(r.Context(), p); err != nil {
		log.Printf("configure hardware wifi %s: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Radio "+name+" staged", "/configure/hardware")
}

// CreateHardware adds a detected-but-unconfigured component to running
// in a single PUT — name+class plus the class-specific child container —
// so the candidate never sees a half-configured component if the request
// is interrupted between writes.
// POST /configure/hardware
func (h *ConfigureHardwareHandler) CreateHardware(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	class := r.FormValue("class")
	if name == "" || class == "" {
		renderSaveError(w, fmt.Errorf("name and class are required"))
		return
	}
	yangClass, ok := yangClassFromSlug(class)
	if !ok {
		renderSaveError(w, fmt.Errorf("unknown hardware class %q", class))
		return
	}

	comp := map[string]any{"name": name, "class": yangClass}
	switch class {
	case classUSB:
		comp["state"] = map[string]any{"admin-state": adminStateUnlocked}
	case classWiFi:
		radio, err := parseWiFiRadio(r)
		if err != nil {
			renderSaveError(w, err)
			return
		}
		comp["infix-hardware:wifi-radio"] = radio
	case classGPS:
		comp["infix-hardware:gps-receiver"] = map[string]any{}
	}
	body := map[string]any{"ietf-hardware:component": []any{comp}}
	if err := h.RC.Put(r.Context(), hwComponentPath(name), body); err != nil {
		log.Printf("configure hardware create %s: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, name+" added", "/configure/hardware")
}

// SaveWiFiCountry writes or clears the box-wide WiFi country code.
// POST /configure/hardware/wifi
func (h *ConfigureHardwareHandler) SaveWiFiCountry(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := h.putWiFiCountry(r.Context(), r.FormValue("country-code")); err != nil {
		log.Printf("configure hardware wifi country: %v", err)
		renderSaveError(w, err)
		return
	}
	// The interfaces page shows the code in its radio forms too.
	if r.FormValue("page") == "interfaces" {
		renderSavedRedirect(w, "WiFi country code staged", "/configure/interfaces")
		return
	}
	renderSaved(w, "WiFi country code staged")
}

// putWiFiCountry sets the box-wide country code, or removes it when
// country is empty so the radios fall back to the world domain default.
func (h *ConfigureHardwareHandler) putWiFiCountry(ctx context.Context, country string) error {
	country = strings.TrimSpace(country)
	path := hwCandPath + "/infix-hardware:wifi/country-code"
	if country == "" {
		if err := h.RC.Delete(ctx, path); err != nil && !restconf.IsNotFound(err) {
			return err
		}
		return nil
	}
	return h.RC.Put(ctx, path, map[string]any{"infix-hardware:country-code": country})
}

func (h *ConfigureHardwareHandler) putAdminState(ctx context.Context, name, state string) error {
	return h.RC.Put(ctx, hwComponentPath(name)+"/state/admin-state",
		map[string]any{"ietf-hardware:admin-state": state})
}

// parseWiFiRadio builds the wifi-radio body from form fields. Band and
// channel are optional and only included when non-empty so we don't
// clobber YANG defaults with empty strings; the result may be empty,
// which still creates the presence container.
func parseWiFiRadio(r *http.Request) (map[string]any, error) {
	radio := map[string]any{}
	if band := strings.TrimSpace(r.FormValue("band")); band != "" {
		radio["band"] = band
	}
	if ch := strings.TrimSpace(r.FormValue("channel")); ch != "" {
		// YANG union: uint16 or the literal "auto". Coerce numeric
		// input so the RESTCONF payload type-matches the union.
		if ch == "auto" {
			radio["channel"] = "auto"
		} else {
			n, err := strconv.Atoi(ch)
			if err != nil {
				return nil, fmt.Errorf("channel must be 'auto' or a number")
			}
			radio["channel"] = n
		}
	}
	return radio, nil
}

// DeleteComponent removes the entire running-config entry for a component,
// leaving only the discovered operational state. Reverts the component to
// YANG/operational defaults until the user adds it again.
// DELETE /configure/hardware/{name}
func (h *ConfigureHardwareHandler) DeleteComponent(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := h.RC.Delete(r.Context(), hwComponentPath(name)); err != nil && !restconf.IsNotFound(err) {
		log.Printf("configure hardware delete %s: %v", name, err)
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, name+" configuration removed", "/configure/hardware")
}

func hwComponentPath(name string) string {
	return candidatePath + hwComponentTarget(name)
}

// hwComponentTarget is the component's path relative to the datastore, the
// form a YANG patch edit takes.
func hwComponentTarget(name string) string {
	return hwRoot + "/component=" + restconf.EscapeKey(name)
}

func isConfigurableClass(class string) bool {
	switch class {
	case classUSB, classWiFi, classGPS:
		return true
	}
	return false
}

func yangClassFromSlug(slug string) (string, bool) {
	switch slug {
	case classUSB:
		return "infix-hardware:usb", true
	case classWiFi:
		return "infix-hardware:wifi", true
	case classGPS:
		return "infix-hardware:gps", true
	}
	return "", false
}

// hwClassDisplay turns the short class slug into a human-readable label.
func hwClassDisplay(class string) string {
	switch class {
	case classChassis:
		return "Chassis"
	case classUSB:
		return "USB port"
	case classWiFi:
		return "WiFi radio"
	case classGPS:
		return "GPS receiver"
	}
	return class
}

func sortAvail(s []hwAvailable) {
	sort.SliceStable(s, func(i, j int) bool { return s[i].Name < s[j].Name })
}
