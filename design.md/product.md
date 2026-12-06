# gos

注解驱动的胶水代码生成器：后端 servlet / DAL / 注入 / RPC，并联动前端结构体与 API。

实体列表上的列辅助分三种：`arrays` 抽出一列并保留重复与顺序；`maps` 用一列索引整行；`sets` 抽出一列并去重，按首次出现顺序返回切片，用来拼 `IN` 条件。

完整说明（简介 → 能力概览 → 注解与用法）见 **[guide.md](guide.md)**。

技术结构见 **[technical.md](technical.md)**。
