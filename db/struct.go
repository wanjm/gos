package db

import (
	"strings"

	"github.com/wanjm/gos/basic"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// 下划线转驼峰（首字母小写）
func toCamelCase(s string, useBig bool) string {
	parts := strings.Split(s, "_")
	for i, part := range parts {
		if !useBig {
			useBig = true
			continue // 保持第一个单词小写
		}
		// 后续单词首字母大写
		parts[i] = cases.Title(language.Dutch).String(part)
	}
	return strings.Join(parts, "")
}

const (
	colMethodNone = iota
	colMethodSlice
	colMethodMap
	colMethodSet
)

// parseMethodName splits a bootstrap collection method name into its field and kind.
// It recognizes a Set or Map suffix first, then a trailing s for the slice helper.
func parseMethodName(methodName string) (fieldName string, kind int) {
	if strings.HasSuffix(methodName, "Set") && len(methodName) > len("Set") {
		return methodName[:len(methodName)-len("Set")], colMethodSet
	}
	if strings.HasSuffix(methodName, "Map") && len(methodName) > len("Map") {
		return methodName[:len(methodName)-len("Map")], colMethodMap
	}
	if strings.HasSuffix(methodName, "s") && len(methodName) > 1 {
		return methodName[:len(methodName)-1], colMethodSlice
	}
	return "", colMethodNone
}

// outputpath 输出路径，会自动输出到entity和dal目录下；
type MysqlGenCfg struct {
	Tables     []basic.TableCfg
	OutPath    string
	ModulePath string
}

// outputpath 输出路径，会自动输出到entity和dal目录下；
type MongoGenCfg = MysqlGenCfg
