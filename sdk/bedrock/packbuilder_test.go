package bedrock_test

import (
	"archive/zip"
	"bytes"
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
