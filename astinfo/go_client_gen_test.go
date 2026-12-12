package astinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wanjm/gos/basic"
)

// TestGoClientGenExportsContracts verifies interfaces, DTO closure, enums, and imports.
// It generates twice, compiles the target package, and reparses the annotations.
func TestGoClientGenExportsContracts(t *testing.T) {
	sourceRoot := t.TempDir()
	targetRoot := t.TempDir()
	writeTestFile(t, sourceRoot, "go.mod", "module example.com/source\n\ngo 1.24\n")
	writeTestFile(t, sourceRoot, "shared/meta.go", `package shared

type Meta struct {
	RequestID string `+"`json:\"requestId\"`"+`
}
`)
	writeTestFile(t, sourceRoot, "api/types.go", `package api

import (
	"time"
	"example.com/source/shared"
)

type State int

const (
	StateUnknown State = iota
	StateReady
)

type ID = int64

type Node struct {
	Value string `+"`json:\"value\"`"+`
	Next *Node `+"`json:\"next,omitempty\"`"+`
	private string
}

type Request struct {
	ID ID `+"`json:\"id\"`"+`
	Codes [2]ID `+"`json:\"codes\"`"+`
	State State `+"`json:\"state\"`"+`
	Meta shared.Meta `+"`json:\"meta\"`"+`
	At time.Time `+"`json:\"at\"`"+`
}

type Response struct {
	Nodes []*Node `+"`json:\"nodes\"`"+`
	ByID map[ID]*Node `+"`json:\"byId\"`"+`
}
`)
	writeTestFile(t, sourceRoot, "api/service.go", `package api

import "context"

// @gos type=servlet; url="/books"
type BookService struct{}

// @gos url="/get"
func (s *BookService) Get(ctx context.Context, req *Request) (*Response, error) {
	return nil, nil
}

// @gos url="/ping"
func (s *BookService) Ping(ctx context.Context) error {
	return nil
}

// @gos type=restful; url="/orders"
type OrderService struct{}

// @gos url="/:id"; method=GET
func (s *OrderService) Find(ctx context.Context, req *Request) (*Response, error) {
	return nil, nil
}
`)

	cfg := &basic.Config{}
	cfg.Generation.GoClient = basic.GoClientCfg{
		OutPath: targetRoot,
		Package: "client",
		Host:    "GetSourceHost()",
	}
	project := parseGoClientTestProject(t, sourceRoot, cfg)
	generator := NewGoClientGen()
	if err := generator.generate(project); err != nil {
		t.Fatalf("first generate: %v", err)
	}
	generatedPath := filepath.Join(targetRoot, goClientFileName)
	first, err := os.ReadFile(generatedPath)
	if err != nil {
		t.Fatal(err)
	}
	firstInfo, err := os.Stat(generatedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := generator.generate(project); err != nil {
		t.Fatalf("second generate: %v", err)
	}
	second, err := os.ReadFile(generatedPath)
	if err != nil {
		t.Fatal(err)
	}
	secondInfo, err := os.Stat(generatedPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("second generation changed output")
	}
	if !firstInfo.ModTime().Equal(secondInfo.ModTime()) {
		t.Fatal("unchanged generation rewrote the output file")
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "go_client.golden.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(golden) {
		t.Fatalf("generated output differs from golden file:\n%s", first)
	}

	content := string(first)
	for _, expected := range []string{
		`context "context"`,
		`time "time"`,
		"type Meta struct",
		"type State int",
		"StateUnknown State = iota",
		"type ID = int64",
		`RequestID string ` + "`json:\"requestId\"`",
		"Next  *Node",
		"`json:\"next,omitempty\"`",
		"Meta  Meta",
		"`json:\"meta\"`",
		"// @gos type=srpc; host=GetSourceHost()",
		`// @gos url="/books/get"`,
		"// @gos type=restrpc; host=GetSourceHost()",
		`// @gos url="/orders/:id"; method=GET`,
		"Get(ctx context.Context, req *Request) (*Response, error)",
		"Ping(ctx context.Context) error",
	} {
		if !strings.Contains(content, expected) {
			t.Errorf("generated output does not contain %q:\n%s", expected, content)
		}
	}
	if strings.Contains(content, "private string") || strings.Contains(content, "shared.Meta") {
		t.Fatalf("generated output retained private or source-qualified fields:\n%s", content)
	}

	writeTestFile(t, targetRoot, "go.mod", "module example.com/target\n\ngo 1.24\n")
	writeTestFile(t, targetRoot, "host.go", `package client

func GetSourceHost() string { return "http://source.internal" }
`)
	command := exec.Command("go", "test", "./...")
	command.Dir = targetRoot
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("target package does not compile: %v\n%s", err, output)
	}

	targetCfg := &basic.Config{}
	target := parseGoClientTestProject(t, targetRoot, targetCfg)
	targetPkg := target.Packages["example.com/target"]
	if targetPkg == nil {
		t.Fatal("target package was not parsed")
	}
	book, ok := targetPkg.Types["BookServiceClient"].(*Interface)
	if !ok || book.Comment.Type != Srpc || len(book.Methods) != 2 {
		t.Fatalf("generated srpc interface was not recognized: %#v", targetPkg.Types["BookServiceClient"])
	}
	order, ok := targetPkg.Types["OrderServiceClient"].(*Interface)
	if !ok || order.Comment.Type != Restrpc || len(order.Methods) != 1 || order.Methods[0].Comment.Method != GET {
		t.Fatalf("generated restrpc interface was not recognized: %#v", targetPkg.Types["OrderServiceClient"])
	}
}

// TestGoClientGenRejectsInvalidContracts verifies actionable validation failures.
// It also proves that failed generation preserves the previous generated file.
func TestGoClientGenRejectsInvalidContracts(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		wantError   string
		packageName string
		host        string
	}{
		{
			name:        "invalid package",
			source:      validGoClientService,
			wantError:   "not a valid Go package name",
			packageName: "bad-name",
			host:        "GetHost()",
		},
		{
			name:        "missing host",
			source:      validGoClientService,
			wantError:   "Host is required",
			packageName: "client",
		},
		{
			name: "non post servlet",
			source: `package api
import "context"
// @gos type=servlet
type Service struct{}
// @gos url="/get"; method=GET
func (s *Service) Get(ctx context.Context) error { return nil }
`,
			wantError:   "supports POST only",
			packageName: "client",
			host:        "GetHost()",
		},
		{
			name: "malformed signature",
			source: `package api
// @gos type=servlet
type Service struct{}
// @gos url="/get"
func (s *Service) Get(name string) error { return nil }
`,
			wantError:   "first parameter must be context.Context",
			packageName: "client",
			host:        "GetHost()",
		},
		{
			name: "unexported required type",
			source: `package api
import "context"
type hidden struct { Value string }
type Request struct { Hidden hidden }
// @gos type=servlet
type Service struct{}
// @gos url="/get"
func (s *Service) Get(ctx context.Context, req *Request) error { return nil }
`,
			wantError:   "required type hidden must be exported",
			packageName: "client",
			host:        "GetHost()",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sourceRoot := t.TempDir()
			targetRoot := t.TempDir()
			writeTestFile(t, sourceRoot, "go.mod", "module example.com/source\n\ngo 1.24\n")
			writeTestFile(t, sourceRoot, "api/service.go", test.source)
			sentinel := []byte("previous generated content\n")
			writeTestFile(t, targetRoot, goClientFileName, string(sentinel))
			cfg := &basic.Config{}
			cfg.Generation.GoClient = basic.GoClientCfg{
				OutPath: targetRoot,
				Package: test.packageName,
				Host:    test.host,
			}
			project := parseGoClientTestProject(t, sourceRoot, cfg)
			err := NewGoClientGen().generate(project)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("error = %v, want text %q", err, test.wantError)
			}
			after, readErr := os.ReadFile(filepath.Join(targetRoot, goClientFileName))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(after) != string(sentinel) {
				t.Fatal("failed generation replaced the previous file")
			}
		})
	}
}

const validGoClientService = `package api
import "context"
// @gos type=servlet
type Service struct{}
// @gos url="/get"
func (s *Service) Get(ctx context.Context) error { return nil }
`

// TestGoClientGenRejectsTypeCollisions verifies same-named DTOs are not renamed.
// It reports both source identities and leaves target API choices explicit.
func TestGoClientGenRejectsTypeCollisions(t *testing.T) {
	sourceRoot := t.TempDir()
	targetRoot := t.TempDir()
	writeTestFile(t, sourceRoot, "go.mod", "module example.com/source\n\ngo 1.24\n")
	writeTestFile(t, sourceRoot, "one/type.go", "package one\ntype Request struct { One string }\n")
	writeTestFile(t, sourceRoot, "two/type.go", "package two\ntype Request struct { Two string }\n")
	writeTestFile(t, sourceRoot, "api/service.go", `package api
import (
	"context"
	"example.com/source/one"
	"example.com/source/two"
)
// @gos type=servlet
type Service struct{}
// @gos url="/one"
func (s *Service) One(ctx context.Context, req *one.Request) error { return nil }
// @gos url="/two"
func (s *Service) Two(ctx context.Context, req *two.Request) error { return nil }
`)
	cfg := &basic.Config{}
	cfg.Generation.GoClient = basic.GoClientCfg{OutPath: targetRoot, Package: "client", Host: "GetHost()"}
	project := parseGoClientTestProject(t, sourceRoot, cfg)
	err := NewGoClientGen().generate(project)
	if err == nil || !strings.Contains(err.Error(), "target type Request collides") {
		t.Fatalf("error = %v, want Request collision", err)
	}
}

// parseGoClientTestProject parses one temporary module with isolated global state.
// It mirrors the CLI parse sequence before project generators run.
func parseGoClientTestProject(t *testing.T, root string, cfg *basic.Config) *MainProject {
	t.Helper()
	project := CreateProject(root, cfg)
	if err := project.CurrentProject.ParseModule(); err != nil {
		t.Fatal(err)
	}
	if err := project.Parse(); err != nil {
		t.Fatal(err)
	}
	return project
}

// writeTestFile creates one fixture file and all required parent directories.
// It keeps test setup concise while surfacing filesystem errors immediately.
func writeTestFile(t *testing.T, root, relative, content string) {
	t.Helper()
	filename := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
