package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/app"
	"github.com/MohammadMD1383/modharbor/internal/instance"
)

// pickInstanceArg returns the instance reference from a positional argument,
// falling back to the global --instance flag and then the config default.
func pickInstanceArg(args []string) string {
	if len(args) > 0 && args[0] != "" {
		return args[0]
	}
	return flagInstance
}

// loaderName maps an instance's loader type to a Modrinth loader tag.
func loaderName(t instance.Type) string {
	switch t {
	case instance.TypeFabric:
		return "fabric"
	case instance.TypeQuilt:
		return "quilt"
	case instance.TypeForge:
		return "forge"
	case instance.TypeNeoForge:
		return "neoforge"
	default:
		return ""
	}
}

// loaderLabel renders a loader type for display.
func loaderLabel(t instance.Type) string {
	if t == instance.TypeUnknown || t == instance.TypeVanilla {
		return "vanilla"
	}
	return strings.ToLower(string(t))
}

// filepathBase is a tiny indirection that keeps call sites terse.
func filepathBase(p string) string { return filepath.Base(p) }

// statFile returns file info, or nil when unavailable.
func statFile(p string) (os.FileInfo, error) { return os.Stat(p) }

// requireInstanceArg resolves an instance reference from args, erroring with a
// helpful message when neither the argument nor the flag names one.
func requireInstanceArg(args []string) (string, error) {
	ref := pickInstanceArg(args)
	if ref == "" {
		return "", errNoInstance
	}
	return ref, nil
}

// resolveInstance turns a command's arguments into the instance it should act
// on, and is the single path every instance-taking command resolves through so
// the missing-instance message never varies between them.
//
// An empty reference is not yet a failure: the configured defaultInstance is
// about to be applied, and failing first would break every user who set one.
// Only once there is no default either does errNoInstance surface — which is
// why this cannot live inside requireInstanceArg, which sees no config.
//
// Commands that parse the instance out of a mixed argument list (`add sodium
// 26.3-fabric-mod`) pass the reference their own parsing settled on as the
// sole element, which is exactly what pickInstanceArg returns for it.
//
// The error is returned rather than wrapped in fail so that Execute still
// recognises it and adds the "try: modharbor instances" hint.
func resolveInstance(a *app.App, args []string) (*instance.Info, error) {
	ref, err := requireInstanceArg(args)
	if fi, statErr := os.Stat(ref); ref == "" || statErr != nil || !fi.IsDir() {
		// Not a direct path, so the instance has to come from the Minecraft
		// folder or another launcher's; say so plainly if there is neither.
		if dirErr := checkMinecraftDir(a); dirErr != nil && len(a.InstanceRoots()) == 0 {
			return nil, dirErr
		}
	}
	if err != nil && a.Config.DefaultInstance == "" {
		return nil, err
	}
	inst, err := a.ResolveInstance(ref)
	if err != nil {
		return nil, err
	}
	if err := applyOverrides(inst); err != nil {
		return nil, err
	}
	return inst, nil
}

// applyOverrides applies --loader and --mc-version to a resolved instance.
func applyOverrides(inst *instance.Info) error {
	if err := applyLoaderOverride(inst); err != nil {
		return err
	}
	if v := strings.TrimSpace(flagMCVersion); v != "" && inst != nil && inst.MCVersion != v {
		verbosef("minecraft override: assuming %s (detected %s)", v, orDash(inst.MCVersion))
		inst.MCVersion = v
	}
	return nil
}

// examples tidies a cobra Example block. strings.TrimSpace used to strip the
// first line's indent, so help output and the generated reference showed the
// first example flush left and the rest indented.
func examples(s string) string {
	return strings.TrimRight(strings.TrimLeft(s, "\n"), " \t\n")
}

// splitInstanceArg separates an optional [instance] argument from n required
// ones. The instance is documented as the last argument; an instance given
// first is still accepted because that is what earlier versions parsed.
func splitInstanceArg(args []string, n int, isInstance func(string) bool) (instRef string, rest []string) {
	if len(args) <= n {
		return flagInstance, args
	}
	last, first := args[len(args)-1], args[0]
	if !isInstance(last) && isInstance(first) {
		return first, args[1:]
	}
	return last, args[:len(args)-1]
}

// requireMCVersion refuses to pick builds for an instance whose Minecraft
// version is unknown. Without it every query would drop the game-version
// filter and offer the newest build for any Minecraft release, which then
// crashes the game.
func requireMCVersion(inst *instance.Info) error {
	if inst == nil || inst.MCVersion != "" {
		return nil
	}
	return fmt.Errorf("cannot tell which Minecraft version %s runs, so no compatible build can be chosen\n\n"+
		"Say it explicitly, for example: --mc-version 1.21.1", inst.ID)
}

// checkMinecraftDir explains a missing Minecraft folder instead of surfacing
// a bare "stat ...: no such file or directory".
func checkMinecraftDir(a *app.App) error {
	dir := a.MinecraftDir()
	fi, err := os.Stat(dir)
	if err == nil && fi.IsDir() {
		return nil
	}
	return fmt.Errorf("no Minecraft folder at %s (is Minecraft installed and launched at least once?)\n\n"+
		"Point modharbor at it with --minecraft <path> or `modharbor config set minecraftDir <path>`", dir)
}

// errNoInstance is returned when no instance could be determined.
var errNoInstance = &missingInstanceError{}

// parseLoaderFlag normalises a --loader value to an instance type.
func parseLoaderFlag(s string) (instance.Type, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "fabric":
		return instance.TypeFabric, nil
	case "quilt":
		return instance.TypeQuilt, nil
	case "forge":
		return instance.TypeForge, nil
	case "neoforge":
		return instance.TypeNeoForge, nil
	default:
		return "", fail("unknown loader %q; use fabric, forge, neoforge or quilt", s)
	}
}

// validateLoaderFlag fails fast on an unusable --loader value, before any
// command runs, so every command reports the same error. A usable value is
// normalised in place, so downstream users can pass flagLoader straight to
// the Modrinth API without re-casing it.
func validateLoaderFlag() error {
	if flagLoader == "" {
		return nil
	}
	t, err := parseLoaderFlag(flagLoader)
	if err != nil {
		return err
	}
	flagLoader = string(t)
	return nil
}

// applyLoaderOverride assumes the --loader flag's loader for an instance that
// declares none. Vanilla instances have no loader metadata, so every query
// would otherwise fall back to fabric; an explicit flag is the only way to ask
// for forge builds against such a folder.
//
// When the flag is set it wins even over a detected loader, because an
// explicit flag is intent. The override is reported on stderr when --verbose
// is set, since the label the command prints will no longer match what the
// version JSON declared.
func applyLoaderOverride(inst *instance.Info) error {
	if flagLoader == "" || inst == nil {
		return nil
	}
	t, err := parseLoaderFlag(flagLoader)
	if err != nil {
		return err
	}
	if inst.Type != t {
		verbosef("loader override: assuming %s (instance declares %s)", t, loaderLabel(inst.Type))
		inst.Type = t
	}
	return nil
}

type missingInstanceError struct{}

func (e *missingInstanceError) Error() string {
	return "no instance specified; pass one as an argument or set a default with `modharbor config set defaultInstance <id>`"
}
