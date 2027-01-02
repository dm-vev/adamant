package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestAquaticBucketRoundTrip(t *testing.T) {
	t.Parallel()
	var originalData world.EntityData
	tropicalFishType.DecodeNBT(map[string]any{
		"id": "minecraft:tropical_fish", "Health": float32(2), "Variant": int32(5),
		"BucketVariantTag": int32(117506305), "Age": int32(-2400),
	}, &originalData)
	original := tropicalFishType.Open(nil, nil, &originalData).(*TropicalFish)
	bucket := original.SaveToBucket(original.BucketItem())
	fishBucket, ok := bucket.Item().(item.FishBucket)
	if !ok || fishBucket.EntityID() != "minecraft:tropical_fish" {
		t.Fatalf("bucket = %#v, want tropical fish bucket", bucket.Item())
	}

	var restoredData world.EntityData
	tropicalFishType.DecodeNBT(fishBucket.Data, &restoredData)
	restored := tropicalFishType.Open(nil, nil, &restoredData).(*TropicalFish)
	if got := restored.Health(); got != 2 {
		t.Fatalf("restored health = %v, want 2", got)
	}
	saved := restored.SaveToBucket(restored.BucketItem()).Item().(item.FishBucket)
	if got := saved.Data["BucketVariantTag"]; got != int32(117506305) {
		t.Fatalf("restored bucket variant = %d, want 117506305", got)
	}
	if got := restored.behaviour().age; got != -2400 {
		t.Fatalf("restored age = %d, want -2400", got)
	}
	if !restored.FromBucket() {
		t.Fatal("restored fish was not marked as bucket-spawned")
	}
}
