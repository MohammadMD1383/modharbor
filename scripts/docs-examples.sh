#!/usr/bin/env bash
# Regenerates docs/examples/*.txt: real modharbor output, captured against the
# live Modrinth API in a throwaway sandbox (fake HOME, two Fabric instances,
# a few older mods). Run from the repository root:
#
#   go build -o bin/modharbor ./cmd/modharbor && scripts/docs-examples.sh
#
# Needs bash and python3. Writes nothing outside the sandbox and docs/examples.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
MH=${MODHARBOR:-$ROOT/bin/modharbor}
OUT=$ROOT/docs/examples
SB=$(mktemp -d "${TMPDIR:-/tmp}/modharbor-docs.XXXXXX")
trap 'chmod -R u+w "$SB" 2>/dev/null; rm -rf "$SB"' EXIT

export HOME=$SB/home XDG_CONFIG_HOME=$SB/xdg/config XDG_DATA_HOME=$SB/xdg/data \
  XDG_CACHE_HOME=$SB/xdg/cache NO_COLOR=1 COLUMNS=100
MC=$HOME/.minecraft
mkdir -p "$MC/versions" "$SB/packs"

MC="$MC" python3 - <<'PY'
import json, os, urllib.parse, urllib.request
MC = os.environ["MC"]
UA = {"User-Agent": "MohammadMD1383/modharbor docs-examples"}
def get(u):
    return json.load(urllib.request.urlopen(urllib.request.Request(u, headers=UA)))
def instance(mc, loader="0.16.10"):
    name = f"fabric-loader-{loader}-{mc}"
    d = f"{MC}/versions/{name}"
    os.makedirs(d + "/mods", exist_ok=True)
    json.dump({"id": name, "inheritsFrom": mc, "type": "release",
               "mainClass": "net.fabricmc.loader.impl.launch.knot.KnotClient",
               "libraries": [{"name": f"net.fabricmc:fabric-loader:{loader}"},
                             {"name": f"net.fabricmc:intermediary:{mc}"}]},
              open(f"{d}/{name}.json", "w"))
    return d
d = instance("1.21.1")
instance("1.21.4")
# A few releases behind the newest, so there is something to update.
for slug, behind in [("sodium", 2), ("lithium", 2), ("fabric-api", 6),
                     ("modmenu", 1), ("ferrite-core", 0), ("iris", 2)]:
    q = urllib.parse.urlencode({"game_versions": '["1.21.1"]', "loaders": '["fabric"]'})
    vs = [v for v in get(f"https://api.modrinth.com/v2/project/{slug}/version?{q}")
          if v["version_type"] == "release"]
    v = vs[min(behind, len(vs) - 1)]
    f = next((f for f in v["files"] if f["primary"]), v["files"][0])
    urllib.request.urlretrieve(f["url"], f"{d}/mods/{f['filename']}")
PY

# The shared game directory the official launcher and TLauncher use when a
# profile has no separate game folder.
mkdir -p "$MC/mods"
cp "$MC"/versions/fabric-loader-0.16.10-1.21.1/mods/{lithium,modmenu}*.jar "$MC/mods/"
cat > "$MC/launcher_profiles.json" <<'EOF'
{"profiles":{"f1":{"name":"Fabric 1.21.1","type":"custom","lastVersionId":"fabric-loader-0.16.10-1.21.1","lastUsed":"2026-12-12T09:00:00.000Z"}},"version":3}
EOF

# A Prism Launcher instance, found in Prism's default data directory.
PRISM="$XDG_DATA_HOME/PrismLauncher/instances/Fabulously Optimized"
mkdir -p "$PRISM/.minecraft/mods"
: > "$XDG_DATA_HOME/PrismLauncher/prismlauncher.cfg"
printf '[General]\nname=Fabulously Optimized\n' > "$PRISM/instance.cfg"
cat > "$PRISM/mmc-pack.json" <<'EOF'
{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"1.21.1"},{"uid":"net.fabricmc.fabric-loader","version":"0.16.10"}]}
EOF
cp "$MC"/versions/fabric-loader-0.16.10-1.21.1/mods/{sodium,lithium,iris}*.jar "$PRISM/.minecraft/mods/"

rm -rf "$OUT"; mkdir -p "$OUT"
cd "$HOME"
c() {
  local name=$1; shift
  { echo "\$ modharbor $*"; "$MH" "$@" 2>&1 || echo "(exit status $?)"; } > "$OUT/$name.txt"
}
c version            version
c instances          instances
c list               list 1.21.1
c scan               scan 1.21.1
c outdated           outdated 1.21.1
c deps-missing       deps 1.21.1 --missing
c doctor-error       doctor 1.21.1
c update-dry-run     update 1.21.1 --dry-run
c update-all         update 1.21.1 --all
c doctor-clean       doctor 1.21.1
c rollback-list      rollback 1.21.1 --list
c rollback-dry-run   rollback 1.21.1 --dry-run
c rollback           rollback 1.21.1 --yes
c update-quiet       update 1.21.1 --all --quiet-summary
c outdated-gamedir   outdated .minecraft
c config-set         config set defaultInstance fabric-loader-0.16.10-1.21.1
c config-list        config list
c search             search zoom --limit 5
c info               info zoomify
c add-dry-run        add zoomify --dry-run
c add                add zoomify --yes
c remove-dry-run     remove zoomify --dry-run
c remove             remove zoomify --yes
c link               link ferritecore ferrite-core
c unlink             unlink ferritecore
c migrate-dry-run    migrate 1.21.1 1.21.4 --dry-run
c migrate            migrate 1.21.1 1.21.4 --yes
c migrate-doctor     doctor 1.21.4
c export             export "$SB/packs"
c import-guard       import "$SB/packs/fabric-loader-0.16.10-1.21.1-1.21.1.mrpack" 1.21.4 --dry-run
c cache-info         cache info
c cache-path         cache path
c config-path        config path
c ambiguous          outdated 1.21
c not-found          list nope

for f in "$OUT"/*.txt; do
  sed -i.bak -e "s#$SB/home#~#g" -e "s#$SB/packs#./packs#g" \
    -e "s#$SB/xdg/config#~/.config#g" -e "s#$SB/xdg/data#~/.local/share#g" \
    -e "s#$SB/xdg/cache#~/.cache#g" "$f" && rm -f "$f.bak"
done
echo "wrote $(ls "$OUT" | wc -l) examples to docs/examples"
