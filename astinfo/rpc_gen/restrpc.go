package rpcgen

import (
	"fmt"
	"strings"
	"text/template"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
)

type RestrpcGen struct {
	baseGen
}

// NewRestrpcGen creates the restrpc client generator.
// It sets Name to restrpc, which GetName returns and ConstructExpr turns into restrpcClient.
func NewRestrpcGen() *RestrpcGen {
	return &RestrpcGen{baseGen: baseGen{Name: "restrpc"}}
}

func (r *RestrpcGen) Generate(class *astinfo.Interface, file *astinfo.GenedFile) error {
	if len(class.Methods) == 0 {
		return nil
	}
	var sb strings.Builder
	className := class.InterfaceName + "Struct"
	sb.WriteString("type " + className + " struct {\nclient restrpcClient\n}\n")
	file.AddBuilder(&sb)
	for _, method := range class.Methods {
		if err := r.genRpcClientCode(file, className, method); err != nil {
			return err
		}
	}
	return nil
}

func (r *RestrpcGen) genRpcClientCode(file *astinfo.GenedFile, structName string, method *astinfo.InterfaceField) error {
	const clientTemplate = `
func (receiver *{{.StructName}}) {{.MethodName}}(ctx context.Context, {{.Params}}) ({{.Results}}) {
	{{if .HasURLFunc}}path, err := receiver.{{.URLFunc}}({{.RequestArg}})
	if err != nil {
		return
	}
	err = receiver.client.SendRequest(ctx, "{{.HttpMethod}}", path, {{.BodyArg}}, {{.ResultArg}}){{else}}err = receiver.client.SendRequest(ctx, "{{.HttpMethod}}", {{.Url}}, {{.RequestArg}}, {{.ResultArg}}){{end}}
	return
}
`

	httpMethod := method.Comment.Method
	if httpMethod == "" {
		httpMethod = "POST"
	}

	data := struct {
		StructName string
		MethodName string
		Params     string
		Results    string
		RequestArg string
		ResultArg  string
		Url        string
		HttpMethod string
		HasURLFunc bool
		URLFunc    string
		BodyArg    string
	}{
		StructName: structName,
		MethodName: method.Name,
		Url:        method.Comment.Url,
		HttpMethod: httpMethod,
	}

	var args []string
	var params []string
	for i, l := 1, len(method.Params); i < l; i++ {
		param := method.Params[i]
		info := param.Name + " " + param.Type.RefName(file)
		params = append(params, info)
		args = append(args, param.Name)
	}
	data.Params = strings.Join(params, ",")

	if len(args) == 1 {
		data.RequestArg = args[0]
	} else if len(args) > 1 {
		data.RequestArg = "[]interface{}{" + strings.Join(args, ",") + "}"
	} else {
		data.RequestArg = "nil"
	}

	var results []string
	if len(method.Results) >= 2 {
		resultP0 := method.Results[0]
		results = append(results, "obj "+resultP0.Type.RefName(file))
		data.ResultArg = "&obj"
	} else {
		data.ResultArg = "nil"
	}
	results = append(results, "err error")
	data.Results = strings.Join(results, ",")

	query := httpMethod == "GET" || httpMethod == "HEAD"
	var request *astinfo.Field
	if len(args) == 1 {
		request = method.Params[1]
	}
	if len(args) > 1 && (query || strings.Contains(method.Comment.Url, "{")) {
		return fmt.Errorf("%s must take one request struct to bind its url", method.Name)
	}
	argType := ""
	if request != nil {
		argType = request.Type.RefName(file)
	}
	call, err := buildRestrpcURLCall(structName, method.Name, data.RequestArg, argType, method.Comment.Url, request, query)
	if err != nil {
		return err
	}
	if call != nil {
		data.HasURLFunc = true
		data.URLFunc = call.FuncName
		data.BodyArg = call.BodyArg
		if call.Strconv {
			file.GetImport(astbasic.SimplePackage("strconv", "strconv"))
		}
	}

	tpl, err := template.New("restrpcClient").Parse(clientTemplate)
	if err != nil {
		panic("Failed to parse restrpc client template: " + err.Error())
	}

	var sb strings.Builder
	if err := tpl.Execute(&sb, data); err != nil {
		panic("Failed to execute restrpc client template: " + err.Error())
	}

	file.GetImport(astbasic.SimplePackage("context", "context"))
	if call != nil {
		var helper strings.Builder
		helper.WriteString(call.Code)
		file.AddBuilder(&helper)
	}
	file.AddBuilder(&sb)
	return nil
}

var restrpcGenerated bool

func (r *RestrpcGen) GenerateCommon(file *astinfo.GenedFile) {
	if restrpcGenerated {
		return
	}
	GenRpcCommon()
	restrpcGenerated = true
	file.GetImport(astbasic.SimplePackage("bytes", "bytes"))
	file.GetImport(astbasic.SimplePackage("context", "context"))
	file.GetImport(astbasic.SimplePackage("encoding/json", "json"))
	file.GetImport(astbasic.SimplePackage("fmt", "fmt"))
	file.GetImport(astbasic.SimplePackage("io", "io"))
	file.GetImport(astbasic.SimplePackage("net/http", "http"))
	file.GetImport(astbasic.SimplePackage("net/url", "url"))
	file.GetImport(astbasic.SimplePackage("sort", "sort"))
	file.GetImport(astbasic.SimplePackage("strings", "strings"))
	var content strings.Builder
	content.WriteString(`
// RestError is the object returned by a restrpc call when HTTP status indicates failure.
type RestError struct {
	StatusCode int             "json:\"-\""
	Code       int             "json:\"code\""
	Message    string          "json:\"message\""
	ErrorText  string          "json:\"error\""
	Raw        json.RawMessage "json:\"-\""
}

func (e *RestError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.ErrorText != "" {
		return e.ErrorText
	}
	if len(e.Raw) > 0 {
		return string(e.Raw)
	}
	return fmt.Sprintf("http status %d", e.StatusCode)
}

func (e *RestError) GetErrorCode() int {
	if e.Code != 0 {
		return e.Code
	}
	return e.StatusCode
}

type restrpcClient struct {
	RestfulClient
}
` + genURLFunc + `
// SendRequest calls a RESTful method through RestfulClient.
// It logs the call, sets Content-Type on a JSON body, turns a non-2xx status into *RestError, and decodes a 2xx body into result. GET and HEAD send no body; the caller passes a path from genUrl.
func (client *restrpcClient) SendRequest(ctx context.Context, method, name string, parameter any, result any) error {
	var request io.Reader
	var raw []byte
	if method != http.MethodGet && method != http.MethodHead {
		var merr error
		raw, merr = client.marshalRequest(parameter)
		if merr != nil {
			return merr
		}
		if raw != nil {
			request = bytes.NewReader(raw)
		}
	}
	reqURL := client.Prefix + name
	client.rpcLogger.LogRequest(ctx, reqURL, string(raw))
	status, responseBody, err := client.Exchange(ctx, method, name, request, func(req *http.Request) {
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}
	})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		restErr := &RestError{
			StatusCode: status,
			Raw:        append(json.RawMessage(nil), responseBody...),
		}
		_ = json.Unmarshal(responseBody, restErr)
		client.rpcLogger.LogError(ctx, reqURL, restErr.Error())
		return restErr
	}
	if result != nil && len(responseBody) > 0 {
		if err := json.Unmarshal(responseBody, result); err != nil {
			client.rpcLogger.LogError(ctx, reqURL, err.Error())
			return err
		}
	}
	return nil
}
`)
	file.AddBuilder(&content)
}

// InitClientVariable no longer assigns a package global for restrpc.
// The client value is produced by ConstructExpr inside initVariable.
func (r *RestrpcGen) InitClientVariable(map[*astinfo.Interface]*astinfo.VarField, *astinfo.GenedFile) string {
	return ""
}
