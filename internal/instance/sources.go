package instance

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Sources says where instances live: the Minecraft directory with its
// versions/<id> instances, plus folders of launcher instances.
type Sources struct {
	// MinecraftDir is the official launcher / TLauncher game directory.
	MinecraftDir string
	// Roots are folders whose subfolders are instances (a Prism "instances"
	// folder, the Modrinth App's "profiles"), or single instance folders.
	Roots []string
}

// Discover lists every instance the sources can see. Instances of the
// Minecraft directory come first, under the same ids Discover gives them;
// launcher instances follow. An id that would clash with one already listed
// is qualified with its launcher ("prism:1.21.1") so every id stays unique.
//
// A missing Minecraft directory is only an error when there is nothing else
// to search.
func (s Sources) Discover() ([]*Info, error) {
	var out []*Info
	seen := map[string]bool{}
	add := func(inst *Info) {
		key := pathKey(inst.Path)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, inst)
	}

	base, err := Discover(s.MinecraftDir)
	if err != nil && len(s.Roots) == 0 {
		return nil, err
	}
	for _, inst := range base {
		add(inst)
	}

	var extra []*Info
	for _, r := range s.Roots {
		extra = append(extra, discoverRoot(r)...)
	}
	sort.SliceStable(extra, func(i, j int) bool {
		if extra[i].Launcher != extra[j].Launcher {
			return extra[i].Launcher < extra[j].Launcher
		}
		return strings.ToLower(extra[i].ID) < strings.ToLower(extra[j].ID)
	})

	ids := map[string]bool{}
	for _, inst := range out {
		ids[strings.ToLower(inst.ID)] = true
	}
	for _, inst := range extra {
		if seen[pathKey(inst.Path)] {
			continue
		}
		inst.ID = uniqueID(inst, ids)
		ids[strings.ToLower(inst.ID)] = true
		add(inst)
	}
	return out, nil
}

// Resolve is Resolve over every source.
func (s Sources) Resolve(ref string) (*Info, error) {
	return resolve(ref, s.Discover)
}

// Matches reports whether ref names exactly one instance, using the same
// rules as Resolve.
func (s Sources) Matches(ref string) bool {
	_, err := s.Resolve(ref)
	return err == nil
}

// discoverRoot lists the instances in one root. A root that is itself an
// instance is returned alone; a launcher data directory is searched in its
// instances folder.
func discoverRoot(root string) []*Info {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return nil
	}
	if inst, ok := loadLauncherInstance(abs); ok {
		return []*Info{inst}
	}
	if inst, ok := loadGameDir(abs); ok {
		return []*Info{inst}
	}
	for _, sub := range []string{"instances", "profiles", "Instances"} {
		p := filepath.Join(abs, sub)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			abs = p
			break
		}
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil
	}
	var out []*Info
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		dir := filepath.Join(abs, e.Name())
		if inst, ok := loadLauncherInstance(dir); ok {
			out = append(out, inst)
		} else if inst, ok := loadGameDir(dir); ok {
			out = append(out, inst)
		}
	}
	return out
}

// launcherSlug is the short launcher name used to qualify clashing ids.
func launcherSlug(l string) string {
	switch l {
	case LauncherPrism, LauncherPrismMultiMC:
		return "prism"
	case LauncherMultiMC:
		return "multimc"
	case LauncherModrinth:
		return "modrinth"
	case LauncherCurseForge:
		return "curseforge"
	case LauncherATLauncher:
		return "atlauncher"
	}
	return "dir"
}

func uniqueID(inst *Info, taken map[string]bool) string {
	id := inst.ID
	if !taken[strings.ToLower(id)] {
		return id
	}
	id = launcherSlug(inst.Launcher) + ":" + inst.ID
	for n := 2; taken[strings.ToLower(id)]; n++ {
		id = launcherSlug(inst.Launcher) + ":" + inst.ID + "-" + strconv.Itoa(n)
	}
	return id
}

func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p)
	}
	return p
}

// ─── launcher discovery ────────────────────────────────────────────────────

// Env is the part of the environment launcher discovery reads. Tests build
// their own so discovery never looks at the real home directory.
type Env struct {
	GOOS        string
	Home        string
	AppData     string // %APPDATA% on Windows
	XDGDataHome string // $XDG_DATA_HOME, or empty for ~/.local/share
}

// OSEnv returns the Env of the running process.
func OSEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{
		GOOS:        runtime.GOOS,
		Home:        home,
		AppData:     os.Getenv("APPDATA"),
		XDGDataHome: os.Getenv("XDG_DATA_HOME"),
	}
}

// LauncherRoots returns the instance folders of the launchers installed in
// their default locations: Prism Launcher, the Modrinth App, the CurseForge
// app and ATLauncher. Only folders that exist are returned. MultiMC is
// portable and has no default location; add its instances folder to the
// instanceRoots setting instead.
func LauncherRoots(env Env) []string {
	if env.Home == "" {
		return nil
	}
	var data []string // per-user application data directories
	switch env.GOOS {
	case "windows":
		appData := env.AppData
		if appData == "" {
			appData = filepath.Join(env.Home, "AppData", "Roaming")
		}
		data = append(data, appData)
	case "darwin":
		data = append(data, filepath.Join(env.Home, "Library", "Application Support"))
	default:
		xdg := env.XDGDataHome
		if xdg == "" {
			xdg = filepath.Join(env.Home, ".local", "share")
		}
		data = append(data, xdg)
	}

	var roots []string
	addDir := func(p string) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			roots = append(roots, p)
		}
	}

	// Prism Launcher, honouring a relocated instance folder.
	prism := []string{}
	for _, d := range data {
		prism = append(prism, filepath.Join(d, "PrismLauncher"))
	}
	if env.GOOS != "windows" && env.GOOS != "darwin" {
		prism = append(prism, filepath.Join(env.Home, ".var", "app", "org.prismlauncher.PrismLauncher", "data", "PrismLauncher"))
	}
	for _, p := range prism {
		if _, err := os.Stat(p); err == nil {
			addDir(prismInstanceDir(p))
		}
	}

	// Modrinth App (formerly "theseus").
	for _, d := range data {
		for _, name := range []string{"ModrinthApp", "com.modrinth.theseus"} {
			addDir(filepath.Join(d, name, "profiles"))
		}
	}

	// CurseForge app.
	addDir(filepath.Join(env.Home, "curseforge", "minecraft", "Instances"))
	if env.GOOS != "linux" {
		addDir(filepath.Join(env.Home, "Documents", "curseforge", "minecraft", "Instances"))
	}

	// ATLauncher.
	for _, d := range data {
		addDir(filepath.Join(d, "ATLauncher", "instances"))
		if env.GOOS != "windows" && env.GOOS != "darwin" {
			addDir(filepath.Join(d, "atlauncher", "instances"))
		}
	}
	if env.GOOS != "windows" && env.GOOS != "darwin" {
		addDir(filepath.Join(env.Home, ".var", "app", "com.atlauncher.ATLauncher", "data", "instances"))
	}
	return dedupePaths(roots)
}

// prismInstanceDir reads InstanceDir from prismlauncher.cfg; a relative value
// is relative to the data directory.
func prismInstanceDir(data string) string {
	dir := "instances"
	if b, err := os.ReadFile(filepath.Join(data, "prismlauncher.cfg")); err == nil {
		if v := unquoteCfg(parseKV(string(b))["InstanceDir"]); v != "" {
			dir = v
		}
	}
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(data, dir)
}

func dedupePaths(ps []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range ps {
		k := pathKey(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}
