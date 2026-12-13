package astinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wanjm/gos/astbasic"
)

const autoTestMainMod = "example.com/app"

// fakeClientGen stands in for rpc_gen, which imports astinfo and cannot be used here.
// It returns a fixed &NameStruct{} so tests can check where the rpc client is assigned.
type fakeClientGen struct{ name string }

func (g *fakeClientGen) GenerateCommon(*GenedFile)             {}
func (g *fakeClientGen) Generate(*Interface, *GenedFile) error { return nil }
func (g *fakeClientGen) GetName() string                       { return g.name }
func (g *fakeClientGen) ConstructExpr(i *Interface, _ *GenedFile) string {
	return "&" + i.InterfaceName + "Struct{}"
}
func (g *fakeClientGen) InitClientVariable(map[*Interface]*VarField, *GenedFile) string {
	return ""
}

// newAutoTestPkg builds an empty parsed package for DI tests.
// It sets the module path and name and allocates the maps collect() reads.
func newAutoTestPkg(modPath, name string) *Package {
	pkg := &Package{
		Structs:   map[string]*Struct{},
		Types:     map[string]Typer{},
		GlobalVar: map[string]*VarField{},
	}
	pkg.ModPath = modPath
	pkg.Name = name
	return pkg
}

// addStruct registers a struct in pkg, optionally marked @gos auto.
// It returns the struct so other structs can use it as a field type.
func addStruct(pkg *Package, name string, auto bool, fields ...*Field) *Struct {
	st := &Struct{StructName: name, GoSource: &Gosourse{Pkg: pkg}, Fields: fields}
	st.Comment.AutoGen = auto
	pkg.Structs[name] = st
	pkg.Types[name] = st
	return st
}

// addClientInterface registers an rpc client interface with the given @gos type.
// It returns the interface for use as a field or global var type.
func addClientInterface(pkg *Package, name, clientType string) *Interface {
	iface := &Interface{InterfaceName: name, GoSource: &Gosourse{Pkg: pkg}}
	iface.Comment.Type = clientType
	pkg.Types[name] = iface
	return iface
}

// addGlobalVar registers a package-level var, optionally marked @gos auto.
// It mirrors `var Name Type` with or without the annotation.
func addGlobalVar(pkg *Package, name string, typer Typer, auto bool) {
	vf := &VarField{Name: name, Type: typer, GoSource: &Gosourse{Pkg: pkg}}
	vf.Comment.AutoFill = auto
	pkg.GlobalVar[name] = vf
}

// genInitVariable runs DI on pkgs the way genPrepare does and returns the saved gen code.
// Whitespace is collapsed to single spaces so assertions do not depend on gofmt alignment.
func genInitVariable(t *testing.T, pkgs ...*Package) string {
	t.Helper()
	mp := &MainProject{Packages: map[string]*Package{}}
	mp.CurrentProject.ModPath = autoTestMainMod
	for _, pkg := range pkgs {
		mp.Packages[pkg.ModPath] = pkg
	}
	oldProject, oldGens := GlobalProject, clientGens
	t.Cleanup(func() { GlobalProject, clientGens = oldProject, oldGens })
	GlobalProject = mp
	clientGens = []ClientGen{&fakeClientGen{Prpc}, &fakeClientGen{Srpc}, &fakeClientGen{Restrpc}}

	mp.SortDataForGen()
	mp.InitInitorator()
	file := astbasic.CreateGenedFile("variable")
	file.Pkg = &astbasic.PkgBasic{Name: "gen", FilePath: t.TempDir()}
	if err := mp.InitManager.Generate(file); err != nil {
		t.Fatal(err)
	}
	file.Save()
	src, err := os.ReadFile(filepath.Join(file.Pkg.FilePath, "variable.gen.go"))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(src)), " ")
}

// assertNotContains fails when any snippet appears in got.
func assertNotContains(t *testing.T, got string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(got, w) {
			t.Errorf("unexpected %q in:\n%s", w, got)
		}
	}
}

// assertOrder fails unless each snippet appears after the previous one.
func assertOrder(t *testing.T, got string, ordered ...string) {
	t.Helper()
	last := -1
	for _, w := range ordered {
		i := strings.Index(got, w)
		if i < 0 || i < last {
			t.Errorf("%q should come after the previous snippet in:\n%s", w, got)
			return
		}
		last = i
	}
}

// TestAutoStructGeneratesInitVariable checks DI code for @gos auto structs in the main module.
// It constructs dependent structs in order and leaves unmarked structs out.
//
// Input:
//
//	package data
//	// @gos auto
//	type TokenDal struct{}
//	// @gos auto
//	type TokenManager struct{ TokenDal *TokenDal }
//	type Plain struct{}
//
// Expected:
//
//	__global_data_tokenDal = &data.TokenDal{}
//	__global_data_tokenManager = &data.TokenManager{TokenDal: __global_data_tokenDal}
//
// Plain produces no __global_data_plain.
func TestAutoStructGeneratesInitVariable(t *testing.T) {
	data := newAutoTestPkg(autoTestMainMod+"/data", "data")
	dal := addStruct(data, "TokenDal", true)
	addStruct(data, "TokenManager", true, NewSimpleField(NewPointerType(dal), "TokenDal"))
	addStruct(data, "Plain", false)

	got := genInitVariable(t, data)

	assertContains(t, got,
		"__global_data_tokenDal *data.TokenDal",
		"__global_data_tokenManager *data.TokenManager",
		"__global_data_tokenDal = &data.TokenDal{",
		"__global_data_tokenManager = &data.TokenManager{ TokenDal: __global_data_tokenDal, }",
	)
	assertOrder(t, got, "__global_data_tokenDal = ", "__global_data_tokenManager = ")
	assertNotContains(t, got, "__global_data_plain")
}

// TestAutoStructOutsideMainProject checks when an external @gos auto struct is generated.
// It skips the struct until a main-project struct depends on it.
func TestAutoStructOutsideMainProject(t *testing.T) {
	// An external auto struct with no main-project user produces no variable.
	//
	// Input:
	//
	//	package cache // example.com/lib/cache
	//	// @gos auto
	//	type Cache struct{}
	//
	// Expected: no __global_cache_cache.
	t.Run("skipped without a consumer", func(t *testing.T) {
		cache := newAutoTestPkg("example.com/lib/cache", "cache")
		addStruct(cache, "Cache", true)

		got := genInitVariable(t, cache)

		assertNotContains(t, got, "__global_cache_cache")
	})
	// A main-project auto struct field pulls in the external instance and receives it.
	//
	// Input:
	//
	//	package cache // example.com/lib/cache
	//	// @gos auto
	//	type Cache struct{}
	//
	//	package biz // example.com/app/biz
	//	// @gos auto
	//	type Service struct{ Cache *cache.Cache }
	//
	// Expected:
	//
	//	__global_cache_cache = &cache.Cache{}
	//	__global_biz_service = &biz.Service{Cache: __global_cache_cache}
	t.Run("generated when a main-project struct uses it", func(t *testing.T) {
		cache := newAutoTestPkg("example.com/lib/cache", "cache")
		c := addStruct(cache, "Cache", true)
		biz := newAutoTestPkg(autoTestMainMod+"/biz", "biz")
		addStruct(biz, "Service", true, NewSimpleField(NewPointerType(c), "Cache"))

		got := genInitVariable(t, cache, biz)

		assertContains(t, got,
			"__global_cache_cache = &cache.Cache{",
			"__global_biz_service = &biz.Service{ Cache: __global_cache_cache, }",
		)
		assertOrder(t, got, "__global_cache_cache = ", "__global_biz_service = ")
	})
}

// TestAutoGlobalVarAssignsInstance checks @gos auto package-level variables.
// It assigns each variable from the generated DI instance of that type.
//
// Shared input for the first three cases:
//
//	package data // example.com/lib/data
//	// @gos auto
//	type TokenManager struct{}
//
//	package filter // example.com/app/filter
//	type Holder struct{} // keeps this package in SortDataForGen
func TestAutoGlobalVarAssignsInstance(t *testing.T) {
	// newPkgs builds an external @gos auto TokenManager and a main-project filter package.
	// The filter package keeps one struct so SortDataForGen lists it.
	newPkgs := func() (*Package, *Package, *Struct) {
		data := newAutoTestPkg("example.com/lib/data", "data")
		tm := addStruct(data, "TokenManager", true)
		filter := newAutoTestPkg(autoTestMainMod+"/filter", "filter")
		addStruct(filter, "Holder", false)
		return data, filter, tm
	}

	// A pointer variable receives the generated pointer after the instance is constructed.
	//
	// Input:
	//
	//	// @gos auto
	//	var GlobalTokenManager *data.TokenManager
	//
	// Expected:
	//
	//	__global_data_tokenManager = &data.TokenManager{}
	//	filter.GlobalTokenManager = __global_data_tokenManager
	t.Run("pointer var gets the instance", func(t *testing.T) {
		data, filter, tm := newPkgs()
		addGlobalVar(filter, "GlobalTokenManager", NewPointerType(tm), true)

		got := genInitVariable(t, data, filter)

		assertContains(t, got,
			"__global_data_tokenManager = &data.TokenManager{",
			"filter.GlobalTokenManager = __global_data_tokenManager",
		)
		assertOrder(t, got, "__global_data_tokenManager = ", "filter.GlobalTokenManager = ")
	})
	// A value variable receives the generated pointer with one dereference.
	//
	// Input:
	//
	//	// @gos auto
	//	var TokenManagerValue data.TokenManager
	//
	// Expected:
	//
	//	filter.TokenManagerValue = *__global_data_tokenManager
	t.Run("value var gets a dereferenced instance", func(t *testing.T) {
		data, filter, tm := newPkgs()
		addGlobalVar(filter, "TokenManagerValue", tm, true)

		got := genInitVariable(t, data, filter)

		assertContains(t, got, "filter.TokenManagerValue = *__global_data_tokenManager")
	})
	// A variable without @gos auto is left unassigned, and its instance is not generated.
	//
	// Input:
	//
	//	var GlobalTokenManager *data.TokenManager
	//
	// Expected: no filter.GlobalTokenManager = and no __global_data_tokenManager.
	t.Run("var without auto is not assigned", func(t *testing.T) {
		data, filter, tm := newPkgs()
		addGlobalVar(filter, "GlobalTokenManager", NewPointerType(tm), false)

		got := genInitVariable(t, data, filter)

		assertNotContains(t, got, "filter.GlobalTokenManager =", "__global_data_tokenManager")
	})
	// A package that only declares the global var still receives the generated instance.
	//
	// Input:
	//
	//	package data // example.com/lib/data
	//	// @gos auto
	//	type TokenManager struct{}
	//
	//	package holder // example.com/app/holder, no struct and no initiator
	//	// @gos auto
	//	var GlobalTokenManager *data.TokenManager
	//
	// Expected:
	//
	//	holder.GlobalTokenManager = __global_data_tokenManager
	t.Run("var in a package without structs or initiators", func(t *testing.T) {
		data := newAutoTestPkg("example.com/lib/data", "data")
		tm := addStruct(data, "TokenManager", true)
		holder := newAutoTestPkg(autoTestMainMod+"/holder", "holder")
		addGlobalVar(holder, "GlobalTokenManager", NewPointerType(tm), true)

		got := genInitVariable(t, data, holder)

		assertContains(t, got, "holder.GlobalTokenManager = __global_data_tokenManager")
	})
}

// TestAutoWiresRpcClientInterface checks prpc, srpc, and restrpc client wiring.
// It injects a generated client into auto struct fields and auto global variables.
func TestAutoWiresRpcClientInterface(t *testing.T) {
	// newPrpcPkg mirrors plaso-common-go/prpc: an external prpc interface, a plain struct, and a global var.
	newPrpcPkg := func(autoVar bool) (*Package, *Interface) {
		prpc := newAutoTestPkg("example.com/common/prpc", "prpc")
		iface := addClientInterface(prpc, "Jsinternal", Prpc)
		addStruct(prpc, "OrgConfig", false)
		addGlobalVar(prpc, "JsinternalClient", iface, autoVar)
		return prpc, iface
	}

	// An auto struct field receives the prpc client, and the unmarked global stays unassigned.
	//
	// Input:
	//
	//	package prpc
	//	// @gos type=prpc
	//	type Jsinternal interface{}
	//	var JsinternalClient Jsinternal
	//
	//	package biz
	//	// @gos auto
	//	type CourseBiz struct{ Client prpc.Jsinternal }
	//
	// Expected:
	//
	//	__global_prpc_jsinternal = &JsinternalStruct{}
	//	__global_biz_courseBiz = &biz.CourseBiz{Client: __global_prpc_jsinternal}
	//
	// prpc.JsinternalClient is not assigned.
	t.Run("auto struct field receives the client", func(t *testing.T) {
		prpc, iface := newPrpcPkg(false)
		biz := newAutoTestPkg(autoTestMainMod+"/biz", "biz")
		addStruct(biz, "CourseBiz", true, NewSimpleField(iface, "Client"))

		got := genInitVariable(t, prpc, biz)

		assertContains(t, got,
			"__global_prpc_jsinternal prpc.Jsinternal",
			"__global_prpc_jsinternal = &JsinternalStruct{}",
			"__global_biz_courseBiz = &biz.CourseBiz{ Client: __global_prpc_jsinternal, }",
		)
		assertOrder(t, got, "__global_prpc_jsinternal = ", "__global_biz_courseBiz = ")
		assertNotContains(t, got, "prpc.JsinternalClient =")
	})
	// An @gos auto global receives the same prpc client variable.
	//
	// Input:
	//
	//	// @gos type=prpc
	//	type Jsinternal interface{}
	//	// @gos auto
	//	var JsinternalClient Jsinternal
	//
	// Expected:
	//
	//	__global_prpc_jsinternal = &JsinternalStruct{}
	//	prpc.JsinternalClient = __global_prpc_jsinternal
	t.Run("auto global var receives the client", func(t *testing.T) {
		prpc, _ := newPrpcPkg(true)

		got := genInitVariable(t, prpc)

		assertContains(t, got,
			"__global_prpc_jsinternal = &JsinternalStruct{}",
			"prpc.JsinternalClient = __global_prpc_jsinternal",
		)
	})
	// Without @gos auto and without a consumer, no client variable is generated.
	//
	// Input:
	//
	//	// @gos type=prpc
	//	type Jsinternal interface{}
	//	var JsinternalClient Jsinternal
	//
	// Expected: no __global_prpc_jsinternal and no prpc.JsinternalClient =.
	t.Run("global var without auto and no consumer stays nil", func(t *testing.T) {
		prpc, _ := newPrpcPkg(false)

		got := genInitVariable(t, prpc)

		assertNotContains(t, got, "__global_prpc_jsinternal", "prpc.JsinternalClient =")
	})
	// An @gos auto srpc global is constructed and assigned the same way as a prpc client.
	//
	// Input:
	//
	//	// @gos type=srpc
	//	type BookClient interface{}
	//	// @gos auto
	//	var BookSvc BookClient
	//
	// Expected:
	//
	//	__global_rpc_bookClient = &BookClientStruct{}
	//	rpc.BookSvc = __global_rpc_bookClient
	t.Run("srpc interface is wired the same way", func(t *testing.T) {
		rpc := newAutoTestPkg("example.com/common/rpc", "rpc")
		iface := addClientInterface(rpc, "BookClient", Srpc)
		addStruct(rpc, "Req", false)
		addGlobalVar(rpc, "BookSvc", iface, true)

		got := genInitVariable(t, rpc)

		assertContains(t, got,
			"__global_rpc_bookClient = &BookClientStruct{}",
			"rpc.BookSvc = __global_rpc_bookClient",
		)
	})
	// An @gos auto restrpc global is constructed and assigned the same way as a prpc client.
	//
	// Input:
	//
	//	// @gos type=restrpc
	//	type Wechat interface{}
	//	// @gos auto
	//	var WechatAPI Wechat
	//
	// Expected:
	//
	//	__global_rest_wechat = &WechatStruct{}
	//	rest.WechatAPI = __global_rest_wechat
	t.Run("restrpc interface is wired the same way", func(t *testing.T) {
		rest := newAutoTestPkg("example.com/common/rest", "rest")
		iface := addClientInterface(rest, "Wechat", Restrpc)
		addStruct(rest, "Req", false)
		addGlobalVar(rest, "WechatAPI", iface, true)

		got := genInitVariable(t, rest)

		assertContains(t, got,
			"__global_rest_wechat = &WechatStruct{}",
			"rest.WechatAPI = __global_rest_wechat",
		)
	})
}
