// SPDX-License-Identifier: MIT

package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"

	"infix/webui/internal/clidiff"
	"infix/webui/internal/restconf"
	"infix/webui/internal/schema"
)

// ConfigureHandler manages the candidate datastore lifecycle.
type ConfigureHandler struct {
	RC       restconf.Fetcher
	Template *template.Template
	Schema   *schema.Cache // tells the diffs of the changes pane what the nodes are
}

// manager returns the schema, nil until it is loaded.
func (h *ConfigureHandler) manager() *schema.Manager {
	if h.Schema == nil {
		return nil
	}
	return h.Schema.Manager()
}

// readForDiff reads a datastore the way its diff wants it: with what was
// set for the diff of the CLI, and without the leaves set to their
// default value for the line diff, which cannot tell them from a change.
func (h *ConfigureHandler) readForDiff(ctx context.Context, mgr *schema.Manager, datastore string) ([]byte, error) {
	if mgr == nil {
		return h.RC.GetDatastoreTrimmed(ctx, datastore)
	}
	return h.RC.GetDatastoreExplicit(ctx, datastore)
}

// staged reports whether the candidate differs from running-config, by
// the diff the changes pane shows.  A candidate that cannot be read
// holds nothing to keep.
func (h *ConfigureHandler) staged(ctx context.Context) bool {
	mgr := h.manager()
	running, err := h.readForDiff(ctx, mgr, "running")
	if err != nil {
		return false
	}
	candidate, err := h.readForDiff(ctx, mgr, "candidate")
	if err != nil {
		return false
	}
	return diffTab(ctx, mgr, "running-config", running, "candidate", candidate) != nil
}

// Enter copies running → candidate, so editing starts from the active
// configuration.  The copy is skipped while edits are staged, whoever
// staged them: the changes pane shows them, with Abort next to them.
// POST /configure/enter
func (h *ConfigureHandler) Enter(w http.ResponseWriter, r *http.Request) {
	if h.staged(r.Context()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := h.RC.CopyDatastore(r.Context(), "running", "candidate"); err != nil {
		log.Printf("configure enter: %v", err)
		if restconf.IsAccessDenied(err) {
			http.Error(w, "You do not have permission to change the configuration",
				http.StatusForbidden)
			return
		}
		http.Error(w, "Could not initialise candidate datastore: "+err.Error(), rcStatus(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// applyError surfaces a failed datastore copy from Apply / Save.
// A RESTCONF error means the device answered and rejected the config, almost
// always a validation failure (e.g. deleting an interface other nodes still
// reference), so the reason goes to the page via an
// HX-Trigger and a 200.  Anything else is answered by rcStatus.
func applyError(w http.ResponseWriter, op string, err error) {
	log.Printf("configure %s: %v", op, err)
	var re *restconf.Error
	if errors.As(err, &re) {
		// parseError always populates Message (server text, else HTTP status
		// text), so a single fallback covers the otherwise-unreachable empty.
		msg := re.Message
		if msg == "" {
			msg = "the device rejected the configuration"
		}
		hxTrigger(w, "cfgApplyError", msg)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Error(w, "Could not copy the datastore: "+err.Error(), rcStatus(err))
}

// Apply copies candidate → running, activating all staged changes
// atomically, then copies running back so the candidate also holds what
// the device derived from the change.
// POST /configure/apply
func (h *ConfigureHandler) Apply(w http.ResponseWriter, r *http.Request) {
	if err := h.RC.CopyDatastore(r.Context(), "candidate", "running"); err != nil {
		applyError(w, "apply", err)
		return
	}
	if err := h.RC.CopyDatastore(r.Context(), "running", "candidate"); err != nil {
		log.Printf("configure apply: resync candidate: %v", err)
	}
	hxTriggers(w, "cfgReload", "", "cfgLogged", "Applied staged changes to running-config")
	w.WriteHeader(http.StatusNoContent)
}

// Abort copies running → candidate, discarding all staged changes.
// POST /configure/abort
func (h *ConfigureHandler) Abort(w http.ResponseWriter, r *http.Request) {
	if err := h.RC.CopyDatastore(r.Context(), "running", "candidate"); err != nil {
		applyError(w, "abort", err)
		return
	}
	hxTriggers(w, "cfgReload", "", "cfgLogged", "Aborted: candidate reset to running-config")
	w.WriteHeader(http.StatusNoContent)
}

// Save copies running → startup, persisting the active configuration.
// POST /configure/save
func (h *ConfigureHandler) Save(w http.ResponseWriter, r *http.Request) {
	if err := h.RC.CopyDatastore(r.Context(), "running", "startup"); err != nil {
		applyError(w, "save", err)
		return
	}
	hxTrigger(w, "cfgLogged", "Saved running-config to startup-config")
	w.WriteHeader(http.StatusNoContent)
}

// configDiffLine is one classified line of unified-diff output.
type configDiffLine struct {
	Class string
	Text  string
}

// changesTab is one diff of the changes pane.  A tab with neither Lines
// nor Err is left out of the pane.
type changesTab struct {
	Lines []configDiffLine
	Err   string
}

// changesData is the template payload of the changes pane.
type changesData struct {
	Staged  *changesTab // running-config → candidate
	Unsaved *changesTab // startup-config → running-config
}

// Changes renders the diffs of the changes pane: what is staged in the
// candidate, and what running-config holds that startup-config does not.
// It always answers 200, also on error, so the connection monitor never
// reads a 5xx as "device disconnected".
// GET /configure/changes
func (h *ConfigureHandler) Changes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var data changesData
	mgr := h.manager()

	running, err := h.readForDiff(ctx, mgr, "running")
	if err != nil {
		log.Printf("configure changes: read running-config: %v", err)
		data.Unsaved = &changesTab{Err: "read running-config: " + err.Error()}
	} else {
		// No access to the candidate means nothing can be staged
		candidate, err := h.readForDiff(ctx, mgr, "candidate")
		switch {
		case err == nil:
			data.Staged = diffTab(ctx, mgr, "running-config", running, "candidate", candidate)
		case !restconf.IsAccessDenied(err):
			log.Printf("configure changes: read candidate: %v", err)
			data.Staged = &changesTab{Err: "read candidate: " + err.Error()}
		}
		startup, err := h.readForDiff(ctx, mgr, "startup")
		if err != nil {
			log.Printf("configure changes: read startup-config: %v", err)
			data.Unsaved = &changesTab{Err: "read startup-config: " + err.Error()}
		} else {
			data.Unsaved = diffTab(ctx, mgr, "startup-config", startup, "running-config", running)
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.Template.ExecuteTemplate(w, "changes-pane.html", data); err != nil {
		log.Printf("configure changes: render: %v", err)
	}
}

// diffTab returns the tab for the diff between two datastores, nil when
// they are the same.  The diff reads like the one of the CLI.  Until the
// schema is loaded, which that takes, it is a line diff of the JSON; see
// readForDiff for what to read for each.
func diffTab(ctx context.Context, mgr *schema.Manager, fromLabel string, from []byte, toLabel string, to []byte) *changesTab {
	if bytes.Equal(from, to) {
		return nil
	}
	if mgr != nil {
		lines, err := clidiff.Diff(mgr, from, to)
		if err == nil {
			if len(lines) == 0 {
				return nil
			}
			return &changesTab{Lines: cliDiffLines(lines)}
		}
		log.Printf("configure changes: %v", err)
	}
	out, err := diffConfigs(ctx, fromLabel, from, toLabel, to)
	if err != nil {
		log.Printf("configure changes: %v", err)
		return &changesTab{Err: err.Error()}
	}
	if strings.TrimSpace(out) == "" {
		return nil
	}
	return &changesTab{Lines: classifyDiff(out)}
}

// diffConfigs writes the two configs to temp files and returns the
// `diff -u` output, empty when they are identical.
func diffConfigs(ctx context.Context, fromLabel string, from []byte, toLabel string, to []byte) (string, error) {
	fromFile, err := writeTempConfig("cfgdiff-from-*.json", from)
	if err != nil {
		return "", err
	}
	defer os.Remove(fromFile)
	toFile, err := writeTempConfig("cfgdiff-to-*.json", to)
	if err != nil {
		return "", err
	}
	defer os.Remove(toFile)

	var stdout, stderr bytes.Buffer
	// busybox diff supports -L (not --label); repeat it for each file.
	cmd := exec.CommandContext(ctx, "diff", "-u",
		"-L", fromLabel, "-L", toLabel, fromFile, toFile)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	// diff exit codes: 0 = identical, 1 = differences (normal), >1 = error.
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() > 1) {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("diff failed: %s", msg)
	}
	return stdout.String(), nil
}

// writeTempConfig writes data to a fresh 0600 temp file and returns its path.
func writeTempConfig(pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// cliDiffLines tags each line of a CLI style diff with a CSS class.
func cliDiffLines(in []clidiff.Line) []configDiffLine {
	lines := make([]configDiffLine, 0, len(in))
	for _, l := range in {
		class := "diff-ctx"
		switch l.Op {
		case clidiff.Create:
			class = "diff-add"
		case clidiff.Delete:
			class = "diff-del"
		case clidiff.Replace:
			class = "diff-chg"
		}
		lines = append(lines, configDiffLine{Class: class, Text: l.Text})
	}
	return lines
}

// classifyDiff tags each unified-diff line with a CSS class for colorization.
func classifyDiff(out string) []configDiffLine {
	raw := strings.Split(strings.TrimRight(out, "\n"), "\n")
	lines := make([]configDiffLine, 0, len(raw))
	for _, ln := range raw {
		class := "diff-ctx"
		switch {
		case strings.HasPrefix(ln, "+++"), strings.HasPrefix(ln, "---"):
			class = "diff-meta"
		case strings.HasPrefix(ln, "@@"):
			class = "diff-hunk"
		case strings.HasPrefix(ln, "+"):
			class = "diff-add"
		case strings.HasPrefix(ln, "-"):
			class = "diff-del"
		}
		lines = append(lines, configDiffLine{Class: class, Text: ln})
	}
	return lines
}

// DeleteLeaf removes a single leaf from the candidate datastore so the YANG
// default takes effect. Used by curated-page reset buttons.
// DELETE /configure/leaf?path=...&redirect=...
func (h *ConfigureHandler) DeleteLeaf(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	redirect := r.URL.Query().Get("redirect")
	if path == "" || redirect == "" {
		http.Error(w, "path and redirect required", http.StatusBadRequest)
		return
	}
	// Swallow data-missing: the leaf was already absent, so the reset
	// semantically succeeded — there was nothing left to remove.
	if err := h.RC.Delete(r.Context(), candidatePath+path); err != nil && !restconf.IsDataMissing(err) {
		renderSaveError(w, err)
		return
	}
	renderSavedRedirect(w, "Reset to default", redirect)
}
