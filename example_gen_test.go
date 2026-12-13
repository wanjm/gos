package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/wanjm/gos/astinfo"
	"github.com/wanjm/gos/basic"
)

// TestExampleGenMatchesCommitted regenerates the example through the production pipeline.
// It requires every generated artifact to match the committed example output.
func TestExampleGenMatchesCommitted(t *testing.T) {
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	sourceExample := filepath.Join(repoRoot, "example")
	tempExample := filepath.Join(t.TempDir(), "example")
	if err := copyExampleTree(sourceExample, tempExample); err != nil {
		t.Fatal(err)
	}

	oldCfg := basic.Cfg
	oldArgument := basic.Argument
	oldProject := astinfo.GlobalProject
	oldGenerators := astinfo.SaveGenerators()
	t.Cleanup(func() {
		basic.Cfg = oldCfg
		basic.Argument = oldArgument
		astinfo.GlobalProject = oldProject
		astinfo.RestoreGenerators(oldGenerators)
		if err := os.Chdir(repoRoot); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	if err := os.Chdir(tempExample); err != nil {
		t.Fatal(err)
	}
	basic.Argument.SourcePath = tempExample
	basic.Argument.DBName = ""
	basic.Argument.GoMod = ""
	basic.Cfg = basic.Config{}
	basic.Cfg.Load()

	project := astinfo.CreateProject(tempExample, &basic.Cfg)
	if err := project.CurrentProject.ParseModule(); err != nil {
		t.Fatal(err)
	}
	genServlet(project)

	expected, err := collectExampleGeneratedFiles(sourceExample)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := collectExampleGeneratedFiles(tempExample)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("UPDATE_EXAMPLE_GOLDEN") == "1" {
		if err := updateCommittedGeneratedFiles(sourceExample, expected, actual); err != nil {
			t.Fatal(err)
		}
		expected, err = collectExampleGeneratedFiles(sourceExample)
		if err != nil {
			t.Fatal(err)
		}
	}
	assertGeneratedFilesEqual(t, expected, actual)
}

// copyExampleTree copies only source inputs without interpreting private configuration.
// It skips committed outputs so every compared artifact must be regenerated.
func copyExampleTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if filepath.ToSlash(relative) == "project.private.toml" {
			return nil
		}
		if !entry.IsDir() && isExampleGeneratedFile(filepath.ToSlash(relative)) {
			return nil
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		destination := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0755)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return copyExampleFile(path, destination, info.Mode().Perm())
	})
}

// updateCommittedGeneratedFiles replaces the golden set from a successful temporary run.
// It only runs when UPDATE_EXAMPLE_GOLDEN=1 is explicitly set.
func updateCommittedGeneratedFiles(root string, expected, actual map[string][]byte) error {
	for path := range expected {
		if _, ok := actual[path]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(path))); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for path, content := range actual {
		target := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, content, 0644); err != nil {
			return err
		}
	}
	return nil
}

// copyExampleFile copies one fixture file and closes both handles promptly.
// It preserves the source permission bits on the destination.
func copyExampleFile(source, target string, mode fs.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return err
	}
	return output.Close()
}

// collectExampleGeneratedFiles reads generated artifacts keyed by slash-separated paths.
// It includes Go, Dart, and TypeScript generated files plus the TS platform helper.
func collectExampleGeneratedFiles(root string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if !isExampleGeneratedFile(relative) {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[relative] = content
		return nil
	})
	return files, err
}

// isExampleGeneratedFile reports whether a path belongs to the golden output set.
// It recognizes generated artifacts under example/gen, including platform.ts.
func isExampleGeneratedFile(relative string) bool {
	return strings.HasPrefix(relative, "gen/") &&
		(strings.HasSuffix(relative, ".gen.go") ||
			strings.HasSuffix(relative, ".gen.dart") ||
			strings.HasSuffix(relative, ".gen.ts") ||
			relative == "gen/ts/platform.ts")
}

// assertGeneratedFilesEqual compares generated file sets and their exact bytes.
// It reports missing paths and a short line-oriented diff for changed files.
func assertGeneratedFilesEqual(t *testing.T, expected, actual map[string][]byte) {
	t.Helper()
	pathSet := make(map[string]struct{}, len(expected)+len(actual))
	for path := range expected {
		pathSet[path] = struct{}{}
	}
	for path := range actual {
		pathSet[path] = struct{}{}
	}
	paths := make([]string, 0, len(pathSet))
	for path := range pathSet {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	for _, path := range paths {
		want, wantOK := expected[path]
		got, gotOK := actual[path]
		switch {
		case !wantOK:
			t.Errorf("generated only in temporary example: %s", path)
		case !gotOK:
			t.Errorf("missing from temporary generation: %s", path)
		case !bytes.Equal(want, got):
			t.Errorf("generated file differs: %s\n%s", path, shortGeneratedDiff(want, got))
		}
	}
}

// shortGeneratedDiff formats the first changed lines without dumping whole files.
// It caps output at forty removed or added lines.
func shortGeneratedDiff(expected, actual []byte) string {
	wantLines := strings.Split(string(expected), "\n")
	gotLines := strings.Split(string(actual), "\n")
	maxLines := len(wantLines)
	if len(gotLines) > maxLines {
		maxLines = len(gotLines)
	}
	var diff strings.Builder
	changes := 0
	for line := 0; line < maxLines && changes < 40; line++ {
		var want, got string
		if line < len(wantLines) {
			want = wantLines[line]
		}
		if line < len(gotLines) {
			got = gotLines[line]
		}
		if want == got {
			continue
		}
		fmt.Fprintf(&diff, "@@ line %d @@\n-%s\n+%s\n", line+1, want, got)
		changes += 2
	}
	if changes >= 40 {
		diff.WriteString("... diff truncated\n")
	}
	return diff.String()
}
