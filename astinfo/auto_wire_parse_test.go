package astinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/basic"
)

// parseAutoWireModule parses a temporary module through the real project parser.
// It returns the project whose packages, comments, and types come from the Go files.
func parseAutoWireModule(t *testing.T, files map[string]string) *MainProject {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "go.mod", "module example.com/app\n\ngo 1.24\n")
	for name, content := range files {
		writeTestFile(t, root, name, content)
	}
	oldProject := GlobalProject
	project := CreateProject(root, &basic.Config{})
	t.Cleanup(func() { GlobalProject = oldProject })
	if err := project.ParseModule(); err != nil {
		t.Fatal(err)
	}
	if err := project.Parse(); err != nil {
		t.Fatal(err)
	}
	return project
}

// generateParsedVariable runs DI on a project produced by Parse.
// It returns the saved variable.gen.go with whitespace collapsed.
func generateParsedVariable(t *testing.T, project *MainProject) string {
	t.Helper()
	oldProject, oldGens := GlobalProject, clientGens
	t.Cleanup(func() { GlobalProject, clientGens = oldProject, oldGens })
	GlobalProject = project
	clientGens = []ClientGen{&fakeClientGen{Prpc}, &fakeClientGen{Srpc}, &fakeClientGen{Restrpc}}

	project.SortDataForGen()
	project.InitInitorator()
	file := astbasic.CreateGenedFile("variable")
	file.Pkg = &astbasic.PkgBasic{Name: "gen", FilePath: t.TempDir()}
	if err := project.InitManager.Generate(file); err != nil {
		t.Fatal(err)
	}
	file.Save()
	src, err := os.ReadFile(filepath.Join(file.Pkg.FilePath, "variable.gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(src)), " ")
}

// TestParseAutoGlobalVarAssignsInstance parses a package that only declares a global.
// It checks that // @gos auto and the cross-package type survive Parse and are assigned.
func TestParseAutoGlobalVarAssignsInstance(t *testing.T) {
	project := parseAutoWireModule(t, map[string]string{
		"data/token.go": `package data

// @gos auto
type TokenManager struct{}
`,
		"holder/global.go": `package holder

import "example.com/app/data"

// @gos auto
var GlobalTokenManager *data.TokenManager
`,
	})

	dataPkg := project.Packages["example.com/app/data"]
	holderPkg := project.Packages["example.com/app/holder"]
	if dataPkg == nil || holderPkg == nil {
		t.Fatalf("parsed packages data=%v holder=%v", dataPkg, holderPkg)
	}
	tm := dataPkg.Structs["TokenManager"]
	vf := holderPkg.GlobalVar["GlobalTokenManager"]
	if tm == nil || !tm.Comment.AutoGen {
		t.Fatalf("TokenManager auto = %v", tm)
	}
	if vf == nil || !vf.Comment.AutoFill {
		t.Fatalf("GlobalTokenManager auto = %v", vf)
	}
	if got, ok := GetRootBasicType(vf.Type).(*Struct); !ok || got != tm {
		t.Fatalf("var type = %v, want parsed TokenManager", vf.Type)
	}

	got := generateParsedVariable(t, project)
	assertContains(t, got,
		"__global_data_tokenManager = &data.TokenManager{",
		"holder.GlobalTokenManager = __global_data_tokenManager",
	)
	assertOrder(t, got, "__global_data_tokenManager = ", "holder.GlobalTokenManager = ")
}

// TestParseAutoWiresRpcClient parses a prpc interface, an auto global, and a struct field.
// It checks the annotations and then the generated client assignment.
func TestParseAutoWiresRpcClient(t *testing.T) {
	project := parseAutoWireModule(t, map[string]string{
		"prpc/client.go": `package prpc

// @gos type=prpc
type Jsinternal interface{}

// @gos auto
var JsinternalClient Jsinternal
`,
		"biz/course.go": `package biz

import "example.com/app/prpc"

// @gos auto
type CourseBiz struct {
	Client prpc.Jsinternal
}
`,
	})

	prpcPkg := project.Packages["example.com/app/prpc"]
	bizPkg := project.Packages["example.com/app/biz"]
	if prpcPkg == nil || bizPkg == nil {
		t.Fatalf("parsed packages prpc=%v biz=%v", prpcPkg, bizPkg)
	}
	iface, _ := prpcPkg.Types["Jsinternal"].(*Interface)
	vf := prpcPkg.GlobalVar["JsinternalClient"]
	course := bizPkg.Structs["CourseBiz"]
	if iface == nil || iface.Comment.Type != Prpc {
		t.Fatalf("Jsinternal = %#v", iface)
	}
	if vf == nil || !vf.Comment.AutoFill || vf.Type != iface {
		t.Fatalf("JsinternalClient = %#v", vf)
	}
	if course == nil || !course.Comment.AutoGen || len(course.Fields) != 1 || course.Fields[0].Type != iface {
		t.Fatalf("CourseBiz = %#v", course)
	}

	got := generateParsedVariable(t, project)
	assertContains(t, got,
		"__global_prpc_jsinternal = &JsinternalStruct{}",
		"prpc.JsinternalClient = __global_prpc_jsinternal",
		"__global_biz_courseBiz = &biz.CourseBiz{ Client: __global_prpc_jsinternal, }",
	)
}
