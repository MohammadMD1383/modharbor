package instance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Third-party launcher instances.
//
// Launchers other than the official one and TLauncher give every instance its
// own folder with a manifest that records the Minecraft version and loader:
//
//	Prism Launcher / MultiMC  instances/<name>/{mmc-pack.json,instance.cfg}, mods in .minecraft/mods (or minecraft/mods)
//	Modrinth App              profiles/<name>/profile.json, mods in mods/
//	CurseForge app            Instances/<name>/minecraftinstance.json, mods in mods/
//	ATLauncher                instances/<name>/instance.json, mods in mods/
//
// For Prism and MultiMC the instance's Path is its game directory (the
// .minecraft folder inside the instance), because that is the folder holding
// mods/, config/ and the other files commands copy and export.

// Launcher names recorded in Info.Launcher for third-party instances.
const (
	LauncherPrism        = "Prism"
	LauncherMultiMC      = "MultiMC"
	LauncherPrismMultiMC = "Prism/MultiMC"
	LauncherModrinth     = "Modrinth App"
	LauncherCurseForge   = "CurseForge"
	LauncherATLauncher   = "ATLauncher"
)

// loadLauncherInstance recognises a third-party launcher's instance folder.
// dir may be the instance folder itself or, for Prism and MultiMC, the game
// directory inside it. It reports false when dir carries no known manifest.
func loadLauncherInstance(dir string) (*Info, bool) {
	// A folder holding <name>.json is a versions/<id> folder of the vanilla
	// layout; its version JSON stays authoritative.
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(dir)+".json")); err == nil {
		return nil, false
	}
	if inst, ok := loadMMCInstance(dir); ok {
		return inst, true
	}
	if b, err := os.ReadFile(filepath.Join(dir, "profile.json")); err == nil {
		if inst, ok := parseModrinthProfile(dir, b); ok {
			return finishLauncherInstance(inst), true
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "minecraftinstance.json")); err == nil {
		if inst, ok := parseCurseForgeInstance(dir, b); ok {
			return finishLauncherInstance(inst), true
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "instance.json")); err == nil {
		if inst, ok := parseATLauncherInstance(dir, b); ok {
			return finishLauncherInstance(inst), true
		}
	}
	return nil, false
}

// finishLauncherInstance fills the fields every launcher layout derives the
// same way.
func finishLauncherInstance(inst *Info) *Info {
	if inst.ModsDir == "" {
		inst.ModsDir = filepath.Join(inst.Path, "mods")
	}
	if inst.Name == "" {
		inst.Name = inst.ID
	}
	if inst.Type == "" {
		inst.Type = TypeVanilla
	}
	inst.ModCount = countMods(inst.ModsDir)
	if fi, err := os.Stat(inst.ModsDir); err == nil {
		inst.LastModified = fi.ModTime().Unix()
	}
	return inst
}

// ─── Prism Launcher / MultiMC ──────────────────────────────────────────────

func isMMCInstanceDir(dir string) bool {
	for _, f := range []string{"mmc-pack.json", "instance.cfg"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

// loadMMCInstance loads a Prism Launcher or MultiMC instance from its folder
// or from the game directory inside it.
func loadMMCInstance(dir string) (*Info, bool) {
	root := dir
	if base := filepath.Base(dir); (base == ".minecraft" || base == "minecraft") && isMMCInstanceDir(filepath.Dir(dir)) {
		root = filepath.Dir(dir)
	}
	if !isMMCInstanceDir(root) {
		return nil, false
	}
	// instance.cfg alone is also what some versions/<id> folders carry; it
	// only marks an instance when a game directory sits next to it.
	game, hasGame := mmcGameDir(root)
	if _, err := os.Stat(filepath.Join(root, "mmc-pack.json")); err != nil && !hasGame {
		return nil, false
	}
	inst := &Info{
		ID:       filepath.Base(root),
		Path:     game,
		Type:     TypeVanilla,
		Launcher: mmcLauncherName(root),
	}
	if b, err := os.ReadFile(filepath.Join(root, "instance.cfg")); err == nil {
		kv := parseKV(string(b))
		inst.Name = unquoteCfg(kv["name"])
		for _, k := range []string{"MinecraftVersion", "IntendedVersion"} {
			if v := unquoteCfg(kv[k]); v != "" && inst.MCVersion == "" {
				inst.MCVersion = v
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "mmc-pack.json")); err == nil {
		applyMMCPack(inst, b)
	}
	return finishLauncherInstance(inst), true
}

// mmcGameDir returns the instance's game directory: .minecraft, or minecraft
// when only that exists, the way Prism and MultiMC pick it.
func mmcGameDir(root string) (string, bool) {
	for _, name := range []string{".minecraft", "minecraft"} {
		p := filepath.Join(root, name)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p, true
		}
	}
	return filepath.Join(root, ".minecraft"), false
}

// mmcLauncherName tells Prism from MultiMC by the config file in the data
// directory the instances folder belongs to. Portable and relocated installs
// often have none to find, so the generic name is the fallback.
func mmcLauncherName(instanceDir string) string {
	data := filepath.Dir(filepath.Dir(instanceDir))
	if _, err := os.Stat(filepath.Join(data, "prismlauncher.cfg")); err == nil {
		return LauncherPrism
	}
	if _, err := os.Stat(filepath.Join(data, "multimc.cfg")); err == nil {
		return LauncherMultiMC
	}
	return LauncherPrismMultiMC
}

func unquoteCfg(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	return s
}

// mmcLoaders maps mmc-pack.json component uids to loader types.
var mmcLoaders = map[string]Type{
	"net.fabricmc.fabric-loader": TypeFabric,
	"org.quiltmc.quilt-loader":   TypeQuilt,
	"net.minecraftforge":         TypeForge,
	"net.neoforged":              TypeNeoForge,
}

// applyMMCPack reads the game and loader versions from mmc-pack.json's
// component list.
func applyMMCPack(inst *Info, b []byte) {
	var doc struct {
		Components []struct {
			UID     string `json:"uid"`
			Version string `json:"version"`
		} `json:"components"`
		// Very old MultiMC builds wrote flat keys instead.
		MinecraftVersion string `json:"MinecraftVersion"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return
	}
	if doc.MinecraftVersion != "" {
		inst.MCVersion = doc.MinecraftVersion
	}
	for _, c := range doc.Components {
		if c.UID == "net.minecraft" && c.Version != "" {
			inst.MCVersion = c.Version
			continue
		}
		if t, ok := mmcLoaders[c.UID]; ok {
			inst.Type = t
			inst.LoaderVersion = c.Version
		}
	}
}

// ─── Modrinth App ──────────────────────────────────────────────────────────

// parseModrinthProfile reads a Modrinth App profile.json. Releases of the app
// have written the fields both at the top level and under "metadata". Newer
// releases keep profiles in a database instead; their folders still load as
// plain game directories.
func parseModrinthProfile(dir string, b []byte) (*Info, bool) {
	type fields struct {
		Name          string          `json:"name"`
		GameVersion   string          `json:"game_version"`
		Loader        string          `json:"loader"`
		LoaderVersion json.RawMessage `json:"loader_version"`
	}
	var doc struct {
		fields
		Metadata *fields `json:"metadata"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return nil, false
	}
	f := doc.fields
	if doc.Metadata != nil {
		if f.Name == "" {
			f.Name = doc.Metadata.Name
		}
		if f.GameVersion == "" {
			f.GameVersion = doc.Metadata.GameVersion
		}
		if f.Loader == "" {
			f.Loader = doc.Metadata.Loader
		}
		if len(f.LoaderVersion) == 0 {
			f.LoaderVersion = doc.Metadata.LoaderVersion
		}
	}
	if f.GameVersion == "" && f.Loader == "" {
		return nil, false
	}
	return &Info{
		ID:            filepath.Base(dir),
		Name:          f.Name,
		Path:          dir,
		MCVersion:     f.GameVersion,
		Type:          loaderType(f.Loader),
		LoaderVersion: modrinthLoaderVersion(f.LoaderVersion),
		Launcher:      LauncherModrinth,
	}, true
}

// modrinthLoaderVersion accepts "0.16.10" or {"id": "0.16.10", ...}.
func modrinthLoaderVersion(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.ID
	}
	return ""
}

// ─── CurseForge app ────────────────────────────────────────────────────────

func parseCurseForgeInstance(dir string, b []byte) (*Info, bool) {
	var doc struct {
		Name          string `json:"name"`
		GameVersion   string `json:"gameVersion"`
		BaseModLoader *struct {
			Name             string `json:"name"`
			ForgeVersion     string `json:"forgeVersion"`
			MinecraftVersion string `json:"minecraftVersion"`
		} `json:"baseModLoader"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return nil, false
	}
	inst := &Info{
		ID:        filepath.Base(dir),
		Name:      doc.Name,
		Path:      dir,
		MCVersion: doc.GameVersion,
		Type:      TypeVanilla,
		Launcher:  LauncherCurseForge,
	}
	if ml := doc.BaseModLoader; ml != nil {
		if inst.MCVersion == "" {
			inst.MCVersion = ml.MinecraftVersion
		}
		// "fabric-0.16.10-1.21.1", "forge-47.2.0", "neoforge-21.1.77".
		kind, rest, _ := strings.Cut(ml.Name, "-")
		inst.Type = loaderType(kind)
		if inst.MCVersion != "" {
			rest = strings.TrimSuffix(rest, "-"+inst.MCVersion)
		}
		inst.LoaderVersion = rest
		if inst.LoaderVersion == "" {
			inst.LoaderVersion = ml.ForgeVersion
		}
	}
	return inst, true
}

// ─── ATLauncher ────────────────────────────────────────────────────────────

func parseATLauncherInstance(dir string, b []byte) (*Info, bool) {
	var doc struct {
		ID               string `json:"id"`
		MinecraftVersion string `json:"minecraftVersion"`
		Launcher         *struct {
			Name          string `json:"name"`
			LoaderVersion *struct {
				Version string `json:"version"`
				Type    string `json:"type"`
			} `json:"loaderVersion"`
		} `json:"launcher"`
	}
	// The "launcher" object is what sets ATLauncher's instance.json apart
	// from any other file of that name.
	if json.Unmarshal(b, &doc) != nil || doc.Launcher == nil {
		return nil, false
	}
	inst := &Info{
		ID:        filepath.Base(dir),
		Name:      doc.Launcher.Name,
		Path:      dir,
		MCVersion: doc.MinecraftVersion,
		Type:      TypeVanilla,
		Launcher:  LauncherATLauncher,
	}
	if inst.MCVersion == "" && isMCRelease(doc.ID) {
		inst.MCVersion = doc.ID
	}
	if lv := doc.Launcher.LoaderVersion; lv != nil {
		inst.Type = loaderType(lv.Type)
		inst.LoaderVersion = lv.Version
	}
	return inst, true
}

// loaderType maps a launcher's loader name to a Type. Names are matched
// loosely because each launcher spells them its own way ("Fabric",
// "neoforge", "LegacyFabric").
func loaderType(s string) Type {
	switch l := strings.ToLower(strings.TrimSpace(s)); {
	case l == "":
		return TypeVanilla
	case l == "vanilla" || l == "minecraft":
		return TypeVanilla
	case strings.Contains(l, "neoforge"):
		return TypeNeoForge
	case strings.Contains(l, "forge"):
		return TypeForge
	case strings.Contains(l, "quilt"):
		return TypeQuilt
	case strings.Contains(l, "fabric"):
		return TypeFabric
	default:
		return TypeUnknown
	}
}
