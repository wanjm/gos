package rpcgen

import (
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"text/template"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
)

type SrpcGen struct {
	baseGen
}

// NewSrpcGen creates the srpc client generator.
// It sets Name to srpc, which GetName returns and ConstructExpr turns into srpcClient.
func NewSrpcGen() *SrpcGen {
	//此处的Name需要跟后面的srpcClient一致,注意
	return &SrpcGen{baseGen: baseGen{Name: "srpc"}}
}

func (srpc *SrpcGen) Generate(class *astinfo.Interface, file *astinfo.GenedFile) error {
	var sb strings.Builder
	className := class.InterfaceName + "Struct"
	sb.WriteString("type " + className + " struct {\nclient srpcClient\n}\n")
	file.AddBuilder(&sb)
	for _, method := range class.Methods {
		srpc.genRpcClientCode(file, className, method)
	}
	srpc.genWithPrefix(file, class, className)
	return nil
}

// genWithPrefix 为 SRPC 客户端生成 WithPrefix。
// 它写入一个复制 logger 与 header、改写 Prefix 的方法。
func (srpc *SrpcGen) genWithPrefix(file *astinfo.GenedFile, class *astinfo.Interface, structName string) {
	const withPrefixTemplate = `
// WithPrefix 返回指向 prefix 的同接口客户端。
// 它复制 logger 和 header，并改写 Prefix，不修改原客户端。
func (receiver *{{.StructName}}) WithPrefix(prefix string) {{.IfaceType}} {
	cloned := *receiver
	cloned.client.Prefix = prefix
	return &cloned
}
`
	data := struct {
		StructName string
		IfaceType  string
	}{
		StructName: structName,
		IfaceType:  class.RefName(file),
	}
	tpl, err := template.New("srpcWithPrefix").Parse(withPrefixTemplate)
	if err != nil {
		panic("Failed to parse srpc WithPrefix template: " + err.Error())
	}
	var sb strings.Builder
	if err := tpl.Execute(&sb, data); err != nil {
		panic("Failed to execute srpc WithPrefix template: " + err.Error())
	}
	file.AddBuilder(&sb)
}

func (srpc *SrpcGen) genRpcClientCode(file *astinfo.GenedFile, structName string, method *astinfo.InterfaceField) {
	const clientTemplate = `
func (receiver *{{.StructName}}) {{.MethodName}}(ctx context.Context, {{.Params}}) ({{.Results}}) {
	err = receiver.client.SendRequest(ctx, {{.Url}}, {{.RequestArg}}, {{.ResultArg}})
	return
}
`

	data := struct {
		StructName string
		MethodName string
		Params     string
		Results    string
		RequestArg string
		ResultArg  string
		Url        string
	}{
		StructName: structName,
		MethodName: method.Name,
		Url:        method.Comment.Url,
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
		data.ResultArg = "&struct{}{}"
	}
	results = append(results, "err error")
	data.Results = strings.Join(results, ",")

	tpl, err := template.New("srpcClient").Parse(clientTemplate)
	if err != nil {
		panic("Failed to parse srpc client template: " + err.Error())
	}

	var sb strings.Builder
	if err := tpl.Execute(&sb, data); err != nil {
		panic("Failed to execute srpc client template: " + err.Error())
	}

	file.GetImport(astbasic.SimplePackage("context", "context"))
	file.AddBuilder(&sb)
}

var srpcGenerated bool

func (srpc *SrpcGen) GenerateCommon(file *astinfo.GenedFile) {
	if srpcGenerated {
		return
	}
	GenRpcCommon()
	srpcGenerated = true
	file.GetImport(astbasic.SimplePackage("bytes", "bytes"))
	file.GetImport(astbasic.SimplePackage("encoding/json", "json"))
	file.GetImport(astbasic.SimplePackage("context", "context"))
	file.GetImport(astbasic.SimplePackage("net/http", "http"))
	var content strings.Builder
	content.WriteString(`
// SrpcError is the JSON body of an srpc call.
// A non-zero Code is returned directly as the call error.
type SrpcError struct {
	Code    int    "json:\"code\""
	Message string "json:\"msg\""
	Object  any    "json:\"obj\""
}

// Error returns the srpc failure text.
// It reads msg from the response.
func (e SrpcError) Error() string {
	return e.Message
}

// GetErrorCode returns the srpc business code.
// It reads code from the response.
func (e SrpcError) GetErrorCode() int {
	return e.Code
}

type srpcClient struct {
	RestfulClient
}

// SendRequest calls a servlet-style method through RestfulClient.
// It posts the request object, logs the JSON body, sets Content-Type, and decodes {code,msg,obj} from the body for any HTTP status.
func (client *srpcClient) SendRequest(ctx context.Context, name string, parameter any, result any) error {
	reqURL := client.Prefix + name
	raw, err := client.marshalRequest(parameter)
	if err != nil {
		client.rpcLogger.LogError(ctx, reqURL, err.Error())
		return err
	}
	client.rpcLogger.LogRequest(ctx, reqURL, string(raw))
	_, responseBody, err := client.Exchange(ctx, "POST", name, bytes.NewReader(raw), func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
	})
	if err != nil {
		return err
	}
	var res SrpcError
	res.Object = result
	dec := json.NewDecoder(bytes.NewReader(responseBody))
	_ = dec.Decode(&res)
	if res.Code != 0 {
		return res
	}
	return nil
}
`)
	file.AddBuilder(&content)
}

// InitClientVariable assigns srpc WithPrefix globals when they are declared.
// The client value itself is produced by ConstructExpr inside initVariable.
func (srpc *SrpcGen) InitClientVariable(rpcClientVar map[*astinfo.Interface]*astinfo.VarField, file *astinfo.GenedFile) string {
	rpcClientTpl := `
func initSrpcClient() {
	{{range .RpcFields}}
	{{.ImportName}}.{{.FieldName}}WithPrefix = func(prefix string) {{.ImportName}}.{{.TypeName}} {
		return &{{.TypeName}}Struct{
			client: srpcClient{
				RestfulClient: RestfulClient{
					Prefix: prefix,
					rpcLogger: &rpclogger,{{.Header}}
				},
			},
		}
	}
	{{end}}
}
	`
	type RpcFieldData struct {
		ImportName string
		FieldName  string
		TypeName   string
		Header     string
	}

	var fields []RpcFieldData
	for iface, field := range rpcClientVar {
		if iface.GoSource.Pkg.GlobalVar[field.Name+"WithPrefix"] == nil {
			continue
		}
		impt := file.GetImport(&iface.GoSource.Pkg.PkgBasic)
		headerFunc, err := headerFuncExpr(iface.Comment.Header, impt.Name)
		if err != nil {
			fmt.Printf("%s on %s\n", err.Error(), iface.InterfaceName)
			os.Exit(1)
		}
		header := ""
		if headerFunc != "" {
			header = "\n\t\t\t\t\theader: " + headerFunc + ","
		}
		fields = append(fields, RpcFieldData{
			ImportName: impt.Name,
			FieldName:  field.Name,
			TypeName:   iface.InterfaceName,
			Header:     header,
		})
	}
	if len(fields) == 0 {
		return ""
	}
	sort.Slice(fields, func(i, j int) bool {
		if fields[i].ImportName != fields[j].ImportName {
			return fields[i].ImportName < fields[j].ImportName
		}
		return fields[i].FieldName < fields[j].FieldName
	})

	tpl, err := template.New("srpcClientInit").Parse(rpcClientTpl)
	if err != nil {
		log.Fatalf("Failed to parse srpc client template: %v", err)
	}

	var content strings.Builder
	if err := tpl.Execute(&content, struct {
		RpcFields []RpcFieldData
	}{RpcFields: fields}); err != nil {
		log.Fatalf("Failed to execute srpc client template: %v", err)
	}

	file.AddBuilder(&content)
	return "initSrpcClient"
}
