package astinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wanjm/gos/basic"
)

type projectFileTestCallableGen struct{}

// GetName identifies the fixture generator as a servlet generator.
// It lets ServerManager associate the fixture service with this stub.
func (g *projectFileTestCallableGen) GetName() string { return Servlet }

// GenerateCommon skips shared callable code for the fixture.
// The project-file tests only need server-file ownership boundaries.
func (g *projectFileTestCallableGen) GenerateCommon(*GenedFile) {}

// GenFilterCode skips filter generation for the fixture.
// The fixture service declares no filters.
func (g *projectFileTestCallableGen) GenFilterCode(*Function, *GenedFile) string {
	return ""
}

// GenRouterCode skips route body generation for the fixture.
// ServerManager still emits the router initializer around the fixture service.
func (g *projectFileTestCallableGen) GenRouterCode(*Method, *GenedFile) string {
	return ""
}

// TestGenProjectCodeSkipsServletFileWithoutServers verifies client-only output separation.
// It removes a stale servlet project file while retaining variable.gen.go and Prepare.
func TestGenProjectCodeSkipsServletFileWithoutServers(t *testing.T) {
	root := t.TempDir()
	genDir := filepath.Join(root, "gen")
	if err := os.MkdirAll(genDir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"goservlet_project.gen.go", "build_in_common.gen.go"} {
		if err := os.WriteFile(filepath.Join(genDir, name), []byte("stale"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	project := newProjectFileTestProject(t, root, false)
	project.genProjectCode()

	for _, name := range []string{"goservlet_project.gen.go", "build_in_common.gen.go"} {
		if _, err := os.Stat(filepath.Join(genDir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", name, err)
		}
	}
	variable := readProjectFileTestOutput(t, genDir, "variable.gen.go")
	for _, expected := range []string{"TraceIdNameInContext", "func getAddr", "func Prepare()", "func prepareVariable()"} {
		if !strings.Contains(variable, expected) {
			t.Errorf("variable.gen.go does not contain %q:\n%s", expected, variable)
		}
	}
}

// TestGenProjectCodeSeparatesServerAndVariables verifies server projects write both files.
// It keeps dependency globals and Prepare out of goservlet_project.gen.go.
func TestGenProjectCodeSeparatesServerAndVariables(t *testing.T) {
	root := t.TempDir()
	project := newProjectFileTestProject(t, root, true)
	project.genProjectCode()

	genDir := filepath.Join(root, "gen")
	variable := readProjectFileTestOutput(t, genDir, "variable.gen.go")
	servlet := readProjectFileTestOutput(t, genDir, "goservlet_project.gen.go")
	for _, expected := range []string{"__global_api_service", "func initVariable()", "func Prepare()"} {
		if !strings.Contains(variable, expected) {
			t.Errorf("variable.gen.go does not contain %q:\n%s", expected, variable)
		}
		if strings.Contains(servlet, expected) {
			t.Errorf("goservlet_project.gen.go unexpectedly contains %q:\n%s", expected, servlet)
		}
	}
	for _, expected := range []string{"func Run(", "func prepare()", "func initServer()"} {
		if !strings.Contains(servlet, expected) {
			t.Errorf("goservlet_project.gen.go does not contain %q:\n%s", expected, servlet)
		}
	}
}

// newProjectFileTestProject creates isolated generation state for one project-file test.
// It optionally registers one servlet service and restores package-level registries afterward.
func newProjectFileTestProject(t *testing.T, root string, withServer bool) *MainProject {
	t.Helper()
	oldProject := GlobalProject
	project := CreateProject(root, &basic.Config{})
	project.CurrentProject.ModPath = "example.com/app"
	project.CurrentProject.FilePath = root

	oldCallableGens, oldClientGens := callableGens, clientGens
	t.Cleanup(func() {
		GlobalProject = oldProject
		callableGens = oldCallableGens
		clientGens = oldClientGens
	})
	callableGens = []CallableGen{&projectFileTestCallableGen{}}
	clientGens = nil

	if withServer {
		pkg := NewPackage("example.com/app/api", false, filepath.Join(root, "api"))
		pkg.Name = "api"
		pkg.finshedParse = true
		source := &Gosourse{Pkg: pkg, Path: filepath.Join(root, "api", "service.go")}
		service := &Struct{StructName: "Service", GoSource: source}
		service.Comment.class = service
		service.Comment.serverType = Servlet
		service.Comment.GroupName = Servlet
		service.Comment.AutoGen = true
		pkg.Structs[service.StructName] = service
		pkg.Types[service.StructName] = service
		project.Packages[pkg.ModPath] = pkg
	}
	return project
}

// readProjectFileTestOutput reads one generated fixture file.
// It fails the current test immediately when generation omitted the expected output.
func readProjectFileTestOutput(t *testing.T, genDir, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(genDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
