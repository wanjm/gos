## 2026-12-16 13:26:00

- **Work item:** restrpc path and query URL
- **Result:** each GET/HEAD method builds its URL with `genUrl`; `{jsonName}` fills the path and is omitted from the query
- **Docs:** guide.md 3.7; technical.md RPC clients
- **Commit:** feat: restrpc 用 genUrl 绑定 path 和 query

## 2026-12-15 22:31:00

- **Work item:** unexport rpc client types
- **Result:** generated prpcClient, srpcClient, and restrpcClient stay in package gen, and Name is used directly in the client expression
- **Docs:** none
- **Commit:** keep rpc client types inside the gen package

## 2026-12-15 22:16:00

- **Work item:** rpc header on prpc, srpc, and restrpc
- **Result:** all three client generators wire `header=` to `RestfulClient.header`; srpc `WithPrefix` keeps that function
- **Docs:** guide.md 3.6.2; technical.md RPC clients
- **Commit:** let srpc and restrpc wire the same header function as prpc

## 2026-12-13 22:58:00

- **Work item:** verify example generation end to end
- **Result:** the real `example` project now regenerates in a temporary directory and must match committed Go, Dart, and TypeScript outputs
- **Docs:** technical.md Generated project files; example-gen-test.md
- **Commit:** verify example output through the production generator

## 2026-12-12 23:00:00

- **Work item:** split variable and server project output
- **Result:** dependency initialization moved to `variable.gen.go`; server runtime is omitted when no server APIs exist
- **Docs:** product.md Go client export; technical.md Generated project files; guide.md 3.8
- **Commit:** separate variable wiring from server runtime

## 2026-12-12 22:48:00

- **Work item:** simplify Go client output configuration
- **Result:** `Generation.GoPath` now derives the output package and `Get<Package>Host()` annotation
- **Docs:** product.md Go client export; technical.md Go client export; guide.md 3.8
- **Commit:** simplify Go client output configuration

## 2026-12-12 22:40:00

- **Work item:** verify Go client export
- **Result:** golden, validation, idempotency, compile, and annotation reparse coverage added
- **Docs:** product.md Go client export; technical.md Go client export; guide.md 3.8
- **Commit:** verify generated Go client contracts

## 2026-12-12 22:35:00

- **Work item:** generate Go RPC interfaces
- **Result:** the project pipeline now exports annotated srpc/restrpc interfaces atomically
- **Docs:** product.md Go client export; technical.md Go client export; guide.md 3.8
- **Commit:** 047c3b9 run Go client export with project generators

## 2026-12-12 22:33:00

- **Work item:** export Go DTO contract
- **Result:** project-local DTO closures and typed enum constants are copied into a standalone target package
- **Docs:** product.md Go client export; technical.md Go client export; guide.md 3.8
- **Commit:** 3e53b91 export self-contained Go client DTO contracts

## 2026-12-12 22:29:00

- **Work item:** define Go client export
- **Result:** Generation.GoClient and its product, technical, and usage contract are documented
- **Docs:** product.md Go client export; technical.md Go client export; guide.md 3.8
- **Commit:** 0cbf6d9 define Go client export contract

## 2026-12-12 12:05:00

- **Work item:** restrpc enters dependency injection
- **Result:** restrpc interfaces are wired like prpc and srpc; package globals need `// @gos auto`
- **Docs:** technical.md RPC clients; guide.md 3.6 and 3.7
- **Commit:** wire restrpc clients through the same dependency injection as prpc and srpc

## 2026-12-04 15:25:00

- **Work item:** sets returns a slice
- **Result:** `Get<Field>Set` returns `[]T` in first-seen order
- **Docs:** technical.md Entity list helpers; guide.md annotation table; product.md list helpers

## 2026-12-04 15:14:00

- **Work item:** sets annotation
- **Result:** `sets` on an entity generates `Get<Field>Set() map[T]struct{}` in `list.gen.go`
- **Docs:** technical.md Entity list helpers; guide.md annotation table; db/design.md table config

## 2026-12-04 15:04:00

- **Work item:** sets annotation design
- **Result:** `sets` generates `Get<Field>Set() map[T]struct{}` on `XxxList`, parallel to `arrays` and `maps`
- **Docs:** product.md entity list helpers; technical.md Entity list helpers; guide.md annotation table

## 2026-11-05 19:51:00

- **Work item:** prpc header stays a developer function
- **Result:** removed the generated call to an interface method; `header=Func` is implemented outside gen
- **Docs:** technical.md RPC clients; guide.md 3.6.2

## 2026-11-05 19:35:00

- **Work item:** prpc header may call an interface method
- **Result:** `header=Method` generates a closure that calls that method; the method's own request skips the header to avoid recursion
- **Docs:** technical.md RPC clients; guide.md 3.6.2

## 2026-11-05 19:32:00

- **Work item:** prpc header function lives outside gen
- **Result:** `header=Func` on the prpc interface points at a same-package function; gen only wires it
- **Docs:** technical.md RPC clients; guide.md 3.6.2

## 2026-11-05 17:00:00

- **Work item:** prpc interface header method
- **Result:** `@gos header` on a prpc interface method is wired to `RestfulClient.header` and sent with the other methods
- **Docs:** technical.md RPC clients; guide.md 3.6.2

## 2026-11-04 11:48:00

- **Work item:** shared RPC HTTP client
- **Result:** prpc and srpc call RestfulClient.Exchange; non-2xx is still decoded as the old envelope
- **Docs:** technical.md RPC clients; guide.md 3.6.1

1. print all the filename to check why is there more file can be skipped;
2. print the struct name to check whether there is more struct can be skipped;
3. 完成缓存的代码生成;