# gos technical

注解、生成物和目录见 **[guide.md](guide.md)**。

## Entity list helpers

`arrays`、`maps`、`sets` 都写在带 `tblName` 的 entity 上，取值是逗号分隔的 **DB 列名**（`DbColumnName`：gorm `column` 或 bson 名），不是 Go 字段名。`genEntityList` 在 `list.gen.go` 里生成 `type XxxList []*Xxx`，并为每个列名生成一个值接收者方法。列名对不上字段时打 Warning 并跳过，与现有 `arrays` / `maps` 相同。逗号两侧不加空格。

| key | 常量 | 方法 | 返回 | 语义 |
|-----|------|------|------|------|
| `arrays` | `arraysKey` | `Get<Field>List` | `[]T` | 按列表顺序收集列值，保留重复，跳过 nil 元素 |
| `maps` | `mapsKey` | `GetMapBy<Field>` | `map[T]*Entity` | 用列值索引整行；同 key 后者覆盖前者 |
| `sets` | `setsKey = "sets"` | `Get<Field>Set` | `[]T` | 列值去重，按首次出现顺序返回；不保留行 |

`sets` 跟 `arrays` 一样返回 `[]T`，内部用 `map[T]struct{}` 去掉重复值，所以 `T` 必须可作 map key。不可比较的列（slice、map、func）生成后无法编译，生成器不额外判断，与 `maps` 一致。零值（`0`、`""`、`false`）计入结果。nil 元素跳过。空列表返回 `make` 出来的空 slice，不是 nil。

同一列可以同时出现在 `arrays`、`maps`、`sets` 里，各生成各的方法。

```go
// @gos tblName=note; dbVariable=db; arrays=id,owner_id; maps=id; sets=id,owner_id
```

```go
func (l NoteList) GetIDSet() []int32 {
	seen := make(map[int32]struct{}, len(l))
	data := make([]int32, 0, len(l))
	for _, item := range l {
		if item == nil {
			continue
		}
		if _, ok := seen[item.ID]; ok {
			continue
		}
		seen[item.ID] = struct{}{}
		data = append(data, item.ID)
	}
	return data
}
```

方法名用 `GetIDSet`，与 `GetIDList` 对齐：两者都是抽出列。不用 `GetSetByID`，因为集合的值不是实体，和 `GetMapByID` 不是同一类索引。

`project.public.toml` 的 `TableCfg` 增加 `Sets []string`。MySQL / Mongo 首次生成 entity 时，把 `sets=` 写进 `@gos` 行，写法与 `arrays=`、`maps=` 相同。Mongo 抽样时 `table.gen.go` 里的旧式 `Xs` / `XMap` 方法再加 `XSet`（`parseMethodName` 先剥 `Set` 再剥 `Map`）。业务侧使用的是 `list.gen.go` 的 `Get<Field>Set`。

改动落点：`astinfo/const.go`、`astinfo/type_struct.go`、`astinfo/dbgenerator.go` 的 `genEntityList`、`basic/config.go`、`db/mysql_struct.go`、`db/mongo_struct.go`、`db/struct.go`。example 的 `note` 加上 `sets=id`，用来对照生成结果。

## RPC clients

prpc、srpc、restrpc 共用 `RestfulClient.Exchange`（生成在 `rpc_common.gen.go`）。三者都作为 interface 的依赖注入实例，在 `initVariable` 里构造；包级变量只在带 `// @gos auto` 时赋值。Exchange 只负责 HTTP：组 URL、写 body、可选的 header、trace header、打日志，返回 status 和 body。

prpc、srpc、restrpc interface 的 `header=函数名` 指向开发者写的同包函数 `func(context.Context) map[string]string`。构造客户端时把 `pkg.函数名` 赋给 `RestfulClient.header`。函数里可以写死头，也可以调用其它接口后再返回 map。srpc 的 `WithPrefix` 会带上同一 header 函数。

包络留在各自的 client：

| Client | 请求 | 响应 | status |
|--------|------|------|--------|
| prpc | JSON array | `{c,o}`，`o` 为 `[error, obj]` | 忽略，任何 status 都解码 body |
| srpc | JSON object（无参时 body 为 `null`） | `{code,msg,obj}` | 忽略 |
| restrpc | JSON object。GET/HEAD 由每个方法生成的 URL 函数调用 `genUrl(rawURL, path map[string]string, query url.Values)`：`{json名}` 替换 path，用过的字段不进 query，`json:"-"` 与 `omitempty` 决定其余 query | body 即业务对象 | 非 2xx 返回 `*RestError` |

## Go client export

`Generation.GoPath` 启用跨 Go 项目的客户端契约导出。generator 用 `filepath.Base(GoPath)` 生成 package 名，并用 Go 首字母大写规则生成 `Get<Package>Host()` host 表达式。project generator 在 AST 全部解析后收集 `type=servlet` 和 `type=restful` 的 struct：

- servlet 输出 `<StructName>Client` + `type=srpc`，只接受 POST；
- restful 输出 `<StructName>Client` + `type=restrpc`，保留 HTTP method；
- method 的 `url` 使用服务级和方法级 URL 的相同 join 规则；
- interface 只允许 `context.Context`、零或一个 request、零或一个 response、末尾 `error`。

生成器从 method request/response 出发遍历项目内 named type 的 AST 闭包。struct、alias、named scalar、嵌套容器和递归引用复制到目标 package；标准库和第三方 type 保持 import。类型化 const 随对应 type 复制，含 `iota` 时保留完整 const block。不同源 package 的同名 type、未导出的必要 type 和不支持的声明直接报错，不做隐式改名。

输出先在内存构建并经 `go/format` 校验，成功后才替换 `gos_client.gen.go`。排序按源 package、service、method、type，确保重复生成结果稳定。目标项目负责实现派生出的 host 函数，再由已有 RPC interface pipeline 生成 HTTP client。

## Generated project files

依赖变量和 HTTP server runtime 分开生成：

- `variable.gen.go`：trace context key、全局依赖变量、`initVariable`、变量查询 map、`Prepare` 和 dependency constructor helper；
- `goservlet_project.gen.go`：`Run` / `Start`、server config、router registry 和 server-only `prepare`；
- RPC client 实现继续写入各自的 `rpc_client_*.gen.go`。

`ServerManager` 没有收集到 server group 时不生成 `goservlet_project.gen.go` / `build_in_common.gen.go`，并删除同名旧生成文件。trace context key 位于 `variable.gen.go`，RPC common 不再为了该 key 触发 servlet common。这样只有 srpc/prpc/restrpc interface 的项目不会依赖 Gin server runtime，但仍可调用 `Prepare` 初始化 client。

`example` 的手写源码是生成结果的黄金样本。比对步骤见 [example 生成回归](example-gen-test.md)。
