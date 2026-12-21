package mrpack

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/MohammadMD1383/modharbor/internal/hashutil"
	"github.com/MohammadMD1383/modharbor/internal/jarcache"
)

// A pack imported once is served from the jar cache the second time: no
// request, and it works offline.
func TestInstallReusesTheJarCache(t *testing.T) {
	isolateEnv(t)
	s := newInstallStub(t, bodyStub(installJarBody))
	cache := jarcache.New(filepath.Join(t.TempDir(), "jars"))

	pack := oneModPack("sodium.jar", s.URL+"/sodium.jar", hashutil.SHA1Bytes([]byte(installJarBody)))
	pack.Files[0].Hashes["sha512"] = hashutil.SHA512Bytes([]byte(installJarBody))

	first := t.TempDir()
	ctx := jarcache.WithCache(context.Background(), cache, false)
	if _, _, err := Install(ctx, nil, pack, filepath.Join(first, "mods"), first, false); err != nil {
		t.Fatalf("first install: %v", err)
	}
	if s.hits() != 1 {
		t.Fatalf("hits = %d, want 1", s.hits())
	}
	if !cache.Has(hashutil.SHA512Bytes([]byte(installJarBody))) {
		t.Fatal("the download was not cached")
	}

	second := t.TempDir()
	offline := jarcache.WithCache(context.Background(), cache, true)
	installed, _, err := Install(offline, nil, pack, filepath.Join(second, "mods"), second, false)
	if err != nil || installed != 1 {
		t.Fatalf("offline re-import = %d, %v", installed, err)
	}
	if s.hits() != 1 {
		t.Errorf("re-import downloaded again (hits = %d)", s.hits())
	}
	assertContent(t, filepath.Join(second, "mods", "sodium.jar"), installJarBody)

	// Offline with an empty cache fails cleanly instead of reaching out.
	third := t.TempDir()
	empty := jarcache.WithCache(context.Background(), jarcache.New(t.TempDir()), true)
	if _, _, err := Install(empty, nil, pack, filepath.Join(third, "mods"), third, false); !errors.Is(err, jarcache.ErrOffline) {
		t.Fatalf("offline miss err = %v, want ErrOffline", err)
	}
	if s.hits() != 1 {
		t.Errorf("an offline import made a request (hits = %d)", s.hits())
	}
}
