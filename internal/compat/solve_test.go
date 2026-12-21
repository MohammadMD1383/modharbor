package compat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/modmeta"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
)

// build is a loaded candidate providing id at version, with jar constraints
// given as "requires sodium 0.9.x" / "breaks lithium <0.10" / "conflicts x".
func build(id, version string, stmts ...string) *Build {
	b := &Build{VersionID: id + "-" + version, Version: version, Loaded: true,
		Provides: map[string]string{id: version}}
	for _, st := range stmts {
		f := strings.Fields(st)
		c := Constraint{Kind: Kind(f[0]), ModID: f[1], Range: "*", Source: "fabric.mod.json"}
		if len(f) > 2 {
			c.Range = strings.Join(f[2:], " ")
		}
		b.Constraints = append(b.Constraints, c)
	}
	return b
}

func mod(key string, builds ...*Build) *Mod {
	return &Mod{Key: key, Project: key, Title: strings.ToUpper(key[:1]) + key[1:], Builds: builds}
}

func loader(version string) *Mod {
	return &Mod{Key: "loader", Title: "fabricloader", Fixed: true,
		Builds: []*Build{{Version: version, Loaded: true, Provides: map[string]string{"fabricloader": version}}}}
}

func picked(t *testing.T, p *Problem, sol *Solution, key string) string {
	t.Helper()
	for i, m := range p.Mods {
		if m.Key == key {
			if sol.Picks[i] == Dropped {
				return "dropped"
			}
			return m.Builds[sol.Picks[i]].Version
		}
	}
	t.Fatalf("no mod %s", key)
	return ""
}

func reason(p *Problem, sol *Solution, key string) string {
	for i, m := range p.Mods {
		if m.Key == key {
			return sol.Reasons[i]
		}
	}
	return ""
}

func TestSolveTakesTheNewestWhenEverythingFits(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("iris", build("iris", "1.8.0", "requires sodium >=0.6")),
		mod("sodium", build("sodium", "0.6.1"), build("sodium", "0.6.0")),
		loader("0.16.0"),
	}}
	sol := Solve(p)
	if !sol.Exact || sol.Aborted {
		t.Fatalf("exact %v aborted %v", sol.Exact, sol.Aborted)
	}
	if picked(t, p, sol, "iris") != "1.8.0" || picked(t, p, sol, "sodium") != "0.6.1" {
		t.Errorf("picks = %v", sol.Picks)
	}
	for _, r := range sol.Reasons {
		if r != "" {
			t.Errorf("unexpected reason %q", r)
		}
	}
}

// The acceptance case of issue #11: Iris 1.11.4 requires Sodium 0.9.x, and the
// newest Sodium for MC 26.1 is 0.8.9. An older Iris that accepts 0.8.x wins.
func TestSolveHoldsBackTheDependentWhenTheDependencyHasNoMatchingBuild(t *testing.T) {
	p := &Problem{Scope: "for MC 26.1", Mods: []*Mod{
		mod("iris",
			build("iris", "1.11.4", "requires sodium 0.9.x"),
			build("iris", "1.11.3", "requires sodium 0.8.x"),
		),
		mod("sodium", build("sodium", "0.8.9"), build("sodium", "0.8.8")),
	}}
	sol := Solve(p)
	if !sol.Exact {
		t.Fatal("want an exact solution")
	}
	if got := picked(t, p, sol, "iris"); got != "1.11.3" {
		t.Errorf("iris = %s, want 1.11.3", got)
	}
	if got := picked(t, p, sol, "sodium"); got != "0.8.9" {
		t.Errorf("sodium = %s, want 0.8.9", got)
	}
	want := "Iris 1.11.4 needs sodium 0.9.x (planned: 0.8.9), but no Sodium build for MC 26.1 matches (newest: 0.8.9)"
	if got := reason(p, sol, "iris"); got != want {
		t.Errorf("reason = %q\nwant      %q", got, want)
	}
}

// When the dependency has an older build that fits, it is the one held back:
// the dependent asked for it.
func TestSolveHoldsBackTheDependencyFirst(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("sodium", build("sodium", "0.7.0"), build("sodium", "0.6.2")),
		mod("iris", build("iris", "1.1.0", "requires sodium 0.6.x"), build("iris", "1.0.0", "requires sodium >=0.5")),
	}}
	sol := Solve(p)
	if picked(t, p, sol, "sodium") != "0.6.2" || picked(t, p, sol, "iris") != "1.1.0" {
		t.Fatalf("sodium %s iris %s", picked(t, p, sol, "sodium"), picked(t, p, sol, "iris"))
	}
	if got := reason(p, sol, "sodium"); got != "Iris 1.1.0 needs sodium 0.6.x" {
		t.Errorf("reason = %q", got)
	}
}

// Backtracking across three mods: the first pick of A forces B, B's only
// fitting build forces C to a build that does not exist, so A must move.
func TestSolveBacktracksThroughAChain(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("a", build("a", "3", "requires b 2.x"), build("a", "2", "requires b 1.x")),
		mod("b", build("b", "2.0", "requires c >=5"), build("b", "1.0", "requires c >=1")),
		mod("c", build("c", "4"), build("c", "3")),
	}}
	sol := Solve(p)
	if !sol.Exact {
		t.Fatal("want exact")
	}
	got := picked(t, p, sol, "a") + " " + picked(t, p, sol, "b") + " " + picked(t, p, sol, "c")
	if got != "2 1.0 4" {
		t.Errorf("picks = %s, want 2 1.0 4", got)
	}
}

func TestSolveAvoidsBreaks(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("a", build("a", "2", "breaks b <2"), build("a", "1")),
		mod("b", build("b", "1.5")),
	}}
	sol := Solve(p)
	if picked(t, p, sol, "a") != "1" || picked(t, p, sol, "b") != "1.5" {
		t.Fatalf("picks = %v", sol.Picks)
	}
	if got := reason(p, sol, "a"); got != "A 2 breaks b <2 (planned: 1.5)" {
		t.Errorf("reason = %q", got)
	}
}

// A range nobody can read is never a conflict.
func TestSolveIgnoresUnreadableBreakRanges(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("a", build("a", "2", "breaks b <2")),
		mod("b", build("b", "snapshot-x")),
	}}
	if sol := Solve(p); !sol.Exact || picked(t, p, sol, "a") != "2" {
		t.Fatalf("picks = %v", sol.Picks)
	}
}

func TestSolveRespectsTheLoader(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("kotlin", build("kotlin", "1.2", "requires fabricloader >=0.20"), build("kotlin", "1.1", "requires fabricloader >=0.15")),
		loader("0.19.5"),
	}}
	sol := Solve(p)
	if picked(t, p, sol, "kotlin") != "1.1" {
		t.Fatalf("picks = %v", sol.Picks)
	}
	if got := reason(p, sol, "kotlin"); got != "Kotlin 1.2 needs fabricloader >=0.20 (installed: 0.19.5)" {
		t.Errorf("reason = %q", got)
	}
}

// Nothing satisfies Iris: every build wants Sodium 0.9.x. A droppable Iris is
// left out with the explanation, and Sodium stays.
func TestSolveUnsatisfiableDropsWithAnExplanation(t *testing.T) {
	iris := mod("iris", build("iris", "1.11.4", "requires sodium 0.9.x"), build("iris", "1.11.3", "requires sodium 0.9.x"))
	iris.Droppable = true
	sodium := mod("sodium", build("sodium", "0.8.9"))
	sodium.Droppable = true
	p := &Problem{Scope: "for MC 26.1", Mods: []*Mod{iris, sodium}}
	sol := Solve(p)
	if sol.Exact {
		t.Fatal("no exact solution exists")
	}
	if picked(t, p, sol, "iris") != "dropped" || picked(t, p, sol, "sodium") != "0.8.9" {
		t.Fatalf("iris %s sodium %s", picked(t, p, sol, "iris"), picked(t, p, sol, "sodium"))
	}
	r := reason(p, sol, "iris")
	if !strings.Contains(r, "Iris 1.11.4 needs sodium 0.9.x") || !strings.Contains(r, "no Sodium build for MC 26.1 matches (newest: 0.8.9)") {
		t.Errorf("reason = %q", r)
	}
	if len(sol.Issues) != 0 {
		t.Errorf("the reduced set is consistent; issues = %v", sol.Issues)
	}
}

// Dropping a dependency does not make its dependents' requirement vanish.
func TestSolveDoesNotDropARequiredDependency(t *testing.T) {
	a := mod("a", build("a", "1", "requires b 1.x"))
	a.Droppable = true
	b := mod("b", build("b", "2.0"))
	b.Droppable = true
	c := mod("c", build("c", "1", "breaks a *"))
	c.Fixed = true
	p := &Problem{Mods: []*Mod{a, b, c}}
	sol := Solve(p)
	if picked(t, p, sol, "a") != "dropped" || picked(t, p, sol, "b") != "2.0" {
		t.Fatalf("a %s b %s", picked(t, p, sol, "a"), picked(t, p, sol, "b"))
	}
}

// With nothing droppable and no solution, the greedy set is returned and
// every broken constraint is listed.
func TestSolveUnsatisfiableNotDroppableReportsIssues(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("iris", build("iris", "1.11.4", "requires sodium 0.9.x")),
		mod("sodium", build("sodium", "0.8.9")),
	}}
	sol := Solve(p)
	if sol.Exact || sol.Aborted {
		t.Fatalf("exact %v aborted %v", sol.Exact, sol.Aborted)
	}
	if picked(t, p, sol, "iris") != "1.11.4" || picked(t, p, sol, "sodium") != "0.8.9" {
		t.Fatalf("picks = %v", sol.Picks)
	}
	if len(sol.Issues) != 1 || !sol.Issues[0].Hard() || sol.Issues[0].Detail != "Iris 1.11.4 needs sodium 0.9.x (planned: 0.8.9)" {
		t.Fatalf("issues = %+v", sol.Issues)
	}
	if sol.Issues[0].With != "Sodium" || sol.Issues[0].Range != "0.9.x" {
		t.Errorf("issue = %+v", sol.Issues[0])
	}
}

// A search that would take too long stops at the bound and returns the
// greedy set, marked as such.
func TestSolveStopsAtTheStepBound(t *testing.T) {
	// a's newest needs z 9.x, which does not exist, but the failure only
	// shows once z is assigned after every filler mod.
	mods := []*Mod{mod("a", build("a", "2", "requires z 9.x"), build("a", "1"))}
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("m%d", i)
		mods = append(mods, mod(id, build(id, "3"), build(id, "2"), build(id, "1")))
	}
	mods = append(mods, mod("z", build("z", "1.0")))
	p := &Problem{Mods: mods, MaxSteps: 5}
	sol := Solve(p)
	if !sol.Aborted || sol.Exact {
		t.Fatalf("aborted %v exact %v", sol.Aborted, sol.Exact)
	}
	if sol.Steps > 5 {
		t.Errorf("steps = %d, want at most the bound", sol.Steps)
	}
	if picked(t, p, sol, "a") != "1" {
		t.Errorf("greedy pick for a = %s, want 1 (its first build that fits)", picked(t, p, sol, "a"))
	}
}

// Backjumping: a failure that involves only the first mod skips straight back
// to it instead of re-trying every combination of the mods in between.
func TestSolveBackjumpsOverUnrelatedMods(t *testing.T) {
	mods := []*Mod{mod("a", build("a", "2", "requires z 9.x"), build("a", "1"))}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("m%d", i)
		mods = append(mods, mod(id, build(id, "3"), build(id, "2"), build(id, "1")))
	}
	mods = append(mods, mod("z", build("z", "1.0")))
	p := &Problem{Mods: mods}
	sol := Solve(p)
	if !sol.Exact || picked(t, p, sol, "a") != "1" {
		t.Fatalf("exact %v a %s", sol.Exact, picked(t, p, sol, "a"))
	}
	// Chronological backtracking would try 3^12 combinations.
	if sol.Steps > 40 {
		t.Errorf("steps = %d, want a direct jump back", sol.Steps)
	}
}

// Builds are read only when the search reaches them.
func TestSolveLoadsBuildsLazily(t *testing.T) {
	var loads []string
	mk := func(id string, versions ...string) *Mod {
		m := &Mod{Key: id, Title: id}
		for _, v := range versions {
			m.Builds = append(m.Builds, &Build{VersionID: id + v, Version: v})
		}
		return m
	}
	p := &Problem{Mods: []*Mod{mk("iris", "3", "2", "1"), mk("sodium", "0.9", "0.8")}}
	p.Load = func(m *Mod, b *Build) error {
		loads = append(loads, m.Key+" "+b.Version)
		b.Provides = map[string]string{m.Key: b.Version}
		if m.Key == "iris" && b.Version == "3" {
			b.Constraints = []Constraint{{Kind: Requires, ModID: "sodium", Range: "0.7.x"}}
		}
		if m.Key == "sodium" && b.Version == "0.8" {
			return fmt.Errorf("download failed")
		}
		return nil
	}
	sol := Solve(p)
	if picked(t, p, sol, "iris") != "2" || picked(t, p, sol, "sodium") != "0.9" {
		t.Fatalf("picks = %v", sol.Picks)
	}
	got := strings.Join(loads, ", ")
	if got != "iris 3, sodium 0.9, sodium 0.8, iris 2" {
		t.Errorf("loads = %s", got)
	}
}

func TestSolveModrinthConstraints(t *testing.T) {
	// Modrinth says a is incompatible with project b, any version, and
	// needs project c at build c-2 or newer.
	a := &Mod{Key: "a", Project: "A", Title: "A", Builds: []*Build{
		{VersionID: "a3", Version: "3", Loaded: true, Constraints: FromModrinth([]modrinth.Dependency{
			{ProjectID: "B", DependencyType: "incompatible"},
		})},
		{VersionID: "a2", Version: "2", Loaded: true, Constraints: FromModrinth([]modrinth.Dependency{
			{ProjectID: "C", VersionID: "c2", DependencyType: "required"},
			{ProjectID: "D", DependencyType: "optional"},
		})},
	}}
	b := &Mod{Key: "b", Project: "B", Title: "B", Fixed: true, Builds: []*Build{{VersionID: "b1", Version: "1", Loaded: true}}}
	c := &Mod{Key: "c", Project: "C", Title: "C", Builds: []*Build{
		{VersionID: "c3", Version: "3", Loaded: true, Constraints: []Constraint{{Kind: Breaks, ProjectID: "A", VersionIDs: []string{"a2"}}}},
		{VersionID: "c2", Version: "2", Loaded: true},
		{VersionID: "c1", Version: "1", Loaded: true},
	}}
	p := &Problem{Mods: []*Mod{a, b, c}}
	sol := Solve(p)
	if !sol.Exact || picked(t, p, sol, "a") != "2" || picked(t, p, sol, "c") != "2" {
		t.Fatalf("a %s c %s exact %v", picked(t, p, sol, "a"), picked(t, p, sol, "c"), sol.Exact)
	}
	if got := reason(p, sol, "a"); got != "A 3 is marked incompatible with B on Modrinth (installed: 1)" {
		t.Errorf("reason a = %q", got)
	}
	if got := reason(p, sol, "c"); got != "C 3 is marked incompatible with A on Modrinth (planned: 2)" {
		t.Errorf("reason c = %q", got)
	}
}

// Soft conflicts are reported, not avoided.
func TestSolveReportsSoftConflicts(t *testing.T) {
	p := &Problem{Mods: []*Mod{
		mod("a", build("a", "2", "conflicts b *"), build("a", "1")),
		mod("b", build("b", "1")),
	}}
	sol := Solve(p)
	if !sol.Exact || picked(t, p, sol, "a") != "2" {
		t.Fatalf("picks = %v", sol.Picks)
	}
	if len(sol.Issues) != 1 || sol.Issues[0].Hard() || sol.Issues[0].Kind != Conflicts {
		t.Fatalf("issues = %+v", sol.Issues)
	}
}

func TestFindConflicts(t *testing.T) {
	a := mod("a", build("a", "1.0", "breaks b <2", "conflicts c"))
	b := mod("b", build("b", "1.5", "breaks a *"))
	c := mod("c", build("c", "0.1"))
	d := mod("d", build("d", "1", "breaks b >=2"))
	for _, m := range []*Mod{a, b, c, d} {
		m.Fixed = true
	}
	got := FindConflicts([]*Mod{a, b, c, d}, nil)
	var lines []string
	for _, is := range got {
		lines = append(lines, fmt.Sprintf("%s %s %s %s", is.Mod, is.Kind, is.With, is.Range))
	}
	want := "A breaks B <2|A conflicts C *|B breaks A *"
	if s := strings.Join(lines, "|"); s != want {
		t.Errorf("conflicts = %s\nwant        %s", s, want)
	}
	if got[0].Detail != "A 1.0 breaks b <2 (installed: 1.5)" || got[0].WithVersion != "1.5" {
		t.Errorf("first = %+v", got[0])
	}
}

func TestFromMeta(t *testing.T) {
	m := &modmeta.Meta{Loader: modmeta.LoaderFabric,
		DependsOn: map[string]string{"Sodium": "0.6.x", "minecraft": "~26.1", "java": ">=21"},
		Breaks:    map[string]string{"optifabric": "*"},
		Conflicts: map[string]string{"oculus": ">=1"},
	}
	got := FromMeta(m)
	if len(got) != 3 {
		t.Fatalf("constraints = %+v", got)
	}
	if c := got[0]; c.Kind != Requires || c.ModID != "sodium" || c.Range != "0.6.x" || c.Source != "fabric.mod.json" {
		t.Errorf("requires = %+v", got[0])
	}
	if got[1].Kind != Breaks || got[1].ModID != "optifabric" || got[2].Kind != Conflicts {
		t.Errorf("got %+v", got)
	}
	p := Provides(&modmeta.Meta{ModID: "Sodium", Version: "0.6.1"}, []modmeta.Nested{{ModID: "fabric-api-base", Version: "1.0"}, {ModID: "sodium", Version: "x"}})
	if p["sodium"] != "0.6.1" || p["fabric-api-base"] != "1.0" || len(p) != 2 {
		t.Errorf("provides = %v", p)
	}
}
