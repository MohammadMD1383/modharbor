package mrpack

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/instance"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/side"
)

// ExportResult summarises a completed export so the CLI can report on it
// without re-reading the archive it just wrote.
type ExportResult struct {
	// Path is the written archive.
	Path string
	// Name is the pack name recorded in the manifest.
	Name string
	// MCVersion is the game version recorded as dependencies.minecraft.
	MCVersion string
	// Resolved counts mods referenced by download URL.
	Resolved int
	// Overrides counts mods carried verbatim.
	Overrides int
	// Total is the number of files in the manifest.
	Total int
	// Skipped lists the mods left out because they do not run on the side
	// the pack was exported for.
	Skipped []SkippedMod
}

// SkippedMod is a mod an export left out, and why.
type SkippedMod struct {
	FileName string
	Title    string
	Reason   string
}

// Export writes an instance's mods as a Modrinth `.mrpack` in dir and returns
// a summary including the path it wrote.
//
// Every jar is identified through Modrinth's hash lookup. A jar Modrinth does
// not know — a private build, a CurseForge mirror — is copied into the
// overrides directory and recorded with its real sha1 and sha512, because the
// only way this format can carry an un-downloadable file is to ship its
// bytes. The pack therefore always round-trips, which is worth more than a
// manifest that is smaller or purer.
//
// The Modrinth client comes from the caller: the application has already
// resolved it from config, the global flags and its own cache, and re-deriving
// one here would discard all three — most visibly a configured mirror, which is
// the only reason to point modharbor anywhere but Modrinth.
func Export(ctx context.Context, mr *modrinth.Client, dir string, instancePath string, mcVersion string, overridesDir string) (ExportResult, error) {
	return ExportFor(ctx, mr, dir, instancePath, mcVersion, overridesDir, side.Both)
}

// ExportFor is Export restricted to the mods that run on target: side.Server
// leaves out client-only mods, side.Client server-only ones, and side.Both
// exports everything. A mod whose side is unknown is always included.
func ExportFor(ctx context.Context, mr *modrinth.Client, dir string, instancePath string, mcVersion string, overridesDir string, target side.Side) (ExportResult, error) {
	inst, err := instance.Load(instancePath)
	if err != nil {
		// The caller has already resolved the instance; failing here would
		// only cost us a label, so fall back to the directory name.
		inst = &instance.Info{ID: filepath.Base(filepath.Clean(instancePath)), Path: instancePath}
	}
	if mcVersion == "" {
		mcVersion = inst.MCVersion
	}

	mods, err := RequiredMods(ctx, mr, instancePath)
	if err != nil {
		return ExportResult{}, err
	}
	if len(mods) == 0 {
		return ExportResult{}, fmt.Errorf("no mods found in %s; nothing to export",
			filepath.Join(instancePath, "mods"))
	}

	if overridesDir == "" {
		overridesDir = filepath.Join(dir, ".modharbor-overrides")
	}
	if err := os.MkdirAll(overridesDir, 0o755); err != nil {
		return ExportResult{}, fmt.Errorf("preparing %s: %w", overridesDir, err)
	}

	mp := &Modpack{
		FormatVersion: FormatVersion,
		Game:          GameMinecraft,
		VersionID:     mcVersion,
		Name:          inst.ID,
		Summary:       "Exported from " + inst.ID + " by modharbor",
		Dependencies:  map[string]Dependency{},
	}
	if mcVersion != "" {
		mp.Dependencies["minecraft"] = Dependency{VersionID: mcVersion, DependencyType: "minecraft"}
	}
	if name, version := loaderDependency(inst); version != "" {
		mp.Dependencies[name] = Dependency{VersionID: version, DependencyType: name}
	}

	res := ExportResult{Name: inst.ID, MCVersion: mcVersion}
	for _, m := range mods {
		if s := m.Side(); !s.RunsOn(target) {
			title := m.Title
			if title == "" {
				title = m.FileName
			}
			res.Skipped = append(res.Skipped, SkippedMod{
				FileName: m.FileName, Title: title, Reason: s.SkipReason(target),
			})
			continue
		}
		f, err := entryFor(ctx, mr, m, overridesDir)
		if err != nil {
			return ExportResult{}, err
		}
		if isOverridePath(f.Path) {
			// The spec requires every files[] entry to carry downloads; an
			// override is shipped as bytes under overrides/ instead and must
			// not be listed (Modrinth and Prism reject such packs).
			res.Overrides++
			continue
		}
		mp.Files = append(mp.Files, f)
		mp.Dependencies[f.Path] = Dependency{
			ProjectID:      m.ProjectID,
			VersionID:      m.VersionID,
			FileName:       m.FileName,
			DependencyType: EnvRequired,
		}
		res.Resolved++
	}

	out := filepath.Join(dir, packFileName(inst.ID, mcVersion))
	if err := Save(out, mp, overridesDir); err != nil {
		return ExportResult{}, err
	}
	res.Path = out
	res.Total = res.Resolved + res.Overrides
	return res, nil
}

// entryFor turns one required mod into a manifest entry.
//
// A resolved mod is referenced by URL so the pack stays small. An unresolved
// one is copied into the overrides tree first, because an entry with no
// download URL is useless to every consumer of the format.
func entryFor(ctx context.Context, mr *modrinth.Client, m RequiredMod, overridesDir string) (File, error) {
	if !m.Resolved() {
		return privateEntry(m, overridesDir)
	}

	// The CDN URL is preferred over the mirror URL: it is what Modrinth hands
	// out to its own launcher and it survives a project changing mirrors.
	// CDNURL degrades to the mirror URL on its own when it cannot resolve one.
	url, err := mr.CDNURL(ctx, m.file)
	if err != nil || url == "" {
		url = m.file.URL
	}
	if url == "" {
		return File{}, fmt.Errorf("%s: modrinth version %s has no download URL",
			m.FileName, m.VersionID)
	}

	hashes := map[string]string{}
	if s := hashutil.Normalize(m.file.SHA1()); s != "" {
		hashes["sha1"] = s
	}
	if s := hashutil.Normalize(m.file.SHA512()); s != "" {
		hashes["sha512"] = s
	}
	return File{
		Path:      ModsPrefix + m.FileName,
		Hashes:    hashes,
		Env:       m.env(),
		Downloads: []string{url},
		FileSize:  int(m.file.Size),
	}, nil
}

// privateEntry copies an unresolvable jar into the overrides tree and
// describes it by its real digests.
//
// The digest comes from the local bytes rather than from anywhere upstream
// precisely because there is no upstream: this record is what lets an import
// verify the file it is about to unpack.
func privateEntry(m RequiredMod, overridesDir string) (File, error) {
	h, err := hashutil.File(m.SourcePath())
	if err != nil {
		return File{}, fmt.Errorf("hashing %s: %w", m.FileName, err)
	}
	rel := ModsPrefix + m.FileName
	dest := filepath.Join(overridesDir, filepath.FromSlash(rel))
	if err := copyFile(m.SourcePath(), dest); err != nil {
		return File{}, fmt.Errorf("staging %s: %w", m.FileName, err)
	}
	return File{
		Path:     OverridesPrefix + rel,
		Hashes:   map[string]string{"sha1": h.SHA1, "sha512": h.SHA512},
		FileSize: int(h.Size),
	}, nil
}

// loaderDependency names the instance's loader and its version for the
// manifest's dependency map, which is what a launcher reads to install the
// right loader. A vanilla instance has none.
func loaderDependency(inst *instance.Info) (name, version string) {
	switch inst.Type {
	case instance.TypeFabric:
		name, version = "fabric-loader", inst.LoaderVersion
	case instance.TypeQuilt:
		name, version = "quilt-loader", inst.LoaderVersion
	case instance.TypeForge:
		name, version = "forge", inst.LoaderVersion
	case instance.TypeNeoForge:
		name, version = "neoforge", inst.LoaderVersion
	}
	return name, version
}

// packFileName builds "<instance>-<mcversion>.mrpack", dropping the version
// when the instance never declared one.
func packFileName(instanceID, mcVersion string) string {
	instanceID = sanitiseName(instanceID)
	if mcVersion == "" {
		return instanceID + ".mrpack"
	}
	return instanceID + "-" + sanitiseName(mcVersion) + ".mrpack"
}

// sanitiseName reduces a name to characters that are safe in a file name on
// every platform modharbor runs on.
func sanitiseName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "instance"
	}
	return out
}

// copyFile copies src to dst through a temporary file, so an interrupted
// export cannot leave a truncated jar in the overrides tree.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".modharbor-cp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}
