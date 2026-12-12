package rpcgen

import (
	"fmt"
	"strings"
	"text/template"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
)

type RestrpcGen struct {
}

func (r *RestrpcGen) GetName() string {
	return "restrpc"
}

func (r *RestrpcGen) Generate(class *astinfo.Interface, file *astinfo.GenedFile) error {
	if len(class.Methods) == 0 {
		return nil
	}
	var sb strings.Builder
	className := class.InterfaceName + "Struct"
	sb.WriteString("type " + className + " struct {\nclient RestrpcClient\n}\n")
	file.AddBuilder(&sb)
	for _, method := range class.Methods {
		r.genRpcClientCode(file, className, method)
	}
	return nil
}

func (r *RestrpcGen) genRpcClientCode(file *astinfo.GenedFile, structName string, method *astinfo.InterfaceField) {
	const clientTemplate = `
func (receiver *{{.StructName}}) {{.MethodName}}(ctx context.Context, {{.Params}}) ({{.Results}}) {
	{{if .UsesQuery}}path, err := receiver.client.calcUrl(ctx, {{.Url}}, {{.RequestArg}})
	if err != nil {
		return
	}
	err = receiver.client.SendRequest(ctx, "{{.HttpMethod}}", path, nil, {{.ResultArg}}){{else}}err = receiver.client.SendRequest(ctx, "{{.HttpMethod}}", {{.Url}}, {{.RequestArg}}, {{.ResultArg}}){{end}}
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
		UsesQuery  bool
	}{
		StructName: structName,
		MethodName: method.Name,
		Url:        method.Comment.Url,
		HttpMethod: httpMethod,
		UsesQuery:  httpMethod == "GET" || httpMethod == "HEAD",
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

	tpl, err := template.New("restrpcClient").Parse(clientTemplate)
	if err != nil {
		panic("Failed to parse restrpc client template: " + err.Error())
	}

	var sb strings.Builder
	if err := tpl.Execute(&sb, data); err != nil {
		panic("Failed to execute restrpc client template: " + err.Error())
	}

	file.GetImport(astbasic.SimplePackage("context", "context"))
	file.AddBuilder(&sb)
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

type RestrpcClient struct {
	RestfulClient
}

// calcUrl appends parameter fields to the restrpc path as a query string.
// A nil parameter returns name unchanged.
func (client *RestrpcClient) calcUrl(ctx context.Context, name string, parameter any) (string, error) {
	path := name
	if parameter != nil {
		query, qerr := restrpcEncodeQuery(parameter)
		if qerr != nil {
			client.rpcLogger.LogError(ctx, client.Prefix+name, qerr.Error())
			return "", qerr
		}
		if query != "" {
			if strings.Contains(client.Prefix+name, "?") {
				path = name + "&" + query
			} else {
				path = name + "?" + query
			}
		}
	}
	return path, nil
}

// SendRequest calls a RESTful method through RestfulClient.
// It turns a non-2xx status into *RestError and decodes a 2xx body into result. GET and HEAD send no body; the caller passes a path from calcUrl.
func (client *RestrpcClient) SendRequest(ctx context.Context, method, name string, parameter any, result any) error {
	var request io.Reader
	if method != http.MethodGet && method != http.MethodHead {
		raw, merr := client.marshalRequest(parameter)
		if merr != nil {
			return merr
		}
		if raw != nil {
			request = bytes.NewReader(raw)
		}
	}
	status, responseBody, err := client.Exchange(ctx, method, name, request, nil)
	if err != nil {
		return err
	}
	reqURL := client.Prefix + name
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

func restrpcEncodeQuery(parameter any) (string, error) {
	content, err := json.Marshal(parameter)
	if err != nil {
		return "", err
	}
	var m map[string]any
	if err := json.Unmarshal(content, &m); err != nil {
		return "", err
	}
	values := url.Values{}
	for k, v := range m {
		if v == nil {
			continue
		}
		values.Set(k, fmt.Sprint(v))
	}
	return values.Encode(), nil
}
`)
	file.AddBuilder(&content)
}

// ConstructExpr builds the restrpc client value for one interface.
// It returns &NameStruct{...} for assignment to the interface variable.
func (r *RestrpcGen) ConstructExpr(iface *astinfo.Interface, file *astinfo.GenedFile) string {
	host := clientHostExpr(iface, file)
	return fmt.Sprintf(`&%sStruct{
		client: RestrpcClient{
			RestfulClient: RestfulClient{
				Prefix: %s,
				rpcLogger: &rpclogger,
			},
		},
	}`, iface.InterfaceName, host)
}

// InitClientVariable no longer assigns a package global for restrpc.
// The client value is produced by ConstructExpr inside initVariable.
func (r *RestrpcGen) InitClientVariable(map[*astinfo.Interface]*astinfo.VarField, *astinfo.GenedFile) string {
	return ""
}
