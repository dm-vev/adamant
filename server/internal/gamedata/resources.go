package gamedata

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
)

//go:embed assets/data/minecraft
var assets embed.FS

type cachedJSON struct {
	value map[string]any
	err   error
}

var jsonResourceCache sync.Map // path -> cachedJSON

// Assets exposes the immutable embedded Java data-pack resources.
func Assets() embed.FS { return assets }

// LoadJSON returns an actual embedded Java data-pack resource as decoded JSON.
// kind identifies a JSON registry or tag; name omits namespace and .json.
// Returned maps and slices are defensive copies so callers cannot mutate the cache.
func LoadJSON(kind, name string) (map[string]any, error) {
	base, extension, err := resourcePath(kind)
	if err != nil {
		return nil, err
	}
	if extension != ".json" {
		return nil, fmt.Errorf("data: resource kind %q is not JSON", kind)
	}
	name = strings.TrimPrefix(name, "minecraft:")
	name = strings.TrimPrefix(name, "/")
	if strings.Contains(name, "..") || strings.HasSuffix(name, ".json") {
		return nil, fmt.Errorf("data: invalid JSON resource name %q", name)
	}
	path := base + "/" + name + extension
	if cached, ok := jsonResourceCache.Load(path); ok {
		entry := cached.(cachedJSON)
		if entry.err != nil {
			return nil, entry.err
		}
		return cloneJSONMap(entry.value), nil
	}
	data, err := assets.ReadFile(path)
	if err != nil {
		entry := cachedJSON{err: fmt.Errorf("%s %q: %w", kind, name, err)}
		jsonResourceCache.Store(path, entry)
		return nil, entry.err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		entry := cachedJSON{err: fmt.Errorf("%s %q: %w", kind, name, err)}
		jsonResourceCache.Store(path, entry)
		return nil, entry.err
	}
	actual, _ := jsonResourceCache.LoadOrStore(path, cachedJSON{value: out})
	entry := actual.(cachedJSON)
	if entry.err != nil {
		return nil, entry.err
	}
	return cloneJSONMap(entry.value), nil
}

func cloneJSONMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneJSONValue(v)
	}
	return dst
}

func cloneJSONSlice(src []any) []any {
	if src == nil {
		return nil
	}
	dst := make([]any, len(src))
	for i, v := range src {
		dst[i] = cloneJSONValue(v)
	}
	return dst
}

func cloneJSONValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneJSONMap(x)
	case []any:
		return cloneJSONSlice(x)
	default:
		return x
	}
}

// ResourceNames returns sorted relative names for the same resource kinds
// accepted by LoadJSON, plus binary structure templates.
func ResourceNames(kind string) ([]string, error) {
	dir, extension, err := resourcePath(kind)
	if err != nil {
		return nil, err
	}
	var names []string
	err = fs.WalkDir(assets, dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, extension) {
			return nil
		}
		names = append(names, strings.TrimSuffix(strings.TrimPrefix(path, dir+"/"), extension))
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

func resourcePath(kind string) (string, string, error) {
	switch kind {
	case "template":
		return "assets/data/minecraft/structure", ".nbt", nil
	case "structure_set", "structure", "template_pool", "processor_list", "placed_feature", "biome", "block_state_provider":
		return "assets/data/minecraft/worldgen/" + kind, ".json", nil
	case "configured_feature":
		return "assets/data/minecraft/worldgen/feature", ".json", nil
	case "configured_carver":
		return "assets/data/minecraft/worldgen/carver", ".json", nil
	case "biome_tag":
		return "assets/data/minecraft/tags/worldgen/biome", ".json", nil
	case "block_tag":
		return "assets/data/minecraft/tags/block", ".json", nil
	case "game_event_tag":
		return "assets/data/minecraft/tags/game_event", ".json", nil
	case "entity_type_tag":
		return "assets/data/minecraft/tags/entity_type", ".json", nil
	case "trial_spawner":
		return "assets/data/minecraft/trial_spawner", ".json", nil
	default:
		return "", "", fmt.Errorf("data: unsupported resource kind %q", kind)
	}
}
