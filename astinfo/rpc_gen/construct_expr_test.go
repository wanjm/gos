package rpcgen

import (
	"strings"
	"testing"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
)

func TestPrpcConstructExpr(t *testing.T) {
	pkg := &astinfo.Package{}
	pkg.Name = "prpc"
	pkg.ModPath = "example.com/prpc"
	iface := &astinfo.Interface{
		InterfaceName: "Jsinternal",
		GoSource:      &astinfo.Gosourse{Pkg: pkg},
	}
	iface.Comment.Host = "GetHost()"
	iface.Comment.Header = "InitHeader"
	file := astbasic.CreateGenedFile("wire")
	got := NewPrpcGen().ConstructExpr(iface, file)
	if !strings.Contains(got, "&JsinternalStruct{") {
		t.Fatalf("missing struct literal: %s", got)
	}
	if !strings.Contains(got, "Prefix: prpc.GetHost()") {
		t.Fatalf("missing host: %s", got)
	}
	if !strings.Contains(got, "header: prpc.InitHeader") {
		t.Fatalf("missing header: %s", got)
	}
	if !strings.Contains(got, "rpcLogger: &rpclogger") {
		t.Fatalf("missing logger: %s", got)
	}
}

func TestSrpcAndRestrpcConstructExprIncludeHeader(t *testing.T) {
	pkg := &astinfo.Package{}
	pkg.Name = "rpc"
	pkg.ModPath = "example.com/rpc"
	iface := &astinfo.Interface{
		InterfaceName: "BookClient",
		GoSource:      &astinfo.Gosourse{Pkg: pkg},
	}
	iface.Comment.Host = `"http://book"`
	iface.Comment.Header = "InitHeader"
	file := astbasic.CreateGenedFile("wire")

	for _, gen := range []interface {
		ConstructExpr(*astinfo.Interface, *astinfo.GenedFile) string
	}{NewSrpcGen(), NewRestrpcGen()} {
		got := gen.ConstructExpr(iface, file)
		if !strings.Contains(got, "header: rpc.InitHeader") {
			t.Fatalf("missing header: %s", got)
		}
	}
}

func TestSrpcConstructExprUsesHostCall(t *testing.T) {
	pkg := &astinfo.Package{}
	pkg.Name = "rpc"
	pkg.ModPath = "example.com/rpc"
	iface := &astinfo.Interface{
		InterfaceName: "LiveclassGo",
		GoSource:      &astinfo.Gosourse{Pkg: pkg},
	}
	iface.Comment.Host = `"http://live"`
	file := astbasic.CreateGenedFile("wire")
	got := NewSrpcGen().ConstructExpr(iface, file)
	if !strings.Contains(got, "client: SrpcClient{") {
		t.Fatalf("missing client type: %s", got)
	}
	if !strings.Contains(got, "Prefix: \"http://live\"") {
		t.Fatalf("quoted host should be copied: %s", got)
	}
}
