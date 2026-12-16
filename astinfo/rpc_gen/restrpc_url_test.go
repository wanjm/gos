package rpcgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wanjm/gos/astinfo"
)

func TestRenderRestrpcURLBindsPathAndQuery(t *testing.T) {
	st := &astinfo.Struct{StructName: "AiExamGetRequest"}
	st.Fields = []*astinfo.Field{
		field("TaskID", astinfo.GetRawType("string"), "taskID"),
		field("Status", astinfo.GetRawType("string"), "status,omitempty"),
		field("Trace", astinfo.GetRawType("string"), "-"),
		field("Page", astinfo.GetRawType("int"), "page"),
	}
	code, usesStrconv, err := renderRestrpcURL("JishuStruct", "getAiExamURL", "req", "*AiExamGetRequest", `"/agent/api/ai_exam/{taskID}"`, st, []string{"taskID"}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !usesStrconv {
		t.Fatal("page needs strconv")
	}
	for _, part := range []string{
		`"taskID": req.TaskID`,
		`req.Status != ""`,
		`query.Set("status", req.Status)`,
		`query.Set("page", strconv.FormatInt(int64(req.Page), 10))`,
		`genUrl("/agent/api/ai_exam/{taskID}", path, query)`,
	} {
		if !strings.Contains(code, part) {
			t.Fatalf("missing %s\n%s", part, code)
		}
	}
	if strings.Contains(code, "Trace") || strings.Contains(code, "req.TaskID") && strings.Contains(code, `query.Set("taskID"`) {
		t.Fatalf("path or skipped field leaked into query\n%s", code)
	}
}

func TestRestrpcPathNamesRejectsMalformed(t *testing.T) {
	if _, err := restrpcPathNames("/order/{id-name}"); err == nil {
		t.Fatal("malformed placeholder should fail")
	}
}

func TestGenURL(t *testing.T) {
	dir := t.TempDir()
	mod := "module example.com/genurl\n\ngo 1.24\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "package genurl\n\nimport (\n\t\"fmt\"\n\t\"net/url\"\n\t\"sort\"\n\t\"strings\"\n)\n" + genURLFunc
	if err := os.WriteFile(filepath.Join(dir, "url.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	testSrc := `package genurl

import (
	"net/url"
	"testing"
)

func TestGen(t *testing.T) {
	got, err := genUrl("/agent/api/ai_exam/{taskID}", map[string]string{"taskID": "a/b"}, url.Values{"status": {"ok"}})
	if err != nil || got != "/agent/api/ai_exam/a%2Fb?status=ok" {
		t.Fatalf("%s %v", got, err)
	}
	if _, err = genUrl("/x/{id}", map[string]string{"id": ""}, nil); err == nil {
		t.Fatal("empty path value")
	}
	if _, err = genUrl("/x/{id}", nil, nil); err == nil {
		t.Fatal("missing path value")
	}
	got, err = genUrl("/x/{id}?a=1", map[string]string{"id": "1"}, url.Values{"b": {"2"}})
	if err != nil || got != "/x/1?a=1&b=2" {
		t.Fatalf("%s %v", got, err)
	}
	got, err = genUrl("/{idExtra}/{id}", map[string]string{"id": "1", "idExtra": "2"}, nil)
	if err != nil || got != "/2/1" {
		t.Fatalf("%s %v", got, err)
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "url_test.go"), []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func field(name string, typ astinfo.Typer, jsonTag string) *astinfo.Field {
	return &astinfo.Field{
		FieldBasic: astinfo.FieldBasic{Name: name, Type: typ},
		Tags:       map[string]string{"json": jsonTag},
	}
}
