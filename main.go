package main

import (
	"bytes"
	"flag"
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
	// Parse command-line flags
	var dir string
	var ignoreDirs string
	flag.StringVar(&dir, "dir", ".", "Directory to scan for Go files")
	flag.StringVar(&ignoreDirs, "ignore", "", "Comma-separated list of directories to ignore (e.g., vendor,testdata)")
	flag.Parse()

	// Parse ignored directories into a map for quick lookup
	ignoreMap := make(map[string]bool)
	if ignoreDirs != "" {
		for _, d := range strings.Split(ignoreDirs, ",") {
			ignoreMap[strings.TrimSpace(d)] = true
		}
	}

	// Find and read module path from go.mod
	goModPath, err := findGoMod(dir)
	if err != nil {
		logStderr("find go.mod:", err)
		os.Exit(2)
	}
	modulePath, err := readModulePath(goModPath)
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

	// Walk the specified directory and process .go files
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Check if this directory should be ignored
			// Try both the directory name and the full path
			if ignoreMap[d.Name()] || ignoreMap[path] {
				return filepath.SkipDir
			}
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

// findGoMod searches for go.mod starting from the given directory and walking up.
func findGoMod(startDir string) (string, error) {
	absDir, err := filepath.Abs(startDir)
	if err != nil {
		return "", err
	}

	currentDir := absDir
	for {
		goModPath := filepath.Join(currentDir, "go.mod")
		if _, err := os.Stat(goModPath); err == nil {
			return goModPath, nil
		}

		parentDir := filepath.Dir(currentDir)
		if parentDir == currentDir {
			// Reached the root directory
			break
		}
		currentDir = parentDir
	}

	return "", fmt.Errorf("go.mod not found in %s or any parent directory", absDir)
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
