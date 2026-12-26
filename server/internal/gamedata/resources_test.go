package gamedata

import (
	"errors"
	"io/fs"
	"testing"
)

func TestLoadJSONDoesNotCacheMissingResources(t *testing.T) {
	const name = "does_not_exist_regression_probe"
	_, err := LoadJSON("template_pool", name)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("LoadJSON missing err = %v, want fs.ErrNotExist", err)
	}
	if _, cached := jsonResourceCache.Load("assets/data/minecraft/worldgen/template_pool/" + name + ".json"); cached {
		t.Fatal("missing JSON resource was cached in jsonResourceCache")
	}
}
