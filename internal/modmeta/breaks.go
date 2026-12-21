package modmeta

import (
	"encoding/json"
	"strings"
)

// addBreak records that m cannot run next to id in the versions spec
// matches. Breaks is created on first use, so the many Meta literals need not
// initialise it.
func addBreak(m *Meta, id, spec string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if spec == "" {
		spec = "*"
	}
	if m.Breaks == nil {
		m.Breaks = map[string]string{}
	}
	m.Breaks[id] = spec
}

// ---------------------------------------------------------------- quilt

// quiltLoaderJSON is quilt.mod.json as published (schema_version 1): every
// field sits under the "quilt_loader" object.
type quiltLoaderJSON struct {
	QuiltLoader struct {
		Group    string `json:"group"`
		ID       string `json:"id"`
		Version  string `json:"version"`
		Metadata struct {
			Name         string            `json:"name"`
			Description  string            `json:"description"`
			Contributors map[string]any    `json:"contributors"`
			Contact      map[string]string `json:"contact"`
			License      flexStringList    `json:"license"`
			Icon         any               `json:"icon"`
		} `json:"metadata"`
		Depends []json.RawMessage `json:"depends"`
		Breaks  []json.RawMessage `json:"breaks"`
	} `json:"quilt_loader"`
}

// quiltDep is one object-form entry of "depends" or "breaks".
type quiltDep struct {
	ID       string          `json:"id"`
	Versions json.RawMessage `json:"versions"`
	Optional bool            `json:"optional"`
	Unless   json.RawMessage `json:"unless"`
}

func parseQuiltLoader(raw []byte) (*Meta, bool) {
	var q quiltLoaderJSON
	if err := json.Unmarshal(raw, &q); err != nil || q.QuiltLoader.ID == "" {
		return nil, false
	}
	ql := q.QuiltLoader
	m := &Meta{
		ModID:       ql.ID,
		Name:        ql.Metadata.Name,
		Version:     ql.Version,
		Description: truncate(ql.Metadata.Description, 200),
		Loader:      LoaderQuilt,
		DependsOn:   map[string]string{},
		Recommends:  map[string]string{},
		Conflicts:   map[string]string{},
		Links:       map[string]string{},
		Licenses:    []string(ql.Metadata.License),
	}
	if icon, ok := ql.Metadata.Icon.(string); ok {
		m.Icon = icon
	}
	for name := range ql.Metadata.Contributors {
		m.Authors = append(m.Authors, name)
	}
	for k, v := range ql.Metadata.Contact {
		m.Links[k] = v
	}
	for _, d := range ql.Depends {
		dep, ok := quiltEntry(d)
		if !ok {
			continue
		}
		if dep.Optional {
			m.Recommends[quiltID(dep.ID)] = quiltVersions(dep.Versions)
		} else {
			m.DependsOn[quiltID(dep.ID)] = quiltVersions(dep.Versions)
		}
	}
	for _, b := range ql.Breaks {
		dep, ok := quiltEntry(b)
		// "unless" makes the break conditional on a third mod; reporting it
		// unconditionally would be a false alarm.
		if !ok || len(dep.Unless) > 0 {
			continue
		}
		addBreak(m, quiltID(dep.ID), quiltVersions(dep.Versions))
	}
	if m.Name == "" {
		m.Name = m.ModID
	}
	return m, true
}

// quiltEntry reads a dependency given as a bare id or as an object. An array
// (any one of several mods) has no single target and is skipped.
func quiltEntry(raw json.RawMessage) (quiltDep, bool) {
	var id string
	if err := json.Unmarshal(raw, &id); err == nil {
		return quiltDep{ID: id}, id != ""
	}
	var d quiltDep
	if err := json.Unmarshal(raw, &d); err != nil || d.ID == "" {
		return quiltDep{}, false
	}
	return d, true
}

// quiltID drops the optional maven group: "org.quiltmc:qsl" is "qsl".
func quiltID(id string) string {
	if i := strings.LastIndexByte(id, ':'); i >= 0 {
		return id[i+1:]
	}
	return id
}

// quiltVersions renders a Quilt version constraint in the syntax verrange
// reads: a string as is, an array or {"any": [...]} as alternatives joined by
// " || ", and {"all": [...]} as space-separated predicates that must all hold.
// Anything else is "*".
func quiltVersions(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "*"
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		if one == "" {
			return "*"
		}
		return one
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil && len(many) > 0 {
		return strings.Join(many, " || ")
	}
	var obj struct {
		Any []string `json:"any"`
		All []string `json:"all"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		switch {
		case len(obj.Any) > 0 && len(obj.All) == 0:
			return strings.Join(obj.Any, " || ")
		case len(obj.All) > 0 && len(obj.Any) == 0:
			for _, p := range obj.All {
				if strings.Contains(p, "||") {
					return "*"
				}
			}
			return strings.Join(obj.All, " ")
		}
	}
	return "*"
}
