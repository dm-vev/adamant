package structure

import "testing"

func TestJigsawRegistryDoesNotCacheMissingPoolGlobally(t *testing.T) {
	const name = "does_not_exist_regression_probe"
	r := newJigsawPoolRegistry()
	pool, err := r.pool(name)
	if err != nil || pool != nil {
		t.Fatalf("pool(%q) = (%v, %v), want (nil, nil)", name, pool, err)
	}
	if _, cached := globalJigsawPools.Load(name); cached {
		t.Fatalf("missing pool %q was stored in globalJigsawPools", name)
	}
	if v, ok := r.pools[name]; !ok || v != nil {
		t.Fatalf("expected missing pool cached in per-registry map, got (%v, %v)", v, ok)
	}
}
