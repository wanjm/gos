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

prpc、srpc、restrpc 共用 `RestfulClient.Exchange`（生成在 `rpc_common.gen.go`）。三者都作为 interface 的依赖注入实例，在 `initVariable` 里构造；包级变量只在带 `// @gos auto` 时赋值。Exchange 只负责 HTTP：组 URL、写 body、可选的 prpc header、trace header、打日志，返回 status 和 body。

prpc interface 的 `header=函数名` 指向开发者写的同包函数 `func(context.Context) map[string]string`。`initRpcClient` 把 `pkg.函数名` 赋给 `RestfulClient.header`。函数里可以写死头，也可以调用其它接口后再返回 map。

包络留在各自的 client：

| Client | 请求 | 响应 | status |
|--------|------|------|--------|
| prpc | JSON array | `{c,o}`，`o` 为 `[error, obj]` | 忽略，任何 status 都解码 body |
| srpc | JSON object（无参时 body 为 `null`） | `{code,msg,obj}` | 忽略 |
| restrpc | JSON object；GET/HEAD 为 query | body 即业务对象 | 非 2xx 返回 `*RestError` |
