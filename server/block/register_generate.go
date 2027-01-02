//go:build ignore

// Run with go generate. The two generators each emit one file. Split their
// declarations here so the generated method sets can be regenerated together.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"golang.org/x/tools/imports"
)

func main() {
	if err := generate(); err != nil {
		log.Fatal(err)
	}
}

func generate() error {
	dir, err := os.MkdirTemp("", "blockgen-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// Both generators ignore their own output file but would mistake the
	// extracted methods for hand-written methods. Hide just those files from
	// go list without moving or deleting any source in the working tree.
	methodFiles := map[string]string{
		"hash_a_d.go": "", "hash_e_p.go": "", "hash_q_z.go": "",
		"accessor_facing.go": "", "accessor_axis.go": "", "accessor_colour.go": "",
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": methodFiles})
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(path, overlay, 0600); err != nil {
		return err
	}
	if err := os.Setenv("GOFLAGS", fmt.Sprintf("%s %q", os.Getenv("GOFLAGS"), "-overlay="+path)); err != nil {
		return err
	}

	output := make(map[string][]byte)
	for _, kind := range []string{"hash", "accessor"} {
		name := kind + ".go"
		tmp := filepath.Join(dir, name)
		cmd := exec.Command("go", "run", "../../cmd/block"+kind, "-o", tmp, ".")
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		src, err := os.ReadFile(tmp)
		if err != nil {
			return err
		}
		if err := split(name, src, output); err != nil {
			return err
		}
	}
	for name := range methodFiles {
		if len(output[name]) == 0 {
			return fmt.Errorf("no methods generated for %s", name)
		}
	}
	for name, src := range output {
		if err := os.WriteFile(name, src, 0644); err != nil {
			return err
		}
	}
	return nil
}

func split(name string, src []byte, output map[string][]byte) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return err
	}
	// Each generator begins with a single import declaration. Keep the
	// comments between declarations with the declaration that follows.
	start := fset.Position(f.Decls[0].End()).Offset
	header := src[:start]
	parts := make(map[string][]byte)
	for _, decl := range f.Decls[1:] {
		end := fset.Position(decl.End()).Offset
		body := src[start:end]
		start = end
		dest := name
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil {
			receiver := fn.Recv.List[0].Type.(*ast.Ident).Name
			dest = methodFile(receiver, fn.Name.Name)
			if dest == "" {
				continue
			}
			if receiver == "Scaffolding" && fn.Name.Name == "Hash" {
				// The original hash reserves four bits for distance. The
				// generator now defaults to eight for all int fields.
				const bottom = "uint64(boolByte(s.Bottom))<<"
				body = bytes.Replace(body, []byte(bottom+"8"), []byte(bottom+"4"), 1)
				if !bytes.Contains(body, []byte(bottom+"4")) {
					return fmt.Errorf("unexpected Scaffolding hash layout")
				}
			}
		}
		parts[dest] = append(parts[dest], body...)
	}
	for dest, body := range parts {
		// Retain only the imports each group of methods actually uses.
		formatted, err := imports.Process(dest, slices.Concat(header, body), nil)
		if err != nil {
			return fmt.Errorf("%s: %w", dest, err)
		}
		output[dest] = formatted
	}
	return nil
}

func methodFile(receiver, method string) string {
	switch method {
	case "Hash":
		switch {
		case receiver[0] <= 'D':
			return "hash_a_d.go"
		case receiver[0] <= 'P':
			return "hash_e_p.go"
		default:
			return "hash_q_z.go"
		}
	// Four types match the generator's field rules but their existing public
	// method sets do not include these accessors.
	case "FacingDirection", "WithFacing":
		switch receiver {
		case "BigDripleaf", "ShelfMushroom", "SmallDripleaf":
			return ""
		}
		return "accessor_facing.go"
	case "PillarAxis", "WithAxis":
		if receiver == "CalcitePillar" {
			return ""
		}
		return "accessor_axis.go"
	case "DyeColour", "WithColour":
		return "accessor_colour.go"
	default:
		panic("unexpected generated method: " + method)
	}
}
