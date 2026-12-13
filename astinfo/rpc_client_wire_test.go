package astinfo

import "testing"

// TestCollectRpcClientWiresInterfaceField checks prpc and restrpc clients in the DI graph.
// It wires an interface field to the generated client, and fills a global only when it has @gos auto.
//
// Input:
//
//	package prpc
//	// @gos type=prpc
//	type Jsinternal interface{}
//	var JsinternalClient Jsinternal // no @gos auto at first
//
//	package rest
//	// @gos type=restrpc
//	type Upload interface{}
//
//	package biz // example.com/app/biz
//	// @gos auto
//	type CourseBiz struct{ Client prpc.Jsinternal }
//
// SortedPacakgeNames in this fixture lists only biz. collect walks every package for RPC
// interfaces, while collectAutofillVars reads only SortedPacakgeNames.
//
// Expected after collect and initParent:
//
//	prpc.Jsinternal and rest.Upload each have a client provider node
//	CourseBiz.Client's dependency parent is the prpc.Jsinternal client
//	autofill is empty
//
// Expected after adding @gos auto on JsinternalClient:
//
//	autofill is JsinternalClient
//	the prpc.Jsinternal client node is marked needed
func TestCollectRpcClientWiresInterfaceField(t *testing.T) {
	ifacePkg := &Package{Types: map[string]Typer{}}
	ifacePkg.ModPath = "example.com/prpc"
	ifacePkg.Name = "prpc"
	iface := &Interface{
		InterfaceName: "Jsinternal",
		GoSource:      &Gosourse{Pkg: ifacePkg},
	}
	iface.Comment.Type = Prpc
	ifacePkg.Types["Jsinternal"] = iface
	ifacePkg.GlobalVar = map[string]*VarField{
		"JsinternalClient": {
			Name:     "JsinternalClient",
			Type:     iface,
			GoSource: iface.GoSource,
		},
	}

	restPkg := &Package{Types: map[string]Typer{}}
	restPkg.ModPath = "example.com/rest"
	rest := &Interface{
		InterfaceName: "Upload",
		GoSource:      &Gosourse{Pkg: restPkg},
	}
	rest.Comment.Type = Restrpc
	restPkg.Types["Upload"] = rest

	bizPkg := &Package{Structs: map[string]*Struct{}}
	bizPkg.ModPath = "example.com/app/biz"
	bizPkg.Name = "biz"
	biz := &Struct{
		StructName: "CourseBiz",
		GoSource:   &Gosourse{Pkg: bizPkg},
		Fields: []*Field{
			NewSimpleField(iface, "Client"),
		},
	}
	biz.Comment.AutoGen = true
	bizPkg.Structs["CourseBiz"] = biz
	bizPkg.SortedStructNames = []string{"CourseBiz"}

	im := &InitManager{project: &MainProject{
		Packages: map[string]*Package{
			ifacePkg.ModPath: ifacePkg,
			restPkg.ModPath:  restPkg,
			bizPkg.ModPath:   bizPkg,
		},
		SortedPacakgeNames: []string{bizPkg.ModPath},
	}}
	nodes, waiting := im.collect()

	// Both client interfaces are providers, and the auto struct is a DI node.
	var clientNode, restNode, bizNode *DependNode
	for _, node := range nodes {
		switch g := node.Generator.(type) {
		case *rpcClientGenerator:
			if g.iface == iface {
				clientNode = node
			}
			if g.iface == rest {
				restNode = node
			}
		case *Struct:
			bizNode = node
		}
	}
	if restNode == nil {
		t.Fatal("restrpc must be registered as a wire provider")
	}
	if clientNode == nil || bizNode == nil {
		t.Fatalf("client=%v biz=%v", clientNode, bizNode)
	}
	// CourseBiz.Client resolves to the prpc client and depends on that node.
	if got := waiting.getVariable(iface, "Client"); got != clientNode {
		t.Fatalf("interface lookup = %v, want the prpc client", got)
	}
	im.initParent(bizNode, waiting)
	if len(bizNode.Parent) != 1 || bizNode.Parent[0] != clientNode {
		t.Fatalf("CourseBiz.Client parent = %v", bizNode.Parent)
	}
	// A global without @gos auto is not an autofill target.
	im.autofillVars = im.collectAutofillVars()
	if len(im.autofillVars) != 0 {
		t.Fatalf("without auto, autofill = %#v", im.autofillVars)
	}
	// @gos auto selects JsinternalClient and marks its prpc client needed.
	ifacePkg.GlobalVar["JsinternalClient"].Comment.AutoFill = true
	im.autofillVars = im.collectAutofillVars()
	if len(im.autofillVars) != 1 || im.autofillVars[0].Name != "JsinternalClient" {
		t.Fatalf("autofill = %#v", im.autofillVars)
	}
	im.markNeededNodes(nodes, waiting)
	if !clientNode.Needed {
		t.Fatal("@gos auto on JsinternalClient must mark the prpc client needed")
	}
}
