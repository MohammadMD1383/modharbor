// Package compat decides which builds of a set of mods can run together.
//
// Every build of a mod states what it needs from the others and what it
// cannot run with, in two places: its jar (fabric.mod.json "depends" and
// "breaks", quilt.mod.json, mods.toml) and its Modrinth version record
// (dependencies of type required or incompatible). Picking each mod's newest
// build on its own ignores both, so the chosen set can crash at launch even
// though every jar "supports" the game version: Iris 1.11.4 requires Sodium
// 0.9.x while the newest Sodium for MC 26.1 is 0.8.9.
//
// Solve searches the candidate builds of every mod, newest first, for one
// build per mod such that all of those statements hold, backtracking when a
// pick leaves another mod without a build that fits. FindConflicts reports
// the declared incompatibilities among jars that are already installed.
package compat

import (
	"fmt"
	"sort"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/verrange"
)

// Kind is the relationship a constraint declares.
type Kind string

// Constraint kinds.
const (
	// Requires: when the target is part of the set, it must be present in a
	// version the range accepts.
	Requires Kind = "requires"
	// Breaks: the target must not be present in a version the range
	// accepts. The loader refuses to start.
	Breaks Kind = "breaks"
	// Conflicts: like Breaks, but the loader only warns. The solver reports
	// these and does not avoid them.
	Conflicts Kind = "conflicts"
)

// Hard reports whether the solver must honour a constraint of this kind.
func (k Kind) Hard() bool { return k == Requires || k == Breaks }

// Constraint is one statement a build makes about another mod.
type Constraint struct {
	Kind Kind
	// ModID names the target by loader mod id (lower case), matched
	// against what each build provides. Range applies to it.
	ModID string
	Range string
	// ProjectID names the target by Modrinth project. VersionIDs, when set,
	// narrow it: for Breaks, exactly those builds; for Requires, that build
	// or a newer one of the same project. A pinned build outside the
	// candidates says nothing, so it is ignored.
	ProjectID  string
	VersionIDs []string
	// Source says where the constraint was read, for messages:
	// "fabric.mod.json", "mods.toml", "Modrinth".
	Source string
}

// Build is one candidate version of a mod.
type Build struct {
	// VersionID is the Modrinth version id, when there is one.
	VersionID string
	// Version is the version shown to the user.
	Version string
	// Provides maps the mod ids this build makes available (its own and
	// those of the jars nested in it) to their versions.
	Provides map[string]string
	// Constraints are what the build declares about other mods.
	Constraints []Constraint
	// Loaded is set once Provides and the jar's constraints are known.
	// Problem.Load is called for a build that is not loaded yet, the first
	// time the search needs it.
	Loaded bool

	failed error
}

// FromMeta turns a jar's declared relationships into constraints. Ids are
// lower-cased; "minecraft" and "java" are left out, because the candidates
// are already filtered by game version and nothing in a mod set provides
// Java.
func FromMeta(m *modmeta.Meta) []Constraint {
	if m == nil {
		return nil
	}
	src := sourceOf(m.Loader)
	var out []Constraint
	add := func(kind Kind, deps map[string]string) {
		ids := make([]string, 0, len(deps))
		for id := range deps {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			lid := strings.ToLower(strings.TrimSpace(id))
			if lid == "" || lid == "minecraft" || lid == "java" {
				continue
			}
			out = append(out, Constraint{Kind: kind, ModID: lid, Range: deps[id], Source: src})
		}
	}
	add(Requires, m.DependsOn)
	add(Breaks, m.Breaks)
	add(Conflicts, m.Conflicts)
	return out
}

func sourceOf(l modmeta.Loader) string {
	switch l {
	case modmeta.LoaderFabric:
		return "fabric.mod.json"
	case modmeta.LoaderQuilt:
		return "quilt.mod.json"
	case modmeta.LoaderForge, modmeta.LoaderNeoForge:
		return "mods.toml"
	}
	return "jar metadata"
}

// Provides lists the mod ids a jar makes available with their versions: its
// own and those of the mods nested inside it.
func Provides(m *modmeta.Meta, nested []modmeta.Nested) map[string]string {
	out := map[string]string{}
	if m != nil && m.ModID != "" {
		out[strings.ToLower(m.ModID)] = m.Version
	}
	for _, n := range nested {
		id := strings.ToLower(n.ModID)
		if id == "" {
			continue
		}
		if _, ok := out[id]; !ok {
			out[id] = n.Version
		}
	}
	return out
}

// FromModrinth turns a Modrinth version's dependency list into constraints.
// Optional and embedded dependencies say nothing about compatibility.
func FromModrinth(deps []modrinth.Dependency) []Constraint {
	var out []Constraint
	for _, d := range deps {
		if d.ProjectID == "" && d.VersionID == "" {
			continue
		}
		c := Constraint{ProjectID: d.ProjectID, Source: "Modrinth"}
		if d.VersionID != "" {
			c.VersionIDs = []string{d.VersionID}
		}
		switch strings.ToLower(d.DependencyType) {
		case modrinth.DependencyRequired:
			c.Kind = Requires
		case modrinth.DependencyIncompatible:
			c.Kind = Breaks
		default:
			continue
		}
		out = append(out, c)
	}
	return out
}

// Issue is a constraint the chosen set does not meet, or a soft conflict it
// contains.
type Issue struct {
	// Mod declared the constraint; With is the mod it is about.
	Mod         string `json:"mod"`
	Version     string `json:"version,omitempty"`
	With        string `json:"with"`
	WithVersion string `json:"withVersion,omitempty"`
	Kind        Kind   `json:"kind"`
	// Range is the declared version range ("" for a Modrinth project-level
	// statement).
	Range  string `json:"range,omitempty"`
	Source string `json:"source,omitempty"`
	// Detail is the whole statement in words.
	Detail string `json:"detail"`

	// ModKey and WithKey are the Mod.Key of either side.
	ModKey  string `json:"-"`
	WithKey string `json:"-"`
}

// Hard reports whether the issue stops the game from starting.
func (i Issue) Hard() bool { return i.Kind.Hard() }

// matches reports whether build b of mod p is what c is about. For Requires
// that means c is met by it; for Breaks and Conflicts that it is hit.
func matches(c Constraint, p *Mod, b *Build) bool {
	if b == nil {
		return false
	}
	if c.ModID != "" {
		v, ok := b.Provides[c.ModID]
		if !ok {
			return false
		}
		sat, known := verrange.Satisfies(v, c.Range)
		if c.Kind == Requires {
			// Unreadable versions count as met: a false conflict is worse
			// than no check.
			return sat
		}
		return sat && known
	}
	if len(c.VersionIDs) == 0 {
		return true
	}
	if c.Kind != Requires {
		for _, id := range c.VersionIDs {
			if id == b.VersionID {
				return true
			}
		}
		return false
	}
	// Requires a pinned build: that build or a newer one, newer meaning
	// earlier in the mod's preference order.
	have := p.indexOf(b)
	for _, id := range c.VersionIDs {
		if k := p.versionIndex(id); k >= 0 && have > k {
			return false
		}
	}
	return true
}

// describe puts a constraint of src's build b in words, with what the plan
// has for its target.
func describe(src *Mod, b *Build, c Constraint, targets []*Mod, picks []*Build) string {
	return statement(src, b, c, targets, plannedText(c, targets, picks))
}

// statement is describe with the plan's side given as text ("" for none).
func statement(src *Mod, b *Build, c Constraint, targets []*Mod, have string) string {
	who := strings.TrimSpace(src.Title + " " + b.Version)
	target := c.ModID
	if target == "" && len(targets) > 0 {
		target = targets[0].Title
	}
	switch c.Kind {
	case Requires:
		if c.ModID == "" && len(c.VersionIDs) > 0 && len(targets) > 0 {
			if v := targets[0].versionNumber(c.VersionIDs[0]); v != "" {
				return fmt.Sprintf("%s needs %s %s or newer (Modrinth)%s", who, target, v, have)
			}
		}
		return fmt.Sprintf("%s needs %s%s%s", who, target, rangeText(c.Range), have)
	case Breaks:
		if c.ModID == "" {
			return fmt.Sprintf("%s is marked incompatible with %s on Modrinth%s", who, target, have)
		}
		return fmt.Sprintf("%s breaks %s%s%s", who, target, rangeText(c.Range), have)
	default:
		return fmt.Sprintf("%s conflicts with %s%s%s", who, target, rangeText(c.Range), have)
	}
}

func rangeText(r string) string {
	r = strings.TrimSpace(r)
	if r == "" || r == "*" {
		return ""
	}
	return " " + r
}

// plannedText renders " (planned: 0.8.9)" or " (installed: 0.19.5)" for the
// target of c, or " (Sodium is left out)".
func plannedText(c Constraint, targets []*Mod, picks []*Build) string {
	var have []string
	word := "planned"
	for i, t := range targets {
		b := picks[i]
		if b == nil {
			continue
		}
		if t.Fixed {
			word = "installed"
		}
		v := b.Version
		if c.ModID != "" {
			if pv, ok := b.Provides[c.ModID]; ok {
				v = pv
			} else {
				continue
			}
		}
		if v != "" {
			have = append(have, v)
		}
	}
	if len(have) == 0 {
		if len(targets) > 0 && c.Kind == Requires {
			return fmt.Sprintf(" (%s is left out)", targets[0].Title)
		}
		return ""
	}
	return fmt.Sprintf(" (%s: %s)", word, strings.Join(have, ", "))
}
