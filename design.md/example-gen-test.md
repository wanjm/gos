# example 生成回归

执行者按下面的顺序做。做完验收命令即停。不要连数据库，不要改 `auto_wire_test.go` 里的手工结构体用例。

## 目标

用仓库里的 `example` 源码跑当前 gos，检查 `example/gen` 和已提交生成物逐字节一致。

这条测试证明解析、依赖注入、servlet、prpc、srpc、restrpc、Flutter、TypeScript 串在一起的结果。`dal/*.gen.go`、entity 生成文件和 `biz/schema.gen.go` 仍作为 example 的输入复制，因为当前非数据库生成流程会解析它们。指针、值、没有 `@gos auto` 等分支仍由 `astinfo/auto_wire_test.go` 覆盖，不要删那些测试。

## 不要做

- 不要给测试传 `-dbname`，不要调用 `genDbData`。`project.public.toml` 里的 DSN 不连接。
- 不要把测试直接写到仓库里的 `example/`。生成只发生在临时副本。
- 不要为了让测试通过去改 `example` 的手写 `.go`（没有 `.gen` 的文件）。
- 不要把 `project.private.toml` 复制到临时目录，也不要打印 TOML 或 DSN。私有配置可能触发外部 Swagger 上传。
- 不要提交 `bin/`、`design.md/desc7-cover.png`。

## 测试放哪

新建仓库根目录 `example_gen_test.go`，`package main`。这样可以直接调用 `main.go` 里的 `genServlet`，注册的就是正式生成器用的那一组 generator。

## 步骤

1. 记下当前工作目录，`t.Cleanup` 里 `os.Chdir` 回去。
2. 把 `example` 的输入复制到 `t.TempDir()`。包含 `go.mod`、`project.public.toml`、手写源码，以及 `gen/` 外现有的 dal/entity/schema 生成代码；跳过 `.git`、`project.private.toml` 和整个待比较的 `gen/` 输出集合。这样 gen 生成器没有运行或漏写文件时测试一定失败。
3. `os.Chdir` 到这个副本。
4. `callableGens`、`clientGens`、`projectGenerators` 是 `astinfo` 的未导出变量，`package main` 的测试不能直接读写。在 `astinfo` 增加两个导出函数：`SaveGenerators` 返回这三份切片头，`RestoreGenerators` 把它们赋回去。测试在调用 `genServlet` 前后使用它们。同时保存并在 `t.Cleanup` 恢复 `basic.Cfg`、`basic.Argument`、`astinfo.GlobalProject`。`Register*` 只会追加，不恢复会在同一次 `go test` 里重复注册。
5. 设置 `basic.Argument.SourcePath` 为副本绝对路径，`basic.Argument.DBName` 为空字符串，`basic.Argument.GoMod` 为空字符串。
6. `basic.Cfg = basic.Config{}`，然后 `basic.Cfg.Load()`。临时目录只有 `project.public.toml`，测试不会读取私有配置或调用外部 Swagger。
7. `project := astinfo.CreateProject(副本路径, &basic.Cfg)`。
8. 若 `project.CurrentProject.ParseModule()` 失败，`t.Fatal`。
9. 调用 `genServlet(project)`。它会先调用 `callable_gen.BeginProjectGeneration` 和 `rpcgen.BeginProjectGeneration`，保证同一个测试进程重复生成项目时仍会重写 common 文件。不要调用 `genDbData`。
10. 比较「仓库里的 `example/gen`」和「副本」中满足下面任一条件的文件，相对路径必须一致，内容必须逐字节一致：
    - 文件名以 `.gen.go`、`.gen.dart`、`.gen.ts` 结尾
    - 相对路径是 `gen/ts/platform.ts`
11. 只在副本里出现、或只在仓库里出现的上述文件，都算失败。失败信息只写相对路径，并附上 `diff` 的前几十行；不要附上整个文件，也不要附上 toml。
12. 比较时跳过 `.git`。

`genServlet` 内部会 `Parse` 并 `GenerateCode`。这条黄金测试只比较 `gen/`，不会把 `dal/*.gen.go`、entity 或 `biz/schema.gen.go` 纳入黄金输出；这些文件有各自的生成测试。

## 第一次结果和仓库里的 example 不一致时

先看 diff，确认是当前生成器的输出，而不是复制漏了文件。

- 差异是生成器本来就会写出的内容（例如仓库里还没有 `variable.gen.go`）：用副本里的对应生成文件覆盖仓库 `example` 里的同名相对路径，和测试放在同一次修改里。
- 差异是生成器把已提交文件改坏了：修生成器，不要改测试去接受坏输出，也不要手改生成文件来凑一致。

确认差异正确后执行下面的显式更新命令。普通测试运行不会修改仓库：

```bash
UPDATE_EXAMPLE_GOLDEN=1 go test -count=1 -run TestExampleGenMatchesCommitted .
```

更新后再跑一次不带环境变量的验收命令。第二次必须不再改仓库里的 `example`。

## 验收

在仓库根目录执行：

```bash
go test -count=1 -run TestExampleGenMatchesCommitted .
```

通过标准：退出码 0。测试名就是 `TestExampleGenMatchesCommitted`。

再执行：

```bash
go test ./astinfo -count=1 -run 'TestAuto|TestParseAuto'
```

这些已有测试仍然通过。
