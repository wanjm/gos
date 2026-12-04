package astinfo

import (
	"log"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/basic"
)

type DbManager struct {
}

func TruncateAtLastEntity(s string) string {
	// 找到最后一个"entity"的起始索引
	lastIndex := strings.LastIndex(s, "entity")
	if lastIndex == -1 {
		return s
	}
	// 从最后一个"entity"的起始位置截断，保留到该位置（不包含"entity"本身）
	// 如果需要包含"entity"，则截断索引应为 lastIndex + len("entityentity")
	return s[:lastIndex]
}

// 此处的目录结构可能是
// entity/mysql/tableName/table.go;
// 但是无论是哪种格式，我们都需要在entity父目录下创建同级的dal目录；
func (db *DbManager) Gen() {
	var pkgMysqlMap = map[string][]*info{}
	var pkgMongoMap = map[string][]*info{}
	//key
	pkgs := GlobalProject.Packages
	for _, pkg := range pkgs {
		var mysqlInfo []*info
		var mongoInfo []*info
		file := pkg.NewFile("column")
		listFile := pkg.NewFile("list")
		hasList := false
		var conflictMap = make(map[string]*NamePair)
		var allColumns []*NamePair

		for _, className := range pkg.SortedStructNames {
			class := pkg.Structs[className]
			if class.Comment.TableName != "" {
				genEntityList(class, listFile)
				hasList = true
				var data = info{
					TableName:    class.StructName,
					RawTableName: class.Comment.TableName,
					DBVariable:   class.Comment.DbVarible,
					Pkg:          &pkg.PkgBasic,
				}
				colNames := map[string]bool{}
				for _, field := range class.Fields {
					if field.DbColumnName != "" && field.DbColumnName != "-" {
						colNames[field.DbColumnName] = true
					}
				}
				for _, field := range class.Fields {
					if field.Tags[GORM] != "" {
						// Collect NamePairs instead of immediately generating columns
						allColumns = append(allColumns, getNamePair(class)...)
						data.OrderField, data.OrderDirection = pickDefaultOrder(colNames, basic.Cfg.Generation.DefaultOrders)
						mysqlInfo = append(mysqlInfo, &data)
						break
					} else if field.Tags[BSON] != "" {
						// Collect NamePairs instead of immediately generating columns
						allColumns = append(allColumns, getNamePair(class)...)
						data.IDName = getIdName(class)
						mongoInfo = append(mongoInfo, &data)
						break
					}
				}
			}
		}

		// Deduplicate all collected columns and generate them
		if len(allColumns) > 0 {
			deduplicatedColumns := DeduplicateNamePairs(conflictMap, allColumns, pkg.FilePath)
			genColumns(file, deduplicatedColumns)
		}

		file.Save()
		if hasList {
			listFile.Save()
		}
		if len(mysqlInfo) == 0 && len(mongoInfo) == 0 {
			continue
		}

		dalPath := TruncateAtLastEntity(pkg.FilePath)
		if len(mysqlInfo) > 0 {
			pkgMysqlMap[dalPath] = append(pkgMysqlMap[dalPath], mysqlInfo...)
		}
		if len(mongoInfo) > 0 {
			pkgMongoMap[dalPath] = append(pkgMongoMap[dalPath], mongoInfo...)
		}
	}
	for pkgPath, mysqlInfo := range pkgMysqlMap {
		//由于保存文件，仅仅使用FilePath；
		pkg := astbasic.PkgBasic{
			Name:     "dal",
			FilePath: filepath.Join(pkgPath, "dal"),
		}
		file := pkg.NewFile("mysql.dal")
		file.GetImport(astbasic.SimplePackage(basic.Cfg.Generation.CommonMod, "common"))
		file.GetImport(astbasic.SimplePackage("context", "context"))
		file.GetImport(astbasic.SimplePackage("gorm.io/gorm", "gorm"))
		if len(mysqlInfo) > 1 {
			slices.SortFunc(mysqlInfo, compareInfo)
		}
		for _, info := range mysqlInfo {
			genMysqlDal(info, file)
		}
		file.Save()
	}
	for pkgPath, mongoInfo := range pkgMongoMap {
		pkg := astbasic.PkgBasic{
			Name:     "dal",
			FilePath: filepath.Join(pkgPath, "dal"),
		}
		file := pkg.NewFile("mongo.dal")
		file.GetImport(astbasic.SimplePackage("context", "context"))
		file.GetImport(astbasic.SimplePackage(basic.Cfg.Generation.CommonMod, "common"))
		// file.GetImport(astbasic.SimplePackage("go.mongodb.org/mongo-driver/bson", "bson"))
		file.GetImport(astbasic.SimplePackage("go.mongodb.org/mongo-driver/bson/primitive", "primitive"))
		file.GetImport(astbasic.SimplePackage("go.mongodb.org/mongo-driver/mongo", "mongo"))
		// file.GetImport(astbasic.SimplePackage("go.mongodb.org/mongo-driver/mongo/options", "options"))
		if len(mongoInfo) > 1 {
			slices.SortFunc(mongoInfo, compareInfo)
		}
		for _, info := range mongoInfo {
			genMongoDal(info, file)
		}
		file.Save()
	}
}

type tbInfo struct {
}
type NamePair struct {
	VarName string
	ColName string
	Comment string
}

// DeduplicateNamePairs takes a map and a slice of NamePair pointers,
// returns a deduplicated slice of NamePair pointers.
// Uses VarName as the key for the map to check for duplicates.
// If a NamePair with the same VarName exists but has different ColName, prints a warning.
func DeduplicateNamePairs(nameMap map[string]*NamePair, namePairs []*NamePair, filePath string) []*NamePair {
	var result []*NamePair

	for _, pair := range namePairs {
		if existingPair, exists := nameMap[pair.VarName]; exists {
			// Check if the existing pair has the same ColName
			if existingPair.ColName != pair.ColName {
				log.Printf("Warning: NamePair with VarName '%s' already exists with ColName '%s', but new pair has ColName '%s' in package %s",
					pair.VarName, existingPair.ColName, pair.ColName, filePath)
			}
			// Skip this pair as it already exists
			continue
		}

		// Add to map and result
		nameMap[pair.VarName] = pair
		result = append(result, pair)
	}

	return result
}

// 这样写，是为了解决一个entity目录中有多个表的情况；
// 但是还需要解决多个表列名重复的问题， 所以最终还是需要一个entity一个目录；
// 为了兼容多个表的情况，代码需要改为先产生namePair，然后在产生column的情况，这样可以去重；但名字相同，列名不同时，可以报错；
func genColumns(file *astbasic.GenedGoFile, columns []*NamePair) {
	tmplText := `
	const (
	{{range .}}
	// {{.Comment}}
	{{.VarName}} = "{{.ColName}}"
	{{end}}
	)
	`
	tmpl, err := template.New("columns").Parse(tmplText)
	if err != nil {
		log.Fatalf("解析模板失败: %v", err)
	}
	var sb strings.Builder
	err = tmpl.Execute(&sb, columns)
	if err != nil {
		log.Fatalf("执行模板失败: %v", err)
	}
	file.AddBuilder(&sb)
}

// getIdName 获取id的变量名，如果id不是系统默认类型，则返回空字符串；
func getIdName(class *Struct) string {
	for _, field := range class.Fields {
		if field.DbColumnName == "_id" {
			// 简单检查是否是ObjectID类型；
			if field.Type.RefName(nil) == "ObjectID" {
				return field.Name
			}
			return ""
		}
	}
	return ""
}

// 获取指定tag的值，目前用在gorm和bson两个tag；
// bson:"orgId,omitempty"
// gorm:"column:id;primary_key;AUTO_INCREMENT"
func getNamePair(class *Struct) []*NamePair {
	var columns []*NamePair
	for _, field := range class.Fields {
		basicType := GetRootBasicType(field.Type)
		if subClass, ok := basicType.(*Struct); ok {
			if subClass.GoSource.Pkg == class.GoSource.Pkg {
				subColumns := getNamePair(subClass)
				columns = append(columns, subColumns...)
			}
		}
		colname := field.DbColumnName
		if colname != "" && colname != "-" {
			columns = append(columns, &NamePair{
				VarName: "C_" + field.Name,
				ColName: colname,
				Comment: field.Comment.CommentText,
			})
		}
	}
	return columns
}

type info struct {
	TableName      string
	RawTableName   string
	DBVariable     string
	Pkg            *astbasic.PkgBasic
	OrderField     string
	OrderDirection string
	IDName         string // mongo中如果_id不是系统默认类型，则插入语句要少生成代码, 否则使用正确的类型；
}

// pickDefaultOrder walks DefaultOrders and returns the first Field present in colNames
// with its Go direction constant (common.ASCStr / common.DESCStr).
// Empty Direction on index >= 1 reuses DefaultOrders[0].Direction (DESC if that is also empty).
func pickDefaultOrder(colNames map[string]bool, orders []basic.OrderFieldCfg) (field, direction string) {
	if len(orders) == 0 {
		return "", ""
	}
	baseDir := strings.TrimSpace(orders[0].Direction)
	if baseDir == "" {
		baseDir = "DESC"
	}
	for _, order := range orders {
		col := strings.TrimSpace(order.Field)
		if col == "" || !colNames[col] {
			continue
		}
		dir := strings.TrimSpace(order.Direction)
		if dir == "" {
			dir = baseDir
		}
		return col, orderDirectionCode(dir)
	}
	return "", ""
}

func orderDirectionCode(dir string) string {
	if strings.EqualFold(dir, "ASC") {
		return "common.ASCStr"
	}
	return "common.DESCStr"
}

func compareInfo(a, b *info) int {
	return strings.Compare(a.TableName, b.TableName)
}

func genMysqlDal(data *info, file *astbasic.GenedGoFile) {
	codeTemplate := `
// {{.RawTableName}}
//
// @gos auto
type {{.TableName}}Dal struct {
	{{.DBVariable}} *gorm.DB
}

func (a *{{.TableName}}Dal) getDB(ctx context.Context) *gorm.DB {
	return a.{{.DBVariable}}.WithContext(ctx).Model(&{{.Pkg.Name}}.{{.TableName}}{})
}
	
func (c *{{.TableName}}Dal) getDBOperation(context context.Context) common.DbOperation {
	return common.DbOperation{
		Db:      c.{{.DBVariable}},
		Module:  &{{.Pkg.Name}}.{{.TableName}}{},
		Context: context,
	}
}

// Create 创建
func (a *{{.TableName}}Dal) Create(ctx context.Context, item *{{.Pkg.Name}}.{{.TableName}}) error {
	dbOperation := a.getDBOperation(ctx)
	err := dbOperation.Create(item)
	if err != nil {
		common.Error(ctx, "insert data to {{.RawTableName}} failed", common.Err(err))
	}
	return err
}

// CreateItems 批量创建
func (a *{{.TableName}}Dal) CreateItems(ctx context.Context, items {{.Pkg.Name}}.{{.TableName}}List) error {
	if len(items) == 0 {
		return nil
	}
	dbOperation := a.getDBOperation(ctx)
	err := dbOperation.Create(items)
	if err != nil {
		common.Error(ctx, "batch insert data to {{.RawTableName}} failed", common.Err(err))
	}
	return err
}

func (a *{{.TableName}}Dal) GetAll(ctx context.Context, options []common.Optioner, cols ...[]string) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	return a.GetLimitAll(ctx, options, 0, cols...)
}
func (a *{{.TableName}}Dal) GetLimitAll(ctx context.Context, options []common.Optioner,count int, cols ...[]string) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	return a.GetLimitAllWithStart(ctx, options, 0, count, cols...)
}
func (a *{{.TableName}}Dal) GetLimitAllWithStart(ctx context.Context, options []common.Optioner,start, count int, cols ...[]string) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	{{if .OrderField -}}
	return a.GetLimitAllWithOrder(ctx, options, start, count, common.OrderByParams{
		{Field: "{{.OrderField}}", Direction: {{.OrderDirection}}},
	}, cols...)
	{{- else -}}
	return a.GetLimitAllWithOrder(ctx, options, start, count, nil, cols...)
	{{- end}}
}

func (a *{{.TableName}}Dal) GetLimitAllWithOrder(ctx context.Context, options []common.Optioner, start, count int, order common.OrderByParams, cols ...[]string) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	var colNames []string
	if len(cols) > 0 {
		colNames = cols[0]
	}
	return a.GetLimitAllWithOptions(ctx, &common.SqlQueryOptions{
		QueryFields:  options,
		Offset:       start,
		Limit:        count,
		OrderFields:  order,
		SelectFields: colNames,
	})
}

func (a *{{.TableName}}Dal) GetLimitAllWithOptions(ctx context.Context, opt *common.SqlQueryOptions) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	dbOperation := a.getDBOperation(ctx)
	err = dbOperation.Query(opt, &item)
	if err != nil {
		//添加log，打印错误日志；
		common.Error(ctx, "GetAll DB record from {{.RawTableName}} failed", common.Err(err))
	}
	return
}

func (a *{{.TableName}}Dal) GetOne(ctx context.Context, options []common.Optioner, cols ...[]string) (item *{{.Pkg.Name}}.{{.TableName}}, err error) {
	res, err := a.GetLimitAll(ctx, options, 1, cols...)
	if err != nil {
		return
	}
	if len(res) > 0 {
		item = res[0]
	}
	return
}

func (a *{{.TableName}}Dal) GetOneById(ctx context.Context, id int32, cols ...[]string) (item *{{.Pkg.Name}}.{{.TableName}}, err error) {
	return a.GetOne(ctx, []common.Optioner{common.Eq("id", id)}, cols...)
}

func (a *{{.TableName}}Dal) List(ctx context.Context, option []common.Optioner, pageNo, pageSize int, cols ...[]string) (list {{.Pkg.Name}}.{{.TableName}}List, total int64, err error) {
	{{if .OrderField -}}
	return a.ListWithOrder(ctx, option, pageNo, pageSize, common.OrderByParams{
		{Field: "{{.OrderField}}", Direction: {{.OrderDirection}}},
	}, cols...)
	{{- else -}}
	return a.ListWithOrder(ctx, option, pageNo, pageSize, nil, cols...)
	{{- end}}
}

func (a *{{.TableName}}Dal) ListWithOrder(ctx context.Context, option []common.Optioner, pageNo, pageSize int, order common.OrderByParams, cols ...[]string) (list {{.Pkg.Name}}.{{.TableName}}List, total int64, err error) {
	var colNames []string
	if len(cols) > 0 {
		colNames = cols[0]
	}
	return a.ListWithOptions(ctx, &common.SqlQueryOptions{
		QueryFields:  option,
		Offset:       pageNo * pageSize,
		Limit:        pageSize,
		OrderFields:  order,
		SelectFields: colNames,
	})
}

func (a *{{.TableName}}Dal) ListWithOptions(ctx context.Context, opt *common.SqlQueryOptions) (list {{.Pkg.Name}}.{{.TableName}}List, total int64, err error) {
	dbop := a.getDBOperation(ctx)
	err = dbop.QueryCV(opt, &total, &list)
	if err != nil {
		//添加log，打印错误日志；
		common.Error(ctx, "List record of {{.RawTableName}} failed", common.Err(err))
	}
	return
}

// Count 按条件统计表中的行数。
// 它只执行 COUNT，返回匹配 options 的总数。
func (a *{{.TableName}}Dal) Count(ctx context.Context, options []common.Optioner) (total int64, err error) {
	dbop := a.getDBOperation(ctx)
	err = dbop.QueryCV(&common.SqlQueryOptions{
		QueryFields: options,
	}, &total, nil)
	if err != nil {
		common.Error(ctx, "Count record of {{.RawTableName}} failed", common.Err(err))
	}
	return
}

// Update
func (a *{{.TableName}}Dal) Update(ctx context.Context, options []common.Optioner,updates map[string]any) (err error) {
	op := a.getDBOperation(ctx)
	err = op.Update(&common.SqlUpdateOptions{
		QueryFields: options,
		Updates:     updates,
	})
	if err != nil {
		//添加log，打印错误日志；
		common.Error(ctx, "Update record of {{.RawTableName}} failed", common.Err(err))
	}
	return
}

func (a *{{.TableName}}Dal) UpdateById(ctx context.Context, id int32, updates map[string]any) error {
	return a.Update(ctx, []common.Optioner{common.Eq("id", id)}, updates)
}

func (a *{{.TableName}}Dal) Delete(ctx context.Context, options []common.Optioner) error {
	op := a.getDBOperation(ctx)
	err := op.Delete(options)
	if err != nil {
		common.Error(ctx, "Delete record of {{.RawTableName}} failed", common.Err(err))
	}
	return err
}

func (a *{{.TableName}}Dal) DeleteByIds(ctx context.Context, ids []int32) error {
	return a.Delete(ctx, []common.Optioner{common.In("id", ids)})
}
`
	var content strings.Builder
	tpl, err := template.New("common").Parse(codeTemplate)
	if err != nil {
		// 处理模板解析错误
		panic(err)
	}
	if err := tpl.Execute(&content, data); err != nil {
		// 处理模板执行错误
		panic(err)
	}
	file.GetImport(data.Pkg)
	file.AddBuilder(&content)
}

func genMongoDal(data *info, file *astbasic.GenedGoFile) {
	codeTemplate := `
// {{.RawTableName}}
//
// @gos auto
type {{.TableName}}Dal struct {
	{{.DBVariable}} *mongo.Database
	DbName string "default:\"{{.RawTableName}}\""
}

func (a *{{.TableName}}Dal) getDB() *mongo.Collection {
	return a.{{.DBVariable}}.Collection(a.DbName)
}

func (a *{{.TableName}}Dal) getOperation(ctx context.Context, opts []common.Optioner) *common.MongoQueryOperation {
	db := a.getDB()
	return common.NewMongoQueryOperation(ctx, db, opts)
}

// Create 创建
func (a *{{.TableName}}Dal) Create(ctx context.Context, item *{{.Pkg.Name}}.{{.TableName}}) error {
	db := a.getDB()
	result, err := db.InsertOne(ctx, item)
	if err != nil {
		common.Error(ctx, "insert record to mongo {{.RawTableName}} failed", common.Err(err))
		return err
	}
	{{if not (eq .IDName "")}}
	if oid, ok := result.InsertedID.(primitive.ObjectID); ok {
		item.{{.IDName}} = oid
	} else {
		common.Error(ctx, "insert record to mongo {{.TableName}} failed as inserted_id is not objectid")
	}
	{{else}}
		_ = result
	{{end}}
	return nil
}

// CreateItems 批量创建
func (a *{{.TableName}}Dal) CreateItems(ctx context.Context, items {{.Pkg.Name}}.{{.TableName}}List) error {
	if len(items) == 0 {
		return nil
	}
	documents := make([]any, len(items))
	for i, item := range items {
		documents[i] = item
	}
	result, err := a.getDB().InsertMany(ctx, documents)
	if err != nil {
		common.Error(ctx, "batch insert records to mongo {{.RawTableName}} failed", common.Err(err))
		return err
	}
	{{if not (eq .IDName "")}}
	for i, id := range result.InsertedIDs {
		if objectID, ok := id.(primitive.ObjectID); ok && items[i] != nil {
			items[i].{{.IDName}} = objectID
		}
	}
	{{else}}
		_ = result
	{{end}}
	return nil
}

func (a *{{.TableName}}Dal) GetAll(ctx context.Context, opts []common.Optioner, cols ...[]string) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	return a.GetLimitAll(ctx, opts, 0, cols...)
}
func (a *{{.TableName}}Dal) GetLimitAll(ctx context.Context, opts []common.Optioner,count int64, cols ...[]string) (item {{.Pkg.Name}}.{{.TableName}}List, err error) {
	op := a.getOperation(ctx, opts)
	op.SetLimit(count)
	if len(cols) > 0 {
		op.SetProjection(cols[0])
	}
	err = op.Query(&item)
	if err != nil {
		common.Error(ctx, "GetAll from mongo {{.RawTableName}} failed when call all/decode", common.Err(err))
		return nil, err
	}
	return
}

func (a *{{.TableName}}Dal) List(ctx context.Context, opts []common.Optioner, pageNum int, pageSize int, cols ...[]string) (list {{.Pkg.Name}}.{{.TableName}}List, total int64, err error) {
	op := a.getOperation(ctx, opts)
	total, err = op.Count()
	if err != nil {
		common.Error(ctx, "count {{.RawTableName}} failed", common.Err(err))
		return nil, 0, err
	}
	// Get paginated results
	skip := int64(pageNum * pageSize)
	limit := int64(pageSize)
	op.SetSkip(skip).SetLimit(limit)
	if len(cols) > 0 {
		op.SetProjection(cols[0])
	}
	err = op.Query(&list)
	if err != nil {
		common.Error(ctx, "query {{.RawTableName}} failed", common.Err(err))
		return nil, 0, err
	}
	return list, total, nil
}

// Count 按条件统计集合中的文档数。
// 它只执行 count，返回匹配 options 的总数。
func (a *{{.TableName}}Dal) Count(ctx context.Context, options []common.Optioner) (total int64, err error) {
	op := a.getOperation(ctx, options)
	total, err = op.Count()
	if err != nil {
		common.Error(ctx, "count {{.RawTableName}} failed", common.Err(err))
		return 0, err
	}
	return
}

func (a *{{.TableName}}Dal) GetOne(ctx context.Context, options []common.Optioner, cols ...[]string) (item *{{.Pkg.Name}}.{{.TableName}}, err error) {
	res, err := a.GetLimitAll(ctx, options, 1, cols...)
	if err != nil {
		return
	}
	if len(res) > 0 {
		item = res[0]
	}
	return
}

func (a *{{.TableName}}Dal) GetOneById(ctx context.Context, id primitive.ObjectID, cols ...[]string) (item *{{.Pkg.Name}}.{{.TableName}}, err error) {
	return a.GetOne(ctx, []common.Optioner{common.Eq("_id", id)}, cols...)
}

func (a *{{.TableName}}Dal) Set(ctx context.Context, opts []common.Optioner,updates map[string]any) (result *mongo.UpdateResult, err error) {
	return a.Update(ctx, opts, common.MongoMap{"$set": updates})
}
// update 支持bit位等操作。如果仅仅简单更新，且需要更简单，需要Set方法；
func (a *{{.TableName}}Dal) Update(ctx context.Context, opts []common.Optioner, updates common.MongoMap) (result *mongo.UpdateResult, err error) {
	filter := common.GenMongoOption(opts)
	db := a.getDB()
	result, err = db.UpdateMany(ctx, filter, updates)
	if err != nil {
		common.Error(ctx, "update mongo record {{.RawTableName}} failed", common.Err(err))
	}
	return
}
`
	tpl, err := template.New("common").Parse(codeTemplate)
	if err != nil {
		// 处理模板解析错误
		panic(err)
	}
	var content strings.Builder
	if err := tpl.Execute(&content, data); err != nil {
		// 处理模板执行错误
		panic(err)
	}
	file.GetImport(data.Pkg)
	file.AddBuilder(&content)
}

func genEntityList(class *Struct, file *astbasic.GenedGoFile) {
	// 1. Setup map keys
	fieldMap := make(map[string]*Field)
	for _, col := range class.Comment.Arrays {
		fieldMap[col] = nil
	}
	for _, col := range class.Comment.Maps {
		fieldMap[col] = nil
	}
	for _, col := range class.Comment.Sets {
		fieldMap[col] = nil
	}

	// 2. Populate map
	for _, field := range class.Fields {
		if _, ok := fieldMap[field.DbColumnName]; ok {
			fieldMap[field.DbColumnName] = field
		}
	}

	// 3. Prepare data for template
	type MethodData struct {
		MethodName string
		FieldType  string
		FieldName  string
	}

	type ListData struct {
		ListType   string
		EntityName string
		Arrays     []MethodData
		Maps       []MethodData
		Sets       []MethodData
	}

	data := ListData{
		ListType:   class.StructName + "List",
		EntityName: class.StructName,
	}

	// Process Arrays
	for _, col := range class.Comment.Arrays {
		field := fieldMap[col]
		if field == nil {
			log.Printf("Warning: Field %s not found in struct %s for array generation", col, class.StructName)
			continue
		}
		data.Arrays = append(data.Arrays, MethodData{
			MethodName: "Get" + field.Name + "List",
			FieldType:  field.Type.RefName(file),
			FieldName:  field.Name,
		})
	}

	// Process Maps
	for _, col := range class.Comment.Maps {
		field := fieldMap[col]
		if field == nil {
			log.Printf("Warning: Field %s not found in struct %s for map generation", col, class.StructName)
			continue
		}
		data.Maps = append(data.Maps, MethodData{
			MethodName: "GetMapBy" + field.Name,
			FieldType:  field.Type.RefName(file),
			FieldName:  field.Name,
		})
	}

	for _, col := range class.Comment.Sets {
		field := fieldMap[col]
		if field == nil {
			log.Printf("Warning: Field %s not found in struct %s for set generation", col, class.StructName)
			continue
		}
		data.Sets = append(data.Sets, MethodData{
			MethodName: "Get" + field.Name + "Set",
			FieldType:  field.Type.RefName(file),
			FieldName:  field.Name,
		})
	}

	// 4. Use template
	tmplText := `
type {{.ListType}} []*{{.EntityName}}
{{range .Arrays}}
func (l {{$.ListType}}) {{.MethodName}}() []{{.FieldType}} {
	data := make([]{{.FieldType}}, 0, len(l))
	for _, item := range l {
		if item != nil {
			data = append(data, item.{{.FieldName}})
		}
	}
	return data
}
{{end}}{{range .Maps}}
func (l {{$.ListType}}) {{.MethodName}}() map[{{.FieldType}}]*{{$.EntityName}} {
	data := make(map[{{.FieldType}}]*{{$.EntityName}}, len(l))
	for _, item := range l {
		if item != nil {
			data[item.{{.FieldName}}] = item
		}
	}
	return data
}
{{end}}{{range .Sets}}
// {{.MethodName}} collects unique {{.FieldName}} values from the list.
// It returns them in first-seen order, skipping nil elements.
func (l {{$.ListType}}) {{.MethodName}}() []{{.FieldType}} {
	seen := make(map[{{.FieldType}}]struct{}, len(l))
	data := make([]{{.FieldType}}, 0, len(l))
	for _, item := range l {
		if item == nil {
			continue
		}
		if _, ok := seen[item.{{.FieldName}}]; ok {
			continue
		}
		seen[item.{{.FieldName}}] = struct{}{}
		data = append(data, item.{{.FieldName}})
	}
	return data
}
{{end}}`

	tmpl, err := template.New("entityList").Parse(tmplText)
	if err != nil {
		panic(err)
	}

	var sb strings.Builder
	if err := tmpl.Execute(&sb, data); err != nil {
		panic(err)
	}

	file.AddBuilder(&sb)
}
