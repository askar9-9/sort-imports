package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	// Read module path from go.mod
	modulePath, err := readModulePath("go.mod")
	if err != nil {
		logStderr("read module path:", err)
		os.Exit(2)
	}

	// Get set of standard library packages
	stdSet, err := getStdPackages()
	if err != nil {
		logStderr("go list std failed:", err)
		os.Exit(2)
	}

	modified := []string{}

	// Walk the internal directory and process .go files
	err = filepath.WalkDir("internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}

		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			return err
		}

		// Iterate declarations and find import blocks
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.IMPORT {
				continue
			}

			// collect import specs into categories
			var stds, modules, thirds, aliases []string
			for _, sp := range gd.Specs {
				spec := sp.(*ast.ImportSpec)
				pathVal := strings.Trim(spec.Path.Value, `"`)
				name := ""
				if spec.Name != nil {
					name = spec.Name.Name
				}
				var entry string
				if name != "" {
					entry = name + " " + fmt.Sprintf("\"%s\"", pathVal)
				} else {
					entry = fmt.Sprintf("\"%s\"", pathVal)
				}

				// categorize import
				if name != "" {
					aliases = append(aliases, entry)
					continue
				}
				if _, ok := stdSet[pathVal]; ok {
					stds = append(stds, entry)
					continue
				}
				if strings.HasPrefix(pathVal, modulePath) {
					modules = append(modules, entry)
					continue
				}
				thirds = append(thirds, entry)
			}

			sort.Strings(stds)
			sort.Strings(modules)
			sort.Strings(thirds)
			sort.Strings(aliases)

			// Build new import block text preserving blank lines between groups
			var parts []string
			appendGroup := func(items []string) {
				if len(items) == 0 {
					return
				}
				if len(parts) > 0 {
					parts = append(parts, "")
				}
				for _, s := range items {
					parts = append(parts, "\t"+s)
				}
			}

			appendGroup(stds)
			appendGroup(modules)
			appendGroup(thirds)
			appendGroup(aliases)

			newBlock := "import (\n" + strings.Join(parts, "\n") + "\n)\n"

			// Replace original bytes in src using token positions
			start := fset.Position(gd.Pos()).Offset
			end := fset.Position(gd.End()).Offset
			if start < 0 || end < start || end > len(src) {
				// Skip if positions are invalid
				continue
			}

			newSrc := append(append([]byte{}, src[:start]...), []byte(newBlock)...)
			newSrc = append(newSrc, src[end:]...)

			// Format the resulting source
			fmtOut, err := formatSource(newSrc)
			if err != nil {
				return fmt.Errorf("format error %s: %w", path, err)
			}

			// If content changed, write file
			if !bytes.Equal(fmtOut, src) {
				if err := os.WriteFile(path, fmtOut, 0o644); err != nil {
					return err
				}
				modified = append(modified, path)
			}
		}

		_ = file // keep for potential future use
		return nil
	})
	if err != nil {
		logStderr("walk error:", err)
		os.Exit(2)
	}

	for _, m := range modified {
		fmt.Println(m)
	}
}

// readModulePath reads the module path from the given go.mod file.
func readModulePath(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(l, "module ")), nil
		}
	}
	return "", fmt.Errorf("module path not found")
}

// getStdPackages returns a set of standard library package paths.
func getStdPackages() (map[string]struct{}, error) {
	out, err := exec.Command("go", "list", "std").Output()
	if err != nil {
		return nil, err
	}
	m := map[string]struct{}{}
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			m[l] = struct{}{}
		}
	}
	return m, nil
}

// formatSource tries gofmt first, falls back to go/format.
func formatSource(src []byte) ([]byte, error) {
	cmd := exec.Command("gofmt")
	cmd.Stdin = bytes.NewReader(src)
	out, err := cmd.Output()
	if err != nil {
		// fallback to go/format
		return format.Source(src)
	}
	return out, nil
}

// logStderr prints to stderr and checks write error to avoid ignoring it.
func logStderr(a ...interface{}) {
	if _, err := fmt.Fprintln(os.Stderr, a...); err != nil {
		// If logging to stderr fails there's not much we can do.
		_ = err
	}
}
