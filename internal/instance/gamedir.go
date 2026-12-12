package instance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A plain game directory.
//
// The official launcher and TLauncher run Fabric, Quilt, Forge and NeoForge
// from the shared game directory by default, so mods live in
// <.minecraft>/mods rather than in versions/<id>/mods. That directory has no
// version JSON of its own; which version uses it is recorded in the
// launcher's profiles. loadGameDir reads the most recently used modded
// profile that points at the directory, so "modharbor list .minecraft" knows
// the game version and loader. When no profile says, --mc-version and
// --loader fill the gap.

type launcherProfiles struct {
	Profiles map[string]struct {
		Name          string `json:"name"`
		LastVersionID string `json:"lastVersionId"`
		GameDir       string `json:"gameDir"`
		LastUsed      string `json:"lastUsed"`
	} `json:"profiles"`
}

// loadGameDir loads a directory that has a mods folder but no version JSON.
func loadGameDir(dir string) (*Info, bool) {
	mods := filepath.Join(dir, "mods")
	if fi, err := os.Stat(mods); err != nil || !fi.IsDir() {
		return nil, false
	}
	inst := &Info{
		ID:      filepath.Base(dir),
		Path:    dir,
		ModsDir: mods,
		Type:    TypeVanilla,
	}
	inst.Name = inst.ID
	if v, launcher := profileVersion(dir); v != nil {
		inst.MCVersion = v.MCVersion
		inst.Type = v.Type
		inst.LoaderVersion = v.LoaderVersion
		inst.JavaVersion = v.JavaVersion
		inst.InheritsFrom = v.ID
		inst.Launcher = launcher
	}
	inst.ModCount = countMods(mods)
	return inst, true
}

// profileVersion returns the modded version the most recently used launcher
// profile runs from dir, and the launcher's name.
func profileVersion(dir string) (*Info, string) {
	for _, name := range []string{"launcher_profiles.json", "launcher_profiles_microsoft_store.json"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var doc launcherProfiles
		if json.Unmarshal(b, &doc) != nil {
			continue
		}
		var (
			best     *Info
			bestUsed time.Time
		)
		for _, p := range doc.Profiles {
			if p.LastVersionID == "" || strings.HasPrefix(p.LastVersionID, "latest-") {
				continue
			}
			if p.GameDir != "" && !samePath(p.GameDir, dir) {
				continue
			}
			v, err := Load(filepath.Join(dir, "versions", p.LastVersionID))
			if err != nil || !v.IsModded() {
				continue
			}
			used, _ := time.Parse(time.RFC3339, p.LastUsed)
			if best == nil || used.After(bestUsed) {
				best, bestUsed = v, used
			}
		}
		if best != nil {
			return best, "official"
		}
	}
	return nil, ""
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}
