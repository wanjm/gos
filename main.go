package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wanjm/gos/astinfo"
	"github.com/wanjm/gos/astinfo/callable_gen"
	"github.com/wanjm/gos/astinfo/flutter_gen"
	"github.com/wanjm/gos/astinfo/js_gen"
	rpcgen "github.com/wanjm/gos/astinfo/rpc_gen"
	"github.com/wanjm/gos/astinfo/ts_gen"
	"github.com/wanjm/gos/basic"
	"github.com/wanjm/gos/db"
)

func parseArgument() {
	flag.StringVar(&basic.Argument.SourcePath, "p", ".", "需要生成代码工程的根目录")
	flag.StringVar(&basic.Argument.ModName, "modname", "all", "指定数据库模块名称")
	flag.StringVar(&basic.Argument.GoMod, "i", "", "本项目的 module 路径；非空时生成 go.mod 及默认 main.go、basic/*.go、project.public.toml、configs/business.public.toml（已存在则跳过）")
	flag.StringVar(&basic.Argument.DBName, "dbname", "", "指定数据库名称")
	h := flag.Bool("h", false, "显示帮助文件")
	v := flag.Bool("v", false, "显示版本信息") // 添加-v参数
	flag.Parse()

	if *v { // 检查是否指定了-v参数
		fmt.Println("gos version", basic.Version) // 打印版本号
		os.Exit(0)                                // 退出程序
	}

	if *h {
		flag.Usage()
		os.Exit(0)
	}
	path, err := filepath.Abs(basic.Argument.SourcePath)
	if err != nil {
		fmt.Printf("open %s failed with %s", path, err.Error())
		os.Exit(1)
	}
	basic.Argument.SourcePath = path
}

func main() {
	parseArgument()
	os.Chdir(basic.Argument.SourcePath)
	cfg := &basic.Cfg
	cfg.Load()
	cfg.CheckMinVersion(basic.Version)
	cfg.InitMain = basic.Argument.GoMod
	var project = astinfo.CreateProject(basic.Argument.SourcePath, cfg)
	if err := project.CurrentProject.ParseModule(); err != nil {
		fmt.Printf("parse module failed with %s", err.Error())
		return
	}
	// 产生db数据；
	if basic.Argument.DBName != "" {
		genDbData(basic.Argument.DBName)
	}

	genServlet(project)
}
func genDbData(dbnames string) {
	var dbMap = make(map[string]*basic.DBConfig)
	var dbs = []string{}
	// 仅处理mysql，生成dbMap，和dbname数组
	for _, db := range basic.Cfg.DBConfig {
		dbMap[db.DBName] = db
		for _, module := range db.DbGenCfgs {
			module.ModulePath = module.OutPath
		}
		dbs = append(dbs, db.DBName)
	}
	// 如果为all，表示所有的db；
	var targetDbs []string
	if dbnames == "all" {
		targetDbs = dbs
	} else {
		// 否则用逗号分隔的db；
		targetDbs = strings.Split(dbnames, ",")
	}
	for _, dbName := range targetDbs {
		if config, ok := dbMap[dbName]; ok {
			var moduleMap = make(map[string]struct{})
			var module = basic.Argument.ModName
			if module == "all" {
				for _, cfg := range config.DbGenCfgs {
					moduleMap[cfg.ModulePath] = struct{}{}
				}
			} else {
				modules := strings.SplitSeq(module, ",")
				for module := range modules {
					moduleMap[module] = struct{}{}
				}
			}

			switch strings.ToLower(config.DBType) {
			case "mysql":
				db.GenTableFromMySQL(config, moduleMap)
			case "mongo":
				err := db.GenTableFromMongo(config, moduleMap)
				if err != nil {
					fmt.Printf("gen mongo table failed with %s", err.Error())
					return
				}
				// db.GenTableFromMongo(config)
			default:
				fmt.Printf("db %s type %s not supported", dbName, config.DBType)
			}
		} else {
			fmt.Printf("db %s not found", dbName)
		}
	}
}

func genServlet(project *astinfo.MainProject) {
	// 先解析-> 产生dal -> 产生注入；
	// 此时有个问题，产生的dal不会被解析，所以注入会报错；
	callable_gen.BeginProjectGeneration()
	rpcgen.BeginProjectGeneration()
	err := project.Parse()
	if err != nil {
		fmt.Printf("parse project failed with %s", err.Error())
		return
	}
	astinfo.RegisterCallableGen(
		callable_gen.NewServletGen(4, 1),
		&callable_gen.PrpcGen{},
		&callable_gen.RestfulGen{},
		&callable_gen.RawGen{},
	)
	astinfo.RegisterProjectGenerator(flutter_gen.NewFlutterGen())
	astinfo.RegisterProjectGenerator(js_gen.NewJsGen())
	astinfo.RegisterProjectGenerator(ts_gen.NewTsGen())
	astinfo.RegisterProjectGenerator(astinfo.NewGoClientGen())
	astinfo.RegisterClientGen(&rpcgen.PrpcGen{}, &rpcgen.SrpcGen{}, &rpcgen.RestrpcGen{})

	// 移除原来的判断，因为现在InitMain直接存储模块名称
	// if len(modName) > 0 {
	// 	project.CurrentProject().Module = modName
	// }

	project.GenerateCode()
}
