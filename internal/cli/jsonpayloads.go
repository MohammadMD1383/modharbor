package cli

import (
	"github.com/MohammadMD1383/modharbor/internal/jarcache"
	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/schedule"
	"github.com/MohammadMD1383/modharbor/internal/store"
)

// Named types for --json payloads that used to be built as ad-hoc maps. A
// named type is what the published JSON Schemas are generated from (see
// jsonschema.go), so every payload needs one.

type instanceRowJSON struct {
	ID        string `json:"id"`
	MCVersion string `json:"mcVersion"`
	Loader    string `json:"loader"`
	LoaderVer string `json:"loaderVersion,omitempty"`
	Mods      int    `json:"mods"`
	Launcher  string `json:"launcher,omitempty"`
	Path      string `json:"path"`
}

type instancesJSON struct {
	Instances []instanceRowJSON `json:"instances"`
}

type depsJSON struct {
	Instance     string   `json:"instance"`
	Dependencies []depRow `json:"dependencies"`
}

type searchJSON = modrinth.SearchResponse

type addJSON struct {
	Instance  string             `json:"instance"`
	Installed int                `json:"installed"`
	Mods      []installedModJSON `json:"mods"`
	Skipped   []string           `json:"skipped"`
	DryRun    bool               `json:"dryRun"`
}

type removeJSON struct {
	Removed int  `json:"removed"`
	DryRun  bool `json:"dryRun"`
	Purged  bool `json:"purged"`
}

type linkJSON = store.Resolution

type snapshotRowJSON struct {
	Timestamp string   `json:"timestamp"`
	Files     int      `json:"files"`
	Names     []string `json:"names"`
}

type rollbackListJSON struct {
	Instance  string            `json:"instance"`
	ModsDir   string            `json:"modsDir"`
	BackupDir string            `json:"backupDir"`
	Snapshots []snapshotRowJSON `json:"snapshots"`
}

type cacheInfoJSON struct {
	store.Stats
	Jars        jarcache.Stats `json:"jars"`
	JarsEnabled bool           `json:"jarCacheEnabled"`
}

type cacheClearJSON struct {
	Cleared bool `json:"cleared"`
}

type cachePruneJSON struct {
	Pruned        int   `json:"pruned"`
	JarsRemoved   int   `json:"jarsRemoved"`
	JarBytesFreed int64 `json:"jarBytesFreed"`
	DryRun        bool  `json:"dryRun"`
}

type endpointJSON struct {
	BaseURL string `json:"baseUrl"`
	APIKey  bool   `json:"apiKey" doc:"whether a key is set; the key itself is never printed"`
}

type notifyConfigJSON struct {
	Webhook       bool   `json:"webhook" doc:"whether a webhook is set; the URL is never printed"`
	WebhookFormat string `json:"webhookFormat"`
}

type configListJSON struct {
	File            string           `json:"file"`
	MinecraftDir    string           `json:"minecraftDir"`
	DefaultInstance string           `json:"defaultInstance"`
	InstanceRoots   []string         `json:"instanceRoots"`
	Channel         string           `json:"channel"`
	Concurrency     int              `json:"concurrency"`
	Modrinth        endpointJSON     `json:"modrinth"`
	CurseForge      endpointJSON     `json:"curseForge"`
	VerifyDownloads bool             `json:"verifyDownloads"`
	AutoBackup      bool             `json:"autoBackup"`
	DisableJarCache bool             `json:"disableJarCache"`
	Notify          notifyConfigJSON `json:"notify"`
}

type configSetJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type scheduleStatusJSON struct {
	Backend   string           `json:"backend"`
	Schedules []schedule.Entry `json:"schedules"`
}

type selfUpdateJSON = selfUpdateResult

type versionInfoJSON struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Go      string `json:"go"`
}
