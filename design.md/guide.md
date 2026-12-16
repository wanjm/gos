# gos 使用指南

## 1. 简介

`gos` 用一系列注解生成重复胶水代码，打通前后端联动，让开发者把精力放在业务上。

典型 HTTP 链路里，后端要做注册、路由、反序列化、校验、拦截、调用、序列化；前端要做请求序列化、发请求、解析响应；两边还要对齐 URL、参数格式、返回值与语义。这些对接成本由 `gos` 承担。

---

## 2. 能力概览（我们有什么）

| 类别 | 能力 |
|------|------|
| HTTP / 路由 | URL 绑定、Swagger、filter 绑定（URL / 定义） |
| 数据层 | entity 自动生成（含注释）、列名生成、常用 DAL、MySQL/Mongo 查询差异屏蔽（`Eq` / `Ne` / `In` / `NotIn` / `Gt` / `Gte` / `Lt` / `Lte` / `Exist`） |
| 映射与集合 | entity → schema（`FromEntity`）、list / map / set 辅助方法 |
| 依赖注入 | 变量生成、自动注入、依赖识别与排序、同类型多对象注入 |
| RPC | 内部 RPC（prpc / srpc / restrpc）定义与调用 |
| 前端联动 | 结构体、API 接口与调用函数、常量、table 生成（含注释） |

**gos 覆盖的三块工作：**

1. 后端服务注解与生成（路由、filter、注入、RPC）
2. 数据库代码自动生成（entity + DAL）
3. 前端代码生成（结构体、API、常量、table）

---

## 3. 详细用法

### 3.1 注解 key 一览

| key | 含义 |
|-----|------|
| `url` | 服务路径 |
| `title` | 服务标题 |
| `auto` | DI：修饰 struct 则生成注入对象；修饰全局 var 则从 DI 赋值（见 [auto](#32-auto)） |
| `group` | 服务所属群组；修饰 struct 与 filter |
| `tblName` | entity 的表名 |
| `dbVariable` | entity 的 DB 变量；DAL 连接驱动接入点 |
| `entity` | schema 上声明目标实体类型名（同包或可解析），用于生成 `FromEntity` 等；取值为 Go 类型名字符串 |
| `arrays` | 逗号分隔的 **DB 列名**（非结构体字段名；与 `DbColumnName` / gorm column 对齐）。在 `XxxList` 上为每列生成 `Get<Field>List() []T` |
| `maps` | 逗号分隔的 DB 列名。在 `XxxList` 上为每列生成 `GetMapBy<Field>() map[T]*Entity` |
| `sets` | 逗号分隔的 DB 列名。在 `XxxList` 上为每列生成 `Get<Field>Set() []T`，按首次出现顺序返回去重后的列值。列类型必须可作 map key。见 [technical.md](technical.md) |
| `host` | prpc / srpc / restrpc 客户端：获取 host 的地址函数 |
| `type` | 类型（见 [type](#33-type)） |
| `method` | HTTP method（servlet / restrpc） |
| `filters` | 过滤器函数名（逗号分隔） |
| `permission` | servlet 权限检测参数；原样复制到配置的检测函数调用中（见 [permission](#permission)） |
| `header` | function 支持 `header="X-AppId:appId,..."`；结构体变量也可声明 header。prpc / srpc / restrpc interface 上 `header=函数名` 指向开发者实现的请求头函数（见 [rpc header](#362-rpc-header)） |
| `swagger` | `swagger=false` 时不生成 OpenAPI；可用于 struct 或 method |
| `folder` | Apifox 目录。Swagger 2.0 写入接口 `tags` 第一项，并写 `x-apifox-folder`；`/` 表示多级目录。方法上的值覆盖 struct 上的值；缺省则不写。有该字段时，导入会更新已有接口的目录 |
| `enum` | 加在 const 后，表示一组取值，会编译为前端 enum |
| `dispalyWord` | const 每个常量的前端显示值；缺省用变量后注释 |
| `displayKey` | const 前端多语言 key；默认用名字 |

### 3.2 auto

裸 key（无取值）。含义由修饰目标决定：

1. 修饰 **struct**：自动生成对象供注入（原 `autogen`）
2. 修饰全局 **var**：在 `initVariable` 末尾将该类型对应的 initiator / `auto` struct / prpc·srpc 客户端赋给该变量（供 filter 等无法注入的场景）

#### deprecated（保留到下一个大版本，之后删除）

1. `autogen` — 等价于 struct 上的 `auto`

### 3.3 type

表示 struct / method / function 的类型：

| type | 说明 |
|------|------|
| `servlet` | 伯索格式的返回，obj，error {code:0, messasge:, obj} |
| `restful` | 返回值就直接返回到http报文中 |
| `prpc` | struct = prpc 服务端；interface = prpc 客户端 |
| `srpc` | 客户端调用对端 servlet 风格接口：POST JSON，响应 `{code,msg,obj}` |
| `restrpc` | 客户端调用对端 RESTful 接口：JSON 请求，HTTP status 表示成败 |
| `filter` | filter 函数 |
| `initiator` | 初始化函数，返回值供依赖注入 |

### 3.4 method

供 servlet / restrpc 使用：`GET` / `POST` / `PUT` / `DELETE` / `PATCH`。

### 3.5 filters

逗号分隔的函数名（即 filter 函数名）。系统从 filter 集合中查找并绑定。

`type=filter` 的 `group` 必须与服务 group 相同（`type=prpc` 默认 group 为 `prpc`）。`url=""` 的 filter 挂到该 server 的全局 gin middleware；非空 `url` 按路径包含关系绑到匹配路由。servlet 失败时返回 `{code,message}`；prpc 失败时返回 `{c,o}`。

#### permission

servlet 方法可加 `permission=<args>`。生成代码在 bind/validate 之后、业务方法之前调用 `Generation.PermissionCheckFunc`（包路径 `PermissionCheckMod`），把 annotation 的值接到 `c` 后面。检测函数返回 **bool**（true 有权限，false 无权限）。false 时 servlet 返回 `PermissionDeniedCode`（未配置则用内部错误码）和 `"no permission"`。

数字字面量原样复制；`pkg.Ident` 必须是**已解析包中的导出 const**（servlet 源文件不必 import，因为名字写在注释里）。gos 在 `servlet.gen.go` 中 import 该包，以便 IDE Find References 能定位到生成调用。type / var / func / 未导出 const 不匹配。

```toml
PermissionCheckFunc = "CheckPermission"
PermissionCheckMod = "gitlab.plaso.cn/nt/nt-common/filter"
PermissionDeniedCode = 11
```

```go
// @gos url="/user/tk/write/admin/create"; permission=user_permission.PermissionGroupUser,user_permission.PermissionTypeCreateAdmin;
```

生成：

```go
if !filter.CheckPermission(c, user_permission.PermissionGroupUser, user_permission.PermissionTypeCreateAdmin) {
    servletJson(c, 200, Response{Code: 11, Message: "no permission"})
    return
}
```

检测函数签名为 `func(ctx context.Context, <copied args>) bool`（传入的是 `*gin.Context`）。未配置 Func/Mod、找不到导出 const、或同名包不唯一且都声明了该 const 时 gos 退出。未加包前缀的 ident 不支持（会落在 `gen` 包）。

### 3.6 prpc / srpc / restrpc 客户端注入

`type=prpc`、`type=srpc` 或 `type=restrpc` 的 interface 会生成 `XxxStruct`，并作为该 interface 的 DI 实例，在 `initVariable` 里构造。生成不再依赖包级变量。

1. interface：`type=prpc`、`type=srpc` 或 `type=restrpc`；`host` 为 base URL 字面量，或同包内返回 host 的函数调用
2. srpc 每个方法：`url` 为相对路径（拼到 `host` 后）；签名 `(ctx, req) (resp, error)`。三种客户端的请求头见 [rpc header](#362-rpc-header)
3. 其它 struct 的**导出字段**类型是该 interface 时，自动注入这个客户端
4. 包级变量要拿到同一实例时，在 var 上加 `// @gos auto`。没有 `auto` 的全局变量不会被赋值

```go
func GetBookHost() string {
	return "http://book.internal"
}

// @gos type=srpc; host=GetBookHost()
type BookClient interface {
	// @gos url="/book/get"
	GetBook(ctx context.Context, req *GetBookRequest) (*GetBookResponse, error)

	// @gos url="/book/list"
	ListBook(ctx context.Context, req *ListBookRequest) (*ListBookResponse, error)
}

// @gos auto
type BookBiz struct {
	Book BookClient
}

func (b *BookBiz) Load(ctx context.Context, id int64) (*GetBookResponse, error) {
	return b.Book.GetBook(ctx, &GetBookRequest{Id: id})
}

// @gos auto
var BookSvc BookClient
```

prpc、restrpc interface 的注入方式相同：导出字段自动注入；包级变量只在带 `// @gos auto` 时被赋值。

同一 srpc interface 要打多个 host 时，再声明工厂变量。变量名必须是「该 interface 某个全局变量名 + `WithPrefix`」。gos 在 `initSrpcClient` 里给这个函数赋值；每次调用返回新客户端。作为名字前缀的那个全局变量本身，只在有 `// @gos auto` 时被赋值。

```go
var BookSvc BookClient
var BookSvcWithPrefix func(prefix string) BookClient

resp, err := BookSvcWithPrefix("http://book-dev").GetBook(ctx, req)
```

### 3.6.1 共用 HTTP

prpc、srpc、restrpc 的请求都经过 `gen/rpc_common.gen.go` 里的 `RestfulClient.Exchange`。它发出 HTTP 并返回 status 和 body，不把非 2xx 当成错误。

- context 里有 trace id 时，`Exchange` 写入 trace 头。
- prpc、srpc 对任何 status 都按原来的包络解码：prpc 是 `{c,o}`，srpc 是 `{code,msg,obj}`。
- 只有 restrpc 把非 2xx 转成 `*RestError`。
- prpc、srpc、restrpc interface 写了 `header` 时，`Exchange` 会在发请求前写入返回的头。

### 3.6.2 rpc header

`header` 写在 prpc、srpc 或 restrpc interface 上，取值是同包函数名，不带调用括号。函数由开发者实现，`gen` 只在每次请求前调用它，并把返回值写成 HTTP 头。签名是 `func(ctx context.Context) map[string]string`。map 的 key 是头名，value 是头值。

可以写死：

```go
func InitHeader(ctx context.Context) map[string]string {
	return map[string]string{"X-App": "yxt"}
}
```

也可以先调别的接口再组装：

```go
func InitHeader(ctx context.Context) map[string]string {
	token, err := TokenSvc.GetToken(ctx)
	if err != nil || token == nil {
		return nil
	}
	return map[string]string{"access-token": token.AccessToken}
}
```

```go
// @gos type=prpc; host=GetHost(); header=InitHeader
// srpc 与 restrpc 同样写 header=InitHeader
type Jsinternal interface {
	// @gos url="/token/getDetail"
	GetTokenDetail(ctx context.Context, tokenStr string) (*info.TokenUser, error)
}
```

`host=GetHost()` 会在初始化时调用。`header=InitHeader` 传入函数本身，每次请求再调用。函数不存在时，生成代码无法通过编译。

### 3.7 restrpc

注入方式与 [prpc / srpc](#36-prpc--srpc--restrpc-客户端注入) 相同：导出字段自动注入，包级变量需要 `// @gos auto`。

与 srpc 的差异：

1. 使用 HTTP method（默认 `POST`；可写 `method=GET|POST|PUT|DELETE|PATCH`）
2. 成功：HTTP 2xx，响应体直接反序列化为返回对象
3. 失败：HTTP 非 2xx，将响应体反序列化为 `*RestError` 并作为 `error` 返回；网络/编解码等本地失败则返回本地 `error`
4. `GET` / `HEAD`：从请求结构体生成 URL。`url` 里的 `{json名}` 用同名 JSON 字段替换，该字段不再进入 query。其余导出字段写入 query；`json:"-"` 跳过，`omitempty` 跳过空值。POST 等 method 的 body 仍是整个结构体；URL 含 `{json名}` 时同样替换 path

```go
func GetOrderHost() string {
	return "http://order.internal"
}

type GetOrderPathRequest struct {
	ID      string `json:"id"`
	Verbose bool   `json:"verbose,omitempty"`
}

// @gos type=restrpc; host=GetOrderHost()
type OrderClient interface {
	// @gos url="/order/get"; method=GET
	GetOrder(ctx context.Context, req *GetOrderRequest) (*GetOrderResponse, error)

	// @gos url="/order/{id}"; method=GET
	GetOrderPath(ctx context.Context, req *GetOrderPathRequest) (*GetOrderResponse, error)

	// @gos url="/order/create"
	CreateOrder(ctx context.Context, req *CreateOrderRequest) (*CreateOrderResponse, error)
}

// @gos auto
var OrderSvc OrderClient
```

```go
resp, err := OrderSvc.GetOrder(ctx, &GetOrderRequest{Id: 1})
if err != nil {
	if restErr, ok := err.(*RestError); ok {
		// HTTP 失败：restErr.StatusCode / Message / Raw
		_ = restErr
	}
	// 否则为本地错误（marshal / network 等）
	return err
}
```

### 3.8 Go client export

服务项目可以把 servlet / restful 定义导出成另一个 Go package 可消费的 RPC interface：

```toml
[Generation]
GoPath = "../target-service/api/ntdata"
```

`GoPath` 为空时不生成。package 名自动取路径 basename；上例是 `ntdata`。host 表达式自动生成为 `GetNtdataHost()`，由目标项目实现。gos 每次完整重写目标目录中的 `gos_client.gen.go`：

- `type=servlet` → `<StructName>Client` + `type=srpc`；
- `type=restful` → `<StructName>Client` + `type=restrpc`；
- 自动写入完整 `url`，restrpc 还写入 `method`；
- 自动复制 request/response 依赖的项目内 DTO、alias、named type 和类型化 const；
- 不生成 HTTP 实现，不修改目标 package 的手写文件。

目标项目把导出目录纳入自身代码，并运行 gos。已有 RPC interface generator 会读取自动写入的 `// @gos` 注解并生成实际 client。

servlet 导出当前只支持 POST，因为 srpc client 固定发送 POST。interface 签名必须是 `context.Context` 开头，之后至多一个 request，并以零或一个 response 加 `error` 结束。路径 basename 不是合法 package 名、同名 DTO 冲突、必要的未导出 type 或非法签名时停止本次导出，旧文件保持不变。

纯 RPC client 项目运行 gos 后会生成 `variable.gen.go` 和 RPC client 文件，但不会生成 `goservlet_project.gen.go`。`Prepare()` 位于 `variable.gen.go`；项目声明 servlet / restful / prpc server API 时才生成 HTTP server runtime。

### 3.9 FromEntity 自动生成

schema 上添加 `@gos entity=EntityName` 时，在当前包 `schema.gen.go` 中生成：

1. `FromEntity(e *EntityName)`
2. `FromEntitys(entitys []*EntityName)`（当前 schema 的数组类型）

字段匹配规则：

- 遍历 entity（支持嵌套，最多向内 5 层），按 **同名字段** 赋值
- 嵌套匹配也会生成，例如 schema 的 `ID` ← `e.BaseInfo.ID`
- 找不到同名字段时编译器 WARNING；可在 schema 上实现 `FormatEntity()`，生成器会在 `FromEntity` 内调用以补充自定义逻辑

---

## 4. 演示与讲解提纲（可选）

用于对外介绍或内部培训时的推进顺序：

1. 后端编写 → 前端显示（胶水代码与前端生成）
2. 引入数据库 → entity / DAL 自动生成
3. 前端列表展示
4. 补充：注入、URL、数据库、filter、结构体与辅助函数
