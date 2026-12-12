package basic

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
	"golang.org/x/mod/semver"
)

// OrderFieldCfg is one candidate default sort column for generated DAL List/GetLimitAll.
// Field is the DB column name; Direction is "ASC" or "DESC".
type OrderFieldCfg struct {
	Field     string
	Direction string
}

// GoClientCfg configures export of Go RPC client contracts.
// It writes annotated interfaces and their DTO closure into one target package.
type GoClientCfg struct {
	OutPath string // target directory; empty disables Go client export
	Package string // package clause used by the generated file
	Host    string // expression copied to the generated @gos host annotation
}

type Generation struct {
	// Version is the minimum gos version required by this project (e.g. "0.5.9").
	// Empty means no check. If greater than the running gos version, gos exits.
	Version       string
	TraceKey      string // 用于定义traceKy的结构体名字；用于context中记录traceId
	TraceKeyMod   string // 用于定义traceKy的结构体所在的包名；
	ResponseKey   string // 用于定义Response的结构体名字；用于context中记录一个http请求的Response String
	ResponseMod   string // 用于定义Response的结构体所在的包名；
	RpcLoggerKey  string // 用于定义RpcLogger的结构体名字; 用于打印rpc请求的日志
	RpcLoggerMod  string // 用于定义RpcLogger的结构体所在的包名；
	CommonMod     string // github.com/wanjm/common 的别名
	AutoGen       bool
	FlutterPath   string   // 自动生成前端的flutter路径
	JsPath        string   // 自动生成前端的javascript路径
	TsPath        string   // 自动生成前端的typescript路径
	Jsonv2        bool     // 是否使用jsonv2
	ParseProjects []string // Additional modPaths to parse (from go.mod require)
	// PermissionCheckFunc is the function called for @gos permission=... on servlets.
	// The annotation value is copied as extra arguments after gin.Context.
	// Signature: func(ctx context.Context, <copied permission args>) bool
	// true means allowed; false means the servlet returns PermissionDeniedCode.
	PermissionCheckFunc  string
	PermissionCheckMod   string // import path of PermissionCheckFunc
	PermissionDeniedCode int    // Response.Code when the check returns false; 0 uses the internal error code
	// DefaultOrders: priority list of default sort columns for MySQL DAL generation.
	// For each table, the first Field that exists on the entity is used.
	// If Direction is empty on index >= 1, index 0's Direction is reused.
	DefaultOrders []OrderFieldCfg
	GoClient      GoClientCfg
}
type Config struct {
	InitMain   string // 改为字符串类型，存储模块名称
	Generation Generation
	SwaggerCfg SwaggerCfg
	DBConfig   []*DBConfig //配置链接的数据库信息
}

type DBConfig struct {
	DSN       string
	DBName    string         //用于生成dal中的db变量名；
	DBType    string         // 数据库类型，mysql或mongo
	DbGenCfgs []*TableGenCfg // 数据库中表的记录；
}

// TableCfg 单个表的生成配置
// Name:     表名或集合名
// Arrays:   需要为实体集合生成返回数组的方法对应字段列表，例如 ["id"]
// Maps:     需要为实体集合生成返回 Map 的方法对应字段列表，例如 ["id"]
// Sets:     需要为实体集合生成去重集合的方法对应字段列表，例如 ["id"]
// RecordIds: 在 mongo 中用于抽样文档生成结构体的记录 id 列表
type TableCfg struct {
	Name      string   // table name (DB table/collection name)
	Arrays    []string // DB column names; generate Get<Field>List
	Maps      []string // DB column names; generate GetMapBy<Field>
	Sets      []string // DB column names; generate Get<Field>Set
	RecordIds []string // for Mongo: sample document ObjectID hex strings
}

type TableGenCfg struct {
	Tables     []TableCfg // 表配置列表，替代原来的 TableNames/RecordIds
	OutPath    string
	ModulePath string
	DBName     string //从DBConfig中复制，无需填写
}

type SwaggerCfg struct {
	ProjectId     int    // 项目id
	ServletFolder int    // 生成的servlet文件夹
	SchemaFolder  int    // 生成的schema文件夹
	UrlPrefix     string // url前缀, 正式环境和本地的路径不一样
	Token         string
	JsonName      string
	ExcludePaths  []string // 全局排除的 servlet url，支持 /health/* 前缀通配
}

var Cfg Config

func (config *Config) Load() {
	buf, err := os.ReadFile("project.public.toml")
	if err == nil {
		_, err = toml.Decode(string(buf), config)
		if err != nil {
			panic(err)
		}
	}
	buf, err = os.ReadFile("project.private.toml")
	if err == nil {
		_, err = toml.Decode(string(buf), config)
		if err != nil {
			panic(err)
		}
	}
	generation := &config.Generation
	if generation.CommonMod == "" {
		generation.CommonMod = "github.com/wanjm/common"
	}
	if generation.TraceKey != "" && generation.TraceKeyMod == "" {
		generation.TraceKeyMod = "github.com/wanjm/common/trace"
	}
	if generation.ResponseKey != "" && generation.ResponseMod == "" {
		generation.ResponseMod = "github.com/wanjm/common/response"
	}
	if len(generation.DefaultOrders) == 0 {
		generation.DefaultOrders = []OrderFieldCfg{
			{Field: "create_time", Direction: "DESC"},
			{Field: "id", Direction: "DESC"},
		}
	}
}

// CheckMinVersion exits if Generation.Version is set and newer than the running gos version.
func (config *Config) CheckMinVersion(current string) {
	required := strings.TrimSpace(config.Generation.Version)
	if required == "" {
		return
	}
	req := toSemver(required)
	cur := toSemver(current)
	if !semver.IsValid(req) {
		fmt.Printf("invalid Generation.Version %q in project config; use X.Y.Z\n", required)
		os.Exit(1)
	}
	if !semver.IsValid(cur) {
		fmt.Printf("invalid gos version %q\n", current)
		os.Exit(1)
	}
	if semver.Compare(req, cur) > 0 {
		fmt.Printf("project requires gos %s, but current is %s; please update gos to the latest version\n", required, current)
		os.Exit(1)
	}
}

func toSemver(v string) string {
	v = strings.TrimSpace(v)
	if v != "" && v[0] != 'v' && v[0] != 'V' {
		return "v" + v
	}
	if strings.HasPrefix(v, "V") {
		return "v" + v[1:]
	}
	return v
}
