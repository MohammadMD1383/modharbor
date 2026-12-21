package instance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFile(t *testing.T, p, body string) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePrism creates a Prism/MultiMC instance under instancesDir and returns
// the instance folder.
func writePrism(t *testing.T, instancesDir, folder, name, gameDir string, components ...map[string]any) string {
	t.Helper()
	dir := filepath.Join(instancesDir, folder)
	writeFile(t, filepath.Join(dir, "instance.cfg"), "[General]\nInstanceType=OneSix\nname="+name+"\n")
	writeJSON(t, filepath.Join(dir, "mmc-pack.json"), map[string]any{"formatVersion": 1, "components": components})
	writeFile(t, filepath.Join(dir, gameDir, "mods", "sodium.jar"), "x")
	return dir
}

func comp(uid, version string) map[string]any { return map[string]any{"uid": uid, "version": version} }

type want struct {
	id, name, path, mc, loaderVer, launcher string
	typ                                     Type
	mods                                    int
}

func check(t *testing.T, inst *Info, w want) {
	t.Helper()
	if inst.ID != w.id {
		t.Errorf("ID = %q, want %q", inst.ID, w.id)
	}
	if w.name != "" && inst.Name != w.name {
		t.Errorf("Name = %q, want %q", inst.Name, w.name)
	}
	if w.path != "" && inst.Path != w.path {
		t.Errorf("Path = %q, want %q", inst.Path, w.path)
	}
	if w.path != "" && inst.ModsDir != filepath.Join(w.path, "mods") {
		t.Errorf("ModsDir = %q, want %q", inst.ModsDir, filepath.Join(w.path, "mods"))
	}
	if inst.MCVersion != w.mc {
		t.Errorf("MCVersion = %q, want %q", inst.MCVersion, w.mc)
	}
	if inst.Type != w.typ {
		t.Errorf("Type = %q, want %q", inst.Type, w.typ)
	}
	if inst.LoaderVersion != w.loaderVer {
		t.Errorf("LoaderVersion = %q, want %q", inst.LoaderVersion, w.loaderVer)
	}
	if inst.Launcher != w.launcher {
		t.Errorf("Launcher = %q, want %q", inst.Launcher, w.launcher)
	}
	if inst.ModCount != w.mods {
		t.Errorf("ModCount = %d, want %d", inst.ModCount, w.mods)
	}
}

func TestLoadPrismInstance(t *testing.T) {
	data := t.TempDir()
	writeFile(t, filepath.Join(data, "prismlauncher.cfg"), "InstanceDir=instances\n")
	dir := writePrism(t, filepath.Join(data, "instances"), "FO", "Fabulously Optimized", ".minecraft",
		comp("org.lwjgl3", "3.3.3"), comp("net.minecraft", "1.21.1"),
		comp("net.fabricmc.intermediary", "1.21.1"), comp("net.fabricmc.fabric-loader", "0.16.10"))
	w := want{id: "FO", name: "Fabulously Optimized", path: filepath.Join(dir, ".minecraft"),
		mc: "1.21.1", typ: TypeFabric, loaderVer: "0.16.10", launcher: LauncherPrism, mods: 1}

	// The instance folder, its game directory and its mods folder all name
	// the same instance.
	for _, p := range []string{dir, filepath.Join(dir, ".minecraft"), filepath.Join(dir, ".minecraft", "mods")} {
		inst, err := Load(p)
		if err != nil {
			t.Fatalf("Load(%s): %v", p, err)
		}
		check(t, inst, w)
	}
	if got := (&Info{Name: "Fabulously Optimized", MCVersion: "1.21.1", Type: TypeFabric}).Label(); !strings.Contains(got, "Fabric") {
		t.Errorf("Label = %q", got)
	}
}

func TestLoadMultiMCInstanceLoaders(t *testing.T) {
	cases := []struct {
		uid string
		typ Type
	}{
		{"net.minecraftforge", TypeForge},
		{"net.neoforged", TypeNeoForge},
		{"org.quiltmc.quilt-loader", TypeQuilt},
	}
	for _, c := range cases {
		t.Run(string(c.typ), func(t *testing.T) {
			data := t.TempDir()
			writeFile(t, filepath.Join(data, "multimc.cfg"), "")
			// Older instances use "minecraft" instead of ".minecraft".
			dir := writePrism(t, filepath.Join(data, "instances"), "pack", "pack", "minecraft",
				comp("net.minecraft", "1.20.1"), comp(c.uid, "47.2.0"))
			inst, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			check(t, inst, want{id: "pack", path: filepath.Join(dir, "minecraft"), mc: "1.20.1",
				typ: c.typ, loaderVer: "47.2.0", launcher: LauncherMultiMC, mods: 1})
		})
	}
}

func TestLoadVanillaPrismInstanceWithoutGameDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	writeFile(t, filepath.Join(dir, "instance.cfg"), "name=\"Fresh one\"\n")
	writeJSON(t, filepath.Join(dir, "mmc-pack.json"), map[string]any{"components": []any{comp("net.minecraft", "1.21.4")}})
	inst, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	check(t, inst, want{id: "fresh", name: "Fresh one", path: filepath.Join(dir, ".minecraft"),
		mc: "1.21.4", typ: TypeVanilla, launcher: LauncherPrismMultiMC})
}

func TestLoadModrinthAppProfile(t *testing.T) {
	cases := map[string]string{
		"top-level": `{"name":"Cozy","game_version":"1.21.1","loader":"fabric","loader_version":"0.16.10"}`,
		"metadata": `{"uuid":"x","path":"cozy","metadata":{"name":"Cozy","game_version":"1.21.1",` +
			`"loader":"fabric","loader_version":{"id":"0.16.10","stable":true}}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "profiles", "cozy")
			writeFile(t, filepath.Join(dir, "profile.json"), body)
			writeFile(t, filepath.Join(dir, "mods", "a.jar"), "x")
			writeFile(t, filepath.Join(dir, "mods", "b.jar"), "x")
			inst, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			check(t, inst, want{id: "cozy", name: "Cozy", path: dir, mc: "1.21.1", typ: TypeFabric,
				loaderVer: "0.16.10", launcher: LauncherModrinth, mods: 2})
		})
	}
}

func TestLoadCurseForgeInstance(t *testing.T) {
	cases := []struct {
		loader, mc, ver string
		typ             Type
	}{
		{"fabric-0.16.10-1.21.1", "1.21.1", "0.16.10", TypeFabric},
		{"forge-47.2.0", "1.20.1", "47.2.0", TypeForge},
		{"neoforge-21.1.77", "1.21.1", "21.1.77", TypeNeoForge},
	}
	for _, c := range cases {
		t.Run(c.loader, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "Instances", "All the Mods")
			writeJSON(t, filepath.Join(mkdir(t, dir), "minecraftinstance.json"), map[string]any{
				"name": "All the Mods", "gameVersion": c.mc,
				"baseModLoader": map[string]any{"name": c.loader, "minecraftVersion": c.mc},
			})
			mkdir(t, filepath.Join(dir, "mods"))
			inst, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			check(t, inst, want{id: "All the Mods", path: dir, mc: c.mc, typ: c.typ,
				loaderVer: c.ver, launcher: LauncherCurseForge})
		})
	}
}

func TestLoadATLauncherInstance(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "instances", "MyPack")
	// ATLauncher's instance.json is also a full version JSON; its manifest
	// fields must win over the version-JSON reading.
	writeJSON(t, filepath.Join(mkdir(t, dir), "instance.json"), map[string]any{
		"id": "1.21.1", "mainClass": "net.fabricmc.loader.impl.launch.knot.KnotClient",
		"libraries": []any{map[string]any{"name": "net.fabricmc:fabric-loader:0.16.10"}},
		"launcher": map[string]any{"name": "My Pack",
			"loaderVersion": map[string]any{"version": "0.16.10", "type": "Fabric"}},
	})
	writeFile(t, filepath.Join(dir, "mods", "a.jar"), "x")
	inst, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	check(t, inst, want{id: "MyPack", name: "My Pack", path: dir, mc: "1.21.1", typ: TypeFabric,
		loaderVer: "0.16.10", launcher: LauncherATLauncher, mods: 1})
}

// A folder with nothing but mods/ is an instance whose version and loader
// come from the flags.
func TestLoadPlainModsFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	writeFile(t, filepath.Join(dir, "mods", "a.jar"), "x")
	inst, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	check(t, inst, want{id: "server", path: dir, typ: TypeVanilla, mods: 1})
	if _, err := Load(filepath.Join(dir, "mods")); err != nil {
		t.Errorf("Load(mods folder): %v", err)
	}
}

// A versions/<id> folder keeps being read from its version JSON even when a
// launcher sidecar sits next to it.
func TestVersionFolderWithSidecarIsUnchanged(t *testing.T) {
	root := t.TempDir()
	dir := writeInstance(t, root, "1.20.1-forge-47.2.0", []string{"net.minecraftforge:forge:1.20.1-47.2.0"}, "")
	writeJSON(t, filepath.Join(dir, "mmc-pack.json"), map[string]any{"components": []any{comp("net.minecraft", "1.20.1")}})
	inst, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if inst.ID != "1.20.1-forge-47.2.0" || inst.Path != dir || inst.Type != TypeForge {
		t.Errorf("got id=%q path=%q type=%q", inst.ID, inst.Path, inst.Type)
	}
}

func TestSourcesDiscoverAndResolve(t *testing.T) {
	tmp := t.TempDir()
	mc := filepath.Join(tmp, ".minecraft")
	writeInstance(t, mc, "1.21.1", nil, "net.minecraft.client.main.Main")
	writeInstance(t, mc, "fabric-loader-0.16.10-1.21.4",
		[]string{"net.fabricmc:fabric-loader:0.16.10", "net.fabricmc:intermediary:1.21.4"}, "")

	prism := filepath.Join(tmp, "PrismLauncher")
	writeFile(t, filepath.Join(prism, "prismlauncher.cfg"), "")
	writePrism(t, filepath.Join(prism, "instances"), "1.21.1", "1.21.1", ".minecraft",
		comp("net.minecraft", "1.21.1"), comp("net.fabricmc.fabric-loader", "0.16.10"))
	writePrism(t, filepath.Join(prism, "instances"), "Cozy", "Cozy", ".minecraft", comp("net.minecraft", "1.21.1"))
	mkdir(t, filepath.Join(prism, "instances", "_LAUNCHER_TEMP"))
	mkdir(t, filepath.Join(prism, "instances", "not-an-instance"))

	modrinth := filepath.Join(tmp, "ModrinthApp", "profiles")
	writeFile(t, filepath.Join(modrinth, "Cozy", "profile.json"), `{"game_version":"1.21.1","loader":"quilt"}`)
	mkdir(t, filepath.Join(modrinth, "Cozy", "mods"))

	src := Sources{MinecraftDir: mc, Roots: []string{
		prism, // a data directory: searched in its instances folder
		modrinth,
		filepath.Join(prism, "instances"), // the same instances again
		filepath.Join(tmp, "missing"),
	}}
	insts, err := src.Discover()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, i := range insts {
		ids = append(ids, i.ID)
	}
	got := strings.Join(ids, ",")
	// The versions/<id> ids come first and keep their names. Launcher
	// instances follow, ordered by launcher and id; one whose id is already
	// taken is qualified with its launcher, and duplicates are dropped.
	if wantIDs := "1.21.1,fabric-loader-0.16.10-1.21.4,Cozy,prism:1.21.1,prism:Cozy"; got != wantIDs {
		t.Fatalf("ids = %s, want %s", got, wantIDs)
	}

	for ref, wantID := range map[string]string{
		"1.21.1":        "1.21.1",
		"prism:1.21.1":  "prism:1.21.1",
		"PRISM:1.21":    "prism:1.21.1",
		"cozy":          "Cozy",
		"prism:cozy":    "prism:Cozy",
		"fabric-loader": "fabric-loader-0.16.10-1.21.4",
	} {
		inst, err := src.Resolve(ref)
		if err != nil {
			t.Errorf("Resolve(%q): %v", ref, err)
			continue
		}
		if inst.ID != wantID {
			t.Errorf("Resolve(%q) = %q, want %q", ref, inst.ID, wantID)
		}
	}
	if inst, _ := src.Resolve("Cozy"); inst == nil || inst.Launcher != LauncherModrinth {
		t.Errorf("Resolve(Cozy) = %+v, want the Modrinth App profile", inst)
	}
	// A fragment shared by several instances is still refused.
	if _, err := src.Resolve("21.1"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("Resolve(21.1) = %v, want an ambiguity error", err)
	}
	if !src.Matches("prism:Cozy") || src.Matches("nothing-like-this") {
		t.Error("Matches disagrees with Resolve")
	}
}

// Launcher instances are found even when there is no .minecraft at all.
func TestSourcesWithoutMinecraftDir(t *testing.T) {
	tmp := t.TempDir()
	cf := filepath.Join(tmp, "Instances")
	writeJSON(t, filepath.Join(mkdir(t, filepath.Join(cf, "pack")), "minecraftinstance.json"),
		map[string]any{"gameVersion": "1.21.1"})
	src := Sources{MinecraftDir: filepath.Join(tmp, "nope"), Roots: []string{cf}}
	inst, err := src.Resolve("pack")
	if err != nil || inst.Launcher != LauncherCurseForge {
		t.Fatalf("Resolve(pack) = %v, %v", inst, err)
	}
	if _, err := (Sources{MinecraftDir: filepath.Join(tmp, "nope")}).Discover(); err == nil {
		t.Error("Discover with no Minecraft dir and no roots should fail")
	}
}

// A bare folder name in the working directory resolves when no id matches.
func TestResolveBareFolderName(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "server", "mods", "a.jar"), "x")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	inst, err := Sources{MinecraftDir: filepath.Join(tmp, "nope")}.Resolve("server")
	if err != nil {
		t.Fatal(err)
	}
	if inst.ModCount != 1 {
		t.Errorf("ModCount = %d", inst.ModCount)
	}
}

func TestLauncherRoots(t *testing.T) {
	t.Run("linux", func(t *testing.T) {
		home := t.TempDir()
		data := filepath.Join(home, ".local", "share")
		custom := mkdir(t, filepath.Join(home, "games", "prism-instances"))
		writeFile(t, filepath.Join(data, "PrismLauncher", "prismlauncher.cfg"), "[General]\nInstanceDir="+custom+"\n")
		flatpak := mkdir(t, filepath.Join(home, ".var", "app", "org.prismlauncher.PrismLauncher", "data", "PrismLauncher", "instances"))
		modrinth := mkdir(t, filepath.Join(data, "ModrinthApp", "profiles"))
		theseus := mkdir(t, filepath.Join(data, "com.modrinth.theseus", "profiles"))
		cf := mkdir(t, filepath.Join(home, "curseforge", "minecraft", "Instances"))
		// ATLauncher is checked before atlauncher; on a case-insensitive
		// filesystem (macOS, Windows) the two are the same folder.
		atl := mkdir(t, filepath.Join(data, "ATLauncher", "instances"))
		got := LauncherRoots(Env{GOOS: "linux", Home: home})
		wantRoots := []string{custom, flatpak, modrinth, theseus, cf, atl}
		if strings.Join(got, "\n") != strings.Join(wantRoots, "\n") {
			t.Errorf("roots =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(wantRoots, "\n"))
		}
	})
	t.Run("xdg", func(t *testing.T) {
		home, xdg := t.TempDir(), t.TempDir()
		mkdir(t, filepath.Join(home, ".local", "share", "PrismLauncher", "instances"))
		p := mkdir(t, filepath.Join(xdg, "PrismLauncher", "instances"))
		got := LauncherRoots(Env{GOOS: "linux", Home: home, XDGDataHome: xdg})
		if len(got) != 1 || got[0] != p {
			t.Errorf("roots = %v, want [%s]", got, p)
		}
	})
	t.Run("windows", func(t *testing.T) {
		home, appData := t.TempDir(), t.TempDir()
		prism := mkdir(t, filepath.Join(appData, "PrismLauncher", "instances"))
		modrinth := mkdir(t, filepath.Join(appData, "ModrinthApp", "profiles"))
		atl := mkdir(t, filepath.Join(appData, "ATLauncher", "instances"))
		cf := mkdir(t, filepath.Join(home, "curseforge", "minecraft", "Instances"))
		got := LauncherRoots(Env{GOOS: "windows", Home: home, AppData: appData})
		wantRoots := []string{prism, modrinth, cf, atl}
		if strings.Join(got, "\n") != strings.Join(wantRoots, "\n") {
			t.Errorf("roots = %v, want %v", got, wantRoots)
		}
	})
	t.Run("darwin", func(t *testing.T) {
		home := t.TempDir()
		support := filepath.Join(home, "Library", "Application Support")
		prism := mkdir(t, filepath.Join(support, "PrismLauncher", "instances"))
		modrinth := mkdir(t, filepath.Join(support, "com.modrinth.theseus", "profiles"))
		cf := mkdir(t, filepath.Join(home, "Documents", "curseforge", "minecraft", "Instances"))
		got := LauncherRoots(Env{GOOS: "darwin", Home: home})
		wantRoots := []string{prism, modrinth, cf}
		if strings.Join(got, "\n") != strings.Join(wantRoots, "\n") {
			t.Errorf("roots = %v, want %v", got, wantRoots)
		}
	})
	t.Run("nothing installed", func(t *testing.T) {
		if got := LauncherRoots(Env{GOOS: "linux", Home: t.TempDir()}); len(got) != 0 {
			t.Errorf("roots = %v, want none", got)
		}
	})
}
