// Package side decides whether a mod runs on the client, the server, or both.
//
// Two sources describe this, and they disagree in reliability:
//
//   - Modrinth's project-level client_side / server_side fields
//     ("required", "optional", "unsupported" or "unknown"). These are what the
//     author published for people building packs, so they win when known.
//   - The jar's own descriptor: Fabric's "environment", Quilt's
//     "minecraft.environment", and Forge's displayTest / clientSideOnly
//     hints, as normalised by modmeta. This is the fallback for mods Modrinth
//     does not know or has no answer for.
//
// Everything that needs a side (migrate --side, export --side, the mrpack env
// map, the list column) goes through this package so the rules live in one
// place.
package side

import (
	"fmt"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/modmeta"
)

// Side is where a mod runs.
type Side string

// The possible sides. Unknown means neither source said anything usable.
const (
	Unknown Side = "unknown"
	Client  Side = "client"
	Server  Side = "server"
	Both    Side = "both"
)

// Modrinth's client_side / server_side vocabulary, which the .mrpack `env`
// map shares.
const (
	Required    = "required"
	Optional    = "optional"
	Unsupported = "unsupported"
)

// Parse reads a --side flag value. An empty value means Both, which applies
// no filtering.
func Parse(s string) (Side, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "both", "all":
		return Both, nil
	case "client":
		return Client, nil
	case "server":
		return Server, nil
	}
	return "", fmt.Errorf("invalid side %q (want client, server or both)", s)
}

// Of combines Modrinth's declarations with the jar's environment, preferring
// Modrinth whenever it gives an answer.
func Of(clientSide, serverSide, jarEnv string) Side {
	if s := FromModrinth(clientSide, serverSide); s != Unknown {
		return s
	}
	return FromJar(jarEnv)
}

// FromModrinth interprets a project's client_side / server_side pair.
//
// A side marked unsupported rules the mod out there even when the other side
// is "unknown": the author has said where it does not run.
func FromModrinth(clientSide, serverSide string) Side {
	c, s := modrinthValue(clientSide), modrinthValue(serverSide)
	switch {
	case c == Unsupported && s == Unsupported:
		return Unknown // contradictory; let the jar decide
	case c == Unsupported:
		return Server
	case s == Unsupported:
		return Client
	case c != "" && s != "":
		return Both
	}
	return Unknown
}

// FromJar interprets a modmeta.Meta Environment value.
func FromJar(env string) Side {
	switch env {
	case modmeta.EnvClient:
		return Client
	case modmeta.EnvServer:
		return Server
	case modmeta.EnvBoth:
		return Both
	}
	return Unknown
}

// RunsOn reports whether a mod of this side belongs in an install for target.
// Only a mod known not to run on the target is ruled out: an unknown side is
// always kept, because dropping a mod a server needs is worse than carrying
// one it ignores.
func (s Side) RunsOn(target Side) bool {
	switch target {
	case Client:
		return s != Server
	case Server:
		return s != Client
	}
	return true
}

// Label is the compact form for tables: "client", "server", "both" or "?".
func (s Side) Label() string {
	switch s {
	case Client, Server, Both:
		return string(s)
	}
	return "?"
}

// SkipReason explains why a mod of side s is left out of a target install.
func (s Side) SkipReason(target Side) string {
	switch {
	case s == Client && target == Server:
		return "client-only mod; not needed on a server"
	case s == Server && target == Client:
		return "server-only mod; not needed on a client"
	}
	return ""
}

// Env renders the .mrpack `env` pair for a mod.
//
// Modrinth's own values are copied when both are valid, which keeps
// "optional" intact. Otherwise the combined side is mapped onto required /
// unsupported. ok is false when nothing is known, in which case the entry
// should carry no env map at all (the spec treats that as required on both).
func Env(clientSide, serverSide, jarEnv string) (client, server string, ok bool) {
	c, s := modrinthValue(clientSide), modrinthValue(serverSide)
	if c != "" && s != "" && !(c == Unsupported && s == Unsupported) {
		return c, s, true
	}
	switch Of(clientSide, serverSide, jarEnv) {
	case Client:
		return Required, Unsupported, true
	case Server:
		return Unsupported, Required, true
	case Both:
		return Required, Required, true
	}
	return "", "", false
}

// modrinthValue normalises a client_side / server_side value, returning ""
// for "unknown", empty or unrecognised values.
func modrinthValue(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case Required:
		return Required
	case Optional:
		return Optional
	case Unsupported:
		return Unsupported
	}
	return ""
}
