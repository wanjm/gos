package astinfo

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"github.com/wanjm/gos/astbasic"
)

const (
	globalPrefix = "__global_"
)

// typeToVariableName converts a type to a variable name suffix
// Examples:
//   - *redis.Client => redis_client
//   - *dal.AiBillingDal => dal_aiBillingDal
func typeToVariableName(typer Typer) string {
	// Get the underlying type (unwrap pointers)
	baseType := GetRootBasicType(typer)

	var pkgName string
	var typeName string

	// Extract package name and type name based on type
	switch t := baseType.(type) {
	case *Struct:
		pkgName = t.GoSource.Pkg.GetName()
		typeName = t.StructName
	case *Alias:
		pkgName = t.Gosourse.Pkg.GetName()
		typeName = t.Name
	case *Interface:
		pkgName = t.GoSource.Pkg.GetName()
		typeName = t.InterfaceName
	default:
		// For other types (RawType, etc.), use RefName
		typeStr := typer.RefName(nil)
		typeStr = strings.TrimPrefix(typeStr, "*")
		typeStr = strings.ReplaceAll(typeStr, ".", "_")
		if len(typeStr) > 0 {
			runes := []rune(typeStr)
			runes[0] = unicode.ToLower(runes[0])
			typeStr = string(runes)
		}
		return typeStr
	}

	// Combine package name and type name
	typeStr := pkgName + "_" + typeName

	// Lowercase the first character of the type name (after the last underscore)
	if idx := strings.LastIndex(typeStr, "_"); idx >= 0 && idx+1 < len(typeStr) {
		// Found underscore, lowercase the character after it
		runes := []rune(typeStr)
		runes[idx+1] = unicode.ToLower(runes[idx+1])
		typeStr = string(runes)
	}

	return typeStr
}

// initiator 方法可以产生variable；
// 结构体也可以产生variable；
type VariableGenerator interface {
	RequiredFields() []*Field //创建variale需要的其他变量；函数的参数，或者结构体的fields
	GeneredFields() []*Field
	GenerateDependcyCode(goGenerated *GenedFile) string
	GetInfo() string // 输出自身信息，便于报错；
}

// 初始化函数依赖关系节点
type DependNode struct {
	Generator          VariableGenerator
	Parent             []*DependNode
	returnVariableName string
	Needed             bool // true if transitively required by main project or routers
}

// getReturnName 获取返回值名称
func (d *DependNode) getReturnName() string {
	//此函数没有判空，是要求其他逻辑保证调用不到该函数。所以暂时不判空。如果有一天觉得无法保证。还是要改的；
	return d.getReturnField().Name
}

// getReturnField 获取返回值字段
func (d *DependNode) getReturnField() *Field {
	fields := d.Generator.GeneredFields()
	if len(fields) == 0 {
		return nil
	}
	return fields[0]
}

type InitGroup struct {
	Initorators []*DependNode
	Default     *DependNode
}

// addNode 添加节点
func (g *InitGroup) addNode(node *DependNode) {
	g.Initorators = append(g.Initorators, node)
	if g.Default == nil {
		g.Default = node
	} else if node.getReturnName() == "" {
		if g.Default.getReturnName() == "" {
			// 这里无法获取函数名，暂时注释掉
			fmt.Printf("more than one function return the same type %s,but without name\n", g.Default.getReturnField().Type.IDName())
		} else {
			g.Default = node
		}
	}
}

type InitManager struct {
	variableMap  VariableMap //存放已经准备好了变量对象；
	readyNode    []*DependNode
	project      *MainProject
	nameValue    map[string]string // 用于生成nameValue map[string]any代码的map
	autofillVars []*VarField       // global vars annotated with @gos auto
}

// Generate(goGenerated *GenedFile) error
func (im *InitManager) Generate(goGenerated *GenedFile) error {
	if len(im.readyNode) == 0 {
		return nil
	}
	// Create a sorted copy of nodes for variable definitions (keep original order for initialization)
	sortedNodes := make([]*DependNode, len(im.readyNode))
	copy(sortedNodes, im.readyNode)
	sort.Slice(sortedNodes, func(i, j int) bool {
		return sortedNodes[i].returnVariableName < sortedNodes[j].returnVariableName
	})

	var definition strings.Builder
	var call strings.Builder
	definition.WriteString("var (\n")
	// Write variable definitions in alphabetical order
	for _, node := range sortedNodes {
		if node.returnVariableName != "" {
			definition.WriteString(fmt.Sprintf("%s %s\n", node.returnVariableName, node.getReturnField().Type.RefName(goGenerated)))
		}
	}
	definition.WriteString(")\n")

	// Write initialization calls in dependency order (original readyNode order)
	call.WriteString("// initVariable constructs generated dependency values.\n")
	call.WriteString("// It initializes dependencies in topological order and fills annotated globals.\n")
	call.WriteString("func initVariable() {\n")
	for _, node := range im.readyNode {
		if node.returnVariableName != "" {
			call.WriteString(fmt.Sprintf("%s = ", node.returnVariableName))
		}
		call.WriteString(node.Generator.GenerateDependcyCode(goGenerated))
		call.WriteString("\n")
	}
	im.appendAutofillAssignments(&call, goGenerated)
	call.WriteString("}\n")
	goGenerated.AddBuilder(&definition)
	goGenerated.AddBuilder(&call)
	im.project.InitFuncs4All = append(im.project.InitFuncs4All, "initVariable")
	return nil
}

// appendAutofillAssignments writes pkg.Var = __global_xxx for @gos auto globals.
func (im *InitManager) appendAutofillAssignments(call *strings.Builder, goGenerated *GenedFile) {
	for _, vf := range im.autofillVars {
		if vf.Type == nil {
			fmt.Printf("autofill: skip %s in %s: type is nil\n", vf.Name, vf.GoSource.Path)
			continue
		}
		node := im.variableMap.getVariable(vf.Type, "")
		if node == nil || node.returnVariableName == "" {
			fmt.Printf("autofill: can't find ready initiator/autogen for %s (%s) in %s\n",
				vf.Name, vf.Type.IDName(), vf.GoSource.Path)
			continue
		}
		sourceCode := node.returnVariableName
		returnField := node.getReturnField()
		delta := PointerDepth(returnField.Type) - PointerDepth(vf.Type)
		if delta < 0 {
			sourceCode = "&" + sourceCode
		} else if delta > 0 {
			sourceCode = strings.Repeat("*", delta) + sourceCode
		}
		impt := goGenerated.GetImport(&vf.GoSource.Pkg.PkgBasic)
		call.WriteString(fmt.Sprintf("%s.%s = %s\n", impt.Name, vf.Name, sourceCode))
	}
}

// GenterateTestCode 生成测试代码
func (im *InitManager) GenterateTestCode(goGenerated *GenedFile) {
	goGenerated.GetImport(astbasic.SimplePackage("reflect", "reflect"))
	var testCode strings.Builder
	textTemplate := `
var nameValue map[string]interface{}
var typeValue map[reflect.Type]interface{}

// GetValue fills a pointer from the generated type lookup.
// It leaves non-pointers, nil pointers, and unknown types unchanged.
func GetValue(value any) {
	// 检查是否为指针类型（否则无法设置值）
	val := reflect.ValueOf(value)
	if val.Kind() != reflect.Ptr || val.IsNil() {
		return // 不是指针或指针为nil，无法设置值
	}
	// 获取指针指向的元素类型
	t := val.Elem().Type()
	// 查找对应的值
	if v, ok := typeValue[t]; ok {
		// 设置值
		val.Elem().Set(reflect.ValueOf(v))
	}
}
// GetValueByName returns a generated dependency by its configured name.
// It reads the name lookup populated by Prepare.
func GetValueByName(name string) any {
	return nameValue[name]
}

// prepareVariable rebuilds generated dependency lookup maps.
// It indexes initialized values by configured name and reflected type.
func prepareVariable() {
	typeValue = make(map[reflect.Type]interface{})
	nameValue = make(map[string]interface{})
	{{range $username, $value := .NameValue}}	
    	nameValue["{{$username}}"] = {{$value}}
	{{end}}
	{{range $value := .TypeValue}}	
    	typeValue[reflect.TypeOf({{$value}})] = {{$value}}
	{{end}}
}`

	tmpl, err := template.New("test").Parse(textTemplate)
	if err != nil {
		panic(err)
	}
	var typeValue []string
	for _, v := range im.variableMap {
		typeValue = append(typeValue, v.Default.returnVariableName)
	}
	sort.Strings(typeValue)
	err = tmpl.Execute(&testCode, struct {
		NameValue map[string]string
		TypeValue []string
	}{
		NameValue: im.nameValue,
		TypeValue: typeValue,
	})
	if err != nil {
		panic(err)
	}
	goGenerated.AddBuilder(&testCode)
}

func (mp *MainProject) InitInitorator() {
	mp.InitManager = &InitManager{
		variableMap: make(map[string]*InitGroup),
		project:     mp,
		nameValue:   make(map[string]string),
	}
	mp.InitManager.initInitorator()
}

// 返回初始化函数和map，key为Typer，value为相同返回值的数组
func (im *InitManager) collect() ([]*DependNode, VariableMap) {
	p := im.project
	dependNode := []*DependNode{}
	var waittingVariableMap VariableMap = make(map[string]*InitGroup)
	// 收集initiator到functions中；
	// 建立候选变量map
	for _, pkgName := range p.SortedPacakgeNames {
		pkg := p.Packages[pkgName]
		for _, function := range pkg.Initiator {
			node := waittingVariableMap.addVGenerator(function)
			dependNode = append(dependNode, node)
		}

		for _, className := range pkg.SortedStructNames {
			class := pkg.Structs[className]
			if class.Comment.AutoGen {
				exist := waittingVariableMap.getVariable(class, "")
				// 自动生成代码如果遇到其他有名字的，则放弃；
				if exist != nil && exist.getReturnName() == "" {
					continue
				}
				node := waittingVariableMap.addVGenerator(class)
				dependNode = append(dependNode, node)
			}
		}
	}
	dependNode = im.collectRpcClients(dependNode, waittingVariableMap)
	return dependNode, waittingVariableMap
}

// rpcClientGenerator provides one prpc or srpc interface value.
// The value is the generated client struct, and the node has no dependencies.
type rpcClientGenerator struct {
	iface *Interface
}

// RequiredFields returns no dependencies.
// Host and logger are not dependency-injected values.
func (g *rpcClientGenerator) RequiredFields() []*Field { return nil }

// GeneredFields returns the interface this client is wired as.
// The declared variable type is the interface, not the generated struct.
func (g *rpcClientGenerator) GeneredFields() []*Field {
	return []*Field{NewSimpleField(g.iface, "")}
}

// GenerateDependcyCode returns the &XxxStruct literal for this interface.
// ClientGen.ConstructExpr supplies the prpc or srpc expression.
func (g *rpcClientGenerator) GenerateDependcyCode(file *GenedFile) string {
	for _, gen := range clientGens {
		if gen.GetName() == g.iface.Comment.Type {
			return gen.ConstructExpr(g.iface, file)
		}
	}
	fmt.Printf("no client generator for %s\n", g.iface.IDName())
	return "nil"
}

// GetInfo identifies this client when a dependency cannot be initialized.
// It prints the interface id.
func (g *rpcClientGenerator) GetInfo() string {
	return "rpc client " + g.iface.IDName()
}

// collectRpcClients registers one provider for each prpc, srpc, or restrpc interface.
// The provider is keyed by the interface type so fields and globals of that type can wire it.
func (im *InitManager) collectRpcClients(dependNode []*DependNode, waiting VariableMap) []*DependNode {
	pkgNames := make([]string, 0, len(im.project.Packages))
	for name := range im.project.Packages {
		pkgNames = append(pkgNames, name)
	}
	sort.Strings(pkgNames)
	for _, pkgName := range pkgNames {
		pkg := im.project.Packages[pkgName]
		typeNames := make([]string, 0, len(pkg.Types))
		for name := range pkg.Types {
			typeNames = append(typeNames, name)
		}
		sort.Strings(typeNames)
		for _, name := range typeNames {
			iface, ok := pkg.Types[name].(*Interface)
			if !ok {
				continue
			}
			if iface.Comment.Type != Prpc && iface.Comment.Type != Srpc && iface.Comment.Type != Restrpc {
				continue
			}
			node := waiting.addVGenerator(&rpcClientGenerator{iface: iface})
			dependNode = append(dependNode, node)
		}
	}
	return dependNode
}

// getGeneratorModPath returns the module path for a VariableGenerator.
func getGeneratorModPath(g VariableGenerator) string {
	switch v := g.(type) {
	case *Function:
		return v.GoSource.Pkg.ModPath
	case *Struct:
		return v.GoSource.Pkg.ModPath
	case *rpcClientGenerator:
		return v.iface.GoSource.Pkg.ModPath
	default:
		return ""
	}
}

// isMainProject returns true if the package belongs to the main project.
func (im *InitManager) isMainProject(modPath string) bool {
	mainMod := im.project.CurrentProject.ModPath
	return mainMod != "" && (modPath == mainMod || strings.HasPrefix(modPath, mainMod+"/"))
}

// collectAutofillVars finds package-level vars annotated with @gos auto.
// A prpc, srpc, or restrpc interface variable is assigned only when it has that annotation.
func (im *InitManager) collectAutofillVars() []*VarField {
	p := im.project
	var result []*VarField
	for _, pkgName := range p.SortedPacakgeNames {
		pkg := p.Packages[pkgName]
		names := make([]string, 0, len(pkg.GlobalVar))
		for name := range pkg.GlobalVar {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			vf := pkg.GlobalVar[name]
			if vf.Comment.AutoFill {
				result = append(result, vf)
			}
		}
	}
	return result
}

// markNeededNodes marks roots (main project + router receivers + autofill sources) and transitively marks all dependencies.
func (im *InitManager) markNeededNodes(functions []*DependNode, waittingVariableMap VariableMap) {
	p := im.project

	// Collect router struct type IDs (structs with GroupName set).
	routerTypeIDs := make(map[string]struct{})
	for _, pkgName := range p.SortedPacakgeNames {
		pkg := p.Packages[pkgName]
		for _, structName := range pkg.SortedStructNames {
			router := pkg.Structs[structName]
			if router.Comment.GroupName != "" {
				routerTypeIDs[router.IDName()] = struct{}{}
			}
		}
	}

	// Mark roots: main project nodes and router receiver types.
	for _, node := range functions {
		if im.isMainProject(getGeneratorModPath(node.Generator)) {
			node.Needed = true
			continue
		}
		rf := node.getReturnField()
		if rf != nil {
			typeID := GetRootBasicType(rf.Type).IDName()
			if _, isRouter := routerTypeIDs[typeID]; isRouter {
				node.Needed = true
			}
		}
	}

	// Mark initiator/@gos auto (struct) sources required by @gos auto globals.
	for _, vf := range im.autofillVars {
		if vf.Type == nil {
			fmt.Printf("autofill: skip %s in %s: type is nil\n", vf.Name, vf.GoSource.Path)
			continue
		}
		source := waittingVariableMap.getVariable(vf.Type, "")
		if source == nil {
			fmt.Printf("autofill: can't find initiator/autogen for %s (%s) in %s\n",
				vf.Name, vf.Type.IDName(), vf.GoSource.Path)
			continue
		}
		source.Needed = true
	}

	// Recursively mark all parents of needed nodes.
	var markParents func(*DependNode)
	markParents = func(node *DependNode) {
		for _, parent := range node.Parent {
			if !parent.Needed {
				parent.Needed = true
				markParents(parent)
			}
		}
	}
	for _, node := range functions {
		if node.Needed {
			markParents(node)
		}
	}
}

// initInitorator 初始化初始化函数
func (im *InitManager) initInitorator() {
	// waittingVariableMap 是所有返回值的map；
	functions, waittingVariableMap := im.collect()
	im.autofillVars = im.collectAutofillVars()
	//将所有节点连接到父节点，
	// 通过watittingVariableMap关联；关联好了后，方便取出依赖关系都完成的节点，建成依赖树；
	for _, node := range functions {
		im.initParent(node, waittingVariableMap)
	}
	// Mark which nodes are needed (main project + router receivers + autofill + their dependencies).
	im.markNeededNodes(functions, waittingVariableMap)
	// Track used variable names to handle conflicts
	usedNames := make(map[string]int)
	// 每轮从functions中取出已经准备好了的function，放到ready的function中；仅处理Needed的节点。
	var found bool = true
	for found {
		found = false
		var index int = 0
		for _, node := range functions {
			if !node.Needed {
				continue
			}
			if im.variableMap.checkReady(node) {
				if node.getReturnField() != nil {
					var realName = node.getReturnName()
					var baseName string
					if realName != "" {
						// Prefer realName if it exists (for initiator functions with named returns)
						baseName = realName
					} else {
						// Use type name if realName is empty
						baseName = typeToVariableName(node.getReturnField().Type)
					}
					// Check for conflicts and append suffix if needed
					// Track base names (without prefix) to detect conflicts
					count := usedNames[baseName]
					var fullName string
					if count == 0 {
						// First occurrence, no suffix
						fullName = globalPrefix + baseName
					} else {
						// Conflict detected, append suffix starting from 0
						fullName = globalPrefix + baseName + "_" + strconv.Itoa(count-1)
					}
					usedNames[baseName] = count + 1
					node.returnVariableName = fullName
					// 如果realName为空，则覆盖，因为原本就没有计划要；
					im.nameValue[realName] = node.returnVariableName
				}
				found = true
				im.variableMap.addNode(node)
				im.readyNode = append(im.readyNode, node)
			} else {
				functions[index] = node
				index++
			}
		}
		functions = functions[:index]
	}
	if len(functions) > 0 {
		// for _, node := range functions {
		// 	fmt.Printf("can't init function\n")
		// }
	}
}

// initParent 初始化父节点
func (im *InitManager) initParent(node *DependNode, waittingVariableMap VariableMap) {
	params := node.Generator.RequiredFields()
	for _, param := range params {
		parent := waittingVariableMap.getVariable(param.Type, param.Name)
		if parent != nil {
			node.Parent = append(node.Parent, parent)
			continue
		}
		fmt.Printf("can't init field: %s of %s\n", param.Name, node.Generator.GetInfo())
	}
}

func (mp *MainProject) GetVariableName(typer Typer, name string) string {
	return mp.InitManager.variableMap.getVariable(typer, name).returnVariableName
}

func (mp *MainProject) GetVariableNode(typer Typer, name string) *DependNode {
	return mp.InitManager.variableMap.getVariable(typer, name)
}

type VariableMap map[string]*InitGroup //key是原始类型的名字"int"，"pkg.Struct"

func (vm VariableMap) getVariable(typer Typer, name string) *DependNode {
	name = astbasic.FirstLower(name)
	group := vm[typer.IDName()]
	if group == nil {
		return nil
	}
	for _, initorator := range group.Initorators {
		if initorator.getReturnName() == name {
			return initorator
		}
	}
	if len(group.Initorators) > 1 {
		fmt.Printf("more than one function return the same type %s, but %s expected\n", typer.IDName(), name)
	}
	return group.Default
}

// addVGenerator 添加初始化函数
func (im VariableMap) addVGenerator(function VariableGenerator) *DependNode {
	var node = &DependNode{
		Generator: function,
	}
	im.addNode(node)
	return node
}

// addNode 添加节点
func (im VariableMap) addNode(node *DependNode) {
	returnField := node.getReturnField()
	if returnField == nil {
		return
	}
	typer := returnField.Type
	group := im[typer.IDName()]
	if group == nil {
		group = &InitGroup{
			Initorators: []*DependNode{},
		}
		im[typer.IDName()] = group
	}
	group.addNode(node)
}

// checkReady 检查是否所有父节点都已初始化
func (im VariableMap) checkReady(node *DependNode) bool {
	for _, parent := range node.Parent {
		if parent.returnVariableName == "" {
			return false
		}
	}
	return true
}
