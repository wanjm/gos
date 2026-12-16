package rpcgen

import "testing"

func TestPrpcHeaderExpr(t *testing.T) {
	got, err := headerFuncExpr("InitHeader", "prpc")
	if err != nil {
		t.Fatal(err)
	}
	if got != "prpc.InitHeader" {
		t.Fatalf("got %s", got)
	}

	got, err = headerFuncExpr("", "prpc")
	if err != nil || got != "" {
		t.Fatalf("empty header: got %q err %v", got, err)
	}

	if _, err = headerFuncExpr("InitHeader()", "prpc"); err == nil {
		t.Fatal("a call expression should be rejected")
	}
}
