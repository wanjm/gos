package db

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"text/template"

	_ "github.com/go-sql-driver/mysql"
	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/astinfo"
	"github.com/wanjm/gos/basic"
)

func GenTableFromMySQL(config *basic.DBConfig, moduleMap map[string]struct{}) error {
	// 1. Connect to MySQL
	db, err := connectToMySQL(config.DSN)
	if err != nil {
		return fmt.Errorf("无法连接到 MySQL: %w", err)
	}
	defer db.Close()
	for _, cfg := range config.DbGenCfgs {
		cfg.DBName = config.DBName
		if _, ok := moduleMap[cfg.ModulePath]; ok {
			genTable(cfg, db)
		}
	}
	return nil
}

// GenTableFromMySQL connects to MySQL, gets the DDL of a table, and generates a Go struct definition.
func genTable(tableCfg *basic.TableGenCfg, db *sql.DB) error {
	pkg := astinfo.GlobalProject.CurrentProject.NewPkgBasic("", tableCfg.ModulePath)
	entityPkg := pkg.NewPkgBasic("entity", "entity")
	file := entityPkg.NewFile("mysql.alias")
	var aliasStringBuilder strings.Builder
	for _, t := range tableCfg.Tables {
		tableName := t.Name
		// 2. Get DDL
		ddl, err := getTableDDL(db, tableName)
		if err != nil {
			fmt.Printf("获取表 DDL 失败: %v\n", err)
			return err
		}
		// 3. Parse DDL and generate struct
		tablepkg := entityPkg.NewPkgBasic(tableName, "mysql/"+tableName)
		file.GetImport(tablepkg)
		tableFile := tablepkg.NewFile("table")
		structName, err := GenerateStructFromDDL(tableName, ddl, tableFile, tableCfg.DBName, t)
		if err != nil {
			fmt.Printf("生成结构体代码失败: %v\n", err)
			return err
		}
		tableFile.Save()
		aliasStringBuilder.WriteString("type " + structName + " = " + tableName + "." + structName + "\n")
	}
	file.AddBuilder(&aliasStringBuilder)
	file.Save()
	return nil
}

// connectToMySQL creates a connection to MySQL using DSN
func connectToMySQL(dsn string) (*sql.DB, error) {
	return sql.Open("mysql", dsn)
}

// getTableDDL retrieves the CREATE TABLE statement for a given table
func getTableDDL(db *sql.DB, tableName string) (string, error) {
	var table string
	var ddl string
	row := db.QueryRow("SHOW CREATE TABLE `" + tableName + "`")
	err := row.Scan(&table, &ddl)
	return ddl, err
}

// GenerateStructFromDDL parses the DDL and appends the generated struct to tableFile (caller creates the file with NewFile and calls Save).
// Returns the struct name.
func GenerateStructFromDDL(tableName, ddl string, tableFile *astbasic.GenedGoFile, dbVariable string, tbCfg basic.TableCfg) (string, error) {
	// Simple parser: extract column lines from DDL
	lines := strings.Split(ddl, "\n")
	type fieldInfo struct {
		Name    string
		Type    string
		JsonTag string
		GormTag string
		Comment string
	}
	var fields []fieldInfo
	var tableComment string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "`") {
			parts := strings.SplitN(line, " ", 3)
			if len(parts) < 2 {
				continue
			}
			colName := strings.Trim(parts[0], "`")
			colType := parts[1]
			var comment string
			if commentIndex := strings.Index(line, "COMMENT '"); commentIndex != -1 {
				commentPart := line[commentIndex+len("COMMENT '"):]
				if endQuoteIndex := strings.Index(commentPart, "'"); endQuoteIndex != -1 {
					comment = commentPart[:endQuoteIndex]
				}
			}
			goType := mysqlTypeToGoType(colName, colType, tableFile)
			fieldName := astbasic.ToCamelCase(colName, true)
			jsonTag := astbasic.ToCamelCase(colName, false)
			gormTag := colName
			fields = append(fields, fieldInfo{
				Name:    fieldName,
				Type:    goType,
				JsonTag: jsonTag,
				GormTag: gormTag,
				Comment: comment,
			})
		} else if strings.HasPrefix(line, ")") {
			if commentIndex := strings.Index(line, "COMMENT='"); commentIndex != -1 {
				commentPart := line[commentIndex+len("COMMENT='"):]
				if endQuoteIndex := strings.Index(commentPart, "'"); endQuoteIndex != -1 {
					tableComment = commentPart[:endQuoteIndex]
				}
			}
		}
	}
	structName := astbasic.ToCamelCase(tableName, true)
	var structComment string
	if tableComment != "" {
		structComment = fmt.Sprintf("// %s %s\n", structName, tableComment)
	}

	// structTpl writes @gos metadata, the entity struct, and TableName() for GORM (schema.Tabler).
	// QuotedTableName is strconv.Quote(tableName): emit a valid Go string literal even if the DB name contained " or \ (rare).
	const structTpl = `
	{{.StructComment}}
	// @gos tblName={{.TableName}} dbVariable={{.DbVariable}}{{if .Arrays}} arrays={{.Arrays}}{{end}}{{if .Maps}} maps={{.Maps}}{{end}}{{if .Sets}} sets={{.Sets}}{{end}}
type {{.StructName}} struct {
{{range .Fields}}
	{{.Name}} {{.Type}} "json:\"{{.JsonTag}}\" gorm:\"column:{{.GormTag}}\"" // {{.Comment}}
{{end}}
}

// TableName implements GORM's physical table name for Model()/schema.Tabler.
func ({{.StructName}}) TableName() string {
	return {{.QuotedTableName}}
}

`

	tpl, err := template.New("struct").Parse(structTpl)
	if err != nil {
		return "", err
	}
	var sb strings.Builder

	arraysStr := strings.Join(tbCfg.Arrays, ",")
	mapsStr := strings.Join(tbCfg.Maps, ",")
	setsStr := strings.Join(tbCfg.Sets, ",")

	err = tpl.Execute(&sb, map[string]interface{}{
		"StructComment":   structComment,
		"StructName":      structName,
		"Fields":          fields,
		"TableName":       tableName,
		"QuotedTableName": strconv.Quote(tableName),
		"DbVariable":      dbVariable,
		"Arrays":          arraysStr,
		"Maps":            mapsStr,
		"Sets":            setsStr,
	})
	if err != nil {
		return "", err
	}
	tableFile.AddBuilder(&sb)
	return structName, nil
}

// mysqlTypeToGoType maps MySQL types to Go types (basic mapping).
// Soft-delete columns deleted_at with a time type become gorm.DeletedAt.
func mysqlTypeToGoType(colName, mysqlType string, file *astbasic.GenedGoFile) string {
	t := strings.ToLower(mysqlType)
	switch {
	case strings.HasPrefix(t, "int"):
		return "int32"
	case strings.HasPrefix(t, "bigint"):
		return "int64"
	// case strings.HasPrefix(t, "tinyint(1)"):
	// return "bool"
	case strings.HasPrefix(t, "tinyint"):
		return "int8"
	case strings.HasPrefix(t, "smallint"):
		return "int16"
	case strings.HasPrefix(t, "mediumint"):
		return "int32"
	case strings.HasPrefix(t, "varchar"), strings.HasPrefix(t, "char"), strings.HasPrefix(t, "text"), strings.HasSuffix(t, "text"):
		return "string"
	case strings.HasPrefix(t, "datetime"), strings.HasPrefix(t, "timestamp"), strings.HasPrefix(t, "date"):
		if colName == "deleted_at" {
			file.GetImport(astbasic.SimplePackage("gorm.io/gorm", "gorm"))
			return "gorm.DeletedAt"
		}
		file.GetImport(&astbasic.PkgBasic{
			ModPath: "time",
			Name:    "time",
		})
		return "time.Time"
	case strings.HasPrefix(t, "float"):
		return "float32"
	case strings.HasPrefix(t, "double"), strings.HasPrefix(t, "decimal"):
		return "float64"
	case strings.HasPrefix(t, "binary"):
		return "[]byte"
	case strings.HasPrefix(t, "json"):
		return "interface{}"
	default:
		return "interface{}"
	}
}
