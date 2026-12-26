package bedrock_test

import (
	"archive/zip"
	"bytes"
	"image"
	"testing"

	"github.com/dm-vev/adamant/sdk/bedrock"
)

func TestPackBuilderAddFilePathValidation(t *testing.T) {
	t.Parallel()

	invalid := []string{
		"",
		".",
		"..",
		"../secret",
		"a/../..",
		"/",
		"///",
		`..\secret`,
	}
	for _, p := range invalid {
		_, err := bedrock.NewPackBuilder("TestPack", "desc").AddFile(p, []byte("x")).BuildZip()
		if err == nil {
			t.Errorf("AddFile(%q): expected error, got nil", p)
		}
	}

	// Leading multiple slashes must be stripped so no absolute path enters the zip.
	raw, err := bedrock.NewPackBuilder("TestPack", "desc").
		AddFile("//etc/passwd", []byte("data")).
		AddFile("textures/custom/a.png", []byte("png")).
		BuildZip()
	if err != nil {
		t.Fatalf("BuildZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	found := map[string]bool{}
	for _, f := range zr.File {
		if len(f.Name) > 0 && f.Name[0] == '/' {
			t.Fatalf("zip contains absolute entry %q", f.Name)
		}
		found[f.Name] = true
	}
	if !found["etc/passwd"] || !found["textures/custom/a.png"] {
		t.Fatalf("unexpected zip entries: %v", found)
	}
}

func TestPackBuilderSubPathValidation(t *testing.T) {
	t.Parallel()

	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	invalid := []string{"", ".", "..", "../evil", "a/../../evil", `..\evil`, "/../evil"}

	for _, key := range invalid {
		b := bedrock.NewPackBuilder("TestPack", "desc").AddItemTexture(key, img)
		if _, err := b.BuildZip(); err == nil {
			t.Errorf("AddItemTexture(%q): expected error, got nil", key)
		}
		b = bedrock.NewPackBuilder("TestPack", "desc").AddBlockTexture(key, img)
		if _, err := b.BuildZip(); err == nil {
			t.Errorf("AddBlockTexture(%q): expected error, got nil", key)
		}
		b = bedrock.NewPackBuilder("TestPack", "desc").AddSound("custom.ev", key, []byte("ogg"))
		if _, err := b.BuildZip(); err == nil {
			t.Errorf("AddSound(%q): expected error, got nil", key)
		}
	}

	// Ensure a rejected AddItemTexture/AddBlockTexture/AddSound does not mutate
	// registered maps after a prior valid entry.
	raw, err := bedrock.NewPackBuilder("TestPack", "desc").
		AddItemTexture("good_item", img).
		AddItemTexture("../bad_item", img).
		BuildZip()
	if err == nil {
		t.Fatalf("expected error from invalid AddItemTexture, got zip of %d bytes", len(raw))
	}
}
