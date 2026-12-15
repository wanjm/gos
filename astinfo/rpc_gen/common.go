package rpcgen

import (
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
)

// baseStruct is the shared identity of the prpc, srpc, and restrpc generators.
// Name is the client kind, and the generated client type is that name plus Client.
type baseStruct struct {
	Name string
}

// GetName returns the client kind stored in Name.
// Callers match it to @gos type=prpc, srpc, or restrpc.
func (b *baseStruct) GetName() string {
	return b.Name
}

// ConstructExpr builds the rpc client value for one interface.
// It assigns NameClient and, when header= names a function, sets RestfulClient.header to that function.
func (b *baseStruct) ConstructExpr(iface *astinfo.Interface, file *astinfo.GenedFile) string {
	impt := file.GetImport(&iface.GoSource.Pkg.PkgBasic)
	headerFunc, err := headerFuncExpr(iface.Comment.Header, impt.Name)
	if err != nil {
		fmt.Printf("%s on %s\n", err.Error(), iface.InterfaceName)
		os.Exit(1)
	}
	return b.constructExpr(iface, file, headerFunc)
}

// headerFuncExpr turns header= into a function value in the interface package.
// It returns an empty string when header is unset, and an error when the value is a call.
func headerFuncExpr(header, importName string) (string, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", nil
	}
	if strings.ContainsAny(header, "()") {
		return "", fmt.Errorf("header %s must be a function name, not a call", header)
	}
	return importName + "." + header, nil
}

// constructExpr builds &IfaceStruct{client: NameClient{...}}.
// headerFunc is written inside RestfulClient when the caller names a header function.
func (b *baseStruct) constructExpr(iface *astinfo.Interface, file *astinfo.GenedFile, headerFunc string) string {
	host := clientHostExpr(iface, file)
	header := ""
	if headerFunc != "" {
		header = "\n\t\t\theader: " + headerFunc + ","
	}
	return fmt.Sprintf(`&%sStruct{
		client: %sClient{
			RestfulClient: RestfulClient{
				Prefix: %s,
				rpcLogger: &rpclogger,%s
			},
		},
	}`, iface.InterfaceName, exportClientPrefix(b.Name), host, header)
}

// exportClientPrefix turns a client kind into the generated type prefix.
// prpc becomes Prpc, so the client type is PrpcClient.
func exportClientPrefix(name string) string {
	if name == "" {
		return name
	}
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}

var rpcCommonGenerated bool

// GenRpcCommon generates shared rpc infrastructure into rpc_common.gen.go.
// It writes the logger and RestfulClient.Exchange, which prpc, srpc, and restrpc call.
func GenRpcCommon() {
	if rpcCommonGenerated {
		return
	}
	rpcCommonGenerated = true

	file := astinfo.CreateGenedFile("rpc_common")
	file.GetImport(astbasic.SimplePackage("context", "context"))
	file.GetImport(astbasic.SimplePackage("encoding/json", "json"))
	file.GetImport(astbasic.SimplePackage("fmt", "fmt"))
	file.GetImport(astbasic.SimplePackage("io", "io"))
	file.GetImport(astbasic.SimplePackage("net/http", "http"))

	var content strings.Builder
	content.WriteString(`
type rpcLogger interface {
	LogRequest(ctx context.Context, url, request string)
	LogResponse(ctx context.Context, url, response string)
	LogError(ctx context.Context, url, err string)
}
type defaultRpcLogger struct{}

func (logger *defaultRpcLogger) LogRequest(_ context.Context, url, request string) {
	fmt.Printf("Request to '%s' content='%s'\n", url, request)
}
func (logger *defaultRpcLogger) LogResponse(_ context.Context, url, response string) {
	fmt.Printf("Response of '%s' content='%s'\n", url, response)
}

func (logger *defaultRpcLogger) LogError(_ context.Context, url, err string) {
	fmt.Printf("Error in '%s' err=%s\n", url, err)
}
`)
	content.WriteString(rpcLoggerVar(file))
	content.WriteString(`
// RestfulClient is the shared HTTP caller for prpc, srpc, and restrpc.
type RestfulClient struct {
	Prefix    string
	rpcLogger rpcLogger
	// header adds request headers for this client. prpc, srpc, and restrpc set the developer function named by header=.
	header func(context.Context) map[string]string
}

// marshalRequest JSON-encodes a non-nil request into bytes.
// A nil request returns nil bytes and a nil error.
func (client *RestfulClient) marshalRequest(request any) ([]byte, error) {
	if request == nil {
		return nil, nil
	}
	return json.Marshal(request)
}

// Exchange sends one HTTP call shared by prpc, srpc, and restrpc.
// It copies client headers and returns the status and body. A nil request sends no body. A non-2xx status is not an error. It sets the trace header when the context has a trace id. prepare runs after the request is built so the caller can set headers.
func (client *RestfulClient) Exchange(ctx context.Context, method, name string, request io.Reader, prepare func(*http.Request)) (int, []byte, error) {
	reqURL := client.Prefix + name
	req, err := http.NewRequestWithContext(ctx, method, reqURL, request)
	var resp *http.Response
	if err == nil {
		if prepare != nil {
			prepare(req)
		}
		if client.header != nil {
			for key, value := range client.header(ctx) {
				req.Header.Set(key, value)
			}
		}
		if v := ctx.Value(TraceIdNameInContext); v != nil {
			if tid, ok := v.(string); ok && tid != "" {
				req.Header.Set(TraceId, tid)
			}
		}
		resp, err = http.DefaultClient.Do(req)
	}
	if err != nil {
		client.rpcLogger.LogError(ctx, reqURL, err.Error())
		return 0, nil, err
	}
	responseBody, _ := io.ReadAll(resp.Body)
	client.rpcLogger.LogResponse(ctx, reqURL, string(responseBody))
	resp.Body.Close()
	return resp.StatusCode, responseBody, nil
}
`)
	file.AddBuilder(&content)
	file.Save()
}

// rpcLoggerVar declares the package-level logger wired clients take the address of.
// It uses the configured logger type, or defaultRpcLogger when none is configured.
func rpcLoggerVar(file *astinfo.GenedFile) string {
	cfg := astinfo.GlobalProject.Cfg.Generation
	if cfg.RpcLoggerKey == "" {
		return "\nvar rpclogger defaultRpcLogger\n"
	}
	impt := file.GetImport(astbasic.SimplePackage(cfg.RpcLoggerMod, "xx"))
	return fmt.Sprintf("\nvar rpclogger %s.%s\n", impt.Name, cfg.RpcLoggerKey)
}

// clientHostExpr returns the Prefix expression for an rpc client.
// A quoted host is copied as a string; a bare name is called in the interface package.
func clientHostExpr(iface *astinfo.Interface, file *astinfo.GenedFile) string {
	impt := file.GetImport(&iface.GoSource.Pkg.PkgBasic)
	host := iface.Comment.Host
	if !strings.HasPrefix(host, `"`) {
		host = impt.Name + "." + host
	}
	return host
}
