# gos

注解驱动的胶水代码生成器：后端 servlet / DAL / 注入 / RPC，并联动前端结构体与 API。

实体列表上的列辅助分三种：`arrays` 抽出一列并保留重复与顺序；`maps` 用一列索引整行；`sets` 抽出一列并去重，按首次出现顺序返回切片，用来拼 `IN` 条件。

## Go client export

服务项目可通过 `Generation.GoPath` 向另一个 Go package 导出客户端契约。只需配置输出目录；package 使用目录 basename，host 自动使用 `Get<Package>Host()`。gos 把所有 servlet 生成带 `type=srpc` 的 interface，把所有 restful 服务生成带 `type=restrpc` 的 interface，并复制签名依赖的 DTO、别名和类型化常量。导出文件只包含定义；目标项目再次运行 gos 后生成实际 HTTP client。

生成器只改写目标目录中的 `gos_client.gen.go`，不改动手写文件。配置与限制见 **[guide.md](guide.md#38-go-client-export)**，实现约束见 **[technical.md](technical.md#go-client-export)**。

客户端项目仍会得到 `variable.gen.go`，用于初始化 RPC client 和其它依赖。只有项目声明 server API 时才生成 `goservlet_project.gen.go`，避免纯客户端引入未使用的 HTTP server runtime。

完整说明（简介 → 能力概览 → 注解与用法）见 **[guide.md](guide.md)**。

技术结构见 **[technical.md](technical.md)**。
