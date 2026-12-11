package qosmonitor

import "encoding/json"

// prefMirror is where confd puts the filter of a mirror.
const prefMirror = 10

// mirrorFilter is the part of a `tc filter show` row a mirror is read from.
type mirrorFilter struct {
	Pref    int    `json:"pref"`
	Kind    string `json:"kind"`
	Options *struct {
		Actions []struct {
			Kind   string `json:"kind"`
			Action string `json:"mirred_action"`
			ToDev  string `json:"to_dev"`
		} `json:"actions"`
	} `json:"options"`
}

// mirrorTo is the interface the filters of one hook, a `tc filter show`
// answer, mirror to, "" when they mirror nothing.  tc names a removed
// destination "*".
func mirrorTo(raw json.RawMessage) string {
	var filters []mirrorFilter
	if json.Unmarshal(raw, &filters) != nil {
		return ""
	}
	for _, f := range filters {
		if f.Kind != "matchall" || f.Pref != prefMirror || f.Options == nil {
			continue
		}
		for _, a := range f.Options.Actions {
			if a.Kind == "mirred" && a.Action == "mirror" && a.ToDev != "*" {
				return a.ToDev
			}
		}
	}
	return ""
}

// mirror is the port's mirror container, nil when it mirrors nothing.
// The destination of a port mirroring both ways is that of its ingress.
func mirror(p port) map[string]any {
	switch {
	case p.MirrorIn != "" && p.MirrorOut != "":
		return map[string]any{"destination": p.MirrorIn, "direction": "both"}
	case p.MirrorIn != "":
		return map[string]any{"destination": p.MirrorIn, "direction": "ingress"}
	case p.MirrorOut != "":
		return map[string]any{"destination": p.MirrorOut, "direction": "egress"}
	}
	return nil
}
