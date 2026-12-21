package compat

import (
	"fmt"
	"sort"
	"strings"
)

// DefaultMaxSteps bounds one search. A step is one candidate build tried for
// one mod; a few thousand cover any real mod set, and the bound keeps a
// pathological one from hanging the command.
const DefaultMaxSteps = 20000

// Mod is one member of the set being resolved.
type Mod struct {
	// Key identifies the mod within the problem.
	Key string
	// Project is its Modrinth project id, "" when it has none.
	Project string
	// Title names it in messages.
	Title string
	// Builds are the candidates in order of preference, best (newest)
	// first. The caller limits how many are offered.
	Builds []*Build
	// Fixed mods are not chosen: Builds[0] is what is there, such as a jar
	// that stays as it is or the loader itself. Their constraints still
	// bind the others.
	Fixed bool
	// Droppable mods may be left out of the set when no build fits, as a
	// last resort. A new install is droppable; an update that can fall back
	// to the installed build offers that build last instead.
	Droppable bool
}

func (m *Mod) indexOf(b *Build) int {
	for i, x := range m.Builds {
		if x == b {
			return i
		}
	}
	return len(m.Builds)
}

func (m *Mod) versionIndex(id string) int {
	for i, b := range m.Builds {
		if b.VersionID == id {
			return i
		}
	}
	return -1
}

func (m *Mod) versionNumber(id string) string {
	if k := m.versionIndex(id); k >= 0 {
		return m.Builds[k].Version
	}
	return ""
}

// Problem is a set of mods to resolve together.
type Problem struct {
	Mods []*Mod
	// Load completes a build that is not Loaded: it reads the jar's
	// provided ids and constraints. An error makes the build unusable.
	// Nil means every build arrives loaded.
	Load func(m *Mod, b *Build) error
	// Scope names the target in explanations, e.g. "for MC 26.1".
	Scope string
	// MaxSteps bounds each search phase; 0 means DefaultMaxSteps.
	MaxSteps int
}

// Dropped marks a mod left out of the solution.
const Dropped = -1

// Solution is the chosen set.
type Solution struct {
	// Picks holds, per Problem.Mods entry, the index of the chosen build,
	// or Dropped.
	Picks []int
	// Reasons explains, per mod, why it did not get its first build: the
	// constraint the newer build would break. "" when it did.
	Reasons []string
	// Exact is set when every hard constraint holds without leaving any
	// droppable mod out.
	Exact bool
	// Aborted is set when the search ran out of steps and the solution is
	// the greedy one.
	Aborted bool
	// Issues are the hard constraints the solution still breaks (only when
	// no assignment satisfies them all), and the soft conflicts it contains.
	// Statements between two fixed mods are not repeated here.
	Issues []Issue
	// Steps is how many candidate builds the search tried.
	Steps int
}

// Solve picks one build per mod.
//
// The search assigns mods one at a time, trying each mod's builds newest
// first, and checks every constraint as soon as both sides are assigned. A mod
// that has no build left jumps straight back to the latest mod involved in
// its failures (conflict-directed backjumping), so an unrelated mod in
// between is not re-tried in every combination.
//
// Mods that nothing else depends on are assigned first, so a dependent keeps
// its newest build and its dependency is held back to fit it; when that
// fails, the dependent is held back instead. Only when no assignment exists
// are droppable mods left out, and only when even that fails (or the step
// bound is reached) does Solve settle for a greedy set and report what it
// breaks.
func Solve(p *Problem) *Solution {
	s := newSolver(p)
	sol := &Solution{Picks: make([]int, len(p.Mods)), Reasons: make([]string, len(p.Mods))}

	found := s.search(false)
	sol.Exact = found
	if !found && !s.aborted && s.anyDroppable() {
		found = s.search(true)
	}
	if !found {
		sol.Aborted = s.aborted
		s.greedy()
	}
	sol.Steps = s.totalSteps
	for i := range p.Mods {
		sol.Picks[i] = s.pick[i]
	}
	s.explain(sol)
	return sol
}

type solver struct {
	p        *Problem
	maxSteps int

	// order is the assignment order: fixed mods first.
	order []int
	pos   []int
	// pick holds the chosen build index per mod: unassigned, Dropped or k.
	pick []int

	byID      map[string][]int
	byProject map[string][]int
	byVersion map[string][]int

	steps, totalSteps int
	aborted           bool
}

const unassigned = -2

func newSolver(p *Problem) *solver {
	s := &solver{
		p: p, maxSteps: p.MaxSteps,
		pos: make([]int, len(p.Mods)), pick: make([]int, len(p.Mods)),
		byID: map[string][]int{}, byProject: map[string][]int{}, byVersion: map[string][]int{},
	}
	if s.maxSteps <= 0 {
		s.maxSteps = DefaultMaxSteps
	}
	// Every mod's first build is read up front: it is the one the plan
	// starts from, and what it provides decides which mods each constraint
	// is about.
	for i, m := range p.Mods {
		if len(m.Builds) > 0 {
			s.load(m, m.Builds[0])
			for id := range m.Builds[0].Provides {
				s.byID[id] = append(s.byID[id], i)
			}
		}
		if m.Project != "" {
			s.byProject[m.Project] = append(s.byProject[m.Project], i)
		}
		for _, b := range m.Builds {
			if b.VersionID != "" {
				s.byVersion[b.VersionID] = append(s.byVersion[b.VersionID], i)
			}
		}
	}
	s.order = s.assignmentOrder()
	for k, i := range s.order {
		s.pos[i] = k
	}
	return s
}

// assignmentOrder puts fixed mods first, then mods that fewer others depend
// on, keeping the input order among equals.
func (s *solver) assignmentOrder() []int {
	dependents := make([]int, len(s.p.Mods))
	for i, m := range s.p.Mods {
		if len(m.Builds) == 0 {
			continue
		}
		seen := map[int]bool{}
		for _, c := range m.Builds[0].Constraints {
			if c.Kind != Requires {
				continue
			}
			for _, j := range s.targets(i, c) {
				if !seen[j] {
					seen[j] = true
					dependents[j]++
				}
			}
		}
	}
	order := make([]int, len(s.p.Mods))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ma, mb := s.p.Mods[order[a]], s.p.Mods[order[b]]
		if ma.Fixed != mb.Fixed {
			return ma.Fixed
		}
		return dependents[order[a]] < dependents[order[b]]
	})
	return order
}

func (s *solver) load(m *Mod, b *Build) bool {
	if b.failed != nil {
		return false
	}
	if !b.Loaded && s.p.Load != nil {
		if err := s.p.Load(m, b); err != nil {
			b.failed = err
			return false
		}
	}
	b.Loaded = true
	return true
}

// targets lists the mods, other than src, that constraint c is about.
func (s *solver) targets(src int, c Constraint) []int {
	var list []int
	switch {
	case c.ModID != "":
		list = s.byID[c.ModID]
	case c.ProjectID != "":
		list = s.byProject[c.ProjectID]
	case len(c.VersionIDs) > 0:
		for _, id := range c.VersionIDs {
			list = append(list, s.byVersion[id]...)
		}
	}
	out := make([]int, 0, len(list))
	for _, j := range list {
		if j != src {
			out = append(out, j)
		}
	}
	return out
}

func (s *solver) build(i int) *Build {
	if k := s.pick[i]; k >= 0 {
		return s.p.Mods[i].Builds[k]
	}
	return nil
}

func (s *solver) anyDroppable() bool {
	for _, m := range s.p.Mods {
		if m.Droppable && !m.Fixed {
			return true
		}
	}
	return false
}

// verdict evaluates one hard constraint of mod src. undecided means a mod it
// depends on is not assigned yet. involved lists the target mods.
func (s *solver) verdict(src int, c Constraint) (ok, undecided bool, involved []int) {
	targets := s.targets(src, c)
	if len(targets) == 0 {
		return true, false, nil
	}
	switch c.Kind {
	case Requires:
		for _, j := range targets {
			if s.pick[j] == unassigned {
				return true, true, targets
			}
		}
		for _, j := range targets {
			if matches(c, s.p.Mods[j], s.build(j)) {
				return true, false, targets
			}
		}
		return false, false, targets
	case Breaks:
		for _, j := range targets {
			if s.pick[j] != unassigned && matches(c, s.p.Mods[j], s.build(j)) {
				return false, false, []int{j}
			}
		}
	}
	return true, false, nil
}

// conflicts checks mod i, just assigned, against everything assigned before
// it and returns the non-fixed mods involved in any failure.
func (s *solver) conflicts(i int) (bool, map[int]bool) {
	var bad map[int]bool
	note := func(mods ...int) {
		if bad == nil {
			bad = map[int]bool{}
		}
		for _, j := range mods {
			if j != i && !s.p.Mods[j].Fixed {
				bad[j] = true
			}
		}
	}
	if b := s.build(i); b != nil {
		for _, c := range b.Constraints {
			if !c.Kind.Hard() {
				continue
			}
			if ok, _, inv := s.verdict(i, c); !ok {
				note(inv...)
			}
		}
	}
	// Constraints of mods already assigned that are about i.
	for _, j := range s.order {
		if j == i || s.pick[j] == unassigned {
			continue
		}
		bj := s.build(j)
		if bj == nil {
			continue
		}
		for _, c := range bj.Constraints {
			if !c.Kind.Hard() || !s.about(j, c, i) {
				continue
			}
			if ok, _, inv := s.verdict(j, c); !ok {
				note(j)
				note(inv...)
			}
		}
	}
	return bad == nil, bad
}

func (s *solver) about(src int, c Constraint, i int) bool {
	for _, j := range s.targets(src, c) {
		if j == i {
			return true
		}
	}
	return false
}

// options lists what mod i may be assigned, in order of preference.
func (s *solver) options(i int, allowDrop bool) []int {
	m := s.p.Mods[i]
	if len(m.Builds) == 0 {
		// Nothing to install: the mod can only be absent.
		return []int{Dropped}
	}
	var out []int
	for k := range m.Builds {
		out = append(out, k)
		if m.Fixed {
			break
		}
	}
	if allowDrop && m.Droppable && !m.Fixed {
		out = append(out, Dropped)
	}
	return out
}

func (s *solver) reset() {
	for i := range s.pick {
		s.pick[i] = unassigned
	}
	s.steps = 0
}

// search runs one backtracking pass and leaves pick filled on success.
func (s *solver) search(allowDrop bool) bool {
	s.reset()
	ok, _ := s.dfs(0, allowDrop)
	s.totalSteps += s.steps
	return ok
}

func (s *solver) dfs(at int, allowDrop bool) (bool, map[int]bool) {
	if at == len(s.order) {
		return true, nil
	}
	i := s.order[at]
	m := s.p.Mods[i]
	conf := map[int]bool{}
	for _, k := range s.options(i, allowDrop) {
		if m.Fixed || k == Dropped && len(m.Builds) == 0 {
			// What is there is there; pre-existing problems between fixed
			// mods are not the search's to solve.
			s.pick[i] = k
			ok, child := s.dfs(at+1, allowDrop)
			if !ok {
				s.pick[i] = unassigned
			}
			return ok, child
		}
		if s.steps >= s.maxSteps {
			s.aborted = true
			return false, nil
		}
		s.steps++
		if k >= 0 && !s.load(m, m.Builds[k]) {
			continue
		}
		s.pick[i] = k
		if ok, bad := s.conflicts(i); !ok {
			for j := range bad {
				conf[j] = true
			}
			s.pick[i] = unassigned
			continue
		}
		ok, child := s.dfs(at+1, allowDrop)
		if ok {
			return true, nil
		}
		s.pick[i] = unassigned
		if s.aborted {
			return false, nil
		}
		if !child[i] {
			// The failure below does not involve this mod: no other build
			// of it can help, so jump past it.
			return false, child
		}
		for j := range child {
			if j != i {
				conf[j] = true
			}
		}
	}
	return false, conf
}

// greedy assigns mods in order without backtracking: each takes its first
// build consistent with the mods before it, or is dropped when it may be,
// or else takes its first usable build regardless.
func (s *solver) greedy() {
	s.reset()
	for _, i := range s.order {
		m := s.p.Mods[i]
		placed := false
		for _, k := range s.options(i, true) {
			if k >= 0 && !s.load(m, m.Builds[k]) {
				continue
			}
			s.pick[i] = k
			if m.Fixed {
				placed = true
				break
			}
			if ok, _ := s.conflicts(i); ok {
				placed = true
				break
			}
		}
		if placed {
			continue
		}
		s.pick[i] = Dropped
		if !m.Droppable {
			for k, b := range m.Builds {
				if s.load(m, b) {
					s.pick[i] = k
					break
				}
			}
		}
	}
	s.repair()
}

// repair revisits the greedy set: a mod whose pick breaks a constraint
// against the now complete set moves to its first option that breaks none.
// A greedy pick can only see the mods before it, so this catches a build
// whose requirement on a later mod turned out unmet.
func (s *solver) repair() {
	for pass := 0; pass < 3; pass++ {
		changed := false
		for _, i := range s.order {
			m := s.p.Mods[i]
			if m.Fixed {
				continue
			}
			if ok, _ := s.conflicts(i); ok {
				continue
			}
			was := s.pick[i]
			for _, k := range s.options(i, true) {
				if k == was || (k >= 0 && !s.load(m, m.Builds[k])) {
					continue
				}
				s.pick[i] = k
				if ok, _ := s.conflicts(i); ok {
					changed = true
					break
				}
				s.pick[i] = was
			}
		}
		if !changed {
			return
		}
	}
}

// violations lists every constraint of the given kinds that the current
// picks break. With skipFixedPairs, statements between two fixed mods are
// left out.
func (s *solver) violations(kinds func(Kind) bool, skipFixedPairs bool) []Issue {
	var out []Issue
	for _, i := range s.order {
		b := s.build(i)
		if b == nil {
			continue
		}
		src := s.p.Mods[i]
		for _, c := range b.Constraints {
			if !kinds(c.Kind) {
				continue
			}
			targets := s.targets(i, c)
			if len(targets) == 0 {
				continue
			}
			var hit []int
			switch c.Kind {
			case Requires:
				if ok, _, _ := s.verdict(i, c); ok {
					continue
				}
				hit = targets
			default:
				for _, j := range targets {
					if matches(c, s.p.Mods[j], s.build(j)) {
						hit = append(hit, j)
					}
				}
			}
			for _, j := range hit {
				t := s.p.Mods[j]
				if skipFixedPairs && src.Fixed && t.Fixed {
					continue
				}
				out = append(out, s.issue(i, b, c, j))
				if c.Kind == Requires {
					break
				}
			}
		}
	}
	return out
}

func (s *solver) issue(i int, b *Build, c Constraint, j int) Issue {
	src, t := s.p.Mods[i], s.p.Mods[j]
	tb := s.build(j)
	is := Issue{
		Mod: src.Title, Version: b.Version, With: t.Title, Kind: c.Kind,
		Range: c.Range, Source: c.Source, ModKey: src.Key, WithKey: t.Key,
	}
	if tb != nil {
		is.WithVersion = tb.Version
		if v, ok := tb.Provides[c.ModID]; ok && c.ModID != "" && v != "" {
			is.WithVersion = v
		}
	}
	targets := []*Mod{t}
	picks := []*Build{tb}
	if c.Kind == Requires {
		targets, picks = nil, nil
		for _, k := range s.targets(i, c) {
			targets = append(targets, s.p.Mods[k])
			picks = append(picks, s.build(k))
		}
	}
	is.Detail = describe(src, b, c, targets, picks)
	return is
}

// explain fills Reasons and Issues for the final picks.
func (s *solver) explain(sol *Solution) {
	if !sol.Exact {
		sol.Issues = append(sol.Issues, s.violations(Kind.Hard, true)...)
	}
	sol.Issues = append(sol.Issues, s.violations(func(k Kind) bool { return k == Conflicts }, true)...)

	for i, m := range s.p.Mods {
		k := s.pick[i]
		if m.Fixed || k == 0 || len(m.Builds) == 0 {
			continue
		}
		sol.Reasons[i] = s.whyNot(i)
	}
}

// whyNot says why mod i did not get its first build: the hard constraints
// that build would break against the final picks of the others.
func (s *solver) whyNot(i int) string {
	m := s.p.Mods[i]
	first := m.Builds[0]
	if first.failed != nil {
		return fmt.Sprintf("the newest build could not be read: %v", first.failed)
	}
	saved := s.pick[i]
	s.pick[i] = 0
	defer func() { s.pick[i] = saved }()

	var parts []string
	seen := map[string]bool{}
	add := func(text string) {
		if !seen[text] {
			seen[text] = true
			parts = append(parts, text)
		}
	}
	// Its own statements about the others.
	for _, c := range first.Constraints {
		if !c.Kind.Hard() {
			continue
		}
		ok, _, inv := s.verdict(i, c)
		if ok {
			continue
		}
		is := s.issue(i, first, c, inv[0])
		text := is.Detail
		if c.Kind == Requires && c.ModID != "" {
			text += s.noBuildMatches(inv, c)
		}
		add(text)
	}
	// The others' statements about it.
	for _, j := range s.order {
		bj := s.build(j)
		if j == i || bj == nil {
			continue
		}
		for _, c := range bj.Constraints {
			if !c.Kind.Hard() || !s.about(j, c, i) {
				continue
			}
			if ok, _, _ := s.verdict(j, c); !ok {
				add(statement(s.p.Mods[j], bj, c, []*Mod{m}, ""))
			}
		}
	}
	if len(parts) == 0 {
		return "a newer build does not fit the rest of the set"
	}
	return strings.Join(parts, "; ")
}

// noBuildMatches adds ", but no Sodium build for MC 26.1 matches (newest:
// 0.8.9)" when none of the candidate builds of the target meets c. Builds
// the search never read are not counted, so the claim is only made when
// every candidate was looked at.
func (s *solver) noBuildMatches(targets []int, c Constraint) string {
	if len(targets) != 1 {
		return ""
	}
	t := s.p.Mods[targets[0]]
	if len(t.Builds) == 0 {
		return ""
	}
	for _, b := range t.Builds {
		if !b.Loaded {
			return ""
		}
		if matches(c, t, b) {
			return ""
		}
	}
	if t.Fixed {
		return ""
	}
	newest := t.Builds[0].Provides[c.ModID]
	if newest == "" {
		newest = t.Builds[0].Version
	}
	scope := ""
	if s.p.Scope != "" {
		scope = " " + s.p.Scope
	}
	return fmt.Sprintf(", but no %s build%s matches (newest: %s)", t.Title, scope, newest)
}

// FindConflicts reports the Breaks and Conflicts statements that hold among
// mods that are all present as they are (each mod's first build). Every
// declaring side is reported, so two mods that break each other give two
// issues.
func FindConflicts(mods []*Mod, load func(*Mod, *Build) error) []Issue {
	s := newSolver(&Problem{Mods: mods, Load: load})
	for i, m := range mods {
		if len(m.Builds) > 0 && m.Builds[0].Loaded {
			s.pick[i] = 0
		} else {
			s.pick[i] = Dropped
		}
	}
	return s.violations(func(k Kind) bool { return k == Breaks || k == Conflicts }, false)
}
